package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
)

func init() { implementApp("answerBluetoothPairing") }

// Bluetooth pairing answer (FR-AUDIO-002, provisional). See
// server/docs/internals.md, "Playback".

const opAnswerPairing = "answerBluetoothPairing"

func (e apiError) VisitAnswerBluetoothPairingResponse(w http.ResponseWriter) error { return e.write(w) }
func (e speakersError) VisitAnswerBluetoothPairingResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (a jsonOK) VisitAnswerBluetoothPairingResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (e staleIncarnation) VisitAnswerBluetoothPairingResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}

var (
	errPairingNotStarter = apiError{code: errcode.Forbidden, msg: "Only the user who started the session can answer the pairing request."}
	errPairingNotWaiting = apiError{code: errcode.SessionNotActive, msg: "The session is not waiting for a Bluetooth source."}
	// errPairingExpired answers an attempt that is over: its 30 seconds
	// passed, a newer one replaced it or it was answered (D-194).
	errPairingExpired = apiError{code: errcode.PairingAttemptExpired, msg: "The pairing attempt is over; ask the phone to pair again."}
)

// pairingAnswerAnswer is an answer answerBluetoothPairing can give.
type pairingAnswerAnswer interface {
	appapi.AnswerBluetoothPairingResponseObject
}

// pairingStep1 is what step 1 found: where and how to call the capture node.
type pairingStep1 struct {
	target  nodes.Target
	binding common.SessionBinding
}

// AnswerBluetoothPairing relays the starter's decision on the phone's
// pairing comparison to the session's capture node (answerBluetoothPairing;
// FR-AUDIO-002). One transaction under the session lock checks the request,
// then the node is called outside any transaction; the attempt is cleared and
// playbackSession changed published once the node answered.
//
// Refusals: no such session, or no Use on its origin: 404; a caller who did
// not start the session: 403; a session that is not active or not waiting for
// its Bluetooth source: 409 session_not_active; a stale incarnation: 409; no
// attempt, an attempt ID that differs or an expired one: 404. A node that did
// not answer in time is 504 node_timeout, any other failure 502 node_refused;
// the attempt stays so the starter can answer again until it expires, except
// when the node no longer knows it (404): then it is cleared and the answer is
// 404.
func (s *appServer) AnswerBluetoothPairing(ctx context.Context, req appapi.AnswerBluetoothPairingRequestObject) (appapi.AnswerBluetoothPairingResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs incarnation and accept.",
			FieldProblem{Field: "/incarnation", Problem: ProblemRequired}, FieldProblem{Field: "/accept", Problem: ProblemRequired}), nil
	}
	st, refusal := s.checkPairingAnswer(ctx, c, req)
	if refusal != nil {
		return refusal, nil
	}
	sid := req.SessionId
	result, err := s.nodeCaller.AnswerBluetoothPairing(ctx, st.target, sid, req.AttemptId,
		nodeapi.AnswerBluetoothPairingJSONRequestBody{Session: st.binding, Accept: req.Body.Accept})
	if err != nil {
		ce := s.logNodeFailure(ctx, opAnswerPairing, st.target.SpeakerID, err)
		e := speakersError{session: &sid, speakers: []pgtype.UUID{{Bytes: st.target.SpeakerID, Valid: true}}}
		switch {
		case ce.Kind == nodes.FailNodeError && ce.Status == http.StatusNotFound:
			// The node no longer knows the attempt: it is over.
			s.finishPairing(ctx, sid, req.AttemptId)
			return errNotFound, nil
		case ce.Kind == nodes.FailNodeError && ce.Status == http.StatusConflict && ce.Code == string(errcode.PairingAttemptExpired):
			// The node's own 30 seconds passed, or it replaced the attempt.
			s.finishPairing(ctx, sid, req.AttemptId)
			return errPairingExpired, nil
		case ce.Kind == nodes.FailTimeout:
			e.code, e.msg = errcode.NodeTimeout, "The speaker did not answer in time."
		default:
			e.code, e.msg = errcode.NodeRefused, "The speaker refused the answer"+nodeCode(ce.Code)+"."
		}
		return e, nil
	}
	// The attempt stays visible: accepted until the phone's user confirms and
	// the source connects, failed after a decline (D-194).
	status := playback.PairingFailed
	if result == nodeapi.Accepted {
		status = playback.PairingAccepted
	}
	if changed, _ := s.sessions.SetPairingStatus(sid, req.AttemptId, status, true); changed {
		s.publishPairingChange(ctx, sid)
	}

	dctx, dcancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer dcancel()
	q := s.queries
	if q == nil {
		return errUnauthenticated, nil
	}
	pid := pgtype.UUID{Bytes: sid, Valid: true}
	body, err := s.buildSession(dctx, q, pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound, nil // the session ended meanwhile
	}
	if err != nil {
		return s.storeFailure(ctx, opAnswerPairing, err), nil
	}
	return jsonOK{body: s.withPairing(body, c)}, nil
}

// finishPairing ends the attempt in memory and tells the session's viewers
// that it changed, when the attempt was still recorded.
func (s *appServer) finishPairing(ctx context.Context, session, attempt common.Id) {
	if !s.sessions.ClearPairing(session, attempt) {
		return
	}
	s.publishPairingChange(ctx, session)
}

// publishPairingChange tells the session's viewers that it changed.
func (s *appServer) publishPairingChange(ctx context.Context, session common.Id) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	id := pgtype.UUID{Bytes: session, Valid: true}
	row, err := s.queries.GetPlaybackSession(dctx, id)
	if err != nil {
		return // the session ended meanwhile; its end was published
	}
	p := row.PlaybackSession
	aud, err := audience.Origin(dctx, s.queries, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "pairing change not published", slog.String("error", err.Error()))
		return
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, session), aud)
}

// checkPairingAnswer is step 1: the checks, in one transaction under the
// session lock. Nothing is changed.
func (s *appServer) checkPairingAnswer(ctx context.Context, c Caller, req appapi.AnswerBluetoothPairingRequestObject) (pairingStep1, pairingAnswerAnswer) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return pairingStep1{}, s.storeFailure(ctx, opAnswerPairing, err)
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	id := pgtype.UUID{Bytes: req.SessionId, Valid: true}
	l, err := q.LockPlaybackSession(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return pairingStep1{}, errNotFound
	case err != nil:
		return pairingStep1{}, s.storeFailure(ctx, opAnswerPairing, err)
	}
	row, err := q.GetPlaybackSession(dctx, id)
	if err != nil {
		return pairingStep1{}, s.storeFailure(ctx, opAnswerPairing, err)
	}
	p := row.PlaybackSession
	use, err := canUseOrigin(dctx, q, c, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	switch {
	case err != nil:
		return pairingStep1{}, s.storeFailure(ctx, opAnswerPairing, err)
	case !use:
		return pairingStep1{}, errNotFound
	case !c.UserID.Valid || !p.StartedBy.Valid || p.StartedBy != c.UserID:
		return pairingStep1{}, errPairingNotStarter
	case l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) || p.Source != string(appapi.SourceKindBluetooth) ||
		p.SourceStatus != string(appapi.PlaybackSessionSourceStatusWaiting) || !p.CaptureSpeakerID.Valid:
		return pairingStep1{}, errPairingNotWaiting
	case int64(req.Body.Incarnation) != l.Incarnation:
		return pairingStep1{}, staleIncarnation{current: int(l.Incarnation)}
	}
	a, current := s.sessions.Pairing(req.SessionId, s.now())
	switch {
	case current && a.AttemptID == req.AttemptId:
		if !a.Status.Answerable() {
			return pairingStep1{}, errPairingExpired // already answered or failed
		}
	case s.sessions.AttemptEnded(req.SessionId, req.AttemptId):
		return pairingStep1{}, errPairingExpired // expired, replaced or over
	default:
		return pairingStep1{}, errNotFound // never reported
	}
	sp, err := q.GetSpeakerNodeTarget(dctx, p.CaptureSpeakerID)
	if err != nil {
		return pairingStep1{}, s.storeFailure(ctx, opAnswerPairing, err)
	}
	return pairingStep1{
		target:  nodes.Target{SpeakerID: store.UUIDOf(sp.ID), Address: sp.Address, Port: int(sp.NodeApiPort), Identity: sp.NodeIdentity},
		binding: common.SessionBinding{SessionId: req.SessionId, RuntimeId: store.UUIDOf(l.RuntimeID), Incarnation: int(l.Incarnation)},
	}, nil
}
