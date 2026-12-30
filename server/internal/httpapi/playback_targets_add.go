package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp(opAddTarget) }

// Adding a place to a running playback (FR-PLAY-013, ADR 0126). See
// server/docs/internals/playback-control.md, "Places of a running session".

const opAddTarget = "addPlaybackTarget"

func (e apiError) VisitAddPlaybackTargetResponse(w http.ResponseWriter) error      { return e.write(w) }
func (e speakersError) VisitAddPlaybackTargetResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitAddPlaybackTargetResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// AddPlaybackTarget lets the speakers of a speaker, room or speaker group
// join a running session (addPlaybackTarget; FR-PLAY-013, FR-PLAY-005,
// FR-PLAY-006, FR-AUDIO-010, IR-PLAY-001). One transaction checks the
// request, takes the speakers out of other sessions when that is confirmed
// and makes them members in `starting` (addTargetOnce). After the commit they
// leave their old streams, are registered with the session's media, and their
// rejoin prepares their nodes: the answer waits for no node (NFR-PLAY-002),
// and no other member notices. A session that a takeover ends is ended in the
// background.
func (s *appServer) AddPlaybackTarget(ctx context.Context, req appapi.AddPlaybackTargetRequestObject) (appapi.AddPlaybackTargetResponseObject, error) {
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
	takeOver := req.Body.TakeOver != nil && *req.Body.TakeOver
	confirmed, problems := confirmedSessions(takeOver, req.Body.TakeOverSessionIds)
	if len(problems) > 0 {
		return fieldErrors(errcode.ValidationFailed, "The request body breaks field rules.", problems...), nil
	}
	id := pgtype.UUID{Bytes: req.SessionId, Valid: true}
	a, err := changePlaces(req.Body.Target, func(places []appapi.Target) (addedTarget, error) {
		return s.addTargetOnce(ctx, c, id, req.Body.Target, takeOver, confirmed, places)
	})
	switch {
	case s.overtaken(ctx, opAddTarget, req.SessionId, err):
		return errDatabaseUnavailable, nil
	case err != nil:
		return s.storeFailure(ctx, opAddTarget, err), nil
	case a.refusal != nil:
		return a.refusal, nil
	case a.changed:
		s.placeAdded(ctx, id, a)
	}
	return jsonOK{body: a.view}, nil
}

// addedTarget is what addTargetOnce did.
type addedTarget struct {
	// refusal is the answer of a request that changed nothing.
	refusal appapi.AddPlaybackTargetResponseObject
	// view is the session afterwards.
	view appapi.PlaybackSession
	// changed is false when every speaker of the place was a member, or
	// skipped, already.
	changed bool
	// members are the media clients of the speakers that joined.
	members map[uuid.UUID]audio.Member
	// speakers are those speakers in ID order, speakerAudiences their
	// audiences and audience that of the session.
	speakers         []uuid.UUID
	speakerAudiences []events.Audience
	audience         events.Audience
	// losing are the sessions that lost speakers, in ID order.
	losing []losingSession
}

// placeAdded does what follows the commit of addTargetOnce.
func (s *appServer) placeAdded(ctx context.Context, id pgtype.UUID, a addedTarget) {
	for _, l := range a.losing {
		s.releaseMemberMedia(ctx, store.UUIDOf(l.session), l.clients)
	}
	s.addMemberMedia(ctx, id, a.members)
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(id)), a.audience)
	for _, l := range a.losing {
		s.speakersTaken(ctx, l)
	}
	for i, speaker := range a.speakers {
		s.publish(ctx, events.Changed(events.ResourceSpeaker, speaker), a.speakerAudiences[i])
	}
	for _, speaker := range a.speakers {
		s.rejoin(speaker)
	}
}

// addTargetOnce is one pass of AddPlaybackTarget's transaction. It locks
// places (the target and the places an earlier pass found held), the target's
// speakers and then every session involved, in that order (ADR 0126 point 5).
// placeLocked and errMembersMoved ask for another pass (changePlaces).
//
// In this order: a target that is missing or hidden, no such session or no
// Use on its origin are 404; a Spotify session is 409 wrong_source
// (errSpotifyPlaces), one that is not active or about to end (takesPlaces) 409
// session_not_active, a group without members 409 group_empty; a place whose
// speakers are all members changes nothing; an offline single speaker is 409
// speaker_offline, a place without an online speaker 409 no_online_member; a
// speaker in another session is 409 speaker_busy (busyElsewhere, which also
// holds a takeover to the confirmed sessions); an audio
// engine that is not ready is 503 audio_engine_unavailable.
func (s *appServer) addTargetOnce(ctx context.Context, c Caller, id pgtype.UUID, target appapi.Target, takeOver bool, confirmed []uuid.UUID, places []appapi.Target) (addedTarget, error) {
	refuse := func(e appapi.AddPlaybackTargetResponseObject) (addedTarget, error) {
		return addedTarget{refusal: e}, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return addedTarget{}, err
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)

	if err := lockPlaces(dctx, q, places); err != nil {
		return addedTarget{}, err
	}
	if use, err := canUseOrigin(dctx, q, c, target); err != nil {
		return addedTarget{}, err
	} else if !use {
		return refuse(errNotFound)
	}
	rows, err := lockPlaceSpeakers(dctx, q, target)
	if err != nil {
		return addedTarget{}, err
	}
	if len(rows) == 0 && target.Kind == appapi.TargetKindSpeaker {
		return refuse(errNotFound) // removed since the rights were read
	}
	// Read once: a speaker that comes online meanwhile stays skipped.
	online := map[pgtype.UUID]bool{}
	for _, r := range rows {
		online[r.ID] = s.liveness.Online(store.UUIDOf(r.ID))
	}
	if found, err := lockSessionsOf(dctx, q, id, rows, online); err != nil {
		return addedTarget{}, err
	} else if !found {
		return refuse(errNotFound)
	}
	p, use, err := usableSession(dctx, q, c, id)
	switch {
	case err != nil:
		return addedTarget{}, err
	case !use:
		return refuse(errNotFound)
	case p.Source == string(appapi.SourceKindSpotify):
		return refuse(errSpotifyPlaces)
	case !takesPlaces(p, s.now()):
		return refuse(errTransportNotActive)
	}

	members, err := q.SessionMemberPlaces(dctx, id)
	if err != nil {
		return addedTarget{}, err
	}
	var joining []db.LockSessionCandidatesRow
	var offline []uuid.UUID
	for _, r := range rows {
		switch {
		case slices.ContainsFunc(members, func(m db.SessionMemberPlacesRow) bool { return m.SpeakerID == r.ID }):
		case online[r.ID]:
			joining = append(joining, r)
		default:
			offline = append(offline, store.UUIDOf(r.ID))
		}
	}
	skipped := s.sessions.Skipped(store.UUIDOf(id))
	offlineNew := slices.ContainsFunc(offline, func(o uuid.UUID) bool { return !slices.Contains(skipped, o) })
	unchanged := len(joining) == 0 && !offlineNew
	switch {
	case len(rows) == 0 && target.Kind == appapi.TargetKindSpeakerGroup:
		return refuse(errGroupEmpty)
	case len(rows) == 0:
		return refuse(errNoOnlineMember)
	case len(joining) == 0 && len(offline) == 0: // all are members, online or not
	case target.Kind == appapi.TargetKindSpeaker && !online[rows[0].ID]:
		return refuse(speakersError{code: errcode.SpeakerOffline, msg: "The speaker is offline.", speakers: candidateIDs(rows)})
	case !slices.ContainsFunc(rows, func(r db.LockSessionCandidatesRow) bool { return online[r.ID] }):
		return refuse(errNoOnlineMember)
	}
	if unchanged {
		v, err := s.buildSession(dctx, q, id)
		return addedTarget{view: v}, err
	}
	taken, busy, err := busyElsewhere(dctx, q, c, id, candidateIDs(joining), takeOver, confirmed)
	switch {
	case err != nil:
		return addedTarget{}, err
	case busy != nil:
		return refuse(*busy)
	}
	if len(joining) > 0 && s.mediaReady(ctx, opAddTarget) != nil {
		return refuse(errMediaNotReady)
	}

	out := addedTarget{changed: true}
	var undos []func()
	committed := false
	defer func() { // before the rollback, so still under the session locks
		if !committed {
			for _, undo := range slices.Backward(undos) {
				undo()
			}
		}
	}()
	for _, t := range taken {
		l, err := s.takeSpeakers(dctx, q, t)
		if err != nil {
			return addedTarget{}, err
		}
		undos = append(undos, l.undo)
		out.losing = append(out.losing, l)
	}
	if err := s.joinMembers(dctx, q, p, target, joining, &out); err != nil {
		return addedTarget{}, err
	}
	if out.audience, err = audience.Origin(dctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)); err != nil {
		return addedTarget{}, err
	}
	undos = append(undos, s.sessions.AddSkipped(store.UUIDOf(id), offline...), s.sessions.RemoveSkipped(store.UUIDOf(id), out.speakers...))
	if out.view, err = s.buildSession(dctx, q, id); err != nil {
		return addedTarget{}, err
	}
	if err := tx.Commit(dctx); err != nil {
		return addedTarget{}, err
	}
	committed = true
	return out, nil
}

// lockSessionsOf locks the session id and every other one that holds an
// online speaker of rows, in ID order, and reports whether id is there. It
// reads the speakers' sessions again under the locks: errMembersMoved when
// one is not locked.
func lockSessionsOf(ctx context.Context, q *db.Queries, id pgtype.UUID, rows []db.LockSessionCandidatesRow, online map[pgtype.UUID]bool) (found bool, err error) {
	var speakers []pgtype.UUID
	for _, r := range rows {
		if online[r.ID] {
			speakers = append(speakers, r.ID)
		}
	}
	busy, err := q.BusySessionSpeakers(ctx, speakers)
	if err != nil {
		return false, err
	}
	ids := []pgtype.UUID{id}
	for _, b := range busy {
		if !slices.Contains(ids, b.SessionID) {
			ids = append(ids, b.SessionID)
		}
	}
	sessions, err := q.LockPlaybackSessions(ctx, ids)
	if err != nil {
		return false, err
	}
	locked := map[pgtype.UUID]bool{}
	for _, l := range sessions {
		locked[l.ID] = true
	}
	if busy, err = q.BusySessionSpeakers(ctx, speakers); err != nil {
		return false, err
	}
	for _, b := range busy {
		if !locked[b.SessionID] {
			return false, errMembersMoved
		}
	}
	return locked[id], nil
}

// confirmedSessions checks takeOverSessionIds of the request (D-268): the
// sessions a takeover may take speakers from, nil for every one the caller
// may stop (the member omitted).
func confirmedSessions(takeOver bool, ids *[]common.Id) ([]uuid.UUID, []FieldProblem) {
	const field = "/takeOverSessionIds"
	switch {
	case ids == nil:
		return nil, nil
	case !takeOver:
		return nil, []FieldProblem{{Field: field, Problem: ProblemNotAllowed}}
	case len(*ids) > appapi.RuleAddPlaybackTargetRequestTakeOverSessionIdsMaxItems:
		return nil, []FieldProblem{{Field: field, Problem: ProblemOutOfRange}}
	}
	out := make([]uuid.UUID, 0, len(*ids))
	for i, id := range *ids {
		if slices.Contains(out, id) {
			return nil, []FieldProblem{{Field: field + "/" + strconv.Itoa(i), Problem: ProblemDuplicate}}
		}
		out = append(out, id)
	}
	return out, nil
}

// takenSpeakers are the speakers to take out of one session.
type takenSpeakers struct {
	from     db.PlaybackSession
	speakers []pgtype.UUID
}

// busyElsewhere, with the sessions locked (lockSessionsOf), finds the speakers that belong to another session than id,
// by the rule of a start (BusySessionSpeakers: as member, origin or capture
// node), and answers whether they can be taken over (FR-PLAY-013,
// FR-PLAY-005). When every such session is active and the caller has Use on
// its origin, it returns them per session in ID order; without takeOver they
// are 409 speaker_busy with the sessions, and so with takeOver when one of
// them is not in confirmed (nil: every one is; an ID there that holds no
// speaker is ignored, D-268). Otherwise the answer names only the
// speakers that cannot be taken, and no session: the caller learns nothing of
// one it may not see.
func busyElsewhere(ctx context.Context, q *db.Queries, c Caller, id pgtype.UUID, speakers []pgtype.UUID, takeOver bool, confirmed []uuid.UUID) ([]takenSpeakers, *speakersError, error) {
	busy, err := q.BusySessionSpeakers(ctx, speakers)
	if err != nil {
		return nil, nil, err
	}
	of := map[pgtype.UUID][]pgtype.UUID{}
	var sessions, all, blocked []pgtype.UUID
	for _, b := range busy {
		if b.SessionID == id {
			continue
		}
		sessions = append(sessions, b.SessionID)
		of[b.SessionID] = append(of[b.SessionID], b.SpeakerID)
		all = append(all, b.SpeakerID)
	}
	sessions = distinctIDs(sessions)
	taken := make([]takenSpeakers, 0, len(sessions))
	for _, sid := range sessions {
		p, use, err := usableSession(ctx, q, c, sid)
		if err != nil {
			return nil, nil, err
		}
		if !use || p.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) {
			blocked = append(blocked, of[sid]...)
		}
		taken = append(taken, takenSpeakers{from: p, speakers: of[sid]})
	}
	e := speakersError{code: errcode.SpeakerBusy, msg: "A requested speaker is already in a playback session."}
	switch {
	case len(blocked) > 0:
		e.speakers = distinctIDs(blocked)
	case len(taken) > 0 && (!takeOver || confirmed != nil &&
		slices.ContainsFunc(sessions, func(sid pgtype.UUID) bool { return !slices.Contains(confirmed, store.UUIDOf(sid)) })):
		e.speakers, e.sessions = distinctIDs(all), sessions
	default:
		return taken, nil, nil
	}
	return nil, &e, nil
}

// distinctIDs sorts ids in place and drops the repeats.
func distinctIDs(ids []pgtype.UUID) []pgtype.UUID {
	slices.SortFunc(ids, func(a, b pgtype.UUID) int { return bytes.Compare(a.Bytes[:], b.Bytes[:]) })
	return slices.Compact(ids)
}

// joinMembers makes the speakers members of the locked session p that join
// through the target now, in one new incarnation: each `starting` at its saved
// volume with a new media client ID. A session without a master volume gets
// 100 with its first addition (FR-AUDIO-010). It fills in what out tells of
// them. With no speaker to join (only the skipped ones change) it raises the
// incarnation.
func (s *appServer) joinMembers(ctx context.Context, q *db.Queries, p db.PlaybackSession, target appapi.Target, joining []db.LockSessionCandidatesRow, out *addedTarget) error {
	if len(joining) == 0 {
		_, err := q.BumpSessionIncarnation(ctx, p.ID)
		return err
	}
	ids := candidateIDs(joining)
	out.speakers = store.UUIDs(ids)
	if _, err := q.InsertSessionMembers(ctx, db.InsertSessionMembersParams{
		SessionID: p.ID, MemberStatus: string(appapi.SessionMemberStatusStarting), SpeakerIds: ids,
		JoinedKind: string(target.Kind), JoinedID: pgtype.UUID{Bytes: target.Id, Valid: true}, JoinedAt: s.now(),
	}); err != nil {
		return err
	}
	transport, err := sessionTransport(p)
	if err != nil {
		return err
	}
	if err := transport.AddMembers(newMediaClientID, out.speakers...); err != nil {
		return err
	}
	raw, err := json.Marshal(transport)
	if err != nil {
		return err
	}
	full := int16(100) // stored only when the session has no master volume yet
	if _, err := q.SetSessionPlaces(ctx, db.SetSessionPlacesParams{ID: p.ID, Transport: raw, MasterVolume: &full}); err != nil {
		return err
	}
	master := percentOf(p.MasterVolume)
	out.members = make(map[uuid.UUID]audio.Member, len(joining))
	for i, r := range joining {
		out.members[out.speakers[i]] = audio.Member{
			MediaClientID: transport.MediaClientIDs[out.speakers[i].String()],
			VolumePercent: playback.OutputVolume(int(r.SavedVolume), master),
		}
		aud, err := audience.Speaker(ctx, q, r.ID)
		if err != nil {
			return err
		}
		out.speakerAudiences = append(out.speakerAudiences, aud)
	}
	return nil
}
