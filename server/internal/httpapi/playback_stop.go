package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("stopPlayback") }

const opStop = "stopPlayback"

func (e apiError) VisitStopPlaybackResponse(w http.ResponseWriter) error { return e.write(w) }

// staleIncarnation answers 409 stale_incarnation with the session's current
// incarnation (IR-AUDIO-003, D-067).
type staleIncarnation struct{ current int }

func (e staleIncarnation) VisitStopPlaybackResponse(w http.ResponseWriter) error {
	writeErrorDetails(w, errcode.StaleIncarnation, "The session changed since it was read; read it again.",
		&common.ErrorDetails{CurrentIncarnation: &e.current})
	return nil
}

// stopAnswer answers 200 with the StopResult.
type stopAnswer struct{ body appapi.StopResult }

func (a stopAnswer) VisitStopPlaybackResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// stopRefusal carries a gate's answer out of endSession.
type stopRefusal struct {
	answer appapi.StopPlaybackResponseObject
}

func (stopRefusal) Error() string { return "stop refused before any change" }

// StopPlayback stops a session (stopPlayback; FR-PLAY-002, IR-PLAY-001,
// NFR-PLAY-002, D-036, D-048). Under the session lock: Use on the session's
// origin, whoever started it (none, or no such session: 404, also through a
// member's grant); a body incarnation other than the current one is
// 409 stale_incarnation. Then endSession with end reason stopped (a session
// already ending keeps its first reason); the answer is 200 with each
// member's result. A member that refused cleanup is reported refused and the
// session stays stopping with it; stopping again retries it.
func (s *appServer) StopPlayback(ctx context.Context, req appapi.StopPlaybackRequestObject) (appapi.StopPlaybackResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	gate := func(ctx context.Context, q *db.Queries, h sessionHead) error {
		use, err := canUseOrigin(ctx, q, c, h.origin)
		switch {
		case err != nil:
			return err
		case !use:
			return stopRefusal{answer: errNotFound}
		case req.Body != nil && int64(req.Body.Incarnation) != h.lock.Incarnation:
			return stopRefusal{answer: staleIncarnation{current: int(h.lock.Incarnation)}}
		}
		return nil
	}
	e, err := s.endSession(ctx, pgtype.UUID{Bytes: req.SessionId, Valid: true}, endBecause(appapi.PlaybackSessionEndReasonStopped), gate)
	var refusal stopRefusal
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound, nil
	case errors.As(err, &refusal):
		return refusal.answer, nil
	case err != nil:
		return s.storeFailure(ctx, opStop, err), nil
	}
	return stopAnswer{body: e.stop}, nil
}
