package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The controls of a Bluetooth or Spotify session (pausePlayback,
// resumePlayback, nextQueueItem, previousQueueItem; FR-AUDIO-023, FR-AUDIO-017,
// IR-AUDIO-003, ADR 0125 point 6): the capture node passes them to the phone,
// the Spotify service to Spotify. The server changes nothing itself: the
// session's state follows the node's bluetooth_playback_changed, or what the
// Spotify service reports. See server/docs/internals/playback-transport.md.

// phoneAnswer is an answer every control of a phone can give.
type phoneAnswer interface {
	appapi.PausePlaybackResponseObject
	appapi.ResumePlaybackResponseObject
	appapi.NextQueueItemResponseObject
	appapi.PreviousQueueItemResponseObject
}

func (e speakersError) VisitPausePlaybackResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e speakersError) VisitResumePlaybackResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e speakersError) VisitNextQueueItemResponse(w http.ResponseWriter) error     { return e.write(w) }
func (e speakersError) VisitPreviousQueueItemResponse(w http.ResponseWriter) error { return e.write(w) }

var (
	errControlUnavailable = apiError{code: errcode.ControlUnavailable, msg: "The source does not take this control now."}
	errPhoneNoResponse    = apiError{code: errcode.PhoneNoResponse, msg: "The phone did not confirm the control in time."}
)

// phoneCall is what checkPhoneControl found: where and how to call the
// capture node.
type phoneCall struct {
	target  nodes.Target
	binding common.SessionBinding
	origin  appapi.Target
}

// phoneControl answers a control of a Bluetooth or Spotify session and returns nil for
// any other session and for a request the file path refuses anyway (no
// caller, no body, no such session): a session's source never changes, so it
// is read without a lock. The checks run in one transaction under the session
// lock; the node is called with no lock and no transaction held, so another
// control or a stop never waits for the phone. queueRevision reports a
// request that carried one, which a phone does not have.
func (s *appServer) phoneControl(ctx context.Context, op string, action nodeapi.BluetoothControl,
	sessionID openapi_types.UUID, body *appapi.IncarnationBinding, queueRevision bool) phoneAnswer {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil || body == nil {
		return nil
	}
	id := pgtype.UUID{Bytes: sessionID, Valid: true}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	row, err := s.queries.GetPlaybackSession(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return s.storeFailure(ctx, op, err)
	case row.PlaybackSession.Source == string(appapi.SourceKindFile):
		return nil
	}
	call, refusal := s.checkPhoneControl(ctx, op, c, id, action, body.Incarnation, queueRevision)
	if refusal != nil {
		return refusal
	}
	if row.PlaybackSession.Source == string(appapi.SourceKindSpotify) {
		if err := s.controlSpotify(ctx, sessionID, action); err != nil {
			return s.spotifyControlFailure(ctx, op, c, sessionID, call.origin, err)
		}
		return s.controlledSession(ctx, op, c, id, call.origin)
	}
	err = s.nodeCaller.ControlBluetoothPlayback(ctx, call.target, sessionID,
		nodeapi.ControlBluetoothPlaybackJSONRequestBody{Session: call.binding, Action: action})
	if err != nil {
		return s.phoneFailure(ctx, op, c, id, call, err)
	}
	return s.controlledSession(ctx, op, c, id, call.origin)
}

// controlledSession is the session as it is now, the answer to a control. The
// rights are read again, since the call takes up to the node-call limit.
func (s *appServer) controlledSession(ctx context.Context, op string, c Caller, id pgtype.UUID, origin appapi.Target) phoneAnswer {
	out, fail := readTx(ctx, s, op, func(ctx context.Context, q *db.Queries) (appapi.PlaybackSession, error) {
		use, err := canUseOrigin(ctx, q, c, origin)
		if err != nil {
			return appapi.PlaybackSession{}, err
		}
		if !use {
			return appapi.PlaybackSession{}, txRefusal(errNotFound)
		}
		out, err := s.buildSession(ctx, q, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, txRefusal(errNotFound) // the session ended meanwhile
		}
		return out, err
	})
	if fail != nil {
		return *fail
	}
	return jsonOK{body: out}
}

// checkPhoneControl is the check of a phone control under the session lock,
// in this order: a live session (else 404), Use on its origin, whoever
// started it (else 404), no queueRevision (else 400), lifecycle active (else
// 409 session_not_active), the incarnation current (else 409
// stale_incarnation), the phone or Spotify connected and taking the control
// (else 409 control_unavailable). Nothing is changed.
func (s *appServer) checkPhoneControl(ctx context.Context, op string, c Caller, id pgtype.UUID,
	action nodeapi.BluetoothControl, incarnation int, queueRevision bool) (phoneCall, phoneAnswer) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return phoneCall{}, s.storeFailure(ctx, op, err)
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	l, err := q.LockPlaybackSession(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return phoneCall{}, errNotFound
	case err != nil:
		return phoneCall{}, s.storeFailure(ctx, op, err)
	}
	row, err := q.GetPlaybackSession(dctx, id)
	if err != nil {
		return phoneCall{}, s.storeFailure(ctx, op, err)
	}
	p := row.PlaybackSession
	origin := playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)
	use, err := canUseOrigin(dctx, q, c, origin)
	switch {
	case err != nil:
		return phoneCall{}, s.storeFailure(ctx, op, err)
	case !use:
		return phoneCall{}, errNotFound
	case queueRevision:
		return phoneCall{}, fieldErrors(errcode.ValidationFailed, "Only a file session has a queue.",
			FieldProblem{Field: "/queueRevision", Problem: ProblemNotAllowed})
	case l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive):
		return phoneCall{}, errTransportNotActive
	case int64(incarnation) != l.Incarnation:
		return phoneCall{}, staleIncarnation{current: int(l.Incarnation)}
	case !sourceTakesControls(p) || !phoneTakes(s.sessions.PhoneControls(store.UUIDOf(id)), action):
		return phoneCall{}, errControlUnavailable
	case p.Source == string(appapi.SourceKindSpotify):
		return phoneCall{origin: origin}, nil
	case !p.CaptureSpeakerID.Valid:
		return phoneCall{}, errControlUnavailable
	}
	sp, err := q.GetSpeakerNodeTarget(dctx, p.CaptureSpeakerID)
	if err != nil {
		return phoneCall{}, s.storeFailure(ctx, op, err)
	}
	return phoneCall{
		target:  nodes.Target{SpeakerID: store.UUIDOf(sp.ID), Address: sp.Address, Port: int(sp.NodeApiPort), Identity: sp.NodeIdentity},
		binding: common.SessionBinding{SessionId: store.UUIDOf(id), RuntimeId: store.UUIDOf(l.RuntimeID), Incarnation: int(l.Incarnation)},
		origin:  origin,
	}, nil
}

// phoneTakes reports whether the phone's controls include action.
func phoneTakes(c playback.PhoneControls, action nodeapi.BluetoothControl) bool {
	switch action {
	case nodeapi.Pause:
		return c.Pause
	case nodeapi.Resume:
		return c.Resume
	case nodeapi.Next:
		return c.Next
	case nodeapi.Previous:
		return c.Previous
	}
	return false
}

// phoneFailure is the answer of a control the capture node did not take. The
// rights are read again first, as for a success: every failure names the
// session or its speaker, so it is 404 once Use is gone.
func (s *appServer) phoneFailure(ctx context.Context, op string, c Caller, id pgtype.UUID, call phoneCall, err error) phoneAnswer {
	ce := s.logNodeFailure(ctx, op, call.target.SpeakerID, err)
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	switch use, err := canUseOrigin(dctx, s.queries, c, call.origin); {
	case err != nil:
		return s.storeFailure(ctx, op, err)
	case !use:
		return errNotFound
	}
	refused := ce.Kind == nodes.FailNodeError
	switch {
	// A node agent without the operation answers 404, with or without the
	// error envelope.
	case (refused || ce.Kind == nodes.FailContractViolation) && ce.Status == http.StatusNotFound:
		return errControlUnavailable
	case refused && ce.Code == string(errcode.ControlUnavailable):
		return errControlUnavailable
	case refused && ce.Code == string(errcode.PhoneNoResponse):
		return errPhoneNoResponse
	case refused && ce.Code == string(errcode.SessionNotActive):
		return errTransportNotActive
	case refused && ce.Code == string(errcode.StaleIncarnation):
		// The incarnation rose between the check and the node (the phone
		// paused, another control's call arrived first). The answer carries
		// the server's present one, so the user reads it and presses again.
		row, err := s.queries.GetPlaybackSession(dctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return errTransportNotActive
		case err != nil:
			return s.storeFailure(ctx, op, err)
		}
		return staleIncarnation{current: int(row.PlaybackSession.Incarnation)}
	}
	sid := store.UUIDOf(id)
	e := speakersError{session: &sid, speakers: []pgtype.UUID{{Bytes: call.target.SpeakerID, Valid: true}},
		code: errcode.NodeRefused, msg: "The speaker refused the control" + nodeCode(ce.Code) + "."}
	if ce.Kind == nodes.FailTimeout {
		e.code, e.msg = errcode.NodeTimeout, "The speaker did not answer in time."
	}
	return e
}

// spotifyControls are the commands of the Spotify service, by control.
var spotifyControls = map[nodeapi.BluetoothControl]spotify.CommandName{
	nodeapi.Pause:    spotify.CommandPause,
	nodeapi.Resume:   spotify.CommandPlay,
	nodeapi.Next:     spotify.CommandNext,
	nodeapi.Previous: spotify.CommandPrevious,
}

// controlSpotify passes a control to the receiver that plays to the session,
// while a listener has it chosen: a command to one that is not could act on
// the listener's other device. Spotify only confirms that it took it.
func (s *appServer) controlSpotify(ctx context.Context, session uuid.UUID, action nodeapi.BluetoothControl) error {
	if s.spotify == nil || s.spotifySessions == nil {
		return spotify.ErrUnavailable
	}
	receiver, ok := s.spotifySessions.receiverOf(session)
	view := s.spotify.Watcher.Latest()
	r, reported := view.Snapshot.Receiver(receiver)
	if !ok || !view.Available || !reported || !r.Running || !r.Active {
		return spotify.ErrNotFound
	}
	return s.spotify.Client.Command(ctx, receiver, spotify.Command{Name: spotifyControls[action]})
}

// spotifyControlFailure is the answer of a control that Spotify did not take.
// As in phoneFailure the rights are read again first.
func (s *appServer) spotifyControlFailure(ctx context.Context, op string, c Caller, session uuid.UUID, origin appapi.Target, err error) phoneAnswer {
	s.log.LogAttrs(ctx, slog.LevelWarn, "spotify did not take a control", slog.String("operation", op),
		slog.String("session_id", session.String()), slog.String("error", err.Error()))
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	switch use, err := canUseOrigin(dctx, s.queries, c, origin); {
	case err != nil:
		return s.storeFailure(ctx, op, err)
	case !use:
		return errNotFound
	}
	return errControlUnavailable
}
