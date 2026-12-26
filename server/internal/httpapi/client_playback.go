package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The nodes' side of a playback session on the Client API: authority
// renewal (NFR-AUDIO-006, D-067) and session events (IR-PLAY-003,
// FR-PLAY-011, FR-AUDIO-016). See server/docs/internals.md, "Playback".

func init() {
	implement(operations.Client, clientImplemented, []string{opRenew, opSessionEvent})
}

const (
	opRenew        = "renewPlaybackAuthority"
	opSessionEvent = "reportSessionEvent"
	// maxRenewWithin is the most AuthorityGrant.renewWithinMs may say
	// (D-067: renewal opportunities at most 10 seconds apart).
	maxRenewWithin = 10 * time.Second
	// pairingAttemptLimit is how long one Bluetooth pairing attempt may
	// take at most, from the node's detection (FR-AUDIO-002, D-194).
	pairingAttemptLimit = 30 * time.Second
)

// clientPlaybackError answers both operations with an error envelope.
type clientPlaybackError struct{ apiError }

func (e clientPlaybackError) VisitRenewPlaybackAuthorityResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e clientPlaybackError) VisitReportSessionEventResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// staleEvent answers 409 stale_incarnation with the session's current
// incarnation, which the node learns again by renewing its authority.
type staleEvent struct{ current int }

func (e staleEvent) VisitReportSessionEventResponse(w http.ResponseWriter) error {
	writeErrorDetails(w, errcode.StaleIncarnation, "The event is bound to an older authority of this node; renew it.",
		&common.ErrorDetails{CurrentIncarnation: &e.current})
	return nil
}

var (
	errNodeUnauthenticated = clientPlaybackError{apiError{code: errcode.Unauthenticated, msg: "Authentication is required."}}
	// errSessionNotActive is the authoritative rejection after which the node
	// mutes and clears the session (FR-AUDIO-008).
	errSessionNotActive = clientPlaybackError{apiError{code: errcode.SessionNotActive,
		msg: "The session has ended, is stopping or is not this node's; mute and clear it."}}
)

// sessionGate is a locked session with the node's membership checked.
type sessionGate struct {
	lock   db.LockPlaybackSessionRow
	member string // the member status
}

// lockMemberSession locks the session for a node's call and checks that it
// is live, of this runtime, and that the speaker is a member; any failure
// is errSessionNotActive (a nil error answer means the gate passed).
func (s *clientServer) lockMemberSession(ctx context.Context, q *db.Queries, op string, sessionID, speakerID pgtype.UUID) (sessionGate, *clientPlaybackError) {
	l, err := q.LockPlaybackSession(ctx, sessionID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return sessionGate{}, &errSessionNotActive
	case err != nil:
		e := clientPlaybackError{s.storeFailure(ctx, op, err)}
		return sessionGate{}, &e
	case l.RuntimeID != s.runtimeID || !playback.LiveLifecycle(l.Lifecycle):
		return sessionGate{}, &errSessionNotActive
	}
	status, err := q.GetSessionMemberStatus(ctx, db.GetSessionMemberStatusParams{SessionID: sessionID, SpeakerID: speakerID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return sessionGate{}, &errSessionNotActive
	case err != nil:
		e := clientPlaybackError{s.storeFailure(ctx, op, err)}
		return sessionGate{}, &e
	}
	return sessionGate{lock: l, member: status}, nil
}

// RenewPlaybackAuthority grants the calling node fresh playback authority
// for its session (renewPlaybackAuthority; NFR-AUDIO-006, FR-AUDIO-008,
// D-067). Only an admitted member's node gets it, for the current runtime,
// while the session is starting or active; anything else, and a node that
// still holds the session of an earlier membership (Registry.SetUncleared), is
// 409 session_not_active. validForMs is playback.authority_validity (never
// over 35 s), renewWithinMs playback.authority_renew_within (never over
// 10 s); the node anchors both before it sent the request. The first grant
// to a starting member, and a grant to a recovering member whose node is
// online again, make it playing (FR-PLAY-011, FR-PLAY-012). The grant's
// incarnation is recorded per node; its later events must carry at least it.
func (s *clientServer) RenewPlaybackAuthority(ctx context.Context, req clientapi.RenewPlaybackAuthorityRequestObject) (clientapi.RenewPlaybackAuthorityResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return errNodeUnauthenticated, nil
	}
	if req.Body == nil {
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "The request needs sessionId and runtimeId.",
			FieldProblem{Field: "/sessionId", Problem: ProblemRequired}, FieldProblem{Field: "/runtimeId", Problem: ProblemRequired})}, nil
	}
	if s.pool == nil || !s.runtimeID.Valid || req.Body.RuntimeId != store.UUIDOf(s.runtimeID) {
		return errSessionNotActive, nil
	}
	sessionID := pgtype.UUID{Bytes: req.Body.SessionId, Valid: true}

	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return clientPlaybackError{s.storeFailure(ctx, opRenew, err)}, nil
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	g, answer := s.lockMemberSession(dctx, q, opRenew, sessionID, node.SpeakerID)
	if answer != nil {
		return *answer, nil
	}
	if s.sessions.Uncleared(req.Body.SessionId, store.UUIDOf(node.SpeakerID)) != 0 {
		// The node still holds the session of an earlier membership, with a
		// media client that is no longer the speaker's: it clears itself, and
		// the rejoin prepares it for the new one (FR-PLAY-013).
		return errSessionNotActive, nil
	}
	incarnation := g.lock.Incarnation
	var aud *events.Audience
	recovers := g.member == string(appapi.SessionMemberStatusStarting) || g.member == string(appapi.SessionMemberStatusRecovering)
	if recovers && s.liveness.Online(store.UUIDOf(node.SpeakerID)) {
		if incarnation, err = q.SetSessionMemberStatus(dctx, db.SetSessionMemberStatusParams{
			SessionID: sessionID, SpeakerID: node.SpeakerID, MemberStatus: string(appapi.SessionMemberStatusPlaying),
		}); err != nil {
			return clientPlaybackError{s.storeFailure(ctx, opRenew, err)}, nil
		}
		a, err := s.sessionAudience(dctx, q, sessionID)
		if err != nil {
			return clientPlaybackError{s.storeFailure(ctx, opRenew, err)}, nil
		}
		aud = &a
	}
	// Recorded under the session lock, so a session that ended meanwhile
	// never gets state again (Registry.Forget runs after its deletion), and
	// the lapse job's recheck under the same lock sees it (ADR 0078 point 1).
	undoGrant := s.sessions.SetGranted(req.Body.SessionId, store.UUIDOf(node.SpeakerID), incarnation, s.now())
	if err := tx.Commit(dctx); err != nil {
		undoGrant() // not committed: the node's events must not be fenced by it
		return clientPlaybackError{s.storeFailure(ctx, opRenew, err)}, nil
	}
	if aud != nil {
		s.publish(ctx, events.Changed(events.ResourcePlaybackSession, req.Body.SessionId), *aud)
	}
	return clientapi.RenewPlaybackAuthority200JSONResponse{
		SessionId:     req.Body.SessionId,
		RuntimeId:     req.Body.RuntimeId,
		Incarnation:   int(incarnation),
		ValidForMs:    int(s.playbackCfg.AuthorityValidity.Std().Milliseconds()),
		RenewWithinMs: int(max(min(s.playbackCfg.AuthorityRenewWithin.Std(), maxRenewWithin), time.Millisecond).Milliseconds()),
	}, nil
}

// sessionAudience is the event audience of a session's origin.
func (s *clientServer) sessionAudience(ctx context.Context, q *db.Queries, sessionID pgtype.UUID) (events.Audience, error) {
	r, err := q.GetPlaybackSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	p := r.PlaybackSession
	return audience.Origin(ctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
}

// eventEffect is what one session event changed.
type eventEffect struct {
	changed bool // the session view changed: publish it
	kick    bool // a source deadline was set: wake the deadline job
	rejoin  bool // a receiver lost its session: trigger its rejoin
	// undo reverts the registry changes the event made, for a transaction
	// that did not commit; nil when there are none.
	undo func()
}

// ReportSessionEvent applies a node's session event (reportSessionEvent;
// IR-PLAY-003, FR-PLAY-011, FR-AUDIO-016). Fencing, in this order, under
// the session lock: another runtime, an ended, stopping or unknown session,
// or a node that is no member is 409 session_not_active; a repeated eventId
// is 204 without effect; an event of a node that still holds the session of
// an earlier membership (Registry.SetUncleared) is 409 session_not_active, but
// its local_session_cleared only starts the rejoin; an incarnation older than this node's last grant
// (or newer than the session's) is 409 stale_incarnation. The incarnation
// of the session's prepare (1) is not stale by itself: the session's own
// changes raise its incarnation all the time, and D-067 binds a node's
// intake to the authority that node holds. See internals.md for each type.
func (s *clientServer) ReportSessionEvent(ctx context.Context, req clientapi.ReportSessionEventRequestObject) (clientapi.ReportSessionEventResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return errNodeUnauthenticated, nil
	}
	ev := req.Body
	switch {
	case ev == nil:
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "The request needs eventId, session and type.",
			FieldProblem{Field: "/type", Problem: ProblemRequired})}, nil
	case !ev.Type.Valid():
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "The event type is unknown.",
			FieldProblem{Field: "/type", Problem: ProblemUnknownValue})}, nil
	case ev.Type == clientapi.BluetoothPairingRequested && ev.Pairing == nil:
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "A pairing request needs pairing.",
			FieldProblem{Field: "/pairing", Problem: ProblemRequired})}, nil
	case ev.Type == clientapi.BluetoothPairingEnded && ev.PairingOutcome == nil:
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "A pairing end needs pairingOutcome.",
			FieldProblem{Field: "/pairingOutcome", Problem: ProblemRequired})}, nil
	case ev.Type != clientapi.BluetoothPairingEnded && ev.PairingOutcome != nil:
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "pairingOutcome belongs to bluetooth_pairing_ended only.",
			FieldProblem{Field: "/pairingOutcome", Problem: ProblemNotAllowed})}, nil
	}
	if problems := validateTrack(ev); problems != nil {
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "The track of the event is not valid.", problems...)}, nil
	}
	if problems := validatePhone(ev); problems != nil {
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "The phone of the event is not valid.", problems...)}, nil
	}
	if problems := validatePlaybackState(ev); problems != nil {
		return clientPlaybackError{fieldErrors(errcode.ValidationFailed, "The playback state of the event is not valid.", problems...)}, nil
	}
	if s.pool == nil {
		return errSessionNotActive, nil
	}
	if !s.runtimeID.Valid || ev.Session.RuntimeId != store.UUIDOf(s.runtimeID) {
		// A session of an earlier runtime can still be stopping, when its
		// speaker refused the cleanup at the server start too.
		if ev.Type == clientapi.LocalSessionCleared {
			s.clearedAfterStop(ctx, node.SpeakerID, ev.Session.SessionId)
		}
		return errSessionNotActive, nil
	}
	now := s.now()
	detected := now
	if ev.DetectedAgoMs != nil {
		detected = now.Add(-time.Duration(*ev.DetectedAgoMs) * time.Millisecond)
	}
	effect, answer := s.applyEvent(ctx, node.SpeakerID, ev, now, detected)
	if answer != nil {
		if e, ok := answer.(clientPlaybackError); ok && e.code == errcode.SessionNotActive && ev.Type == clientapi.LocalSessionCleared {
			s.clearedAfterStop(ctx, node.SpeakerID, ev.Session.SessionId)
			s.sessions.ReportCleared(ev.Session.SessionId, store.UUIDOf(node.SpeakerID), detected) // taken out of a live session
		}
		return answer, nil
	}
	if effect.changed {
		s.publishSession(ctx, ev.Session.SessionId)
	}
	if effect.kick {
		s.deadlines.Kick()
	}
	if effect.rejoin && s.rejoin != nil {
		s.rejoin(store.UUIDOf(node.SpeakerID)) // only starts it: never on the request path
	}
	return clientapi.ReportSessionEvent204Response{}, nil
}

// clearedAfterStop completes the end of a stopping session whose speaker
// refused its cleanup and now reports that it cleared (BUG-088): the event
// itself changes nothing and is answered 409, but the end-retry job asks the
// speaker to stop again, which it now confirms. Without it the speaker stayed
// reserved until somebody pressed Stop again.
func (s *clientServer) clearedAfterStop(ctx context.Context, speakerID pgtype.UUID, session uuid.UUID) {
	if s.endRetries == nil {
		return
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	switch id, err := s.queries.StoppingSessionOfSpeaker(dctx, speakerID); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		s.storeFailure(ctx, opSessionEvent, err)
	case store.UUIDOf(id) == session:
		s.endRetries.Add(session)
	}
}

// publishSession publishes playbackSession changed to the audience of the
// session's origin, read after the commit; a session gone meanwhile was
// announced by its end.
func (s *clientServer) publishSession(ctx context.Context, id uuid.UUID) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	aud, err := s.sessionAudience(dctx, s.queries, pgtype.UUID{Bytes: id, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return
	case err != nil:
		s.storeFailure(ctx, opSessionEvent+" audience", err)
		return
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, id), aud)
}

// applyEvent runs one session event in a transaction under the session
// lock. The event ID is recorded only there, after the row was found, and
// dropped again when the change is not committed.
func (s *clientServer) applyEvent(ctx context.Context, speakerID pgtype.UUID, ev *clientapi.SessionEvent, now, detected time.Time) (eventEffect, clientapi.ReportSessionEventResponseObject) {
	sessionID := pgtype.UUID{Bytes: ev.Session.SessionId, Valid: true}
	speaker := store.UUIDOf(speakerID)
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return eventEffect{}, clientPlaybackError{s.storeFailure(ctx, opSessionEvent, err)}
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	g, answer := s.lockMemberSession(dctx, q, opSessionEvent, sessionID, speakerID)
	if answer != nil {
		return eventEffect{}, *answer
	}
	if s.sessions.EventSeen(ev.Session.SessionId, ev.EventId) {
		return eventEffect{}, nil // a repeat: acknowledged without effect
	}
	if s.sessions.Uncleared(ev.Session.SessionId, speaker) != 0 {
		// The event is about the session of an earlier membership, which the
		// node still held (FR-PLAY-013). Its clear changes nothing of the new
		// membership but lets the rejoin prepare it now; anything else is not
		// this membership's.
		if ev.Type != clientapi.LocalSessionCleared {
			return eventEffect{}, errSessionNotActive
		}
		s.sessions.AcceptEvent(ev.Session.SessionId, ev.EventId)
		s.sessions.ReportCleared(ev.Session.SessionId, speaker, detected)
		return eventEffect{rejoin: true}, nil
	}
	granted, hasGrant := s.sessions.Granted(ev.Session.SessionId, speaker)
	if inc := int64(ev.Session.Incarnation); (hasGrant && inc < granted) || inc > g.lock.Incarnation {
		return eventEffect{}, staleEvent{current: int(g.lock.Incarnation)}
	}
	s.sessions.AcceptEvent(ev.Session.SessionId, ev.EventId)
	committed := false
	defer func() {
		if !committed {
			s.sessions.DropEvent(ev.Session.SessionId, ev.EventId)
		}
	}()
	r, err := q.GetPlaybackSession(dctx, sessionID)
	if err != nil {
		return eventEffect{}, clientPlaybackError{s.storeFailure(ctx, opSessionEvent, err)}
	}
	effect, err := s.eventChange(dctx, q, r.PlaybackSession, g.member, speakerID, ev, now, detected)
	if err == nil {
		err = tx.Commit(dctx)
	}
	if err != nil {
		if effect.undo != nil {
			effect.undo()
		}
		return eventEffect{}, clientPlaybackError{s.storeFailure(ctx, opSessionEvent, err)}
	}
	committed = true
	return effect, nil
}

// eventChange makes the change of one event type (inside applyEvent's
// transaction). Source events count only from the session's capture node
// (FR-PLAY-004); from another member they are accepted without effect.
func (s *clientServer) eventChange(ctx context.Context, q *db.Queries, p db.PlaybackSession, member string, speakerID pgtype.UUID, ev *clientapi.SessionEvent, now, detected time.Time) (eventEffect, error) {
	capture := p.CaptureSpeakerID.Valid && p.CaptureSpeakerID == speakerID
	setSource := func(status appapi.PlaybackSessionSourceStatus, deadline *time.Time) (eventEffect, error) {
		// A lost, failed or cleared source has no song, cover or controls,
		// and after a reconnect the node sends them again (D-237, D-243).
		// The phone's pause and resume are no new source
		// (playbackChanged).
		undo := s.sessions.ClearPhone(store.UUIDOf(p.ID))
		_, err := q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{ID: p.ID, SourceStatus: string(status), SourceDeadlineAt: deadline})
		return eventEffect{changed: true, kick: deadline != nil, undo: undo}, err
	}
	setMember := func(status appapi.SessionMemberStatus) (eventEffect, error) {
		if member == string(status) {
			return eventEffect{}, nil
		}
		_, err := q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{SessionID: p.ID, SpeakerID: speakerID, MemberStatus: string(status)})
		return eventEffect{changed: true}, err
	}
	status := appapi.PlaybackSessionSourceStatus(p.SourceStatus)
	switch ev.Type {
	case clientapi.SourceConnected:
		// The phone connected, or the confirmed one came back within its grace
		// (FR-AUDIO-016): no deadline any more, and pairing is over.
		if !capture || (status != appapi.PlaybackSessionSourceStatusWaiting && status != appapi.PlaybackSessionSourceStatusReconnectWait) {
			return eventEffect{}, nil
		}
		undoPairing, compared := func() {}, s.sessions.Compared(store.UUIDOf(p.ID))
		if a, ok := s.sessions.Pairing(store.UUIDOf(p.ID), now); ok {
			_, undoPairing = s.sessions.ClearPairingUndo(store.UUIDOf(p.ID), a.AttemptID)
		}
		eff, err := setSource(appapi.PlaybackSessionSourceStatusConnected, nil)
		undoTrack := eff.undo
		eff.undo = func() { undoTrack(); undoPairing() }
		// Only a connection to the initial wait counts, and only a phone the
		// starter compared becomes a new one: a phone forgotten since the
		// start does not return (FR-AUDIO-024).
		if err == nil && ev.Phone != nil && status == appapi.PlaybackSessionSourceStatusWaiting {
			err = s.rememberPhone(ctx, q, p, speakerID, ev, compared, now)
		}
		return eff, err
	case clientapi.SourceDisconnected:
		// The grace starts at detection, not at receipt; a repeat while
		// waiting never moves it (IR-PLAY-003, FR-AUDIO-016).
		// A paused phone is connected, so it gets the grace too.
		if !capture || !phoneStatus(status) {
			return eventEffect{}, nil
		}
		deadline := detected.Add(s.playbackCfg.ReconnectGrace.Std())
		return setSource(appapi.PlaybackSessionSourceStatusReconnectWait, &deadline)
	case clientapi.SourceFailed:
		if !capture || status == appapi.PlaybackSessionSourceStatusSourceError {
			return eventEffect{}, nil
		}
		return setSource(appapi.PlaybackSessionSourceStatusSourceError, &now) // ending follows at once
	case clientapi.BluetoothPairingRequested:
		return s.pairingRequested(p, capture, ev, now, detected), nil // no database write
	case clientapi.BluetoothPairingEnded:
		return s.pairingEnded(p, capture, ev, now), nil // no database write
	case clientapi.BluetoothTrackChanged:
		return s.trackChanged(p, capture, ev), nil // no database write, so no new incarnation
	case clientapi.BluetoothPlaybackChanged:
		return s.playbackChanged(ctx, q, p, capture, ev)
	case clientapi.OutputFault:
		return setMember(appapi.SessionMemberStatusOutputFault)
	case clientapi.OutputRecovered:
		if member != string(appapi.SessionMemberStatusOutputFault) {
			return eventEffect{}, nil
		}
		if s.liveness.Online(store.UUIDOf(speakerID)) {
			return setMember(appapi.SessionMemberStatusPlaying)
		}
		return setMember(appapi.SessionMemberStatusRecovering)
	case clientapi.LocalSessionCleared:
		// A clear detected before the rejoin's latest prepare of this node,
		// with a grant since, is stale: the node was prepared and granted
		// again since (ADR 0078 point 4). A grant alone never makes it stale:
		// a renewal answered while the node cleared would hide the clear.
		if s.sessions.StaleClear(store.UUIDOf(p.ID), store.UUIDOf(speakerID), detected) {
			return eventEffect{}, nil
		}
		// The required source node cleared its session: the session ends
		// (FR-PLAY-011). Another member is only a receiver that lost it.
		if capture {
			if status == appapi.PlaybackSessionSourceStatusSourceError {
				return eventEffect{}, nil
			}
			return setSource(appapi.PlaybackSessionSourceStatusSourceError, &now)
		}
		eff, err := setMember(appapi.SessionMemberStatusRecovering)
		eff.rejoin = true // a receiver that lost the session rejoins it
		return eff, err
	}
	return eventEffect{}, nil
}

// pairingRequested records the pairing attempt a phone started on the
// capture node of a Bluetooth session still waiting for its first source
// (FR-AUDIO-002), replacing an earlier one. The attempt lasts at most
// pairingAttemptLimit from detection and never past the source deadline. A
// session that still starts has no deadline yet (awaitPhone sets it): the
// capture node is prepared and may be asked before the others are, and the
// starter sees the attempt once the start is answered.
// The starter answers it with the App API (A5.10).
func (s *clientServer) pairingRequested(p db.PlaybackSession, capture bool, ev *clientapi.SessionEvent, now, detected time.Time) eventEffect {
	if !capture || p.Source != string(appapi.SourceKindBluetooth) || p.SourceStatus != string(appapi.PlaybackSessionSourceStatusWaiting) {
		return eventEffect{}
	}
	expires := detected.Add(pairingAttemptLimit)
	if p.SourceDeadlineAt != nil && p.SourceDeadlineAt.Before(expires) {
		expires = *p.SourceDeadlineAt
	}
	if !now.Before(expires) {
		return eventEffect{}
	}
	undo := s.sessions.SetPairing(store.UUIDOf(p.ID), playback.PairingAttempt{
		AttemptID: ev.Pairing.AttemptId, ComparisonCode: ev.Pairing.ComparisonCode,
		ExpiresAt: expires, StarterUserID: uuid.UUID(p.StartedBy.Bytes),
	})
	return eventEffect{changed: true, undo: undo}
}
