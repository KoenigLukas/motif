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
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("setMasterVolume", "setSpeakerSessionVolume") }

// Session volumes (FR-AUDIO-009, FR-AUDIO-010, IR-AUDIO-001): the master
// volume of a session that has one (a room or group session, or a speaker
// session with an added place) and the individual level of one playing
// speaker. See server/docs/internals.md, "Playback".

const (
	opMasterVolume  = "setMasterVolume"
	opSpeakerVolume = "setSpeakerSessionVolume"
)

// volumeAnswer is an error answer both volume operations can give.
type volumeAnswer interface {
	appapi.SetMasterVolumeResponseObject
	appapi.SetSpeakerSessionVolumeResponseObject
}

func (e speakersError) VisitUpdateSpeakerResponse(w http.ResponseWriter) error { return e.write(w) }

func (e apiError) VisitSetMasterVolumeResponse(w http.ResponseWriter) error { return e.write(w) }
func (e apiError) VisitSetSpeakerSessionVolumeResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (e speakersError) VisitSetMasterVolumeResponse(w http.ResponseWriter) error { return e.write(w) }
func (e speakersError) VisitSetSpeakerSessionVolumeResponse(w http.ResponseWriter) error {
	return e.write(w)
}
func (a jsonOK) VisitSetMasterVolumeResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (a jsonOK) VisitSetSpeakerSessionVolumeResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}
func (e staleIncarnation) VisitSetMasterVolumeResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}
func (e staleIncarnation) VisitSetSpeakerSessionVolumeResponse(w http.ResponseWriter) error {
	return e.VisitStopPlaybackResponse(w)
}

var errVolumeSessionNotActive = apiError{code: errcode.SessionNotActive, msg: "The session is not active."}

// volumeRequest is one level change. speaker is set for an individual change
// (and then session is looked up from it); otherwise it is a master change
// bound to incarnation.
type volumeRequest struct {
	session     pgtype.UUID
	speaker     pgtype.UUID
	volume      int
	incarnation int
	// current takes the incarnation as it is under the session lock, and of an
	// individual change only session: Spotify's slider knows no incarnation and
	// stands for its own session (setSpotifyVolume).
	current bool
	// saved takes the speaker's saved volume, read under the session lock,
	// instead of volume: of two saves the later one wins (applySavedVolume).
	saved bool
}

// volumeApplied is a stored change, with what to send the nodes and the
// answer to give once they confirmed.
type volumeApplied struct {
	session pgtype.UUID
	binding common.SessionBinding
	targets []playback.VolumeTarget
	// unreachable are the offline members of a master change: not called, and
	// reported as failed.
	unreachable []pgtype.UUID
	// joining are the targets whose node may not hold the
	// session yet: the member is starting, recovering or output_fault.
	joining map[uuid.UUID]bool
	// body is the PlaybackSession (master change) or Speaker (individual).
	body any
	// file is set for a session with server-side media (file and Bluetooth,
	// playback.HasServerMedia): its media clients get the levels too.
	file bool
}

// SetMasterVolume sets the master volume of a session that has one
// (setMasterVolume; FR-AUDIO-010, IR-AUDIO-001). See applyVolume.
func (s *appServer) SetMasterVolume(ctx context.Context, req appapi.SetMasterVolumeRequestObject) (appapi.SetMasterVolumeResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs volume and incarnation.",
			FieldProblem{Field: "/volume", Problem: ProblemRequired}, FieldProblem{Field: "/incarnation", Problem: ProblemRequired}), nil
	}
	a, refusal := s.applyVolume(ctx, opMasterVolume, c, volumeRequest{
		session: pgtype.UUID{Bytes: req.SessionId, Valid: true}, volume: req.Body.Volume, incarnation: req.Body.Incarnation,
	})
	if refusal != nil {
		return refusal, nil
	}
	if failure := s.sendVolumes(ctx, opMasterVolume, a); failure != nil {
		return failure, nil
	}
	return jsonOK{body: a.body}, nil
}

// SetSpeakerSessionVolume sets the individual level of a speaker in its
// current active session (setSpeakerSessionVolume; FR-AUDIO-009,
// FR-AUDIO-010, IR-AUDIO-001). See applyVolume.
func (s *appServer) SetSpeakerSessionVolume(ctx context.Context, req appapi.SetSpeakerSessionVolumeRequestObject) (appapi.SetSpeakerSessionVolumeResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	if req.Body == nil {
		return fieldErrors(errcode.ValidationFailed, "The request needs volume.", FieldProblem{Field: "/volume", Problem: ProblemRequired}), nil
	}
	a, refusal := s.applyVolume(ctx, opSpeakerVolume, c, volumeRequest{
		speaker: pgtype.UUID{Bytes: req.SpeakerId, Valid: true}, volume: req.Body.Volume,
	})
	if refusal != nil {
		return refusal, nil
	}
	if failure := s.sendVolumes(ctx, opSpeakerVolume, a); failure != nil {
		return failure, nil
	}
	return jsonOK{body: a.body}, nil
}

// notEnded reports whether a member status still takes part in the session.
func notEnded(status string) bool {
	return status != string(appapi.SessionMemberStatusStopping) && status != string(appapi.SessionMemberStatusStopUnconfirmed)
}

// applyVolume is step 1 of a level change: one transaction under the
// session lock that checks the request, stores the new level, which
// increases the incarnation, and publishes playbackSession changed (and
// speaker changed for the members whose output changes) before any node
// call.
//
// Master change: Use on the session's origin (none, or no such session: 404,
// as in stopPlayback), the session active (else 409 session_not_active), a
// session with a master volume (else 400 validation_failed), the body incarnation
// current (else 409 stale_incarnation). Individual change: the speaker in an
// active session that is not stopping it (else 409 session_not_active) and
// online (else 409 speaker_offline); the router has checked Use on the
// speaker. A refused request changes nothing.
func (s *appServer) applyVolume(ctx context.Context, op string, c Caller, r volumeRequest) (volumeApplied, volumeAnswer) {
	if r.volume < common.RulePercentMinimum || r.volume > common.RulePercentMaximum {
		return volumeApplied{}, fieldErrors(errcode.ValidationFailed, "The volume must be 0 to 100.",
			FieldProblem{Field: "/volume", Problem: ProblemOutOfRange})
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	individual := r.speaker.Valid
	missing := errNotFound
	if individual {
		missing = errVolumeSessionNotActive
	}

	id := r.session
	if individual {
		switch sid, err := q.SessionOfSpeaker(dctx, r.speaker); {
		case errors.Is(err, pgx.ErrNoRows):
			return volumeApplied{}, errVolumeSessionNotActive
		case err != nil:
			return volumeApplied{}, s.storeFailure(ctx, op, err)
		case r.current && sid != r.session:
			return volumeApplied{}, errVolumeSessionNotActive
		default:
			id = sid
		}
	}
	l, err := q.LockPlaybackSession(dctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return volumeApplied{}, missing
	case err != nil:
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}
	row, err := q.GetPlaybackSession(dctx, id)
	if err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}
	p := row.PlaybackSession
	origin := playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)
	if !individual {
		use, err := canUseOrigin(dctx, q, c, origin)
		switch {
		case err != nil:
			return volumeApplied{}, s.storeFailure(ctx, op, err)
		case !use:
			return volumeApplied{}, errNotFound
		}
	}
	if l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) {
		return volumeApplied{}, errVolumeSessionNotActive
	}
	members, err := q.SessionVolumeTargets(dctx, id)
	if err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}

	var master *int
	if p.MasterVolume != nil {
		m := int(*p.MasterVolume)
		master = &m
	}
	var incarnation int64
	changed := map[pgtype.UUID]int{} // speaker -> its individual level after the change
	for _, m := range members {
		changed[m.ID] = int(m.IndividualVolume)
	}
	if r.saved {
		cur, err := q.GetAdoptedSpeaker(dctx, r.speaker)
		if err != nil {
			return volumeApplied{}, s.storeFailure(ctx, op, err)
		}
		r.volume = int(cur.SavedVolume)
	}
	if individual {
		i := -1
		for k, m := range members {
			if m.ID == r.speaker {
				i = k
			}
		}
		switch {
		case i < 0 || !notEnded(members[i].MemberStatus):
			return volumeApplied{}, errVolumeSessionNotActive
		case !s.liveness.Online(store.UUIDOf(r.speaker)):
			return volumeApplied{}, speakersError{code: errcode.SpeakerOffline, msg: "The speaker is offline.", speakers: []pgtype.UUID{r.speaker}}
		}
		members = members[i : i+1]
		changed = map[pgtype.UUID]int{r.speaker: r.volume}
		incarnation, err = q.SetSessionMemberVolume(dctx, db.SetSessionMemberVolumeParams{
			IndividualVolume: int16(r.volume), SessionID: id, SpeakerID: r.speaker,
		})
	} else {
		switch {
		case master == nil:
			return volumeApplied{}, fieldErrors(errcode.ValidationFailed, "A session on one speaker to which nothing was added has no master volume.",
				FieldProblem{Field: "/sessionId", Problem: ProblemNotAllowed})
		case !r.current && int64(r.incarnation) != l.Incarnation:
			return volumeApplied{}, staleIncarnation{current: int(l.Incarnation)}
		}
		m := r.volume
		master = &m
		incarnation, err = q.SetSessionMasterVolume(dctx, db.SetSessionMasterVolumeParams{ID: id, MasterVolume: int16(r.volume)})
	}
	if err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}

	a := volumeApplied{
		session: id,
		binding: common.SessionBinding{SessionId: store.UUIDOf(id), RuntimeId: store.UUIDOf(l.RuntimeID), Incarnation: int(incarnation)},
		file:    playback.HasServerMedia(p.Source),
		joining: map[uuid.UUID]bool{},
	}
	for _, m := range members {
		if !notEnded(m.MemberStatus) {
			continue
		}
		// A member that is offline gets no call on a master change: it cannot
		// be reached, so the change is reported as not delivered to it
		// (FR-AUDIO-010); the stored level reaches it with its next authority.
		if !individual && !s.liveness.Online(store.UUIDOf(m.ID)) {
			a.unreachable = append(a.unreachable, m.ID)
			continue
		}
		if m.MemberStatus != string(appapi.SessionMemberStatusPlaying) {
			a.joining[store.UUIDOf(m.ID)] = true
		}
		a.targets = append(a.targets, playback.VolumeTarget{
			Target: nodes.Target{SpeakerID: store.UUIDOf(m.ID), Address: m.Address, Port: int(m.NodeApiPort), Identity: m.NodeIdentity},
			Volume: playback.OutputVolume(changed[m.ID], master),
		})
	}
	if individual {
		a.body, err = s.speakerAfterVolume(dctx, q, c, r.speaker, id, origin, members[0].MemberStatus, r.volume, master)
	} else {
		a.body, err = s.buildSession(dctx, q, id)
	}
	if err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}
	aud, err := audience.Origin(dctx, q, origin)
	if err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}
	// Every member whose output changed, called or not.
	affected := slices.Clone(a.unreachable)
	for _, t := range a.targets {
		affected = append(affected, pgtype.UUID{Bytes: t.Target.SpeakerID, Valid: true})
	}
	speakerEvents := make([]pgtype.UUID, 0, len(affected))
	speakerAud := make([]events.Audience, 0, len(affected))
	for _, sid := range affected {
		sa, err := audience.Speaker(dctx, q, sid)
		if err != nil {
			return volumeApplied{}, s.storeFailure(ctx, op, err)
		}
		speakerEvents, speakerAud = append(speakerEvents, sid), append(speakerAud, sa)
	}
	if err := tx.Commit(dctx); err != nil {
		return volumeApplied{}, s.storeFailure(ctx, op, err)
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(id)), aud)
	for i, sid := range speakerEvents {
		s.publish(ctx, events.Changed(events.ResourceSpeaker, store.UUIDOf(sid)), speakerAud[i])
	}
	return a, nil
}

// speakerAfterVolume is the Speaker answer of an individual change: the
// speaker as the caller sees it, its playback summary naming the session and
// its origin when the caller has Use on the origin, otherwise busy without
// them (FR-PLAY-007), and the new session levels.
func (s *appServer) speakerAfterVolume(ctx context.Context, q *db.Queries, c Caller, speaker, session pgtype.UUID, origin appapi.Target,
	status string, individual int, master *int) (appapi.Speaker, error) {
	rt := RightsOn(q)
	ir, err := rt.Speaker(ctx, c, speaker)
	if err != nil {
		return appapi.Speaker{}, err
	}
	r, err := q.GetAdoptedSpeaker(ctx, speaker)
	if err != nil {
		return appapi.Speaker{}, err
	}
	pv, err := loadPlayback(ctx, q, c, []pgtype.UUID{speaker})
	if err != nil {
		return appapi.Speaker{}, err
	}
	sp, err := s.buildSpeaker(ctx, rt, c, storedSpeaker{
		ID: r.ID, Name: r.Name, Description: r.Description, RoomID: r.RoomID, RoomName: r.RoomName,
		SavedVolume: r.SavedVolume, OutputMethod: r.OutputMethod, LastHeartbeatAt: r.LastHeartbeatAt,
		IdentityConflictAt: r.IdentityConflictAt, IdentityConflictAddress: r.IdentityConflictAddress,
	}, ir, map[pgtype.UUID]bool{}, pv)
	if err != nil {
		return appapi.Speaker{}, err
	}
	use, err := canUseOrigin(ctx, q, c, origin)
	if err != nil {
		return appapi.Speaker{}, err
	}
	sp.Playback = appapi.PlaybackSummary{State: appapi.PlaybackSummaryStateBusy}
	if use {
		sp.Playback.State = appapi.PlaybackSummaryStatePlaying
		if status == string(appapi.SessionMemberStatusStarting) {
			sp.Playback.State = appapi.PlaybackSummaryStateStarting
		}
		sid := openapi_types.UUID(session.Bytes)
		sp.Playback.SessionId, sp.Playback.Origin = &sid, &origin
	}
	sp.Playback.SessionVolume = &struct {
		IndividualVolume common.Percent `json:"individualVolume"`
		OutputVolume     common.Percent `json:"outputVolume"`
	}{IndividualVolume: individual, OutputVolume: playback.OutputVolume(individual, master)}
	return sp, nil
}

// sendVolumes is step 2 of a level change, outside any transaction: the
// resulting output levels go to the nodes, bound to the session incarnation
// the change produced. nil when every node confirmed. Otherwise the answer
// is 504 node_timeout when every failure was a timeout and 502 node_refused
// else, naming the failed speakers and the session. The stored change is
// kept in either case (it is the level the user asked for, and the speakers
// that failed take it with their next authority); the nodes that confirmed
// already play it, and the failure is never reported as applied. A joining
// member whose node answers session_not_active is no failure, of a master or
// an individual change: it is silent, and its rejoin prepares it at the stored
// level (FR-PLAY-012, FR-PLAY-013, D-268). For a file
// session, every target also gets its output level on its media client,
// whatever its node answered (setMediaVolumes).
func (s *appServer) sendVolumes(ctx context.Context, op string, a volumeApplied) volumeAnswer {
	results := playback.SetVolumes(ctx, s.nodeCaller, a.binding, a.targets)
	results = s.retryStaleVolumes(ctx, a, results)
	if a.file {
		s.setMediaVolumes(ctx, op, a)
	}
	var failed []playback.Result
	for _, r := range results {
		notPrepared := a.joining[r.SpeakerID] && nodeAnswered(r.Err, errcode.SessionNotActive)
		if r.Outcome != playback.Done && !notPrepared {
			failed = append(failed, r)
		}
	}
	if len(failed) == 0 && len(a.unreachable) == 0 {
		return nil
	}
	for _, id := range a.unreachable {
		s.log.LogAttrs(ctx, slog.LevelWarn, "volume not delivered to an offline member",
			slog.String("operation", op), slog.String("speaker_id", store.UUIDOf(id).String()))
	}
	sid := store.UUIDOf(a.session)
	e := speakersError{session: &sid, speakers: slices.Clone(a.unreachable)}
	allTimeouts, code := s.nodeFailures(ctx, op, failed, &e.speakers)
	allTimeouts = allTimeouts && len(a.unreachable) == 0 // an offline member is not a timeout
	if allTimeouts {
		e.code, e.msg = errcode.NodeTimeout, "A speaker did not answer in time; the volume was stored but not confirmed."
		return e
	}
	e.code, e.msg = errcode.NodeRefused, "A speaker refused the volume"+nodeCode(code)+"; the volume was stored but not confirmed."
	return e
}

// applySavedVolume makes a saved volume the online speaker's level at once
// (updateSpeaker; FR-AUDIO-005). In an active session it becomes the
// speaker's individual level, scaled by the unchanged master, and the answer
// is the speaker with it. Without one the node gets the level it idles at,
// and the answer is nil. A failed delivery is logged and not an error of the
// request (D-157 (2)): the value is stored, and the node takes it with its
// next session or its next return. A session that is still
// starting takes the value once it is active (applyLateSaves).
func (s *appServer) applySavedVolume(ctx context.Context, c Caller, id pgtype.UUID) any {
	const op = "updateSpeaker"
	a, refusal := s.applyVolume(ctx, op, c, volumeRequest{speaker: id, saved: true})
	if refusal == nil {
		_ = s.sendVolumes(ctx, op, a) // it logged each failure
		return a.body
	}
	if e, ok := refusal.(apiError); !ok || e.code != errcode.SessionNotActive {
		return nil // offline since, or a store failure, which is logged
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	row, err := s.queries.GetSpeakerNodeTarget(dctx, id)
	var cur db.GetAdoptedSpeakerRow
	if err == nil {
		cur, err = s.queries.GetAdoptedSpeaker(dctx, id)
	}
	cancel()
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // removed meanwhile
	} else if err != nil {
		s.storeFailure(ctx, op, err)
		return nil
	}
	t := nodes.Target{SpeakerID: store.UUIDOf(id), Address: row.Address, Port: int(row.NodeApiPort), Identity: row.NodeIdentity}
	if _, err := s.nodeCaller.SetVolume(ctx, t, nodeapi.VolumeRequest{Volume: int(cur.SavedVolume)}); err != nil {
		_ = s.logNodeFailure(ctx, op, t.SpeakerID, err)
	}
	return nil
}

// applyLateSaves gives a session that just became active the saved volumes
// that changed since its admission read them (FR-AUDIO-005): a save during
// the start found no active session to change. A save after this reads the
// members finds the session active and applies itself.
func (s *appServer) applyLateSaves(ctx context.Context, c Caller, a admitted) {
	for _, m := range a.members {
		dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
		cur, err := s.queries.GetAdoptedSpeaker(dctx, m.ID)
		cancel()
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			s.storeFailure(ctx, opStart, err)
		case cur.SavedVolume != m.SavedVolume:
			s.applySavedVolume(ctx, c, m.ID)
		}
	}
}

// nodeAnswered reports whether a node call failed because the node answered
// code.
func nodeAnswered(err error, code errcode.Code) bool {
	var ce *nodes.CallError
	return errors.As(err, &ce) && ce.Kind == nodes.FailNodeError && ce.Code == string(code)
}

// retryStaleVolumes sends the change once more, at the session's current
// incarnation, to the nodes that answered 409 stale_incarnation: a state
// change committed after this change (a member's first grant, a lapse, a
// rejoin) bumped the incarnation, and the node learned it from its renewal
// before this push arrived (FEAT-043 hardware run 4). The level is the one
// this change stored; a later volume change sends its own.
func (s *appServer) retryStaleVolumes(ctx context.Context, a volumeApplied, results []playback.Result) []playback.Result {
	var idx []int
	for i, r := range results {
		if nodeAnswered(r.Err, errcode.StaleIncarnation) {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return results
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	row, err := s.queries.GetPlaybackSession(dctx, a.session)
	cancel()
	if err != nil || int(row.PlaybackSession.Incarnation) <= a.binding.Incarnation {
		return results
	}
	binding := a.binding
	binding.Incarnation = int(row.PlaybackSession.Incarnation)
	targets := make([]playback.VolumeTarget, len(idx))
	for j, i := range idx {
		targets[j] = a.targets[i] // SetVolumes answers in the order of its targets
	}
	for j, r := range playback.SetVolumes(ctx, s.nodeCaller, binding, targets) {
		results[idx[j]] = r
	}
	return results
}

// setMediaVolumes applies the output level of every target of the change to
// its media client in snapserver, whatever its node answered (D-184: the
// server alone sets the media client volume and it is the only audible level,
// the node mixer is fixed; NFR-AUDIO-005). The stored level is what the user
// asked for, so an unreachable or refusing node must not keep playing the old
// one; the node call only concerns the node's own state. A session has no
// mute, so muted is false. A failure is logged: snapserver's reconcile loop
// applies the remembered level.
func (s *appServer) setMediaVolumes(ctx context.Context, op string, a volumeApplied) {
	sid := store.UUIDOf(a.session)
	for _, t := range a.targets {
		if err := s.media.SetVolume(ctx, sid, t.Target.SpeakerID, t.Volume, false); err != nil {
			s.log.LogAttrs(ctx, slog.LevelWarn, "media client volume not set", slog.String("operation", op),
				slog.String("session_id", sid.String()), slog.String("speaker_id", t.Target.SpeakerID.String()), slog.String("error", err.Error()))
		}
	}
}
