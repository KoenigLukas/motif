package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() {
	implementApp("updateLibrary", "deleteLibrary")
}

// Library update and removal (FR-AUDIO-012, FR-AUDIO-013, FR-AUDIO-015). Both
// run in one transaction that holds the library's row lock, so a queue
// append or file start (which take FOR SHARE on the row) is serialized
// against the in-use check.

func (e apiError) VisitUpdateLibraryResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitDeleteLibraryResponse(w http.ResponseWriter) error { return e.write(w) }
func (a noContent) VisitDeleteLibraryResponse(w http.ResponseWriter) error {
	return a.write(w)
}
func (a jsonOK) VisitUpdateLibraryResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

var errLibraryInUse = apiError{code: errcode.LibraryInUse, msg: "A queue still references this library."}

// libraryInUse reads, under the row lock the caller holds, whether a queue
// references the library. inUse is true when answer is to be returned:
// 409 library_in_use naming every referencing session in
// details.sessionIds (D-207) and the lowest of them in details.sessionId
// (FR-AUDIO-012), or a store failure.
func (s *appServer) libraryInUse(ctx, dctx context.Context, q *db.Queries, op string, id pgtype.UUID) (answer apiError, inUse bool) {
	sessions, err := q.LibraryQueueSessions(dctx, id)
	switch {
	case err != nil:
		return s.storeFailure(ctx, op, err), true
	case len(sessions) == 0:
		return apiError{}, false
	}
	e := errLibraryInUse
	e.sessionIDs = make([]common.Id, len(sessions))
	for i, session := range sessions {
		e.sessionIDs[i] = store.UUIDOf(session)
	}
	e.sessionID = &e.sessionIDs[0]
	return e, true
}

// isQueueItemReference reports a violation of the foreign key
// queue_items.library_id (ON DELETE RESTRICT, SQLSTATE 23001, or 23503 when
// the check is deferred), the backstop of the in-use check.
func isQueueItemReference(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23001" || pgErr.Code == "23503") && pgErr.TableName == "queue_items"
}

// UpdateLibrary renames, re-points, enables, disables or unpublishes a library
// (updateLibrary; FR-AUDIO-012, FR-AUDIO-013, FR-AUDIO-015). A change of
// rootPath, expectedMountSource or enabled, or unpublishing (D-229), is
// refused with 409 library_in_use while a queue item references the library. A changed root must be a
// readable directory now (for nas_mount the expected mount); its availability
// is recorded in the same transaction. `published` may only be false.
func (s *appServer) UpdateLibrary(ctx context.Context, req appapi.UpdateLibraryRequestObject) (appapi.UpdateLibraryResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	b := req.Body
	if b == nil || (b.Name == nil && b.RootPath == nil && !bodyHas(ctx, "expectedMountSource") && b.Enabled == nil && b.Published == nil && !bodyHas(ctx, "symbol")) {
		return fieldErrors(errcode.ValidationFailed, "The request body needs at least one member to change.", FieldProblem{Field: "/name", Problem: ProblemRequired}), nil
	}
	var problems []FieldProblem
	name := ""
	if b.Name != nil {
		name = strings.TrimSpace(*b.Name)
		problems = append(problems, validateName(name)...)
	}
	if b.Published != nil && *b.Published {
		problems = append(problems, FieldProblem{Field: "/published", Problem: ProblemUnknownValue})
	}
	symbol, symbolProblems := validateSymbol(b.Symbol)
	problems = append(problems, symbolProblems...)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}

	id := pgtype.UUID{Bytes: req.LibraryId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout+s.checkTimeout())
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "updateLibrary", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	old, err := q.LockLibrary(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errLibraryNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "updateLibrary", err), nil
	}

	next := old
	if b.Name != nil {
		next.Name = name
	}
	if b.Enabled != nil {
		next.Enabled = *b.Enabled
	}
	if b.Published != nil {
		next.Published = false
	}
	if bodyHas(ctx, "symbol") {
		next.Symbol = symbol // null clears the choice
	}
	source := old.ExpectedMountSource
	if bodyHas(ctx, "expectedMountSource") {
		source = trimmedSource(b.ExpectedMountSource)
	}
	rootPath := old.RootPath
	if b.RootPath != nil {
		rootPath = *b.RootPath
	}
	if b.RootPath != nil || bodyHas(ctx, "expectedMountSource") {
		if problems := libraryLocationProblems(old.Kind, rootPath, source); len(problems) > 0 {
			return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
		}
		rootPath = path.Clean(rootPath)
		if b.RootPath != nil && rootPath != old.RootPath {
			// ADR 0063 point 2: a server-created root is fixed, and no typed root may
			// overlap the data root (in it, or a parent of it) or lie in a folder of
			// the refusal list (audit 2026-12-13 F-11).
			switch {
			case old.ServerCreated:
				return fieldErrors(errcode.ValidationFailed, "The root of a server-created library cannot change.", FieldProblem{Field: "/rootPath", Problem: ProblemNotChangeable}), nil
			case s.refusedRoot(rootPath):
				return fieldErrors(errcode.ValidationFailed, "The root path lies in storage the server owns or a system folder.", FieldProblem{Field: "/rootPath", Problem: ProblemInsideDataRoot}), nil
			}
		}
	}
	next.RootPath, next.ExpectedMountSource = rootPath, source

	rootChanged := next.RootPath != old.RootPath || !equalStrings(next.ExpectedMountSource, old.ExpectedMountSource)
	// FR-AUDIO-012: changing the root, disabling or unpublishing is refused
	// while a queue references the library; a rename never is.
	if rootChanged || next.Enabled != old.Enabled || (old.Published && !next.Published) {
		if aerr, inUse := s.libraryInUse(ctx, dctx, q, "updateLibrary", id); inUse {
			return aerr, nil
		}
	}
	now := s.now()
	if rootChanged {
		root, err := s.libraryRoot(old.Kind, next.RootPath, next.ExpectedMountSource)
		if err != nil {
			return fieldErrors(errcode.ValidationFailed, "The root path cannot describe a library.", FieldProblem{Field: "/rootPath", Problem: ProblemInvalidFormat}), nil
		}
		avail, err := root.Check(dctx)
		if err != nil {
			return s.storeFailure(ctx, "updateLibrary check", err), nil
		}
		if !avail.Available {
			s.log.LogAttrs(ctx, slog.LevelInfo, "library root refused",
				slog.String("operation", "updateLibrary"), slog.String("reason", avail.Reason))
			msg := "The root path is not a readable directory on the server."
			if old.Kind == string(library.KindNASMount) {
				msg = "The root path is not a readable directory with the expected mount on the server."
			}
			return fieldErrors(errcode.ValidationFailed, msg, FieldProblem{Field: "/rootPath", Problem: ProblemUnavailable}), nil
		}
		next.Availability, next.AvailabilityCheckedAt = string(appapi.LibraryAvailabilityAvailable), &now
		if next.Writable, err = libraryWritable(dctx, root, old.Kind, true); err != nil {
			return s.storeFailure(ctx, "updateLibrary writable", err), nil
		}
	}
	row, err := q.UpdateLibrary(dctx, db.UpdateLibraryParams{
		ID: id, Name: next.Name, RootPath: next.RootPath, ExpectedMountSource: next.ExpectedMountSource,
		Enabled: next.Enabled, Published: next.Published, Availability: next.Availability,
		AvailabilityCheckedAt: next.AvailabilityCheckedAt, Writable: next.Writable, Symbol: next.Symbol, Now: now,
	})
	switch {
	case store.IsUniqueViolation(err, "audio_libraries_name_lower_key"):
		return errLibraryNameTaken, nil
	case err != nil:
		return s.storeFailure(ctx, "updateLibrary", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "updateLibrary", err), nil
	}
	// Readers learn of an unpublication as well as of a change to a
	// published library.
	s.publishLibraryEvent(dctx, "updateLibrary", row.ID, old.Published || row.Published, old.Enabled || row.Enabled)
	// While it was disabled no look could read it.
	s.music.ask([]db.AudioLibrary{row}, row.Enabled && !old.Enabled)
	return jsonOK{body: s.adminLibraryView(row)}, nil
}

// DeleteLibrary removes a library's configuration (deleteLibrary;
// FR-AUDIO-012, FR-AUDIO-015). It never touches the files and is refused with
// 409 library_in_use while a queue item references the library.
func (s *appServer) DeleteLibrary(ctx context.Context, req appapi.DeleteLibraryRequestObject) (appapi.DeleteLibraryResponseObject, error) {
	if _, ok := CallerFrom(ctx); !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.LibraryId, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "deleteLibrary", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	old, err := q.LockLibrary(dctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errLibraryNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "deleteLibrary", err), nil
	}
	if aerr, inUse := s.libraryInUse(ctx, dctx, q, "deleteLibrary", id); inUse {
		return aerr, nil
	}
	// A server-created library takes its files with it, so the caller must
	// confirm (FR-AUDIO-019); a typed root keeps its files whatever the flag.
	deleteFiles := old.ServerCreated && req.Params.DeleteFiles != nil && *req.Params.DeleteFiles
	if old.ServerCreated && !deleteFiles {
		return fieldErrors(errcode.ValidationFailed, "Deleting a server-created library deletes its files; confirm with deleteFiles=true.", FieldProblem{Field: "deleteFiles", Problem: ProblemRequired}), nil
	}
	// The audience includes the grant holders, who go with the library: take
	// it before the delete (D-176).
	aud, audErr := audience.LibraryOf(dctx, q, id, old.Published, old.Enabled)
	switch _, err := q.DeleteLibrary(dctx, id); {
	case isQueueItemReference(err):
		return errLibraryInUse, nil
	case err != nil:
		return s.storeFailure(ctx, "deleteLibrary", err), nil
	}
	if err := tx.Commit(dctx); err != nil {
		if isQueueItemReference(err) {
			return errLibraryInUse, nil
		}
		return s.storeFailure(ctx, "deleteLibrary", err), nil
	}
	s.newest.forget(old.ID)
	s.music.forget(old.ID)
	if deleteFiles {
		// After the commit, so a failed delete never loses files; a failed
		// removal leaves an orphaned folder, logged for the administrator.
		if s.dataRoot == nil {
			s.storageFailure(ctx, "deleteLibrary files", errNoDataRoot)
		} else if err := s.dataRoot.RemoveFolder(old.RootPath); err != nil {
			s.log.LogAttrs(ctx, slog.LevelError, "library folder not removed",
				slog.String("operation", "deleteLibrary"), slog.String("library_id", store.UUIDOf(old.ID).String()),
				slog.String("error", err.Error()))
		}
	}
	if audErr != nil {
		s.storeFailure(ctx, "deleteLibrary event audience", audErr)
	} else {
		s.publish(ctx, events.Deleted(events.ResourceLibrary, store.UUIDOf(old.ID)), aud)
	}
	return noContent{}, nil
}

// checkTimeout is the bound of one root check (library.check_timeout).
func (s *appServer) checkTimeout() time.Duration {
	if s.library.Timeout > 0 {
		return s.library.Timeout
	}
	return library.DefaultCheckTimeout
}

func equalStrings(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
