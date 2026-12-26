package lifecycle

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// uploadHarness is a harness whose lifecycle logs through a real
// logging.Handler into sink and ships sink's queue.
type uploadHarness struct {
	*harness
	sink  *logging.Sink
	takes *takeRecorder
	fill  *slog.Logger // feeds the sink like the rest of the agent
}

// takeRecorder is the sink, recording the limits of each Take.
type takeRecorder struct {
	*logging.Sink
	mu     sync.Mutex
	limits [][2]int
}

func (r *takeRecorder) Take(maxLines, maxBytes int) []logging.Line {
	r.mu.Lock()
	r.limits = append(r.limits, [2]int{maxLines, maxBytes})
	r.mu.Unlock()
	return r.Sink.Take(maxLines, maxBytes)
}

func (r *takeRecorder) get() [][2]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][2]int(nil), r.limits...)
}

func newUploadHarness(t *testing.T, initial state.State) *uploadHarness {
	t.Helper()
	h := newHarness(t, initial)
	h.api.heartbeat = beatOK
	sink := logging.NewSink()
	log, err := logging.NewWithSink(h.logs, "debug", "lifecycle", sink)
	if err != nil {
		t.Fatal(err)
	}
	takes := &takeRecorder{Sink: sink}
	h.l, err = New(Deps{
		Dir: h.dir, Identity: nodeIdentity(t), NewAPI: h.api.factory, NodeAPIPort: 7443,
		Logger: log, Clock: h.clock, Reporter: h.rep, Logs: takes,
	})
	if err != nil {
		t.Fatal(err)
	}
	fill := slog.New(logging.NewHandler(slog.NewTextHandler(io.Discard, nil), slog.LevelDebug, sink))
	return &uploadHarness{harness: h, sink: sink, takes: takes, fill: fill}
}

// queue logs n lines "line NNNNN" padded to at least pad characters and
// returns their texts.
func (h *uploadHarness) queue(n, pad int) []string {
	out := make([]string, n)
	for i := range out {
		s := fmt.Sprintf("line %05d ", i)
		if len(s) < pad {
			s += strings.Repeat("x", pad-len(s))
		}
		h.fill.Info(s)
		out[i] = s
	}
	return out
}

func (h *uploadHarness) batches() [][]logging.Line {
	h.api.mu.Lock()
	defer h.api.mu.Unlock()
	return append([][]logging.Line(nil), h.api.batches...)
}

func texts(ls []logging.Line) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Text
	}
	return out
}

// stored is the texts of the batches the fake stored (failed indexes
// excluded), in order.
func stored(bs [][]logging.Line, failed ...int) []string {
	skip := map[int]bool{}
	for _, f := range failed {
		skip[f] = true
	}
	var out []string
	for i, b := range bs {
		if !skip[i] {
			out = append(out, texts(b)...)
		}
	}
	return out
}

func bodySize(b []logging.Line) int {
	n := controlclient.LogBatchOverhead - 1
	for _, l := range b {
		n += l.Cost()
	}
	return n
}

// Verifies: FR-OPS-013, FR-SEC-003 (after an answered heartbeat the queued
// lines are uploaded with the node credential; nothing before the first
// answered heartbeat)
func TestRunUploadsLogsAfterHeartbeat(t *testing.T) {
	h := newUploadHarness(t, adoptedState())
	h.api.maxCalls = 4
	h.api.heartbeat = func(n int) (controlclient.HeartbeatResult, error) {
		if n == 0 {
			return controlclient.HeartbeatResult{}, apiErr("heartbeat", http.StatusServiceUnavailable, "database_unavailable")
		}
		return beatOK(n)
	}
	want := h.queue(5, 0)
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatal(err)
	}
	if ops := strings.Join(h.api.ops(), ","); ops != "heartbeat,heartbeat,upload,heartbeat" {
		t.Fatalf("calls %s", ops)
	}
	up := h.api.callsOf("upload")[0]
	if up.cred != cred || !up.callerOK {
		t.Errorf("upload credential %q, bounded %v", up.cred, up.callerOK)
	}
	got := texts(h.batches()[0])
	// The failed heartbeat's warning is queued after the five lines.
	if len(got) != 6 || fmt.Sprint(got[:5]) != fmt.Sprint(want) || !strings.HasPrefix(got[5], "heartbeat failed") {
		t.Errorf("uploaded %q", got)
	}
	if h.sink.Pending() != 0 {
		t.Errorf("%d lines left", h.sink.Pending())
	}
}

// Verifies: FR-OPS-014 (a batch holds at most 1000 lines, and its body
// stays under 64 KiB)
func TestRunUploadBatchLimits(t *testing.T) {
	t.Run("lines", func(t *testing.T) {
		h := newUploadHarness(t, adoptedState())
		// With its timestamp every line costs over 65 bytes, so 1000 lines
		// never fit in 64 KiB: the line limit is checked as Take's argument.
		h.api.maxCalls = 30
		want := h.queue(2500, 0)
		if err := h.l.Run(h.ctx); err != nil {
			t.Fatal(err)
		}
		bs := h.batches()
		takes := h.takes.get()
		if len(bs) < 3 || len(takes) < len(bs) {
			t.Fatalf("%d batches, %d takes", len(bs), len(takes))
		}
		for i, tk := range takes {
			if tk != [2]int{1000, 64<<10 - 1 - 12} {
				t.Errorf("take %d limits %v, want 1000 lines and 64 KiB - 13 bytes", i, tk)
			}
		}
		for i, b := range bs {
			if len(b) > 1000 || bodySize(b) >= controlclient.MaxLogBodyBytes {
				t.Errorf("batch %d: %d lines, %d bytes", i, len(b), bodySize(b))
			}
		}
		if fmt.Sprint(stored(bs)) != fmt.Sprint(want) {
			t.Error("lines out of order or lost")
		}
	})
	t.Run("bytes", func(t *testing.T) {
		h := newUploadHarness(t, adoptedState())
		h.api.maxCalls = 20
		want := h.queue(60, 4000)
		if err := h.l.Run(h.ctx); err != nil {
			t.Fatal(err)
		}
		bs := h.batches()
		if len(bs) < 4 {
			t.Fatalf("%d batches, want the 60 lines of 4 KB split", len(bs))
		}
		for i, b := range bs {
			size := bodySize(b)
			if size >= controlclient.MaxLogBodyBytes {
				t.Errorf("batch %d body %d bytes, want under 64 KiB", i, size)
			}
			if i < len(bs)-1 && size+b[0].Cost() < controlclient.MaxLogBodyBytes-1 {
				t.Errorf("batch %d body %d bytes: another line would have fit", i, size)
			}
		}
		if fmt.Sprint(stored(bs)) != fmt.Sprint(want) {
			t.Error("lines out of order or lost")
		}
	})
}

// Verifies: FR-OPS-014 (413 keeps the lines and halves the batch, which
// grows again after a success; a single refused line is dropped)
func TestRunUploadTooLargeHalves(t *testing.T) {
	h := newUploadHarness(t, adoptedState())
	h.api.maxCalls = 8
	h.api.upload = func(n int, _ []logging.Line) error {
		if n == 0 {
			return fmt.Errorf("upload logs: %w", &controlclient.TooLargeError{API: &controlclient.APIError{Status: 413, Code: "body_too_large"}})
		}
		return nil
	}
	want := h.queue(1500, 0)
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatal(err)
	}
	bs := h.batches()
	takes := h.takes.get()
	if len(bs) < 3 || len(takes) < 3 {
		t.Fatalf("%d batches, %d takes", len(bs), len(takes))
	}
	refused := bodySize(bs[0]) - controlclient.LogBatchOverhead + 1 // its Cost sum
	// The refused batch is halved by lines and bytes, then doubled after
	// the success.
	if takes[1] != [2]int{len(bs[0]) / 2, refused / 2} {
		t.Errorf("take after 413 %v, want half of %d lines and %d bytes", takes[1], len(bs[0]), refused)
	}
	if takes[2] != [2]int{takes[1][0] * 2, takes[1][1] * 2} {
		t.Errorf("take after the success %v, want double %v", takes[2], takes[1])
	}
	if len(bs[1]) > len(bs[0])/2 || len(bs[2]) <= len(bs[1]) {
		t.Errorf("batch sizes %d, %d, %d", len(bs[0]), len(bs[1]), len(bs[2]))
	}
	if fmt.Sprint(stored(bs, 0)) != fmt.Sprint(want) {
		t.Error("lines out of order or lost")
	}

	t.Run("one line", func(t *testing.T) {
		h := newUploadHarness(t, adoptedState())
		h.api.maxCalls = 4
		h.api.upload = func(int, []logging.Line) error {
			return fmt.Errorf("upload logs: %w", &controlclient.TooLargeError{API: &controlclient.APIError{Status: 413}})
		}
		h.queue(1, 0)
		if err := h.l.Run(h.ctx); err != nil {
			t.Fatal(err)
		}
		if n := h.api.count("upload"); n != 1 {
			t.Errorf("%d uploads, want the refused line dropped after one", n)
		}
		if h.sink.Pending() != 0 || !strings.Contains(h.logs.String(), "1 log line dropped") {
			t.Errorf("pending %d, log:\n%s", h.sink.Pending(), h.logs.String())
		}
	})
}

// Verifies: FR-OPS-013, NFR-OPS-002 (lines are kept on other failures and
// sent after the next heartbeat; failure logs are debug, never queued, and
// hold no credential; 401 and 404 stay the heartbeat's to judge)
func TestRunUploadFailureKeepsLines(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"unreachable", fmt.Errorf("upload logs: %w", io.ErrUnexpectedEOF)},
		{"5xx", apiErr("upload logs", http.StatusServiceUnavailable, "database_unavailable")},
		{"401", apiErr("upload logs", http.StatusUnauthorized, controlclient.CodeUnauthenticated)},
		{"404", apiErr("upload logs", http.StatusNotFound, controlclient.CodeNotFound)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newUploadHarness(t, adoptedState())
			h.api.maxCalls = 5
			h.api.upload = func(n int, _ []logging.Line) error {
				if n == 0 {
					return tt.err
				}
				return nil
			}
			want := h.queue(4, 0)
			if err := h.l.Run(h.ctx); err != nil {
				t.Fatal(err)
			}
			if ops := strings.Join(h.api.ops(), ","); ops != "heartbeat,upload,heartbeat,upload,heartbeat" {
				t.Fatalf("calls %s", ops)
			}
			bs := h.batches()
			if fmt.Sprint(texts(bs[0])) != fmt.Sprint(want) || fmt.Sprint(texts(bs[1])) != fmt.Sprint(want) {
				t.Errorf("batches %q, want the same lines again and no failure log among them", bs)
			}
			out := h.logs.String()
			if !strings.Contains(out, `"level":"DEBUG","msg":"log upload failed`) {
				t.Errorf("no debug failure log:\n%s", out)
			}
			if strings.Contains(out, cred) {
				t.Errorf("credential in the log:\n%s", out)
			}
			if s := h.saved(t); s.NeedsSetup {
				t.Errorf("an upload answer marked the node for setup: %+v", s)
			}
		})
	}
}

// Verifies: FR-OPS-013 (nothing is uploaded while not paired, nor by setup)
func TestUploadOnlyWhenPaired(t *testing.T) {
	t.Run("not paired", func(t *testing.T) {
		st := adoptedState()
		st.Paired = false
		h := newUploadHarness(t, st)
		h.api.maxCalls = 3
		h.queue(3, 0)
		if err := h.l.Run(h.ctx); err != nil {
			t.Fatal(err)
		}
		if n := h.api.count("upload"); n != 0 || h.sink.Pending() != 3 {
			t.Errorf("uploads %d, pending %d", n, h.sink.Pending())
		}
	})
	t.Run("setup", func(t *testing.T) {
		h := newUploadHarness(t, state.State{ServerURL: serverURL, ServerFingerprint: pinFP})
		h.api.register = adopted
		h.api.issue = issued
		h.queue(3, 0)
		if err := h.l.Setup(h.ctx); err != nil {
			t.Fatal(err)
		}
		if n := h.api.count("upload"); n != 0 {
			t.Errorf("setup uploaded %d batches", n)
		}
	})
}

// Verifies: FR-OPS-013 (an upload is bounded by the time left until the
// next heartbeat, so it never delays it).
func TestRunUploadBoundedByNextHeartbeat(t *testing.T) {
	h := newUploadHarness(t, adoptedState())
	h.api.maxCalls = 3
	h.queue(3, 0)
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatal(err)
	}
	h.api.mu.Lock()
	left := append([]time.Duration(nil), h.api.uploadLeft...)
	h.api.mu.Unlock()
	if len(left) == 0 {
		t.Fatal("no upload had a deadline")
	}
	for _, d := range left {
		if d <= 0 || d > h.l.period() {
			t.Errorf("upload had %v left, want (0, %v]", d, h.l.period())
		}
	}
}
