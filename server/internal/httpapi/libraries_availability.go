package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// errLibraryGone: the library was deleted between its read and the
// availability update.
var errLibraryGone = errors.New("library deleted during availability check")

// availabilityStored is how long a stored result stands for equal ones.
const availabilityStored = 30 * time.Second

// refreshLibraryAvailability checks the root of l now (bounded by the
// configured check timeout, FR-AUDIO-015) and records the result with
// SetLibraryAvailability (ADR 0054: on create and update, on every browse
// and file start, and by the background job). It returns the stored row.
// When the availability changed, it publishes a `library` change event to
// administrators, and to every library_browse-eligible user when the
// library is published. A root that package library cannot describe counts
// as unavailable. The check's reason goes only to the log.
//
// A re-point that commits during the check makes the result stale: it is not
// recorded and the current row comes back as it is stored.
//
// A result that says what was stored a moment ago is not stored again: a page
// of covers makes a check for each, and none of them has to wait for the disk.
//
// The error is the end of ctx, a store failure, or errLibraryGone; callers
// map the first two with storeFailure and the last to 404.
func (s *appServer) refreshLibraryAvailability(ctx context.Context, op string, l db.AudioLibrary) (db.AudioLibrary, error) {
	available, writable, reason := false, false, ""
	root, err := s.libraryRoot(l.Kind, l.RootPath, l.ExpectedMountSource)
	if err != nil {
		reason = err.Error()
	} else {
		avail, err := root.Check(ctx)
		if err != nil {
			return l, err
		}
		available, reason = avail.Available, avail.Reason
		if writable, err = libraryWritable(ctx, root, l.Kind, available); err != nil {
			return l, err
		}
	}
	state := "available"
	if !available {
		state = "unavailable"
		s.log.LogAttrs(ctx, slog.LevelInfo, "library unavailable",
			slog.String("operation", op), slog.String("library_id", store.UUIDOf(l.ID).String()), slog.String("reason", reason))
	}

	checked := s.now()
	if last := l.AvailabilityCheckedAt; state == l.Availability && writable == l.Writable && last != nil && checked.Sub(*last) >= 0 && checked.Sub(*last) < availabilityStored {
		return l, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	row, err := s.queries.SetLibraryAvailability(dctx, db.SetLibraryAvailabilityParams{
		ID: l.ID, Availability: state, CheckedAt: &checked, Writable: writable,
		Kind: l.Kind, RootPath: l.RootPath, ExpectedMountSource: l.ExpectedMountSource,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Either the library is gone, or a re-point committed during the
		// check, so the result belongs to the old root and is dropped.
		// Then the current row is returned unchanged; its availability is
		// refreshed by the next check of the new root.
		cur, gerr := s.queries.GetLibrary(dctx, l.ID)
		switch {
		case errors.Is(gerr, pgx.ErrNoRows):
			return l, errLibraryGone
		case gerr != nil:
			return l, fmt.Errorf("read library after availability check: %w", gerr)
		}
		return cur, nil
	case err != nil:
		return l, fmt.Errorf("record library availability: %w", err)
	}
	out := db.AudioLibrary{
		ID: row.ID, Name: row.Name, Kind: row.Kind, RootPath: row.RootPath,
		ExpectedMountSource: row.ExpectedMountSource, Enabled: row.Enabled, Published: row.Published,
		Availability: row.Availability, AvailabilityCheckedAt: row.AvailabilityCheckedAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, ServerCreated: row.ServerCreated, Writable: row.Writable,
	}
	if row.WasAvailability != row.Availability || row.WasWritable != row.Writable {
		s.publishLibraryEvent(ctx, op, out.ID, out.Published, out.Enabled)
	}
	return out, nil
}
