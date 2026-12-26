package playback

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// DeadlineStore reads the source deadlines of the live sessions of this
// runtime (playback_sessions.source_deadline_at): the initial source wait
// (D-044), the phone reconnect grace (FR-AUDIO-016) and the immediate end the
// server asks for when a required source is lost (FR-PLAY-011).
type DeadlineStore interface {
	// DueSessions returns the starting or active sessions whose deadline is
	// at or before now, earliest first.
	DueSessions(ctx context.Context, now time.Time) ([]uuid.UUID, error)
	// NextDeadline returns the earliest deadline of those sessions; false
	// when none has one.
	NextDeadline(ctx context.Context) (time.Time, bool, error)
}

// EndFunc ends one session whose deadline passed through the end-session
// routine (FR-PLAY-002). It rechecks the deadline under the session lock and
// returns nil when the session is gone or no longer due.
type EndFunc func(ctx context.Context, sessionID uuid.UUID) error

// Waits of the deadline job.
const (
	// DeadlineMaxWait is the longest the job sleeps without a kick, so a
	// deadline it missed (for example one written by a failed kick) is
	// still found.
	DeadlineMaxWait = 30 * time.Second
	// DeadlineRetryWait is the wait after a failed read or end.
	DeadlineRetryWait = time.Second
	// deadlineMinWait keeps a deadline that is due but not ended yet from
	// spinning the loop.
	deadlineMinWait = 10 * time.Millisecond
)

// Deadlines is the job that ends sessions whose source deadline passed. The
// handlers that set a deadline Kick it; it otherwise sleeps until the
// earliest deadline (at most DeadlineMaxWait). The browser listener binds
// the store and the end routine (httpapi), and internal/server runs it.
// Kick is safe on a nil *Deadlines, which is a job that never runs.
type Deadlines struct {
	kick chan struct{}

	mu    sync.Mutex
	store DeadlineStore
	end   EndFunc
}

// NewDeadlines returns an unbound job.
func NewDeadlines() *Deadlines { return &Deadlines{kick: make(chan struct{}, 1)} }

// Bind sets the store and the end routine. Call it before Run.
func (d *Deadlines) Bind(store DeadlineStore, end EndFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.store, d.end = store, end
}

func (d *Deadlines) bound() (DeadlineStore, EndFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.store, d.end
}

// Kick wakes the job for a pass, for example after a deadline was set or
// moved. It never blocks.
func (d *Deadlines) Kick() {
	if d == nil {
		return
	}
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// Run makes passes until ctx ends: each ends the due sessions, one after
// the other, and then sleeps until the next deadline, a kick or
// DeadlineMaxWait. now is the clock the deadlines were written with.
func (d *Deadlines) Run(ctx context.Context, now func() time.Time, log *slog.Logger) {
	for {
		t := time.NewTimer(d.Pass(ctx, now, log))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-d.kick:
			t.Stop()
		case <-t.C:
		}
	}
}

// Pass ends the sessions due at now() and returns how long to wait before
// the next pass. Without a bound store it does nothing.
func (d *Deadlines) Pass(ctx context.Context, now func() time.Time, log *slog.Logger) time.Duration {
	store, end := d.bound()
	if store == nil || end == nil {
		return DeadlineMaxWait
	}
	ids, err := store.DueSessions(ctx, now())
	if err != nil {
		if ctx.Err() == nil {
			log.LogAttrs(ctx, slog.LevelError, "session deadlines not read", slog.String("error", err.Error()))
		}
		return DeadlineRetryWait
	}
	failed := false
	for _, id := range ids {
		// A panic fails this session only and is retried (supervise.Recover).
		if err := supervise.Recover(log, "session deadline end", func() error { return end(ctx, id) }); err != nil {
			failed = true
			if ctx.Err() == nil {
				log.LogAttrs(ctx, slog.LevelError, "session past its deadline not ended",
					slog.String("session_id", id.String()), slog.String("error", err.Error()))
			}
		}
	}
	if failed {
		return DeadlineRetryWait
	}
	next, ok, err := store.NextDeadline(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.LogAttrs(ctx, slog.LevelError, "next session deadline not read", slog.String("error", err.Error()))
		}
		return DeadlineRetryWait
	}
	wait := DeadlineMaxWait
	if ok {
		wait = min(wait, next.Sub(now()))
	}
	return max(wait, deadlineMinWait)
}
