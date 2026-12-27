package playback

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// cleanupDBTimeout bounds each database step of the old-runtime cleanup.
const cleanupDBTimeout = 10 * time.Second

// CleanupOptions configures EndOldRuntimeSessions.
type CleanupOptions struct {
	Pool *pgxpool.Pool
	// Nodes calls stopNodeSession; every call is bounded by its Timeout.
	Nodes NodeCaller
	// RuntimeID is this process's runtime ID; sessions with another one are
	// ended.
	RuntimeID pgtype.UUID
	// The cleanup does not release media: the audio manager's start sweep
	// removes every non-lobby stream, every client and every session FIFO,
	// and file starts are refused until it ran (ADR 0073), so a hung
	// snapserver cannot add a timeout per old session to the startup.
	Logger *slog.Logger
}

// CleanupResult counts what EndOldRuntimeSessions did.
type CleanupResult struct {
	// Deleted sessions: every member confirmed or could not be reached.
	Deleted int
	// Retained sessions: at least one member explicitly refused cleanup; the
	// session stays stopping with only those members, stop_unconfirmed.
	Retained int
}

// EndOldRuntimeSessions ends every playback session left by an earlier
// server process, at startup (FR-PLAY-011 "Backend restart", D-067,
// data-model.md playback_sessions). It follows the ending rule of
// FR-PLAY-002 that every automatic end uses (D-048, NFR-PLAY-001):
//
//  1. per session, one transaction: LockPlaybackSession (skipped when the
//     row is gone or now belongs to this runtime), lifecycle stopping (terminal,
//     a new incarnation, so no old authority can be renewed) with end reason
//     source_error unless one is stored (the old process's source is gone,
//     D-207) and every member
//     stopping, committed before any node call;
//  2. no transaction: stopNodeSession on every member of every session in
//     parallel, the whole fan-out bounded by one node-call limit (the old
//     sessions' media is not touched here: the audio manager's start sweep
//     removes it);
//  3. per session, one transaction under the session lock: when no member
//     explicitly refused (the node's documented 500), the row is deleted and
//     its members cascade, freeing the speakers; otherwise the members that
//     confirmed or could not be reached are released and the refusing ones
//     stay stop_unconfirmed in the terminal session (a later stopPlayback or
//     the next start retries them).
//
// A node that is unreachable, times out or refuses never stops the cleanup.
// Database failures are joined into the returned error after every session
// was tried; the caller logs them and starts anyway (the sessions left keep
// their speakers reserved until a stop or the next start ends them).
func EndOldRuntimeSessions(ctx context.Context, o CleanupOptions) (CleanupResult, error) {
	var res CleanupResult
	lctx, cancel := context.WithTimeout(ctx, cleanupDBTimeout)
	old, err := db.New(o.Pool).ListSessionsOfOtherRuntimes(lctx, o.RuntimeID)
	cancel()
	if err != nil || len(old) == 0 {
		return res, err
	}
	type ending struct {
		id      pgtype.UUID
		targets []nodes.Target
		stops   []Result
	}
	var errs []error
	ends := make([]*ending, 0, len(old))
	for _, s := range old {
		targets, ok, err := beginOldEnd(ctx, o, s.ID)
		switch {
		case err != nil:
			errs = append(errs, err)
		case ok:
			ends = append(ends, &ending{id: s.ID, targets: targets})
		}
	}
	co := NewCoordinator(o.Nodes)
	var wg sync.WaitGroup
	for _, e := range ends {
		wg.Go(func() { e.stops = co.Stop(ctx, uuid.UUID(e.id.Bytes), e.targets) })
	}
	wg.Wait()
	for _, e := range ends {
		var released, refused []pgtype.UUID
		for _, r := range e.stops {
			sid := pgtype.UUID{Bytes: r.SpeakerID, Valid: true}
			if StopRefused(r) {
				refused = append(refused, sid)
			} else {
				released = append(released, sid)
			}
			if r.Outcome != Done && o.Logger != nil {
				o.Logger.LogAttrs(ctx, slog.LevelWarn, "old-runtime session stop not confirmed",
					slog.String("session_id", uuid.UUID(e.id.Bytes).String()), slog.String("speaker_id", r.SpeakerID.String()),
					slog.Bool("refused", StopRefused(r)), slog.String("error", r.Err.Error()))
			}
		}
		deleted, err := finishOldEnd(ctx, o.Pool, e.id, released, refused)
		switch {
		case err != nil:
			errs = append(errs, err)
		case deleted:
			res.Deleted++
		default:
			res.Retained++
		}
	}
	return res, errors.Join(errs...)
}

// StopRefused reports whether a stop result is an explicit cleanup refusal
// (D-048): only the node's documented 500 (cleanup_failed, or internal_error:
// its output stays muted and it refuses new sessions, FR-AUDIO-008). Every
// other failure is unconfirmed and releases the member. It matches the App
// API's MemberStopResult refused.
func StopRefused(r Result) bool {
	var ce *nodes.CallError
	return r.Outcome == Refused && errors.As(r.Err, &ce) && ce.Kind == nodes.FailNodeError && ce.Status == http.StatusInternalServerError
}

// beginOldEnd is step 1 for one session. ok is false when the session is
// gone or belongs to this runtime.
func beginOldEnd(ctx context.Context, o CleanupOptions, id pgtype.UUID) (targets []nodes.Target, ok bool, err error) {
	dctx, cancel := context.WithTimeout(ctx, cleanupDBTimeout)
	defer cancel()
	tx, err := o.Pool.Begin(dctx)
	if err != nil {
		return nil, false, err
	}
	defer store.RollbackWithin(tx, dctx, cleanupDBTimeout)
	q := db.New(o.Pool).WithTx(tx)
	l, err := q.LockPlaybackSession(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	case l.RuntimeID == o.RuntimeID:
		return nil, false, nil
	}
	// No row: the session is already ending, which is terminal as well.
	reason := string(appapi.PlaybackSessionEndReasonSourceError)
	if _, err := q.SetSessionLifecycle(dctx, db.SetSessionLifecycleParams{
		ID: id, Lifecycle: string(appapi.PlaybackSessionLifecycleStopping), EndReason: &reason,
	}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	if _, err := q.SetAllSessionMembersStatus(dctx, db.SetAllSessionMembersStatusParams{ID: id, MemberStatus: string(appapi.SessionMemberStatusStopping)}); err != nil {
		return nil, false, err
	}
	rows, err := q.SessionStopTargets(dctx, id)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(dctx); err != nil {
		return nil, false, err
	}
	targets = make([]nodes.Target, len(rows))
	for i, m := range rows {
		targets[i] = nodes.Target{SpeakerID: uuid.UUID(m.ID.Bytes), Address: m.Address, Port: int(m.NodeApiPort), Identity: m.NodeIdentity}
	}
	return targets, true, nil
}

// finishOldEnd is step 3 for one session. deleted is true when the row is
// gone (deleted here or by a concurrent end).
func finishOldEnd(ctx context.Context, pool *pgxpool.Pool, id pgtype.UUID, released, refused []pgtype.UUID) (deleted bool, err error) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupDBTimeout)
	defer cancel()
	tx, err := pool.Begin(dctx)
	if err != nil {
		return false, err
	}
	defer store.RollbackWithin(tx, dctx, cleanupDBTimeout)
	q := db.New(pool).WithTx(tx)
	switch _, err := q.LockPlaybackSession(dctx, id); {
	case errors.Is(err, pgx.ErrNoRows):
		return true, nil
	case err != nil:
		return false, err
	}
	if len(refused) == 0 {
		if _, err := q.DeletePlaybackSession(dctx, id); err != nil {
			return false, err
		}
		return true, tx.Commit(dctx)
	}
	if len(released) > 0 {
		if _, err := q.DeleteSessionMembers(dctx, db.DeleteSessionMembersParams{SessionID: id, SpeakerIds: released}); err != nil {
			return false, err
		}
		// A released capture node no longer counts as taking part (BUG-097).
		if err := q.ClearReleasedCapture(dctx, db.ClearReleasedCaptureParams{ID: id, SpeakerIds: released}); err != nil {
			return false, err
		}
	}
	if _, err := q.SetAllSessionMembersStatus(dctx, db.SetAllSessionMembersStatusParams{ID: id, MemberStatus: string(appapi.SessionMemberStatusStopUnconfirmed)}); err != nil {
		return false, err
	}
	return false, tx.Commit(dctx)
}
