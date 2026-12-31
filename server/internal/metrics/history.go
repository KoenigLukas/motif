package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// historyTimeout bounds the reads of one course; the page still has the
// current state when the store is slow.
const historyTimeout = 3 * time.Second

// maxStoreAnswer bounds one answer of the store: a few hundred numbers.
const maxStoreAnswer = 1 << 20

// Step is a range the store is asked for and the distance of its points.
type Step struct{ Range, Step time.Duration }

// query is one series of the monitoring page. %s is the window of a point: at
// least four scrapes, and the whole step, so nothing between two points is
// lost.
type query struct{ name, promql string }

var queries = [...]query{
	{"memoryBytes", `max_over_time(process_resident_memory_bytes{job="motif"}[%s])`},
	{"cpuPercent", `100 * rate(process_cpu_seconds_total{job="motif"}[%s])`},
	{"answerMedianMs", `1000 * histogram_quantile(0.5, sum(rate(motif_http_request_duration_seconds_bucket{job="motif",api="app"}[%s])) by (le))`},
	{"answerP95Ms", `1000 * histogram_quantile(0.95, sum(rate(motif_http_request_duration_seconds_bucket{job="motif",api="app"}[%s])) by (le))`},
	{"playing", `max_over_time(motif_playback_playing{job="motif"}[%s])`},
	{"speakersOnline", `min_over_time(motif_speakers_online{job="motif"}[%s])`},
	{"hostCpuPercent", `100 * sum(rate(motif_host_cpu_seconds_total{job="motif",mode="busy"}[%[1]s])) / sum(rate(motif_host_cpu_seconds_total{job="motif",mode="all"}[%[1]s]))`},
	{"hostMemoryPercent", `100 * max_over_time(motif_host_memory_used_bytes{job="motif"}[%[1]s]) / max_over_time(motif_host_memory_bytes{job="motif"}[%[1]s])`},
	{"hostTemperature", `max_over_time(motif_host_temperature_celsius{job="motif"}[%s])`},
}

// speakerQuery is the share of a point in which each speaker was online.
const speakerQuery = `avg by (speaker) (avg_over_time(motif_speaker_online{job="motif"}[%s]))`

// Series is one value over a range. A NaN means nothing was measured.
type Series struct {
	Name   string
	From   time.Time
	Step   time.Duration
	Values []float64
}

// Store reads from a server with the Prometheus query API.
type Store struct {
	url    string
	client *http.Client
}

// NewStore returns the store at the base address; nil for an empty one.
func NewStore(base string) *Store {
	if base == "" {
		return nil
	}
	return &Store{url: strings.TrimSuffix(base, "/") + "/api/v1/query_range", client: &http.Client{
		Timeout: historyTimeout,
		// The store is a neighbour with a plain address: no proxy, no redirect.
		Transport:     &http.Transport{MaxIdleConnsPerHost: len(queries), IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// ErrNoStore means the server runs without a store.
var ErrNoStore = errors.New("metrics: no store is set")

// History reads every series up to now, and the course of each speaker by its
// ID. It fails as a whole: half a page of charts would look like a fault of the
// server.
func (s *Store) History(ctx context.Context, now time.Time, step Step) (series []Series, speakers map[string][]float64, err error) {
	if s == nil {
		return nil, nil, ErrNoStore
	}
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	// Points on whole steps, so a course does not jitter from read to read.
	end := now.Truncate(step.Step)
	from := end.Add(-step.Range)
	window := promDuration(max(step.Step, time.Minute))
	out, errs := make([]Series, len(queries)), make([]error, len(queries)+1)
	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Go(func() {
			out[i] = Series{Name: q.name, From: from, Step: step.Step}
			var read map[string][]float64
			read, errs[i] = s.read(ctx, fmt.Sprintf(q.promql, window), "", from, end, step.Step)
			if out[i].Values = read[""]; out[i].Values == nil {
				out[i].Values = unknown(from, end, step.Step)
			}
		})
	}
	wg.Go(func() {
		speakers, errs[len(queries)] = s.read(ctx, fmt.Sprintf(speakerQuery, window), "speaker", from, end, step.Step)
	})
	wg.Wait()
	return out, speakers, errors.Join(errs...)
}

func promDuration(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + "s" }

// unknown is a series of which nothing was measured.
func unknown(from, end time.Time, step time.Duration) []float64 {
	out := make([]float64, int(end.Sub(from)/step)+1)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

// read asks for a query and puts its points on the steps, for each value of the
// label.
func (s *Store) read(ctx context.Context, promql, label string, from, end time.Time, step time.Duration) (map[string][]float64, error) {
	q := url.Values{
		"query": {promql}, "start": {strconv.FormatInt(from.Unix(), 10)}, "end": {strconv.FormatInt(end.Unix(), 10)},
		"step": {promDuration(step)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metrics: the store answered %d", resp.StatusCode)
	}
	var answer struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string    `json:"metric"`
				Values [][2]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxStoreAnswer)).Decode(&answer); err != nil {
		return nil, fmt.Errorf("metrics: answer of the store: %w", err)
	}
	if answer.Status != "success" {
		return nil, errors.New("metrics: the store refused the query")
	}
	out := map[string][]float64{}
	for _, r := range answer.Data.Result {
		values := out[r.Metric[label]]
		if values == nil {
			values = unknown(from, end, step)
			out[r.Metric[label]] = values
		}
		for _, p := range r.Values {
			at, err1 := strconv.ParseFloat(string(p[0]), 64)
			v, err2 := strconv.ParseFloat(strings.Trim(string(p[1]), `"`), 64)
			i := int(math.Round((at - float64(from.Unix())) / step.Seconds()))
			if err1 == nil && err2 == nil && i >= 0 && i < len(values) && !math.IsInf(v, 0) {
				values[i] = v
			}
		}
	}
	return out, nil
}
