package playback

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// EndRetryFunc runs the end-session routine (FR-PLAY-002) once more for a
// session whose normal ending failed after it began. (true, nil): the routine
// ended the session. (false, nil): nothing was left to do (the session is
// gone, or its ending never began and the job that began it owns it). An
// error: the end failed again, and the job tries again after EndRetryWait.
type EndRetryFunc func(ctx context.Context, sessionID uuid.UUID) (ended bool, err error)

// EndRetryWait is the wait between two tries of a failed ending (BUG-008).
const EndRetryWait = time.Second

// EndRetries is the job that finishes the normal endings (the last file
// ended by itself, a source deadline passed) whose database work failed
// after the session was recorded stopping (BUG-008): without it such a
// session kept its speakers reserved until Stop or a server restart, since
// the job that began the end drops it once it is no longer live. Add takes
// a session; Run tries each once every EndRetryWait, one after the other,
// until the bound EndRetryFunc returns no error. The set is in memory only: a
// process that exits leaves the session to the restart cleanup (D-067).
// It also takes a stopping session whose speaker refused its cleanup and
// later cleared by itself or came back without the session (BUG-088): the
// next pass asks that speaker to stop again and so completes the end.
// Add is safe on a nil *EndRetries, which retries nothing.
type EndRetries struct {
	mu      sync.Mutex
	end     EndRetryFunc
	pending map[uuid.UUID]int // failed tries so far
	// trying is the session of the running try; again is set when it was
	// added meanwhile, so the try's outcome does not drop it.
	trying uuid.UUID
	again  bool
}

// NewEndRetries returns an unbound job.
func NewEndRetries() *EndRetries { return &EndRetries{pending: map[uuid.UUID]int{}} }

// Bind sets the routine. Call it before Run.
func (r *EndRetries) Bind(end EndRetryFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.end = end
}

// Add takes a session whose ending failed. It reports whether the session
// is new to the set, so the caller logs the first failure only. It never
// blocks; on a nil job it does nothing and reports false.
func (r *EndRetries) Add(sessionID uuid.UUID) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[sessionID]; ok {
		r.again = r.again || sessionID == r.trying
		return false
	}
	r.pending[sessionID] = 1
	return true
}

// Len is the number of sessions still to end.
func (r *EndRetries) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending)
}

// Run makes a pass every EndRetryWait until ctx ends. It returns once the
// pass running then returned, so no routine outlives it.
func (r *EndRetries) Run(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(EndRetryWait)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Pass(ctx, log)
		}
	}
}

// Pass tries every pending session once, one after the other; each try is
// bounded by the routine's own database and node-call limits. A repeated
// failure is logged at Debug (the caller logged the first at Warn), the
// end after retries at Info, a session that needed no end at Debug. Nothing
// begins once ctx ended or without a bound routine.
func (r *EndRetries) Pass(ctx context.Context, log *slog.Logger) {
	r.mu.Lock()
	end := r.end
	ids := make([]uuid.UUID, 0, len(r.pending))
	for id := range r.pending {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	if end == nil {
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.trying, r.again = id, false
		r.mu.Unlock()
		// A panic fails this try only; the next pass tries again
		// (supervise.Recover).
		var ended bool
		err := supervise.Recover(log, "session end retry", func() error {
			var err error
			ended, err = end(ctx, id)
			return err
		})
		sid := slog.String("session_id", id.String())
		r.mu.Lock()
		tries := r.pending[id]
		again := r.again
		r.trying, r.again = uuid.Nil, false
		switch {
		case err == nil && again && !ended:
			// Added during the try: what the try read may be older.
		case err == nil:
			delete(r.pending, id)
		case ctx.Err() == nil:
			r.pending[id] = tries + 1
		}
		r.mu.Unlock()
		switch {
		case err == nil && ended:
			log.LogAttrs(ctx, slog.LevelInfo, "session ended after retries", sid, slog.Int("failed_tries", tries))
		case err == nil:
			log.LogAttrs(ctx, slog.LevelDebug, "session no longer needs an end retry", sid,
				slog.String("reason", "session gone, its ending not begun or refused by a speaker again"), slog.Int("failed_tries", tries))
		case ctx.Err() == nil:
			log.LogAttrs(ctx, slog.LevelDebug, "session end failed again; trying again", sid, slog.String("error", err.Error()))
		}
	}
}
