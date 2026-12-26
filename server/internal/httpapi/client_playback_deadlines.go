package httpapi

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The end of a session whose source deadline passed (D-044, FR-AUDIO-016,
// FR-PLAY-011): the browser listener binds endDue with the deadline store
// (jobs.SessionDeadlines, BrowserOptions.DeadlineStore) to playback.Deadlines,
// which internal/server runs.

// errNotDue aborts an end whose deadline moved or went away meanwhile (for
// example the phone connected).
var errNotDue = errors.New("session deadline no longer due")

// opSourceDeadline names the deadline end in logs.
const opSourceDeadline = "sourceDeadline"

// endDue ends a session whose source deadline passed, through endSession
// (FR-PLAY-002: unreachable members are released, a refusing member keeps
// the session stopping), with the end reason of the source status at that
// moment (deadlineReason). Under the session lock it checks again that the
// session is starting or active and its deadline is at or before now. A
// session gone or no longer due is no error. Any other failure also goes to
// the end-retry job (endFailed, BUG-008), which finishes an end that
// already went stopping.
func (s *appServer) endDue(ctx context.Context, id uuid.UUID) error {
	sid := pgtype.UUID{Bytes: id, Valid: true}
	_, err := s.endSession(ctx, sid, deadlineCause, func(ctx context.Context, q *db.Queries, h sessionHead) error {
		if !playback.LiveLifecycle(h.lock.Lifecycle) {
			return errNotDue
		}
		r, err := q.GetPlaybackSession(ctx, sid)
		if err != nil {
			return err
		}
		if at := r.PlaybackSession.SourceDeadlineAt; at == nil || at.After(s.now()) {
			return errNotDue
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errNotDue) {
		return nil
	}
	if err != nil {
		s.endFailed(ctx, sid, opSourceDeadline, err)
	}
	return err
}
