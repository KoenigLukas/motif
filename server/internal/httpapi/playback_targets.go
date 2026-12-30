package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp(opRemoveTarget) }

// Taking a place out of a running playback (FR-PLAY-013, ADR 0126). See
// server/docs/internals/playback-control.md, "Places of a running session".

const opRemoveTarget = "removePlaybackTarget"

func (e apiError) VisitRemovePlaybackTargetResponse(w http.ResponseWriter) error { return e.write(w) }
func (e speakersError) VisitRemovePlaybackTargetResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (a jsonOK) VisitRemovePlaybackTargetResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// targetAttempts bounds how often a change of places starts over because
// another change held a place it needs (placeLocked).
const targetAttempts = 4

// errMembersMoved asks for another pass: a speaker of the place is in a
// session this pass has not locked.
var errMembersMoved = errors.New("the speakers of the place changed their session")

// changePlaces runs once, one pass of a change of places, until it does not
// ask to start over (placeLocked, errMembersMoved), at most targetAttempts
// times. Each pass gets the places to lock first: the target and those an
// earlier pass found held. The last error is returned as it is.
func changePlaces[R any](target appapi.Target, once func(places []appapi.Target) (R, error)) (r R, err error) {
	places := []appapi.Target{target}
	for range targetAttempts {
		r, err = once(places)
		var held placeLocked
		switch {
		case errors.As(err, &held):
			places = append(places, held.place)
		case !errors.Is(err, errMembersMoved):
			return r, err
		}
	}
	return r, err
}

// overtaken reports whether err is what changePlaces returns when its passes
// ran out, and logs it: other changes got in the way each time, nothing
// changed, and the client may try again (errDatabaseUnavailable).
func (s *appServer) overtaken(ctx context.Context, op string, session uuid.UUID, err error) bool {
	var held placeLocked
	if !errors.As(err, &held) && !errors.Is(err, errMembersMoved) {
		return false
	}
	s.log.LogAttrs(ctx, slog.LevelWarn, "places not changed; other changes got in the way", slog.String("operation", op),
		slog.String("session_id", session.String()), slog.String("error", err.Error()))
	return true
}

// takesPlaces reports whether the session p takes changes of its places at
// now: it is active and not about to end. A failed source, and a source
// deadline that has passed, end it as soon as the deadline job runs; a
// session that waits for its phone has its deadline still ahead.
func takesPlaces(p db.PlaybackSession, now time.Time) bool {
	return p.Lifecycle == string(appapi.PlaybackSessionLifecycleActive) &&
		p.SourceStatus != string(appapi.PlaybackSessionSourceStatusSourceError) &&
		(p.SourceDeadlineAt == nil || p.SourceDeadlineAt.After(now))
}

// checkPlace checks the target of a request that names one place; nil means
// it is well formed.
func checkPlace(t appapi.Target) *apiError {
	var e apiError
	switch {
	case t.Kind == "":
		e = fieldErrors(errcode.ValidationFailed, "The request needs a target.", FieldProblem{Field: "/target/kind", Problem: ProblemRequired})
	case !t.Kind.Valid():
		e = fieldErrors(errcode.ValidationFailed, "The target kind is unknown.", FieldProblem{Field: "/target/kind", Problem: ProblemUnknownValue})
	case t.Id == uuid.Nil:
		e = fieldErrors(errcode.ValidationFailed, "The request needs a target ID.", FieldProblem{Field: "/target/id", Problem: ProblemRequired})
	default:
		return nil
	}
	return &e
}

// RemovePlaybackTarget takes a speaker, room or speaker group out of a
// running session (removePlaybackTarget; FR-PLAY-013, FR-PLAY-002,
// IR-PLAY-001, NFR-PLAY-002). One transaction checks the request, takes the
// members that belong to the place now out of the session and hands the
// session over when its origin has none left (removeTargetOnce,
// leaveSession). After the commit they are silenced and stopped (stopLeft);
// they are free whatever their nodes answer. The answer is the session, null
// when the caller has no Use on its new origin, and what each node answered.
func (s *appServer) RemovePlaybackTarget(ctx context.Context, req appapi.RemovePlaybackTargetRequestObject) (appapi.RemovePlaybackTargetResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs a target.", FieldProblem{Field: "/target", Problem: ProblemRequired}), nil
	}
	if e := checkPlace(req.Body.Target); e != nil {
		return *e, nil
	}
	id := pgtype.UUID{Bytes: req.SessionId, Valid: true}
	r, err := changePlaces(req.Body.Target, func(places []appapi.Target) (removedTarget, error) {
		return s.removeTargetOnce(ctx, c, id, req.Body.Target, places)
	})
	switch {
	case s.overtaken(ctx, opRemoveTarget, req.SessionId, err):
		return errDatabaseUnavailable, nil
	case err != nil:
		return s.storeFailure(ctx, opRemoveTarget, err), nil
	case r.refusal != nil:
		return r.refusal, nil
	}
	out := appapi.RemovePlaybackTargetResult{Session: r.view, Members: []appapi.MemberStopResult{}}
	if r.left != nil {
		s.publishLeft(ctx, *r.left)
		out.Members = s.stopLeft(ctx, *r.left)
	}
	return jsonOK{body: out}, nil
}

// removedTarget is what removeTargetOnce did.
type removedTarget struct {
	// refusal is the answer of a request that changed nothing.
	refusal appapi.RemovePlaybackTargetResponseObject
	// left is what leaves the session; nil when none of the place's speakers
	// was a member, and nothing changed.
	left *leftSession
	// view is the session afterwards; nil when the caller has no Use on its
	// new origin.
	view *appapi.PlaybackSession
}

// removeTargetOnce is one pass of RemovePlaybackTarget's transaction. It
// locks places (the target and the places an earlier pass found held), the
// target's speakers and then the session, in that order (ADR 0126 point 5).
// A placeLocked error asks for another pass that also locks that place.
//
// In this order: a room or group that is missing or hidden, no such session
// or no Use on its origin, and a speaker that is no member and hidden are
// 404; a Spotify session is 409 wrong_source (errSpotifyPlaces), one that is
// not active or about to end (takesPlaces) 409 session_not_active; the Bluetooth
// session's capture speaker among the members to take out, or no online
// member left, is 409 member_required.
func (s *appServer) removeTargetOnce(ctx context.Context, c Caller, id pgtype.UUID, target appapi.Target, places []appapi.Target) (removedTarget, error) {
	refuse := func(e appapi.RemovePlaybackTargetResponseObject) (removedTarget, error) {
		return removedTarget{refusal: e}, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return removedTarget{}, err
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if err := lockPlaces(dctx, q, places); err != nil {
		return removedTarget{}, err
	}
	if target.Kind != appapi.TargetKindSpeaker {
		if use, err := canUseOrigin(dctx, q, c, target); err != nil {
			return removedTarget{}, err
		} else if !use {
			return refuse(errNotFound)
		}
	}
	rows, err := lockPlaceSpeakers(dctx, q, target)
	if err != nil {
		return removedTarget{}, err
	}
	speakers := candidateIDs(rows)
	if _, err := q.LockPlaybackSession(dctx, id); errors.Is(err, pgx.ErrNoRows) {
		return refuse(errNotFound)
	} else if err != nil {
		return removedTarget{}, err
	}
	p, use, err := usableSession(dctx, q, c, id)
	if err != nil {
		return removedTarget{}, err
	} else if !use {
		return refuse(errNotFound)
	}
	members, err := q.SessionMemberPlaces(dctx, id)
	if err != nil {
		return removedTarget{}, err
	}
	var leaving, onlineLeaving []pgtype.UUID
	onlineRemains := false
	for _, m := range members {
		online := s.liveness.Online(store.UUIDOf(m.SpeakerID))
		if !slices.Contains(speakers, m.SpeakerID) {
			onlineRemains = onlineRemains || online
			continue
		}
		leaving = append(leaving, m.SpeakerID)
		if online {
			onlineLeaving = append(onlineLeaving, m.SpeakerID)
		}
	}
	if len(leaving) == 0 && target.Kind == appapi.TargetKindSpeaker {
		// Use on the session covers its member speakers only.
		if use, err := canUseOrigin(dctx, q, c, target); err != nil {
			return removedTarget{}, err
		} else if !use {
			return refuse(errNotFound)
		}
	}
	switch {
	case p.Source == string(appapi.SourceKindSpotify):
		return refuse(errSpotifyPlaces)
	case !takesPlaces(p, s.now()):
		return refuse(errTransportNotActive)
	case len(leaving) == 0:
		v, err := s.buildSession(dctx, q, id)
		return removedTarget{view: &v}, err
	case p.CaptureSpeakerID.Valid && slices.Contains(leaving, p.CaptureSpeakerID):
		return refuse(speakersError{
			code: errcode.MemberRequired, msg: "The speaker that receives the phone cannot be taken out of the playback.",
			speakers: []pgtype.UUID{p.CaptureSpeakerID},
		})
	case !onlineRemains:
		return refuse(speakersError{
			code: errcode.MemberRequired, msg: "No online speaker would remain in the playback; stop it instead.", speakers: onlineLeaving,
		})
	}

	left, err := s.leaveSession(dctx, q, id, leaving)
	if err != nil {
		return removedTarget{}, err
	}
	undoSkipped := s.sessions.RemoveSkipped(store.UUIDOf(id), store.UUIDs(speakers)...)
	committed := false
	defer func() { // before the rollback, so still under the session lock
		if !committed {
			undoSkipped()
			left.undo()
		}
	}()
	out := removedTarget{left: &left}
	use, err = canUseOrigin(dctx, q, c, left.origin)
	if err != nil {
		return removedTarget{}, err
	}
	if use {
		v, err := s.buildSession(dctx, q, id)
		if err != nil {
			return removedTarget{}, err
		}
		out.view = &v
	}
	if err := tx.Commit(dctx); err != nil {
		return removedTarget{}, err
	}
	committed = true
	return out, nil
}

// lockPlaces locks the rooms and speaker groups among places, in ID order, as
// a start locks its origin. A place that is gone is left out; speakers have
// no place row to lock (lockPlaceSpeakers locks them).
func lockPlaces(ctx context.Context, q *db.Queries, places []appapi.Target) error {
	places = slices.SortedFunc(slices.Values(places), func(a, b appapi.Target) int { return bytes.Compare(a.Id[:], b.Id[:]) })
	for _, p := range places {
		id := pgtype.UUID{Bytes: p.Id, Valid: true}
		var err error
		switch p.Kind {
		case appapi.TargetKindRoom:
			_, err = q.LockSessionOriginRoom(ctx, id)
		case appapi.TargetKindSpeakerGroup:
			_, err = q.LockSessionOriginGroup(ctx, id)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return nil
}

// lockPlaceSpeakers locks the adopted speakers that belong to the place now,
// in ID order, and returns them. Lock the place first (lockPlaces).
func lockPlaceSpeakers(ctx context.Context, q *db.Queries, place appapi.Target) ([]db.LockSessionCandidatesRow, error) {
	id := pgtype.UUID{Bytes: place.Id, Valid: true}
	var ids []pgtype.UUID
	var err error
	switch place.Kind {
	case appapi.TargetKindRoom:
		ids, err = q.RoomSpeakerIDs(ctx, id)
	case appapi.TargetKindSpeakerGroup:
		var ms []db.ListSpeakerGroupMembersRow
		ms, err = q.ListSpeakerGroupMembers(ctx, []pgtype.UUID{id})
		for _, m := range ms {
			ids = append(ids, m.ID)
		}
	default:
		ids = []pgtype.UUID{id}
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.LockSessionCandidates(ctx, ids)
	if err != nil {
		return nil, err
	}
	if place.Kind == appapi.TargetKindRoom {
		// updateSpeaker moves a speaker without the room lock: drop the
		// speakers that left the room while this waited for them.
		rows = slices.DeleteFunc(rows, func(r db.LockSessionCandidatesRow) bool { return r.RoomID != id })
	}
	return rows, nil
}

// candidateIDs are the IDs of locked speakers.
func candidateIDs(rows []db.LockSessionCandidatesRow) []pgtype.UUID {
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}
