package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Ending a live session (FR-PLAY-002, FR-PLAY-003, D-048, D-067), shared by
// stopPlayback, the removals that end a session first (removeSpeaker,
// deleteRoom, deleteSpeakerGroup), the natural end, the source deadline and
// the end-retry job (retryEnd, BUG-008). See server/docs/internals.md, "Playback".

// sessionHead is a session locked by endSession, as its gate sees it.
type sessionHead struct {
	lock   db.LockPlaybackSessionRow
	origin appapi.Target
}

// endCause gives the reason an end writes (PlaybackSession.endReason,
// D-207) from the session row as step 1 reads it under the session lock. nil
// writes none. A stored reason is never replaced (SetSessionLifecycle), so a
// stop retry or a second end path keeps the first one.
type endCause func(p db.PlaybackSession) appapi.PlaybackSessionEndReason

// endBecause is the endCause of a fixed reason.
func endBecause(r appapi.PlaybackSessionEndReason) endCause {
	return func(db.PlaybackSession) appapi.PlaybackSessionEndReason { return r }
}

// deadlineCause is the endCause of a passed source deadline: the reason
// follows the source status at that moment (deadlineReason). A Spotify session
// that stayed paused is wait_expired (D-279).
func deadlineCause(p db.PlaybackSession) appapi.PlaybackSessionEndReason {
	if p.Source == string(appapi.SourceKindSpotify) && p.SourceStatus == string(appapi.PlaybackSessionSourceStatusPaused) {
		return appapi.PlaybackSessionEndReasonWaitExpired
	}
	return deadlineReason(appapi.PlaybackSessionSourceStatus(p.SourceStatus))
}

// deadlineReason maps the source status of a session whose deadline passed
// to its end reason: the initial wait ran out (waiting) is wait_expired, the
// phone's grace time ran out (reconnect_wait) source_lost, and a failed
// source, the loss of the capture node or of every member included
// (source_error, with a deadline of now), source_error. Any other status
// carries no deadline; it maps to source_error as well.
func deadlineReason(st appapi.PlaybackSessionSourceStatus) appapi.PlaybackSessionEndReason {
	switch st {
	case appapi.PlaybackSessionSourceStatusWaiting:
		return appapi.PlaybackSessionEndReasonWaitExpired
	case appapi.PlaybackSessionSourceStatusReconnectWait:
		return appapi.PlaybackSessionEndReasonSourceLost
	}
	return appapi.PlaybackSessionEndReasonSourceError
}

// endReasonArg is the end_reason argument of SetSessionLifecycle for cause.
func endReasonArg(cause endCause, p db.PlaybackSession) *string {
	if cause == nil {
		return nil
	}
	r := string(cause(p))
	return &r
}

// endGate runs inside endSession's first transaction, under the session
// lock and before anything changes. A non-nil error aborts the end with
// nothing changed and is returned by endSession as is.
type endGate func(ctx context.Context, q *db.Queries, h sessionHead) error

// ended is what endSession did.
type ended struct {
	// stop has one result per member asked to clean up, in speaker ID order.
	stop appapi.StopResult
	// refused are the members that explicitly refused cleanup. Empty: the
	// session row is deleted. Otherwise the session stays in the terminal
	// lifecycle stopping with only these members, stop_unconfirmed, still
	// reserved (FR-PLAY-002 "Explicit refusal is terminal").
	refused []pgtype.UUID
	// view is the session as step 1 committed it (endSessionView only).
	view *appapi.PlaybackSession
}

// endSession ends the live session id:
//
//  1. one transaction: LockPlaybackSession (no row: pgx.ErrNoRows), the
//     gate, then lifecycle stopping (terminal, a new incarnation) with the
//     cause's end reason unless one is stored already, and every
//     member stopping, recorded and committed before any node call;
//     playbackSession changed goes to the origin's audience;
//  2. no transaction: a file or Bluetooth session's media is released
//     first (the feed stops, which also ends a running capture upload, then
//     snapserver's clients go to lobby and its records, stream and FIFO are
//     removed; releaseMedia, failures only logged), then
//     stopNodeSession on every member in parallel, with its saved volume as
//     the level to return to (FR-AUDIO-009), the whole fan-out
//     bounded by the node-call limit (Coordinator.Stop);
//  3. one transaction under the session lock: when no member refused, the
//     session row is deleted (its members cascade), the registry forgets it
//     and playbackSession deleted is published; otherwise the members that
//     confirmed or could not be reached are released (D-048), a released
//     capture node is forgotten, the ones that refused stay
//     stop_unconfirmed, and playbackSession changed is published. Then, for
//     each released member (but a speaker that stays the session's origin), speaker changed goes to that speaker's
//     audience. A session ended meanwhile by a concurrent end is left alone.
//
// Ending a session that is already stopping retries the cleanup of the
// members it still holds. The result maps each member's outcome
// (memberStopResult): cleared is confirmed, the node's documented 500
// (cleanup_failed, internal_error) refused, anything else (timeout,
// unreachable, a 400, 401 or 403) unconfirmed.
func (s *appServer) endSession(ctx context.Context, id pgtype.UUID, cause endCause, gate endGate) (ended, error) {
	return s.endSessionView(ctx, id, cause, gate, false)
}

// endSessionView is endSession; with view set, ended.view is the session as
// step 1 committed it (buildSession in that transaction), for an answer
// that shows the stopping session even when step 3 deletes it.
func (s *appServer) endSessionView(ctx context.Context, id pgtype.UUID, cause endCause, gate endGate, view bool) (ended, error) {
	b, err := s.beginEnd(ctx, id, cause, gate, view)
	if err != nil {
		return ended{}, err
	}
	return s.completeEnd(ctx, id, b)
}

// completeEnd is steps 2 and 3 of endSession, for an end that beginEnd or
// beginEndIn committed.
func (s *appServer) completeEnd(ctx context.Context, id pgtype.UUID, b begun) (ended, error) {
	if b.file {
		s.releaseMedia(ctx, id)
	}
	stops := playback.NewCoordinator(s.nodeCaller).StopIdle(ctx, store.UUIDOf(id), b.targets, b.idle)
	out := ended{stop: appapi.StopResult{SessionId: store.UUIDOf(id), Members: make([]appapi.MemberStopResult, len(stops))}, view: b.view}
	var released []pgtype.UUID
	for i, r := range stops {
		sid := pgtype.UUID{Bytes: r.SpeakerID, Valid: true}
		res := memberStopResult(r)
		out.stop.Members[i] = appapi.MemberStopResult{SpeakerId: r.SpeakerID, Result: res}
		if res == appapi.Refused {
			out.refused = append(out.refused, sid)
		} else {
			released = append(released, sid)
		}
		if r.Outcome != playback.Done {
			s.log.LogAttrs(ctx, slog.LevelWarn, "session stop not confirmed", slog.String("session_id", store.UUIDOf(id).String()),
				slog.String("speaker_id", r.SpeakerID.String()), slog.String("result", string(out.stop.Members[i].Result)),
				slog.String("error", r.Err.Error()))
		}
	}
	return out, s.finishEnd(ctx, id, b.origin, released, out.refused)
}

// errEndNotBegun aborts a retried end of a session that is not stopping:
// its ending never committed step 1, so the job that began it (the item-end
// or the deadline job) tries it again under its own checks.
var errEndNotBegun = errors.New("session ending not begun")

// endFailed hands a session whose normal ending (the natural end, a source
// deadline, a takeover) failed to the end-retry job (BUG-008): once step 1 committed
// stopping, the job that began the end drops it, since the session is no
// longer live, and its speakers would stay reserved until Stop or a
// restart. The first failure of a session is logged at Warn.
func (s *appServer) endFailed(ctx context.Context, id pgtype.UUID, op string, err error) {
	if !s.endRetries.Add(store.UUIDOf(id)) {
		return
	}
	s.log.LogAttrs(ctx, slog.LevelWarn, "session ending failed; trying again", slog.String("operation", op),
		slog.String("session_id", store.UUIDOf(id).String()), slog.String("error", err.Error()))
}

// retryEnd is the playback.EndRetryFunc, for an ending that failed and for a
// refused cleanup the speaker made up for (BUG-088): endSession once more,
// gated on lifecycle stopping, so only an ending that began is finished here
// (it retries the cleanup of the members the session still holds, as Stop
// does, and keeps the end reason the ending wrote). It reports ended false
// for a session that is gone (ended by another path) or not stopping, and
// for one a speaker refused again.
func (s *appServer) retryEnd(ctx context.Context, id uuid.UUID) (bool, error) {
	e, err := s.endSession(ctx, pgtype.UUID{Bytes: id, Valid: true}, nil, func(_ context.Context, _ *db.Queries, h sessionHead) error {
		if h.lock.Lifecycle != string(appapi.PlaybackSessionLifecycleStopping) {
			return errEndNotBegun
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errEndNotBegun) {
		return false, nil
	}
	return err == nil && len(e.refused) == 0, err
}

// memberStopResult maps a stop call's result to its MemberStopResult
// (D-048). Only a node that answered stopNodeSession with its documented
// 500 (cleanup_failed, or internal_error: its output stays muted and it
// refuses new sessions, FR-AUDIO-008) explicitly refused the cleanup and
// keeps its reservation. Every other failure, a documented 400, 401 or 403
// (for example a node that no longer accepts this controller) included, is
// unconfirmed and released, so no node can hold a reservation forever.
func memberStopResult(r playback.Result) appapi.MemberStopResultResult {
	if r.Outcome == playback.Done {
		return appapi.Confirmed
	}
	if playback.StopRefused(r) {
		return appapi.Refused
	}
	return appapi.Unconfirmed
}

// begun is what beginEnd committed.
type begun struct {
	// targets are the members to stop.
	targets []nodes.Target
	// idle are their saved volumes, which the nodes return to (FR-AUDIO-009).
	idle   map[uuid.UUID]int
	origin appapi.Target
	// audience is that of the origin, for the event that the session changed.
	audience events.Audience
	// view is the session as committed (with view set only).
	view *appapi.PlaybackSession
	// file is set for a session with server-side media
	// (playback.HasServerMedia), which the end releases.
	file bool
}

// beginEnd is step 1 of endSession in a transaction of its own (beginEndIn),
// and announces it.
func (s *appServer) beginEnd(ctx context.Context, id pgtype.UUID, cause endCause, gate endGate, view bool) (begun, error) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return begun{}, err
	}
	defer store.RollbackLive(tx, dctx)
	b, err := s.beginEndIn(dctx, s.queries.WithTx(tx), id, cause, gate, view)
	if err != nil {
		return b, err
	}
	if err := tx.Commit(dctx); err != nil {
		return b, err
	}
	// A stopping session keeps no song, cover or controls; after the commit
	// no event or upload of its node adds any (D-243).
	s.sessions.ClearPhone(store.UUIDOf(id))
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(id)), b.audience)
	return b, nil
}

// beginEndIn records the terminal intent of an end (with cause's end reason
// when none is stored) inside the caller's transaction and returns the
// members to stop, the session's origin, its source and, with view set, the
// session as it is now. On an error after the gate, origin is set. After the
// commit the caller clears the session's phone state (Registry.ClearPhone),
// publishes the change and runs completeEnd.
func (s *appServer) beginEndIn(dctx context.Context, q *db.Queries, id pgtype.UUID, cause endCause, gate endGate, view bool) (begun, error) {
	l, err := q.LockPlaybackSession(dctx, id)
	if err != nil {
		return begun{}, err
	}
	r, err := q.GetPlaybackSession(dctx, id)
	if err != nil {
		return begun{}, err
	}
	p := r.PlaybackSession
	b := begun{origin: playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID), file: playback.HasServerMedia(p.Source)}
	if gate != nil {
		if err := gate(dctx, q, sessionHead{lock: l, origin: b.origin}); err != nil {
			return b, err
		}
	}
	// No row: the session is already ending, which is terminal as well.
	if _, err := q.SetSessionLifecycle(dctx, db.SetSessionLifecycleParams{
		ID: id, Lifecycle: string(appapi.PlaybackSessionLifecycleStopping), EndReason: endReasonArg(cause, p),
	}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return b, err
	}
	if _, err := q.SetAllSessionMembersStatus(dctx, db.SetAllSessionMembersStatusParams{ID: id, MemberStatus: string(appapi.SessionMemberStatusStopping)}); err != nil {
		return b, err
	}
	rows, err := q.SessionStopTargets(dctx, id)
	if err != nil {
		return b, err
	}
	if b.audience, err = audience.Origin(dctx, q, b.origin); err != nil {
		return b, err
	}
	if view {
		v, err := s.buildSession(dctx, q, id)
		if err != nil {
			return b, err
		}
		b.view = &v
	}
	b.targets, b.idle = make([]nodes.Target, len(rows)), make(map[uuid.UUID]int, len(rows))
	for i, m := range rows {
		b.idle[store.UUIDOf(m.ID)] = int(m.SavedVolume)
		b.targets[i] = nodes.Target{SpeakerID: store.UUIDOf(m.ID), Address: m.Address, Port: int(m.NodeApiPort), Identity: m.NodeIdentity}
	}
	return b, nil
}

// speakerAudiences are the audiences of the speakers ids, read in the
// transaction that makes them busy or idle, for publishSpeakers.
func speakerAudiences(ctx context.Context, q *db.Queries, ids []pgtype.UUID) ([]events.Audience, error) {
	auds := make([]events.Audience, len(ids))
	for i, id := range ids {
		var err error
		if auds[i], err = audience.Speaker(ctx, q, id); err != nil {
			return nil, err
		}
	}
	return auds, nil
}

// publishSpeakers publishes speaker changed for each of the speakers ids to
// its audience (speakerAudiences): everyone with Use on it, or on a place
// that holds it, whether the playback's own events reach them or not.
func (s *appServer) publishSpeakers(ctx context.Context, ids []pgtype.UUID, auds []events.Audience) {
	for i, id := range ids {
		s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(id)), auds[i])
	}
}

// finishEnd is step 3 of endSession. It runs even when the client has gone,
// since the nodes were already asked to stop.
func (s *appServer) finishEnd(ctx context.Context, id pgtype.UUID, origin appapi.Target, released, refused []pgtype.UUID) error {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return err
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	switch _, err := q.LockPlaybackSession(dctx, id); {
	case errors.Is(err, pgx.ErrNoRows):
		s.sessions.Forget(store.UUIDOf(id)) // a concurrent end finished it
		return nil
	case err != nil:
		return err
	}
	aud, err := audience.Origin(dctx, q, origin)
	if err != nil {
		return err
	}
	// A released speaker is idle for everyone with Use on it, or on a place
	// that holds it, the users of the origin or not (BUG-112). Not the origin
	// speaker of a session that stays because another one refused: the
	// session still names it as its origin, so it stays busy.
	idle := released
	if len(refused) > 0 && origin.Kind == appapi.TargetKindSpeaker {
		idle = slices.DeleteFunc(slices.Clone(released), func(sid pgtype.UUID) bool { return store.UUIDOf(sid) == origin.Id })
	}
	freed, err := speakerAudiences(dctx, q, idle)
	if err != nil {
		return err
	}
	if len(refused) == 0 {
		if _, err := q.DeletePlaybackSession(dctx, id); err != nil {
			return err
		}
		if err := tx.Commit(dctx); err != nil {
			return err
		}
		s.sessions.Forget(store.UUIDOf(id))
		s.publish(ctx, events.Deleted(events.ResourcePlaybackSession, store.UUIDOf(id)), aud)
		s.publishSpeakers(ctx, idle, freed)
		return nil
	}
	if len(released) > 0 {
		if _, err := q.DeleteSessionMembers(dctx, db.DeleteSessionMembersParams{SessionID: id, SpeakerIds: released}); err != nil {
			return err
		}
		// The capture node counts as taking part (BusySessionSpeakers), so
		// a released one is forgotten with its member row (BUG-097).
		if err := q.ClearReleasedCapture(dctx, db.ClearReleasedCaptureParams{ID: id, SpeakerIds: released}); err != nil {
			return err
		}
	}
	if _, err := q.SetAllSessionMembersStatus(dctx, db.SetAllSessionMembersStatusParams{ID: id, MemberStatus: string(appapi.SessionMemberStatusStopUnconfirmed)}); err != nil {
		return err
	}
	if err := tx.Commit(dctx); err != nil {
		return err
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(id)), aud)
	s.publishSpeakers(ctx, idle, freed)
	return nil
}

// removalAttempts bounds how often a removal ends a session and finds a new
// one under its target lock (a start that won the race each time).
const removalAttempts = 3

// errSessionsKeepStarting is logged when removalAttempts ran out.
var errSessionsKeepStarting = errors.New("new playback sessions kept involving the item to remove")

// removalAnswer is an answer every removal that ends a session can give.
type removalAnswer interface {
	appapi.RemoveSpeakerResponseObject
	appapi.DeleteRoomResponseObject
	appapi.DeleteSpeakerGroupResponseObject
}

func (e speakersError) VisitRemoveSpeakerResponse(w http.ResponseWriter) error { return e.write(w) }
func (e speakersError) VisitDeleteRoomResponse(w http.ResponseWriter) error    { return e.write(w) }
func (e speakersError) VisitDeleteSpeakerGroupResponse(w http.ResponseWriter) error {
	return e.write(w)
}

// involvement reports, with the session locked, whether it still involves the
// item a removal is about to delete.
type involvement func(ctx context.Context, q *db.Queries, h sessionHead) (bool, error)

// startedOn is the involvement of a room or speaker group: it is the
// session's present origin.
func startedOn(place appapi.Target) involvement {
	return func(_ context.Context, _ *db.Queries, h sessionHead) (bool, error) { return h.origin == place, nil }
}

// errNotForRemoval aborts the end of a session that a removal may not end
// any more (removalGate).
var errNotForRemoval = errors.New("the session is not the removal's to end")

// removalGate lets a removal end a session only while it still involves the
// item and the caller has Use on its present origin: the pass that found the
// session has released its locks, and a change of places may have moved the
// item out of it or handed it over since (FR-PLAY-013).
func removalGate(c Caller, involves involvement) endGate {
	return func(ctx context.Context, q *db.Queries, h sessionHead) error {
		if in, err := involves(ctx, q, h); err != nil {
			return err
		} else if !in {
			return errNotForRemoval
		}
		if use, err := canUseOrigin(ctx, q, c, h.origin); err != nil {
			return err
		} else if !use {
			return errNotForRemoval
		}
		return nil
	}
}

// endForRemoval ends, one after the other, the sessions a removal found under
// its target lock and then released (FR-PLAY-003), each with end reason
// stopped. A session that is gone, or that gate refuses with
// errNotForRemoval, is left alone: the next pass deletes the item, or finds
// the session again and answers what the caller lacks. It returns the stop
// result of the last session it ended, nil when none was left to end. When a
// member refuses cleanup the session is retained and so must the item be: the
// answer is then 502 node_refused naming the refusing members, with the
// session.
func (s *appServer) endForRemoval(ctx context.Context, op string, sessions []pgtype.UUID, gate endGate) (*appapi.StopResult, removalAnswer) {
	var last *appapi.StopResult
	for _, id := range sessions {
		e, err := s.endSession(ctx, id, endBecause(appapi.PlaybackSessionEndReasonStopped), gate)
		switch {
		case errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errNotForRemoval):
			continue // ended or changed meanwhile
		case err != nil:
			return nil, s.storeFailure(ctx, op, err)
		}
		if len(e.refused) > 0 {
			sid := store.UUIDOf(id)
			return nil, speakersError{
				code: errcode.NodeRefused, msg: "A speaker refused to stop the session; nothing was removed. Stop the session again later.",
				speakers: e.refused, session: &sid,
			}
		}
		last = &e.stop
	}
	return last, nil
}

// removeWithRetry runs a removal that ends the sessions in its way
// (DeleteRoom, DeleteSpeakerGroup, RemoveSpeaker; FR-PLAY-003). once is one
// pass under the target lock: it commits and answers (answered true), or
// rolls back and returns the sessions it found (answered false). Those are
// ended with no lock held (endForRemoval), each only while it still involves
// the item by involves and c may end it (removalGate), and the next pass runs
// with the last stop result, at most removalAttempts passes; then the answer
// is the store failure of errSessionsKeepStarting. A refused cleanup answers
// 502 node_refused. answered is explicit because R is an interface type.
// It is a free function because methods take no type parameters.
func removeWithRetry[R any](ctx context.Context, s *appServer, op string, c Caller, involves involvement, once func(stopped *appapi.StopResult) (R, []pgtype.UUID, bool)) R {
	return retryRemoval(once, func(sessions []pgtype.UUID) (*appapi.StopResult, removalAnswer) {
		return s.endForRemoval(ctx, op, sessions, removalGate(c, involves))
	}, func() removalAnswer {
		return s.storeFailure(ctx, op, errSessionsKeepStarting)
	})
}

// retryRemoval is the loop of removeWithRetry, with end ending the sessions
// and giveUp the answer once removalAttempts ran out. R is one of the
// removal answers, which removalAnswer embeds, so the assertions hold.
func retryRemoval[R any](once func(*appapi.StopResult) (R, []pgtype.UUID, bool), end func([]pgtype.UUID) (*appapi.StopResult, removalAnswer), giveUp func() removalAnswer) R {
	var stopped *appapi.StopResult
	for attempt := 1; ; attempt++ {
		answer, sessions, answered := once(stopped)
		if answered {
			return answer
		}
		if attempt == removalAttempts {
			return any(giveUp()).(R)
		}
		st, refusal := end(sessions)
		if refusal != nil {
			return any(refusal).(R)
		}
		if st != nil {
			stopped = st
		}
	}
}
