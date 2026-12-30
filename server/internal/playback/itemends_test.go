package playback

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Verifies: FR-AUDIO-017 (each end of the engine is acted on once; an older
// token of the same session is ignored), ADR 0073 point 5
func TestItemEndsEnded(t *testing.T) {
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	e := NewItemEnds()
	sid := uuid.New()
	e.Ended(ItemEnd{SessionID: sid, Token: 2})
	if got := e.Pass(t.Context(), now, quiet()); got != itemEndIdleWait {
		t.Errorf("unbound pass waits %s", got)
	}
	var mu sync.Mutex
	var ended []ItemEnd
	e.Bind(func(_ context.Context, end ItemEnd, retry bool) error {
		if retry {
			t.Error("a first try is marked as a retry")
		}
		mu.Lock()
		ended = append(ended, end)
		mu.Unlock()
		return nil
	}, 0)
	e.Ended(ItemEnd{SessionID: sid, Token: 1}) // older: ignored
	e.Pass(t.Context(), now, quiet())
	e.Wait()
	e.Pass(t.Context(), now, quiet())
	e.Wait()
	if len(ended) != 1 || ended[0].Token != 2 {
		t.Errorf("ended = %+v, want token 2 once", ended)
	}
	var none *ItemEnds
	none.Ended(ItemEnd{SessionID: sid}) // a nil job drops ends
	none.Kick()
}

// Verifies: FR-AUDIO-017 (no silent stuck session: a source failure the
// server re-queues replaces a pending clean end of the same token or of any
// token when it carries none, also while that end runs), ADR 0073 point 5
// (D-10 of FEAT-040.9)
func TestItemEndsErrorReplacesCleanEnd(t *testing.T) {
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	lost := errors.New("media lost")
	for _, tc := range []struct {
		name    string
		token   uint64
		running bool
	}{
		{name: "same token", token: 5},
		{name: "no token", token: 0},
		{name: "same token while the clean end runs", token: 5, running: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sid := uuid.New()
			e := NewItemEnds()
			release := make(chan struct{})
			var mu sync.Mutex
			var ended []ItemEnd
			e.Bind(func(_ context.Context, end ItemEnd, _ bool) error {
				mu.Lock()
				ended = append(ended, end)
				mu.Unlock()
				if end.Err == nil && tc.running {
					<-release
				}
				return errors.New("library_unavailable") // a clean end keeps failing
			}, 1)
			e.Ended(ItemEnd{SessionID: sid, Token: 5})
			if tc.running {
				e.Pass(t.Context(), now, quiet())
			} else {
				e.Ended(ItemEnd{SessionID: sid, Token: tc.token, Err: lost})
			}
			if tc.running {
				e.Ended(ItemEnd{SessionID: sid, Token: tc.token, Err: lost})
				close(release)
				e.Wait()
			}
			e.Pass(t.Context(), now, quiet())
			e.Wait()
			mu.Lock()
			defer mu.Unlock()
			last := ended[len(ended)-1]
			if !errors.Is(last.Err, lost) || last.Token != tc.token {
				t.Errorf("ended = %+v, want the source failure last", ended)
			}
			// A later clean end of the same token does not replace the failure.
			e.Ended(ItemEnd{SessionID: sid, Token: tc.token})
			e.mu.Lock()
			got := e.pending[sid].end
			e.mu.Unlock()
			if !errors.Is(got.Err, lost) {
				t.Errorf("pending = %+v, want the source failure", got)
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (retry after one second; a steady failure is logged
// once; a newer end replaces a failing one), ADR 0066
func TestItemEndsRetry(t *testing.T) {
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	sid := uuid.New()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	result := errors.New("library_unavailable")
	var retries []bool
	var tokens []uint64
	e := NewItemEnds()
	e.Bind(func(_ context.Context, end ItemEnd, retry bool) error {
		retries = append(retries, retry)
		tokens = append(tokens, end.Token)
		return result
	}, 1)
	pass := func(wantCalls int) {
		t.Helper()
		e.Pass(t.Context(), now, log)
		e.Wait()
		if len(retries) != wantCalls {
			t.Fatalf("%d tries, want %d", len(retries), wantCalls)
		}
	}
	e.Ended(ItemEnd{SessionID: sid, Token: 1})
	pass(1)
	if got := e.Pass(t.Context(), now, log); got != ItemEndRetryWait {
		t.Errorf("wait after a failure = %s, want 1s", got)
	}
	pass(1) // not yet due
	for i := range 3 {
		at = at.Add(ItemEndRetryWait)
		pass(2 + i)
	}
	if got := strings.Count(buf.String(), "library_unavailable"); got != 1 {
		t.Errorf("a steady failure was logged %d times", got)
	}
	at = at.Add(ItemEndRetryWait)
	result = nil
	pass(5)
	if retries[0] || !retries[1] || !retries[4] {
		t.Errorf("retry marks = %v", retries)
	}
	if !strings.Contains(buf.String(), "after retries") {
		t.Errorf("the recovery was not logged:\n%s", buf.String())
	}
	pass(5) // done: nothing left

	// A newer end of a failing session is tried at once, as a first try.
	result = errors.New("library_unavailable")
	e.Ended(ItemEnd{SessionID: sid, Token: 3})
	pass(6)
	e.Ended(ItemEnd{SessionID: sid, Token: 4})
	result = ErrItemEndDropped
	pass(7)
	if retries[6] || tokens[6] != 4 {
		t.Errorf("the newer end: retry %v token %d", retries[6], tokens[6])
	}
	pass(7) // dropped: forgotten
	if len(e.pending) != 0 {
		t.Errorf("ends left pending: %v", e.pending)
	}
}

// Verifies: FR-AUDIO-017 (FEAT-232: a try that asks for a longer wait is
// repeated after it, not after a second)
func TestItemEndsRetryLater(t *testing.T) {
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	log := slog.New(slog.DiscardHandler)
	calls := 0
	e := NewItemEnds()
	e.Bind(func(context.Context, ItemEnd, bool) error {
		calls++
		return fmt.Errorf("wrapped: %w", RetryLater{Err: errors.New("library_unavailable"), Wait: 5 * time.Second})
	}, 1)
	e.Ended(ItemEnd{SessionID: uuid.New(), Token: 1})
	for _, step := range []struct {
		after time.Duration
		calls int
	}{{0, 1}, {4 * time.Second, 1}, {time.Second, 2}} {
		at = at.Add(step.after)
		e.Pass(t.Context(), now, log)
		e.Wait()
		if calls != step.calls {
			t.Errorf("after %s more: %d tries, want %d", step.after, calls, step.calls)
		}
	}
}

// Verifies: NFR-OPS-004 (a panic in an item end is logged and counts as a
// failed end: its slot is freed for other sessions and it is retried after
// a second instead of the process ending)
func TestItemEndsPanicIsAFailedEnd(t *testing.T) {
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	sid, other := uuid.New(), uuid.New()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	var calls []string
	e := NewItemEnds()
	e.Bind(func(_ context.Context, end ItemEnd, retry bool) error {
		if end.SessionID == sid && !retry {
			panic("end boom")
		}
		calls = append(calls, fmt.Sprintf("%v retry=%v", end.SessionID == sid, retry))
		return nil
	}, 1) // one slot at a time
	e.Ended(ItemEnd{SessionID: sid, Token: 1})
	e.Pass(t.Context(), now, log)
	e.Wait()
	if !strings.Contains(buf.String(), "background goroutine panicked") || !strings.Contains(buf.String(), "end boom") {
		t.Fatalf("the panic was not logged:\n%s", buf.String())
	}
	e.Ended(ItemEnd{SessionID: other, Token: 1})
	e.Pass(t.Context(), now, log) // the panicked end is not due yet; the slot is free
	e.Wait()
	at = at.Add(ItemEndRetryWait)
	e.Pass(t.Context(), now, log)
	e.Wait()
	if want := []string{"false retry=false", "true retry=true"}; strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if len(e.pending) != 0 || e.running != 0 {
		t.Errorf("left pending %v, running %d", e.pending, e.running)
	}
}
