package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The source deadlines of the live sessions (D-044, FR-AUDIO-016,
// FR-PLAY-011): the store the browser listener binds, with its end routine
// (endDue in internal/httpapi), to playback.Deadlines, which internal/server
// runs.

// SessionDeadlines is the playback.DeadlineStore on the database, for the
// sessions of this runtime.
type SessionDeadlines struct {
	Queries *db.Queries
	// RuntimeID marks this process's sessions; only their deadlines count.
	RuntimeID pgtype.UUID
}

// DueSessions returns the sessions of this runtime whose deadline is at or
// before now.
func (d SessionDeadlines) DueSessions(ctx context.Context, now time.Time) ([]uuid.UUID, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	ids, err := d.Queries.DueSessionDeadlines(dctx, db.DueSessionDeadlinesParams{RuntimeID: d.RuntimeID, Now: now})
	if err != nil {
		return nil, err
	}
	return store.UUIDs(ids), nil
}

// NextDeadline returns the earliest deadline of this runtime's sessions; ok
// is false when there is none.
func (d SessionDeadlines) NextDeadline(ctx context.Context) (time.Time, bool, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	at, err := d.Queries.NextSessionDeadline(dctx, d.RuntimeID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return time.Time{}, false, nil
	case err != nil:
		return time.Time{}, false, err
	case at == nil:
		return time.Time{}, false, nil
	}
	return *at, true, nil
}
