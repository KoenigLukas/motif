package playback

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// ItemEndFunc acts on one item end the Engine reported: the advance of a
// clean end, the source error of a failed one. nil: done. ErrItemEndDropped:
// the end no longer applies (the session changed, another item plays), so
// nothing is to do. Any other error: it failed, usually with nothing
// changed; its text is a short, stable reason, and the job tries again.
// retry marks a call after a failed one, which must not log the same failure
// again.
type ItemEndFunc func(ctx context.Context, end ItemEnd, retry bool) error

// RetryLater is an error of an ItemEndFunc that asks for another wait than
// ItemEndRetryWait before the next try.
type RetryLater struct {
	Err  error
	Wait time.Duration
}

func (e RetryLater) Error() string { return e.Err.Error() }
func (e RetryLater) Unwrap() error { return e.Err }

// ErrItemEndDropped is the answer for an end that no longer applies.
var ErrItemEndDropped = errors.New("the session changed before its item ended")

// Waits of the item-end job.
const (
	// ItemEndRetryWait is the wait after a failed advance (FR-AUDIO-017,
	// ADR 0066).
	ItemEndRetryWait = time.Second
	// itemEndIdleWait is the longest the job sleeps without a kick.
	itemEndIdleWait = 30 * time.Second
	// itemEndMinWait keeps the loop from spinning.
	itemEndMinWait = 10 * time.Millisecond
)

// ItemEnds is the job that acts on the Engine's item ends (FR-AUDIO-017,
// ADR 0073 point 5, which replaced the wall-clock job of ADR 0066): Ended
// takes an end, Run hands each to the bound ItemEndFunc. An advance checks
// files and may be slow, so each runs in its own goroutine, one per session
// (a later end of the same session waits for the one running, then
// replaces any older one still waiting) and at most limit at a time (Bind).
// A failed one is tried again after ItemEndRetryWait (or the wait of a
// RetryLater) while no newer end of its session came. Ended is safe on a nil *ItemEnds, which drops every end.
type ItemEnds struct {
	kick chan struct{}
	wg   sync.WaitGroup

	mu      sync.Mutex
	end     ItemEndFunc
	limit   int
	running int
	pending map[uuid.UUID]*itemEndAttempt
}

// itemEndAttempt is a session's end that is still to be acted on.
type itemEndAttempt struct {
	end ItemEnd
	// gen counts the replacements of end, so a routine that returns can tell
	// whether the end it ran is still the pending one (a replacement may carry
	// the same token).
	gen     uint64
	running bool
	// notBefore holds back the next try after a failure.
	notBefore time.Time
	// failure is the reason last logged; empty when the last try did not fail.
	failure string
}

// NewItemEnds returns an unbound job.
func NewItemEnds() *ItemEnds {
	return &ItemEnds{kick: make(chan struct{}, 1), pending: map[uuid.UUID]*itemEndAttempt{}}
}

// Bind sets the routine and how many run at a time (at least one). Call it
// before Run.
func (e *ItemEnds) Bind(end ItemEndFunc, limit int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.end, e.limit = end, max(limit, 1)
}

// Ended takes an item end of the Engine (EngineOptions.OnEnd). An end older
// than the session's one already taken (a lower token) is ignored, unless it
// carries an error: a failed source replaces a pending end of the same or a
// lower token (a clean end, or one whose token is unknown, 0), so a source
// failure the server tries again is never lost behind an older clean end
// (FR-AUDIO-017: no silent stuck session). It never blocks.
func (e *ItemEnds) Ended(end ItemEnd) {
	if e == nil {
		return
	}
	e.mu.Lock()
	a := e.pending[end.SessionID]
	switch {
	case a == nil:
		e.pending[end.SessionID] = &itemEndAttempt{end: end}
	case end.Token > a.end.Token,
		end.Err != nil && a.end.Err == nil && (end.Token == 0 || end.Token == a.end.Token):
		a.end, a.notBefore, a.failure = end, time.Time{}, ""
		a.gen++
	}
	e.mu.Unlock()
	e.Kick()
}

// Kick wakes the job for a pass. It never blocks.
func (e *ItemEnds) Kick() {
	if e == nil {
		return
	}
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// Run makes passes until ctx ends and returns once no routine runs any more.
// now is the clock of the retry waits.
func (e *ItemEnds) Run(ctx context.Context, now func() time.Time, log *slog.Logger) {
	defer e.wg.Wait()
	for {
		t := time.NewTimer(e.Pass(ctx, now, log))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-e.kick:
			t.Stop()
		case <-t.C:
		}
	}
}

// Wait returns once no routine runs. Do not call it while Run runs.
func (e *ItemEnds) Wait() { e.wg.Wait() }

// Pass begins the routine of every pending end that is due at now() and
// returns how long to wait before the next pass. A routine that returns
// kicks the job. Nothing begins once ctx ended or without a bound routine.
func (e *ItemEnds) Pass(ctx context.Context, now func() time.Time, log *slog.Logger) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	wait := itemEndIdleWait
	if e.end == nil || ctx.Err() != nil {
		return wait
	}
	at := now()
	for id, a := range e.pending {
		switch {
		case a.running:
			continue // its return kicks
		case a.notBefore.After(at):
			wait = min(wait, max(a.notBefore.Sub(at), itemEndMinWait))
			continue
		case e.running >= e.limit:
			return wait // the return of a running one kicks
		}
		e.begin(ctx, id, a, now, log)
	}
	return wait
}

// begin starts the routine of one end. Call with mu held.
func (e *ItemEnds) begin(ctx context.Context, id uuid.UUID, a *itemEndAttempt, now func() time.Time, log *slog.Logger) {
	a.running = true
	e.running++
	end, it, gen, retry := e.end, a.end, a.gen, a.failure != ""
	e.wg.Go(func() {
		// A panic in end is logged and counts as a failed end, which is
		// tried again like any other (supervise.Recover).
		err := supervise.Recover(log, "item end", func() error { return end(ctx, it, retry) })
		e.mu.Lock()
		defer e.mu.Unlock()
		defer e.Kick()
		a.running = false
		e.running--
		if a.gen != gen {
			return // a newer end of the session came meanwhile: that one is next
		}
		sid := slog.String("session_id", id.String())
		switch {
		case err == nil:
			if retry {
				log.LogAttrs(ctx, slog.LevelInfo, "ended file advanced after retries", sid)
			}
			delete(e.pending, id)
		case errors.Is(err, ErrItemEndDropped) || ctx.Err() != nil:
			delete(e.pending, id)
		default:
			wait := ItemEndRetryWait
			if later, ok := errors.AsType[RetryLater](err); ok {
				wait = later.Wait
			}
			a.notBefore = now().Add(wait)
			if err.Error() != a.failure {
				a.failure = err.Error()
				log.LogAttrs(ctx, slog.LevelWarn, "ended file not advanced; trying again", sid, slog.String("reason", a.failure))
			}
		}
	})
}
