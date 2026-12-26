package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Speakers that leave a session which goes on (FR-PLAY-013, ADR 0126 points
// 2 to 4), for a place taken out and for a takeover.

// leftSession is what leaveSession changed and what its caller does once the
// transaction committed.
type leftSession struct {
	session uuid.UUID
	// targets are the nodes of the speakers that left, in ID order, idle
	// their saved volumes, which the nodes return to (FR-AUDIO-009), and
	// marks their marks of Registry.SetUncleared.
	targets []nodes.Target
	idle    map[uuid.UUID]int
	marks   map[uuid.UUID]uint64
	// clients are the media client IDs of the membership that ended.
	clients map[uuid.UUID]string
	// origin is the session's origin now, the same one unless it was handed
	// over.
	origin appapi.Target
	// audience is that of the origin before and after, so users who can no
	// longer read the session learn of the change: they read it again and
	// get 404.
	audience events.Audience
	// speakerAudiences are those of the speakers that left, as targets.
	speakerAudiences []events.Audience
	// undo reverts the registry changes; call it, still under the session
	// lock, when the transaction does not commit.
	undo func()
}

// placeLocked reports that another transaction holds the place a session is
// to be handed over to. Roll back and start over with the place locked
// before the session (lockPlaces): waiting for it here could deadlock.
type placeLocked struct{ place appapi.Target }

func (e placeLocked) Error() string { return "the place " + e.place.Id.String() + " is being changed" }

// errNoMemberLeft is a programming error of leaveSession's caller.
var errNoMemberLeft = errors.New("no member would remain in the session")

// leaveSession takes the members leaving out of the live session id, inside
// the caller's transaction. The caller has locked the session, has checked
// that others remain, and ends it in the same transaction when the capture
// speaker is among those that leave (takeSpeakers); the session names no
// capture speaker from then on, so that speaker is free of it however long
// the end takes. In one new incarnation it deletes the member rows, drops
// their media client IDs and hands the session over when no remaining member joined
// through its origin (successor); a session handed over takes the new place's
// name as its display name, as a start does, and keeps its master volume. The
// last step forgets the registry's state of the members and marks them
// uncleared; after an error nothing of the registry changed. A placeLocked
// error: see there.
func (s *appServer) leaveSession(ctx context.Context, q *db.Queries, id pgtype.UUID, leaving []pgtype.UUID) (leftSession, error) {
	row, err := q.GetPlaybackSession(ctx, id)
	if err != nil {
		return leftSession{}, err
	}
	p := row.PlaybackSession
	from := playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)
	sid := store.UUIDOf(id)
	l := leftSession{session: sid, origin: from, idle: map[uuid.UUID]int{}, marks: map[uuid.UUID]uint64{}, clients: map[uuid.UUID]string{}}

	members, err := q.SessionStopTargets(ctx, id)
	if err != nil {
		return leftSession{}, err
	}
	for _, m := range members {
		if !slices.Contains(leaving, m.ID) {
			continue
		}
		speaker := store.UUIDOf(m.ID)
		aud, err := audience.Speaker(ctx, q, m.ID)
		if err != nil {
			return leftSession{}, err
		}
		l.targets = append(l.targets, nodes.Target{SpeakerID: speaker, Address: m.Address, Port: int(m.NodeApiPort), Identity: m.NodeIdentity})
		l.idle[speaker] = int(m.SavedVolume)
		l.speakerAudiences = append(l.speakerAudiences, aud)
	}
	if _, err := q.DeleteSessionMembers(ctx, db.DeleteSessionMembersParams{SessionID: id, SpeakerIds: leaving}); err != nil {
		return leftSession{}, err
	}

	change := db.SetSessionPlacesParams{ID: id, ClearCapture: p.CaptureSpeakerID.Valid && slices.Contains(leaving, p.CaptureSpeakerID)}
	remaining, err := q.SessionMemberPlaces(ctx, id)
	switch {
	case err != nil:
		return leftSession{}, err
	case len(remaining) == 0:
		return leftSession{}, errNoMemberLeft
	}
	if !slices.ContainsFunc(remaining, func(m db.SessionMemberPlacesRow) bool {
		return m.JoinedKind == string(from.Kind) && store.UUIDOf(m.JoinedID) == from.Id
	}) {
		var name string
		if l.origin, name, err = successor(ctx, q, id, remaining[0]); err != nil {
			return leftSession{}, err
		}
		change.DisplayName = &name
		place := pgtype.UUID{Bytes: l.origin.Id, Valid: true}
		full := int16(100) // stored only when the session has no master volume yet
		switch l.origin.Kind {
		case appapi.TargetKindRoom:
			change.OriginRoomID, change.MasterVolume = place, &full
		case appapi.TargetKindSpeakerGroup:
			change.OriginGroupID, change.MasterVolume = place, &full
		default:
			change.OriginSpeakerID = place
		}
	}
	if l.audience, err = audience.Origin(ctx, q, from); err != nil {
		return leftSession{}, err
	}
	if l.origin != from {
		to, err := audience.Origin(ctx, q, l.origin)
		if err != nil {
			return leftSession{}, err
		}
		l.audience = events.AnyOf(l.audience, to)
	}

	transport, err := sessionTransport(p)
	if err != nil {
		return leftSession{}, err
	}
	for _, t := range l.targets {
		l.clients[t.SpeakerID] = transport.MediaClientIDs[t.SpeakerID.String()]
	}
	transport.DropMembers(store.UUIDs(leaving)...)
	if change.Transport, err = json.Marshal(transport); err != nil {
		return leftSession{}, err
	}
	if _, err := q.SetSessionPlaces(ctx, change); err != nil {
		return leftSession{}, err
	}

	var undos []func()
	now := s.now()
	for _, t := range l.targets {
		mark, unmark := s.sessions.SetUncleared(sid, t.SpeakerID, now)
		l.marks[t.SpeakerID] = mark
		undos = append(undos, unmark, s.sessions.ForgetMember(sid, t.SpeakerID))
	}
	l.undo = func() {
		for _, u := range undos {
			u()
		}
	}
	return l, nil
}

// successor picks the origin a session is handed over to when no member of
// its origin's place remains (ADR 0126 point 4), and its name: the place its
// longest-standing member first joined through, or that speaker when the
// place is gone or is the origin of another session. The speaker itself
// always can be: it is a member of this session only, and a member that is
// an origin is one of its own session. The member then counts as joined
// through itself, so the new origin holds as long as it stays.
func successor(ctx context.Context, q *db.Queries, id pgtype.UUID, first db.SessionMemberPlacesRow) (appapi.Target, string, error) {
	place := appapi.Target{Kind: appapi.TargetKind(first.JoinedKind), Id: store.UUIDOf(first.JoinedID)}
	speaker := appapi.Target{Kind: appapi.TargetKindSpeaker, Id: store.UUIDOf(first.SpeakerID)}
	if place == speaker {
		return speaker, first.SpeakerName, nil
	}
	var name string
	var locked bool
	var of db.SessionsOfOriginParams
	err := pgx.ErrNoRows
	switch place.Kind {
	case appapi.TargetKindRoom:
		var r db.TryLockSuccessorRoomRow
		r, err = q.TryLockSuccessorRoom(ctx, first.JoinedID)
		name, locked, of.RoomID = r.Name, r.Locked, first.JoinedID
	case appapi.TargetKindSpeakerGroup:
		var r db.TryLockSuccessorGroupRow
		r, err = q.TryLockSuccessorGroup(ctx, first.JoinedID)
		name, locked, of.GroupID = r.Name, r.Locked, first.JoinedID
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows): // the place is gone
	case err != nil:
		return appapi.Target{}, "", err
	case !locked:
		return appapi.Target{}, "", placeLocked{place: place}
	default:
		others, err := q.SessionsOfOrigin(ctx, of)
		if err != nil {
			return appapi.Target{}, "", err
		}
		if len(others) == 0 {
			return place, name, nil
		}
	}
	_, err = q.SetSessionMemberJoinedAsSpeaker(ctx, db.SetSessionMemberJoinedAsSpeakerParams{SessionID: id, SpeakerID: first.SpeakerID})
	return speaker, first.SpeakerName, err
}

// publishLeft announces a committed leaveSession: playbackSession changed to
// the users of the old and the new origin, and speaker changed for each
// speaker that left.
func (s *appServer) publishLeft(ctx context.Context, l leftSession) {
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, l.session), l.audience)
	for i, t := range l.targets {
		s.publish(ctx, events.Changed(events.ResourceSpeaker, t.SpeakerID), l.speakerAudiences[i])
	}
}

// stopLeft silences and stops the speakers of a committed leaveSession, also
// when the request was cancelled: first they leave the session's stream, so
// they are silent even if a node does not answer, then stopNodeSession goes
// to all of them in parallel with their saved volumes, bounded by the
// node-call limit. It returns one result per speaker; a refusal holds nothing
// back, since the speakers are free since the commit.
//
// A node that confirmed loses its mark, and its speaker's rejoin is
// triggered: when the speaker was added to this session again meanwhile and
// prepared before the stop reached its node, the stop ended the new local
// session, and the rejoin prepares it once more. For a speaker in no session
// the trigger does nothing. A stop that reaches the node only after the call
// gave up is not seen here; the lapse of the member's authority then starts
// the rejoin (ADR 0078).
func (s *appServer) stopLeft(ctx context.Context, l leftSession) []appapi.MemberStopResult {
	s.releaseMemberMedia(ctx, l.session, l.clients)
	stops := s.coordinator().StopIdle(ctx, l.session, l.targets, l.idle)
	out := make([]appapi.MemberStopResult, len(stops))
	for i, r := range stops {
		out[i] = appapi.MemberStopResult{SpeakerId: r.SpeakerID, Result: memberStopResult(r)}
		if r.Outcome == playback.Done {
			s.sessions.ConfirmCleared(l.session, r.SpeakerID, l.marks[r.SpeakerID])
			s.rejoin(r.SpeakerID)
			continue
		}
		s.log.LogAttrs(ctx, slog.LevelWarn, "stop of a speaker taken out not confirmed", slog.String("session_id", l.session.String()),
			slog.String("speaker_id", r.SpeakerID.String()), slog.String("result", string(out[i].Result)), slog.String("error", r.Err.Error()))
	}
	return out
}

// losingSession is what takeSpeakers did to one session and what its caller
// does once the transaction committed (speakersTaken).
type losingSession struct {
	session pgtype.UUID
	// clients are the media client IDs of the speakers taken, to be released
	// before they join the other session's stream.
	clients map[uuid.UUID]string
	// audience is that of the session's origin before and after.
	audience events.Audience
	// deleted is set when no member remained: the session is gone already.
	deleted bool
	// end does the rest of the session's end; nil when it plays on.
	end func(ctx context.Context) error
	// undo reverts the registry changes (leftSession.undo).
	undo func()
}

// takeSpeakers takes speakers out of a locked, active session for another one
// (FR-PLAY-013, ADR 0126 point 2), inside the caller's transaction. While an
// online member remains and the speaker that receives the phone stays, the
// session plays on (leaveSession). Otherwise it ends with reason `stopped`:
//
//   - With members left, they leave it by leaveSession too, which also hands
//     over an origin that is one of them, and the end begins in this
//     transaction (beginEndIn). Its targets are the remaining members only, so
//     it never stops a speaker taken, and it is an end like any other: a
//     refusing member stays reserved, a failure is retried, and a restart
//     cleans it up.
//   - With none left there is no node to stop and nothing that could refuse.
//     The row is deleted here, so its origin is free for the session the
//     speakers join (a later handover to it must not find it taken).
//
// A placeLocked error: see there.
func (s *appServer) takeSpeakers(ctx context.Context, q *db.Queries, t takenSpeakers) (losingSession, error) {
	id := t.from.ID
	members, err := q.SessionMemberPlaces(ctx, id)
	if err != nil {
		return losingSession{}, err
	}
	remain, onlineRemains := false, false
	for _, m := range members {
		if !slices.Contains(t.speakers, m.SpeakerID) {
			remain = true
			onlineRemains = onlineRemains || s.liveness.Online(store.UUIDOf(m.SpeakerID))
		}
	}
	if !remain {
		return s.takeAllSpeakers(ctx, q, t)
	}
	left, err := s.leaveSession(ctx, q, id, t.speakers)
	if err != nil {
		return losingSession{}, err
	}
	l := losingSession{session: id, clients: left.clients, audience: left.audience, undo: left.undo}
	captureLeaves := t.from.CaptureSpeakerID.Valid && slices.Contains(t.speakers, t.from.CaptureSpeakerID)
	if onlineRemains && !captureLeaves {
		return l, nil
	}
	b, err := s.beginEndIn(ctx, q, id, endBecause(appapi.PlaybackSessionEndReasonStopped), nil, false)
	if err != nil {
		left.undo()
		return losingSession{}, err
	}
	l.end = func(ctx context.Context) error {
		_, err := s.completeEnd(ctx, id, b)
		return err
	}
	return l, nil
}

// takeAllSpeakers is takeSpeakers for the last members of a session.
func (s *appServer) takeAllSpeakers(ctx context.Context, q *db.Queries, t takenSpeakers) (losingSession, error) {
	p := t.from
	l := losingSession{session: p.ID, clients: map[uuid.UUID]string{}, deleted: true, undo: func() {}}
	transport, err := sessionTransport(p)
	if err != nil {
		return losingSession{}, err
	}
	for _, speaker := range store.UUIDs(t.speakers) {
		l.clients[speaker] = transport.MediaClientIDs[speaker.String()]
	}
	if l.audience, err = audience.Origin(ctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)); err != nil {
		return losingSession{}, err
	}
	if _, err := q.DeletePlaybackSession(ctx, p.ID); err != nil {
		return losingSession{}, err
	}
	l.end = func(ctx context.Context) error {
		if playback.HasServerMedia(p.Source) {
			s.releaseMedia(ctx, p.ID)
		}
		return nil
	}
	return l, nil
}

// speakersTaken announces a committed takeSpeakers and starts the rest of the
// session's end in the background, so neither its media nor its nodes delay
// the answer. An end that fails is retried by the end-retry job, and the
// cleanup at the next start finishes one this process does not (FR-PLAY-011).
// The speakers taken are announced by the session they joined.
func (s *appServer) speakersTaken(ctx context.Context, l losingSession) {
	sid := store.UUIDOf(l.session)
	switch {
	case l.deleted:
		s.sessions.Forget(sid)
		s.publish(ctx, events.Deleted(events.ResourcePlaybackSession, sid), l.audience)
	default:
		if l.end != nil {
			s.sessions.ClearPhone(sid) // as beginEnd does
		}
		s.publish(ctx, events.Changed(events.ResourcePlaybackSession, sid), l.audience)
	}
	if l.end == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		if err := supervise.Recover(s.log, "session end after a takeover", func() error { return l.end(bg) }); err != nil {
			s.endFailed(bg, l.session, opAddTarget, err)
		}
	}()
}
