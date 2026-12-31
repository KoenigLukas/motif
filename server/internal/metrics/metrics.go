// Package metrics counts what the server does, writes it in the Prometheus
// text format for a store beside the server, and reads the course of a few
// values back from that store (ADR 0183). It is a small writer of its own: the
// server has some twenty families, and the client library would bring five
// modules with it.
//
// No label carries a name or anything a user typed: the labels are operationIds,
// status classes, sources, kinds of failure and the IDs of speakers.
package metrics

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// buckets are the upper bounds of the answer times in seconds. They are dense
// where a server on a small machine answers, 1 ms to 1 s.
var buckets = [...]float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Recent is the time Recent looks back.
const Recent = 5 * time.Minute

// recentMax bounds the remembered requests: with more in five minutes, the
// newest ones decide.
const recentMax = 2048

// Metrics holds the counters. Its methods are safe for concurrent use, and a
// nil *Metrics counts nothing.
type Metrics struct {
	now   func() time.Time
	start time.Time

	songsStarted, songsFailed, decoderFailed atomic.Int64

	mu          sync.Mutex
	requests    map[requestKey]*requestCount
	durations   map[string]*histogram // by API
	nodeFailed  map[string]int64      // by kind
	recent      []recentRequest       // a ring once it is full
	next        int
	cpuBefore   cpuSample
	cpuPercent  float64 // negative until known
	hostBefore  Host
	hostPercent float64 // negative until known
}

type requestKey struct{ api, operation, class string }

type requestCount struct {
	n       int64
	seconds float64
}

type histogram struct {
	counts [len(buckets) + 1]int64
	sum    float64
}

type recentRequest struct {
	at     time.Time
	took   time.Duration
	failed bool
}

// New returns the counters of a server that starts now; nil means time.Now.
func New(now func() time.Time) *Metrics {
	if now == nil {
		now = time.Now
	}
	return &Metrics{
		now: now, start: now(), cpuPercent: -1, hostPercent: -1,
		requests: map[requestKey]*requestCount{}, durations: map[string]*histogram{}, nodeFailed: map[string]int64{},
	}
}

// Started is when the server started.
func (m *Metrics) Started() time.Time { return m.start }

// Request counts one answered request of the API ("app", "client"). A
// streaming operation counts without its duration, which is the time the
// client stayed.
func (m *Metrics) Request(api, operation string, status int, took time.Duration, stream bool) {
	if m == nil {
		return
	}
	key := requestKey{api, operation, statusClass(status)}
	seconds := took.Seconds()
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.requests[key]
	if c == nil {
		c = &requestCount{}
		m.requests[key] = c
	}
	c.n++
	if stream {
		return
	}
	c.seconds += seconds
	h := m.durations[api]
	if h == nil {
		h = &histogram{}
		m.durations[api] = h
	}
	i, _ := slices.BinarySearch(buckets[:], seconds)
	h.counts[i]++
	h.sum += seconds
	if api != "app" {
		return
	}
	r := recentRequest{at: m.now(), took: took, failed: status >= 500}
	if len(m.recent) < recentMax {
		m.recent = append(m.recent, r)
		return
	}
	m.recent[m.next] = r
	m.next = (m.next + 1) % recentMax
}

// statusClass is "2xx" to "5xx"; an answer without a status was a 200.
func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	}
	return "2xx"
}

// SongStarted counts a file that begins to play.
func (m *Metrics) SongStarted() {
	if m != nil {
		m.songsStarted.Add(1)
	}
}

// SongsFailed counts files that were skipped because they could not be played.
func (m *Metrics) SongsFailed(n int) {
	if m != nil {
		m.songsFailed.Add(int64(n))
	}
}

// DecoderFailed counts a file the decoder did not open or whose sound broke
// off before its end.
func (m *Metrics) DecoderFailed() {
	if m != nil {
		m.decoderFailed.Add(1)
	}
}

// NodeCallFailed counts a failed call to a speaker node by its kind.
func (m *Metrics) NodeCallFailed(kind string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.nodeFailed[kind]++
	m.mu.Unlock()
}

// Songs returns the files started and failed since the start.
func (m *Metrics) Songs() (started, failed int64) {
	return m.songsStarted.Load(), m.songsFailed.Load()
}

// RecentRequests sums up the App API requests of the last five minutes.
type RecentRequests struct {
	Count, Failed int
	Median, P95   time.Duration
}

// RecentRequests returns the requests of the last five minutes (Recent).
func (m *Metrics) RecentRequests() RecentRequests {
	var out RecentRequests
	m.mu.Lock()
	since := m.now().Add(-Recent)
	took := make([]time.Duration, 0, len(m.recent))
	for _, r := range m.recent {
		if r.at.Before(since) {
			continue
		}
		took = append(took, r.took)
		if r.failed {
			out.Failed++
		}
	}
	m.mu.Unlock()
	out.Count = len(took)
	if out.Count > 0 {
		slices.Sort(took)
		out.Median = took[(len(took)-1)/2]
		out.P95 = took[(len(took)*95+99)/100-1]
	}
	return out
}
