package metrics

import (
	"bytes"
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// ContentType is that of the Prometheus text format.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Text collects metric families in the Prometheus text format.
type Text struct{ b bytes.Buffer }

// Bytes returns what was written.
func (t *Text) Bytes() []byte { return t.b.Bytes() }

// Family starts a family; its samples follow. Kind is counter, gauge or
// histogram.
func (t *Text) Family(name, kind, help string) {
	t.b.WriteString("# HELP " + name + " " + strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(help) + "\n# TYPE " + name + " " + kind + "\n")
}

var escapeLabel = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// Sample writes one value; labels are names and values in turn.
func (t *Text) Sample(name string, v float64, labels ...string) {
	t.b.WriteString(name)
	for i := 0; i+1 < len(labels); i += 2 {
		if i == 0 {
			t.b.WriteByte('{')
		} else {
			t.b.WriteByte(',')
		}
		t.b.WriteString(labels[i] + `="` + escapeLabel.Replace(labels[i+1]) + `"`)
	}
	if len(labels) > 1 {
		t.b.WriteByte('}')
	}
	t.b.WriteString(" " + number(v) + "\n")
}

// Single writes a family of one sample without labels.
func (t *Text) Single(name, kind, help string, v float64) {
	t.Family(name, kind, help)
	t.Sample(name, v)
}

func number(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// WriteCounters writes everything m counted, in a fixed order.
func (m *Metrics) WriteCounters(t *Text) {
	m.mu.Lock()
	keys := make([]requestKey, 0, len(m.requests))
	for k := range m.requests {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b requestKey) int {
		return cmp.Or(cmp.Compare(a.api, b.api), cmp.Compare(a.operation, b.operation), cmp.Compare(a.class, b.class))
	})
	t.Family("motif_http_requests_total", "counter", "Answered requests.")
	for _, k := range keys {
		t.Sample("motif_http_requests_total", float64(m.requests[k].n), "api", k.api, "operation", k.operation, "class", k.class)
	}
	t.Family("motif_http_operation_seconds_total", "counter", "Time spent on the requests of an operation, without streams and uploads.")
	for _, k := range keys {
		if s := m.requests[k].seconds; s > 0 {
			t.Sample("motif_http_operation_seconds_total", s, "api", k.api, "operation", k.operation, "class", k.class)
		}
	}
	t.Family("motif_http_request_duration_seconds", "histogram", "Answer times, without streams and uploads.")
	apis := make([]string, 0, len(m.durations))
	for a := range m.durations {
		apis = append(apis, a)
	}
	slices.Sort(apis)
	for _, a := range apis {
		h, sum := m.durations[a], int64(0)
		for i, le := range buckets {
			sum += h.counts[i]
			t.Sample("motif_http_request_duration_seconds_bucket", float64(sum), "api", a, "le", number(le))
		}
		sum += h.counts[len(buckets)]
		t.Sample("motif_http_request_duration_seconds_bucket", float64(sum), "api", a, "le", "+Inf")
		t.Sample("motif_http_request_duration_seconds_sum", h.sum, "api", a)
		t.Sample("motif_http_request_duration_seconds_count", float64(sum), "api", a)
	}
	kinds := make([]string, 0, len(m.nodeFailed))
	for k := range m.nodeFailed {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	t.Family("motif_node_call_failures_total", "counter", "Failed calls to speaker nodes.")
	for _, k := range kinds {
		t.Sample("motif_node_call_failures_total", float64(m.nodeFailed[k]), "kind", k)
	}
	m.mu.Unlock()
	t.Single("motif_songs_started_total", "counter", "Files begun.", float64(m.songsStarted.Load()))
	t.Single("motif_songs_failed_total", "counter", "Files skipped because they could not be played.", float64(m.songsFailed.Load()))
	t.Single("motif_decoder_failures_total", "counter", "Files the decoder did not open or whose sound broke off.", float64(m.decoderFailed.Load()))
}

// Write writes the numbers of the process.
func (p Process) Write(t *Text) {
	t.Single("process_resident_memory_bytes", "gauge", "Memory the process holds.", float64(p.ResidentBytes))
	t.Single("process_cpu_seconds_total", "counter", "Processor time used.", p.CPUSeconds)
	t.Single("go_goroutines", "gauge", "Goroutines.", float64(p.Goroutines))
	t.Single("go_heap_objects_bytes", "gauge", "Memory of live and unswept objects.", float64(p.HeapBytes))
	t.Single("go_memory_total_bytes", "gauge", "Memory Go took from the system.", float64(p.GoBytes))
	t.Single("go_gc_cycles_total", "counter", "Completed garbage collections.", float64(p.GCCycles))
}
