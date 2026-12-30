package supervise

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock records the waits and advances by them at once.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
	// onSleep runs before a wait returns; it may end the context.
	onSleep func()
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	f := c.onSleep
	c.mu.Unlock()
	if f != nil {
		f()
	}
	return ctx.Err()
}

// Verifies: NFR-OPS-004 (a panic in a background loop is logged with its
// stack and the loop restarts with a backoff; cancellation stops it)
func TestLoop(t *testing.T) {
	tests := []struct {
		name string
		// panics is how many runs panic before one returns; -1 panics always.
		panics int
		// runFor is how long each run takes on the clock.
		runFor time.Duration
		// cancelAfterWaits ends the context during that wait (0: never).
		cancelAfterWaits int
		cancelFirst      bool
		wantRuns         int
		wantWaits        []time.Duration
	}{
		{name: "returns: one run", panics: 0, wantRuns: 1},
		{name: "panics are restarted with a doubling backoff", panics: 3, wantRuns: 4,
			wantWaits: []time.Duration{MinBackoff, 2 * MinBackoff, 4 * MinBackoff}},
		{name: "backoff is capped", panics: 10, wantRuns: 11,
			wantWaits: []time.Duration{MinBackoff, 2 * MinBackoff, 4 * MinBackoff, 8 * MinBackoff, 16 * MinBackoff,
				32 * MinBackoff, 64 * MinBackoff, 128 * MinBackoff, 256 * MinBackoff, MaxBackoff}},
		{name: "a long healthy run resets the backoff", panics: 3, runFor: MaxBackoff, wantRuns: 4,
			wantWaits: []time.Duration{MinBackoff, MinBackoff, MinBackoff}},
		{name: "cancellation during the backoff stops it", panics: -1, cancelAfterWaits: 2, wantRuns: 2,
			wantWaits: []time.Duration{MinBackoff, 2 * MinBackoff}},
		{name: "an ended context runs once and does not restart", panics: -1, cancelFirst: true, wantRuns: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelFirst {
				cancel()
			}
			clk := &fakeClock{now: time.Unix(0, 0)}
			clk.onSleep = func() {
				if len(clk.waits) == tc.cancelAfterWaits {
					cancel()
				}
			}
			var buf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&buf, nil))
			runs := 0
			done := make(chan struct{})
			go func() {
				defer close(done)
				loop(ctx, log, "test job", func(context.Context) {
					runs++
					clk.mu.Lock()
					clk.now = clk.now.Add(tc.runFor)
					clk.mu.Unlock()
					if tc.panics < 0 || runs <= tc.panics {
						panic("boom")
					}
				}, clk)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("loop did not return")
			}
			if runs != tc.wantRuns {
				t.Errorf("runs = %d, want %d", runs, tc.wantRuns)
			}
			if len(clk.waits) != len(tc.wantWaits) {
				t.Fatalf("waits = %v, want %v", clk.waits, tc.wantWaits)
			}
			for i := range clk.waits {
				if clk.waits[i] != tc.wantWaits[i] {
					t.Errorf("waits = %v, want %v", clk.waits, tc.wantWaits)
					break
				}
			}
			logged := strings.Count(buf.String(), `"msg":"background goroutine panicked"`)
			wantLogged := tc.wantRuns
			if tc.panics >= 0 {
				wantLogged = tc.panics
			}
			if logged != wantLogged {
				t.Errorf("panic records = %d, want %d:\n%s", logged, wantLogged, buf.String())
			}
			if wantLogged > 0 && (!strings.Contains(buf.String(), `"goroutine":"test job"`) ||
				!strings.Contains(buf.String(), `"panic":"boom"`) || !strings.Contains(buf.String(), "supervise_test.go")) {
				t.Errorf("panic record lacks name, value or stack:\n%s", buf.String())
			}
		})
	}
}

// Verifies: NFR-OPS-004 (a panic in one-shot work is logged with its stack
// and returned as an error, once; fn's own result passes through)
func TestRecover(t *testing.T) {
	plain := errors.New("plain failure")
	tests := []struct {
		name       string
		fn         func() error
		wantErr    error
		wantLogged bool
	}{
		{name: "success", fn: func() error { return nil }},
		{name: "error passes through", fn: func() error { return plain }, wantErr: plain},
		{name: "panic is an error", fn: func() error { panic("boom") }, wantErr: ErrPanicked, wantLogged: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			runs := 0
			err := Recover(slog.New(slog.NewJSONHandler(&buf, nil)), "one shot", func() error { runs++; return tc.fn() })
			if runs != 1 {
				t.Errorf("runs = %d, want 1", runs)
			}
			if tc.wantErr == nil && err != nil || tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
			out := buf.String()
			logged := strings.Contains(out, `"msg":"background goroutine panicked"`) && strings.Contains(out, `"goroutine":"one shot"`) &&
				strings.Contains(out, `"panic":"boom"`) && strings.Contains(out, "supervise_test.go")
			if logged != tc.wantLogged || !tc.wantLogged && out != "" {
				t.Errorf("log = %q, want a panic record: %v", out, tc.wantLogged)
			}
		})
	}
}

// Verifies: NFR-OPS-004 (many parts run at once within the bound, each once;
// an error or a panic in one is returned and ends the rest)
func TestEach(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	var (
		mu      sync.Mutex
		runs    [100]int
		running int
		most    int
	)
	err := Each(log, "part", len(runs), 4, func(i int) error {
		mu.Lock()
		runs[i]++
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(100 * time.Microsecond)
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	})
	if err != nil || most > 4 {
		t.Errorf("err = %v, %d at once, want at most 4", err, most)
	}
	for i, n := range runs {
		if n != 1 {
			t.Errorf("part %d ran %d times", i, n)
		}
	}

	plain := errors.New("plain failure")
	for name, tc := range map[string]struct {
		fail func() error
		want error
	}{
		"error": {func() error { return plain }, plain},
		"panic": {func() error { panic("boom") }, ErrPanicked},
	} {
		started := 0
		err := Each(log, "part", 10, 1, func(i int) error {
			started++
			if i == 2 {
				return tc.fail()
			}
			return nil
		})
		if !errors.Is(err, tc.want) || started != 3 {
			t.Errorf("%s: err = %v after %d parts, want %v after 3", name, err, started, tc.want)
		}
	}
	if err := Each(log, "part", 0, 4, func(int) error { return plain }); err != nil {
		t.Errorf("no parts: %v", err)
	}
}
