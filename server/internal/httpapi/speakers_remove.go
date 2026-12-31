package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("removeSpeaker") }

func (e apiError) VisitRemoveSpeakerResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitRemoveSpeakerResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// RemoveSpeaker removes an adopted speaker, online or offline
// (removeSpeaker; FR-SPKR-004, FR-SPKR-005, FR-PLAY-003, D-036). One
// transaction on the locked row:
//
//  1. no adopted speaker or no Use: 404; Use without Manage: 403;
//  2. every live session that refers to the speaker (member, origin or
//     capture node; their foreign keys block the delete) needs Use on its
//     origin (the speaker, room or group it started from), else 403. When
//     there is one, the transaction is rolled back, the session is ended
//     (endSession, no lock held across the node calls; removalGate checks
//     again under its lock that it refers to the speaker and that the caller
//     has Use on its present origin) and the removal starts over at 1, at most removalAttempts times. A member that refuses
//     cleanup keeps the session and the speaker: 502 node_refused naming it
//     (FR-PLAY-003 "Session cannot be ended");
//  3. the audience.Speaker snapshot, then the delete (grants, group
//     memberships and position cascade, the credential goes with the row).
//
// The answer carries the stop result of the ended session as
// stoppedSession, null when there was none. After the commit: the liveness
// entry is forgotten, the stored logs are deleted (a failure is logged, the
// removal stands) and speaker deleted is published to the former rights
// holders and the administrators. A heartbeat racing the removal is answered
// 404 by the authenticator once the row is gone, and the heartbeat handler's
// zero-rows path forgets the entry again, so a re-added entry lasts at most
// until the next heartbeat answer or the timeout sweep; Forget after the
// commit is enough.
//
// Known window: a heartbeat that passed authentication just before the
// delete can still call Beat after Forget and re-add the entry (a stray
// online event, then offline from the sweep); an uploadNodeLogs request in
// the same window can append a log file after Delete (an orphan file). Both
// last microseconds and need no code.
func (s *appServer) RemoveSpeaker(ctx context.Context, req appapi.RemoveSpeakerRequestObject) (appapi.RemoveSpeakerResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	id := pgtype.UUID{Bytes: req.SpeakerId, Valid: true}
	involved := func(ctx context.Context, q *db.Queries, h sessionHead) (bool, error) {
		sessions, err := q.SpeakerSessions(ctx, id)
		return slices.Contains(sessions, h.lock.ID), err
	}
	return removeWithRetry(ctx, s, "removeSpeaker", c, involved, func(stopped *appapi.StopResult) (appapi.RemoveSpeakerResponseObject, []pgtype.UUID, bool) {
		answer, sessions := s.removeSpeakerOnce(ctx, c, id, stopped)
		return answer, sessions, answer != nil
	}), nil
}

// removeSpeakerOnce is one pass of RemoveSpeaker: an answer, or the sessions
// to end before the next pass.
func (s *appServer) removeSpeakerOnce(ctx context.Context, c Caller, id pgtype.UUID, stopped *appapi.StopResult) (appapi.RemoveSpeakerResponseObject, []pgtype.UUID) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if _, err := q.LockAdoptedSpeaker(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil
	} else if err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	}
	ir, err := RightsOn(q).Speaker(dctx, c, id)
	if err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	}
	switch {
	case !ir.Use:
		return errNotFound, nil
	case !ir.Manage:
		return errManageDenied, nil
	}

	sessions, err := q.SpeakerSessions(dctx, id)
	if err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	}
	if len(sessions) > 0 {
		for _, sid := range sessions {
			r, err := q.GetPlaybackSession(dctx, sid)
			if err != nil {
				return s.storeFailure(ctx, "removeSpeaker", err), nil
			}
			p := r.PlaybackSession
			use, err := canUseOrigin(dctx, q, c, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
			if err != nil {
				return s.storeFailure(ctx, "removeSpeaker", err), nil
			}
			if !use {
				return apiError{code: errcode.Forbidden, msg: "The speaker is in a session; removing it needs the right to use that session's target."}, nil
			}
		}
		return nil, sessions
	}

	aud, err := audience.Speaker(dctx, q, id)
	if err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	}
	if n, err := q.DeleteAdoptedSpeaker(dctx, id); err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	} else if n == 0 {
		return errNotFound, nil
	}
	if err := tx.Commit(dctx); err != nil {
		return s.storeFailure(ctx, "removeSpeaker", err), nil
	}

	uid := store.UUIDOf(id)
	s.liveness.Forget(uid)
	if s.speakerLogs != nil {
		if err := s.speakerLogs.Delete(uid); err != nil {
			s.log.LogAttrs(ctx, slog.LevelError, "speaker logs not deleted", slog.String("speaker", uid.String()), slog.String("error", err.Error()))
		}
	}
	if err := s.monitor.o.Logs.DeleteSpeaker(ctx, uid); err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "speaker logs not deleted from the log store", slog.String("speaker", uid.String()), slog.String("error", err.Error()))
	}
	s.publish(ctx, events.Deleted(events.ResourceSpeaker, uid), aud)
	return jsonOK{body: appapi.RemovalResult{StoppedSession: stopped}}, nil
}
