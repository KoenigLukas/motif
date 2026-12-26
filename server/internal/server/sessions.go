package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// idleSessionDeleter deletes the sessions whose refresh idle lifetime ended
// at or before cutoff and returns their IDs; *db.Queries in production.
type idleSessionDeleter interface {
	DeleteIdleSessions(ctx context.Context, cutoff time.Time) ([]pgtype.UUID, error)
}

// sessionEnder is told which sessions ended, so their open event streams
// send signed_out and close (CON-APP-002); *events.Hub in production.
type sessionEnder interface {
	EndSessions(sessionIDs ...uuid.UUID)
}

// sessionCleanupTimeout bounds one cleanup run.
const sessionCleanupTimeout = 30 * time.Second

// runSessionCleanup deletes the auth_sessions rows past
// refresh_idle_expires_at once at start and then every interval
// (auth.session_cleanup_interval, data-model.md auth_sessions), until ctx
// ends, and signals ender with exactly the deleted sessions, so their open
// event streams end (CON-APP-002; the stream's own session re-check at each
// keep-alive would catch them too). A failed run is logged and retried at
// the next tick; it never stops the server. The rows it deletes are already
// unusable: their refresh token has expired, and their access token expired
// earlier.
func runSessionCleanup(ctx context.Context, del idleSessionDeleter, ender sessionEnder, interval time.Duration, now func() time.Time, log *slog.Logger) {
	run := func() {
		runCtx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
		defer cancel()
		ids, err := del.DeleteIdleSessions(runCtx, now())
		switch {
		case err != nil && ctx.Err() == nil:
			log.Warn("session cleanup failed", slog.String("error", err.Error()))
		case len(ids) > 0:
			ended := make([]uuid.UUID, 0, len(ids))
			for _, id := range ids {
				if id.Valid {
					ended = append(ended, uuid.UUID(id.Bytes))
				}
			}
			ender.EndSessions(ended...)
			log.Info("idle sessions deleted", slog.Int("count", len(ids)))
		}
	}
	if ctx.Err() != nil {
		return
	}
	if interval <= 0 { // the configuration rejects it; never panic in NewTicker
		interval = time.Hour
	}
	run()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
