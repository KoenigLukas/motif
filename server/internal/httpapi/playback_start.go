package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implementApp("startPlayback") }

func (e apiError) VisitStartPlaybackResponse(w http.ResponseWriter) error { return e.write(w) }

// speakersError is an error answer naming speakers in details.speakerIds,
// a session in details.sessionId when set (speaker_busy, node_refused,
// node_timeout), and several in details.sessionIds (speaker_busy of
// addPlaybackTarget).
type speakersError struct {
	code     errcode.Code
	msg      string
	speakers []pgtype.UUID
	session  *uuid.UUID
	sessions []pgtype.UUID
}

func (e speakersError) write(w http.ResponseWriter) error {
	ids := make([]common.Id, len(e.speakers))
	for i, s := range e.speakers {
		ids[i] = openapi_types.UUID(s.Bytes)
	}
	d := &common.ErrorDetails{SpeakerIds: &ids, SessionId: e.session}
	if len(e.sessions) > 0 {
		sessions := store.UUIDs(e.sessions)
		d.SessionIds = &sessions
	}
	writeErrorDetails(w, e.code, e.msg, d)
	return nil
}

func (e speakersError) VisitStartPlaybackResponse(w http.ResponseWriter) error { return e.write(w) }

// startedSession answers 201 with the session and its Location.
type startedSession struct{ body appapi.PlaybackSession }

func (a startedSession) VisitStartPlaybackResponse(w http.ResponseWriter) error {
	w.Header().Set("Location", "/api/v1/playback/sessions/"+a.body.Id.String())
	return writeJSON(w, http.StatusCreated, a.body)
}

// startAnswer is every answer of startPlayback.
type startAnswer = appapi.StartPlaybackResponseObject

const opStart = "startPlayback"

// parseStartSource reads the source kind of a start request; "" when the
// source or its kind is missing.
func parseStartSource(src appapi.StartPlaybackRequest_Source) string {
	raw, err := src.MarshalJSON()
	if err != nil {
		return ""
	}
	var k struct {
		Kind *string `json:"kind"`
	}
	if json.Unmarshal(raw, &k) != nil || k.Kind == nil {
		return ""
	}
	return *k.Kind
}

// checkStartRequest validates a start request before any database or node
// access (FR-PLAY-009): the target's shape, then the source. Only bluetooth
// is enabled; file passes here and is checked against its library later.
func checkStartRequest(body *appapi.StartPlaybackRequest) (appapi.Target, appapi.SourceKind, startAnswer) {
	if body == nil {
		return appapi.Target{}, "", fieldErrors(errcode.ValidationFailed, "The request body needs target and source.",
			FieldProblem{Field: "/target", Problem: ProblemRequired}, FieldProblem{Field: "/source", Problem: ProblemRequired})
	}
	t := body.Target
	if e := checkPlace(t); e != nil {
		return t, "", *e
	}
	const enabled = " Enabled sources: bluetooth, file."
	switch kind := appapi.SourceKind(parseStartSource(body.Source)); kind {
	case sourceMusic:
		return t, appapi.SourceKindFile, nil
	case appapi.SourceKindBluetooth:
		return t, kind, nil
	case appapi.SourceKindFile:
		// The router does not look inside the source union.
		if fs, err := body.Source.AsStartPlaybackRequestSource1(); err == nil && fs.Sort != nil && !library.Sort(*fs.Sort).Valid() {
			return t, "", fieldErrors(errcode.ValidationFailed, "The sort is not default, name or newest.",
				FieldProblem{Field: "/source/sort", Problem: ProblemUnknownValue})
		}
		return t, kind, nil
	case "":
		return t, "", apiError{code: errcode.SourceUnsupported, msg: "The request names no playback source." + enabled}
	case appapi.SourceKindSpotify:
		return t, "", apiError{code: errcode.SourceUnsupported, msg: "Playback from Spotify is started in a Spotify app." + enabled}
	}
	return t, "", apiError{code: errcode.SourceUnsupported, msg: "The playback source is not supported." + enabled}
}

// admitted is a start that passed admission and is recorded at
// incarnation 1 with lifecycle starting.
type admitted struct {
	session pgtype.UUID
	origin  appapi.Target
	members []db.LockSessionCandidatesRow // admitted, online, in ID order
	skipped []pgtype.UUID                 // offline members, not admitted
	capture pgtype.UUID                   // Bluetooth capture node; invalid for none
	phones  *capturePhones                // the phones remembered on the capture node; nil for none
	file    *fileQueue                    // the queue snapshot of a file source
	// media are the media client IDs issued to the members, by speaker ID,
	// as stored in the session's transport. Never logged.
	media map[pgtype.UUID]string
	// first is the decoded first item of a file source, handed to the
	// engine at activation (openFirstItem); nil for other sources.
	first *firstItem
	// mediaAdded is set once activation registered the session with the
	// media pipeline, so compensation releases it.
	mediaAdded bool
}

// StartPlayback starts playback on a speaker, room or speaker group
// (startPlayback; FR-PLAY-001, FR-PLAY-004..006, FR-PLAY-009, IR-PLAY-001,
// IR-PLAY-003, NFR-PLAY-001, NFR-PLAY-002). See server/docs/internals.md,
// "Playback": admission in one transaction, prepare outside it, then
// compensation or activation.
func (s *appServer) StartPlayback(ctx context.Context, req appapi.StartPlaybackRequestObject) (appapi.StartPlaybackResponseObject, error) {
	c, ok := CallerFrom(ctx)
	if !ok || s.pool == nil {
		return errUnauthenticated, nil
	}
	target, source, answer := checkStartRequest(req.Body)
	if answer != nil {
		return answer, nil
	}
	// A file source is resolved to its queue snapshot first, outside any
	// transaction: probing may take the library check timeout. The media
	// pipeline must be ready (CON-AUDIO-001), and the decoder is the
	// decisive check of the first item, before any reservation (ADR 0073
	// point 3, FR-AUDIO-011). A Bluetooth session needs the media pipeline
	// too: its capture node's audio plays through it (ADR 0077 point 6).
	var fq *fileQueue
	first := &firstItem{}
	defer first.close() // unless activation handed it to the engine
	if answer = s.mediaReady(ctx, opStart); answer != nil {
		return answer, nil
	}
	if source == appapi.SourceKindFile {
		resolve := s.resolveFileStart
		if parseStartSource(req.Body.Source) == sourceMusic {
			resolve = s.resolveMusicStart
		}
		if fq, answer = resolve(ctx, c, target, req.Body.Source); answer != nil {
			return answer, nil
		}
		if first.s, answer = s.openFirstItem(ctx, fq); answer != nil {
			return answer, nil
		}
	}
	return s.runStart(ctx, c, target, source, fq, first), nil
}

// runStart is a start after its request was read: admission, prepare, then
// compensation or activation. startSpotifySession shares it. fq and first are
// those of a file source.
func (s *appServer) runStart(ctx context.Context, c Caller, target appapi.Target, source appapi.SourceKind, fq *fileQueue, first *firstItem) startAnswer {
	a, answer := s.admitStart(ctx, c, target, source)
	if answer != nil {
		return answer
	}
	a.file, a.first = fq, first
	s.sessions.SetSkipped(store.UUIDOf(a.session), store.UUIDs(a.skipped))

	ps := make([]playback.Participant, len(a.members))
	for i, m := range a.members {
		ps[i] = playback.Participant{
			Target: nodes.Target{SpeakerID: store.UUIDOf(m.ID), Address: m.Address, Port: int(m.NodeApiPort), Identity: m.NodeIdentity},
			Role:   nodeapi.Output, Volume: int(m.SavedVolume), MediaClientID: a.media[m.ID],
		}
		if m.OutputMethod != nil {
			ps[i].OutputID = *m.OutputMethod
		}
		if m.ID == a.capture {
			ps[i].Role = nodeapi.Capture
			ps[i].Capture = s.captureSettings(m.Name, a.phones)
		}
	}
	coord := s.coordinator()
	binding := common.SessionBinding{SessionId: store.UUIDOf(a.session), RuntimeId: store.UUIDOf(s.runtimeID), Incarnation: 1}
	results := coord.Prepare(ctx, binding, nodeapi.PrepareSessionRequestSourceKind(source), ps)
	if failed := failedResults(results); len(failed) > 0 {
		s.compensateStart(ctx, a, ps, results)
		return s.prepareFailure(ctx, failed)
	}
	answer, st := s.activateStart(ctx, &a, source)
	switch st {
	case activated:
		s.applyLateSaves(context.WithoutCancel(ctx), c, a)
	case activationFailed:
		// Every node prepared but the session could not be activated: undo
		// it as a failed prepare would (A5.5 review D-1).
		s.compensateStart(ctx, a, ps, results)
	case activationSuperseded:
		// A stop ended the session while it started. Its node calls may have
		// reached a node before that node's prepare did, so the prepared
		// nodes are stopped once more; the stop owns the session's rows.
		s.stopPrepared(ctx, a, ps)
	}
	return answer
}

// stopPrepared asks every admitted member to stop a session whose rows a
// concurrent end owns, best effort: outcomes other than confirmed are logged.
func (s *appServer) stopPrepared(ctx context.Context, a admitted, ps []playback.Participant) {
	targets := make([]nodes.Target, len(ps))
	for i, p := range ps {
		targets[i] = p.Target
	}
	for _, r := range s.coordinator().Stop(ctx, store.UUIDOf(a.session), targets) {
		if r.Outcome != playback.Done {
			s.log.LogAttrs(ctx, slog.LevelWarn, "stop after a superseded start not confirmed", slog.String("speaker_id", r.SpeakerID.String()),
				slog.String("session_id", store.UUIDOf(a.session).String()), slog.String("error", r.Err.Error()))
		}
	}
}

func failedResults(rs []playback.Result) []playback.Result {
	var out []playback.Result
	for _, r := range rs {
		if r.Outcome != playback.Done {
			out = append(out, r)
		}
	}
	return out
}

// admitStart runs the admission transaction and commits the new session,
// or returns the refusal. Lock order: the origin row, then the candidate
// speakers in ID order (queries/playback.sql).
func (s *appServer) admitStart(ctx context.Context, c Caller, target appapi.Target, source appapi.SourceKind) (admitted, startAnswer) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return admitted{}, s.storeFailure(ctx, opStart, err)
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	rt := RightsOn(q)
	originID := pgtype.UUID{Bytes: target.Id, Valid: true}

	// 1. The origin row, then Use on it (no row or no Use: 404, FR-PERM-004).
	var name string
	var ir ItemRights
	switch target.Kind {
	case appapi.TargetKindSpeaker:
		var r db.LockSessionOriginSpeakerRow
		if r, err = q.LockSessionOriginSpeaker(dctx, originID); err == nil {
			name = r.Name
			ir, err = rt.Speaker(dctx, c, originID)
		}
	case appapi.TargetKindRoom:
		var r db.LockSessionOriginRoomRow
		if r, err = q.LockSessionOriginRoom(dctx, originID); err == nil {
			name = r.Name
			ir, err = rt.Room(dctx, c, originID)
		}
	default:
		var r db.LockSessionOriginGroupRow
		if r, err = q.LockSessionOriginGroup(dctx, originID); err == nil {
			name = r.Name
			ir, err = rt.SpeakerGroup(dctx, c, originID)
		}
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return admitted{}, errNotFound
	case err != nil:
		return admitted{}, s.storeFailure(ctx, opStart, err)
	case !ir.Use:
		return admitted{}, errNotFound
	}

	// 2. A file source was resolved before this transaction
	// (resolveFileStart); activation re-checks its library under FOR SHARE.

	// 3. The members: the speaker itself, the room's speakers or the
	// group's members, locked in ID order.
	rows, err := lockPlaceSpeakers(dctx, q, target)
	if err != nil {
		return admitted{}, s.storeFailure(ctx, opStart, err)
	}
	if len(rows) == 0 {
		if target.Kind == appapi.TargetKindSpeakerGroup {
			return admitted{}, errGroupEmpty
		}
		return admitted{}, errNoOnlineMember
	}
	cands := candidateIDs(rows)

	// 4. Busy, also when offline (FR-PLAY-005).
	if answer := s.busyCheck(dctx, q, c, target, cands); answer != nil {
		return admitted{}, answer
	}

	// 5. Online members only (FR-PLAY-006).
	a := admitted{origin: target}
	for _, r := range rows {
		if s.liveness.Online(store.UUIDOf(r.ID)) {
			a.members = append(a.members, r)
		} else {
			a.skipped = append(a.skipped, r.ID)
		}
	}
	switch {
	case target.Kind == appapi.TargetKindSpeaker && len(a.members) == 0:
		return admitted{}, speakersError{code: errcode.SpeakerOffline, msg: "The speaker is offline.", speakers: []pgtype.UUID{originID}}
	case len(a.members) == 0:
		return admitted{}, errNoOnlineMember
	}

	// 6. Bluetooth needs a capture node among the admitted members
	// (FR-PLAY-004), which also coordinates the source: the one that
	// remembers the starter's last used phone, else the first by ID.
	coordinator := "server"
	if source == appapi.SourceKindBluetooth {
		if a.capture, err = captureNode(dctx, q, c.UserID, candidateIDs(a.members)); err == nil {
			a.phones, err = readCapturePhones(dctx, q, c.UserID, a.capture)
		}
		if err != nil {
			return admitted{}, s.storeFailure(ctx, opStart, err)
		}
		coordinator = store.UUIDOf(a.capture).String()
	}

	// 7. Record the session, the media client IDs issued to its members
	// (IR-AUDIO-002) and the members.
	if a.session, err = store.NewID(); err != nil {
		return admitted{}, s.storeFailure(ctx, opStart, err)
	}
	var transport []byte
	if a.media, transport, err = issueMediaClientIDs(a.members); err != nil {
		return admitted{}, s.storeFailure(ctx, opStart, err)
	}
	p := db.InsertPlaybackSessionParams{
		ID: a.session, RuntimeID: s.runtimeID, Source: string(source), DisplayName: name,
		Lifecycle: string(appapi.PlaybackSessionLifecycleStarting), SourceStatus: string(appapi.PlaybackSessionSourceStatusWaiting),
		Coordinator: coordinator, CaptureSpeakerID: a.capture, Transport: transport, StartedBy: c.UserID, StartedAt: s.now(),
	}
	switch target.Kind {
	case appapi.TargetKindSpeaker:
		p.OriginSpeakerID = originID
	case appapi.TargetKindRoom:
		p.OriginRoomID = originID
	default:
		p.OriginGroupID = originID
	}
	if target.Kind != appapi.TargetKindSpeaker {
		full := int16(100)
		p.MasterVolume = &full
	}
	err = q.InsertPlaybackSession(dctx, p)
	if err == nil {
		_, err = q.InsertSessionMembers(dctx, db.InsertSessionMembersParams{
			SessionID: a.session, MemberStatus: string(appapi.SessionMemberStatusStarting), SpeakerIds: candidateIDs(a.members),
			JoinedKind: string(target.Kind), JoinedID: originID, JoinedAt: p.StartedAt,
		})
	}
	if err == nil {
		err = tx.Commit(dctx)
	}
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == store.UniqueViolation:
		// The unique indexes (member, origin) are the last guard against a
		// racing start: name what collides now, read outside the failed
		// transaction.
		store.RollbackLive(tx, dctx)
		if answer := s.busyCheck(dctx, s.queries, c, target, cands); answer != nil {
			return admitted{}, answer
		}
		return admitted{}, speakersError{code: errcode.SpeakerBusy, msg: "A playback session already plays on this target."}
	case err != nil:
		return admitted{}, s.storeFailure(ctx, opStart, err)
	}
	return a, nil
}

// The answers for a place without members, or without an online one
// (FR-PLAY-006), of a start and of an addition.
var (
	errGroupEmpty     = apiError{code: errcode.GroupEmpty, msg: "The speaker group has no members."}
	errNoOnlineMember = apiError{code: errcode.NoOnlineMember, msg: "The target has no online speaker."}
)

// usableSession reads a session and whether the caller has Use on its origin.
func usableSession(ctx context.Context, q *db.Queries, c Caller, id pgtype.UUID) (db.PlaybackSession, bool, error) {
	r, err := q.GetPlaybackSession(ctx, id)
	if err != nil {
		return db.PlaybackSession{}, false, err
	}
	p := r.PlaybackSession
	use, err := canUseOrigin(ctx, q, c, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
	return p, use, err
}

// busyCheck answers 409 speaker_busy when a candidate takes part in a live
// session or a live session already has the room or group origin (its
// members may all have left the target, so speakerIds names only the
// candidates that collide and may be empty; A5.5 review D-2), with that
// session's ID when it is one session and the caller has Use on its origin
// (FR-PLAY-005); nil when nothing collides.
func (s *appServer) busyCheck(ctx context.Context, q *db.Queries, c Caller, origin appapi.Target, cands []pgtype.UUID) startAnswer {
	busy, err := q.BusySessionSpeakers(ctx, cands)
	if err != nil {
		return s.storeFailure(ctx, opStart, err)
	}
	var sessions []pgtype.UUID
	if origin.Kind != appapi.TargetKindSpeaker {
		p := db.SessionsOfOriginParams{}
		if origin.Kind == appapi.TargetKindRoom {
			p.RoomID = pgtype.UUID{Bytes: origin.Id, Valid: true}
		} else {
			p.GroupID = pgtype.UUID{Bytes: origin.Id, Valid: true}
		}
		if sessions, err = q.SessionsOfOrigin(ctx, p); err != nil {
			return s.storeFailure(ctx, opStart, err)
		}
	}
	if len(busy) == 0 && len(sessions) == 0 {
		return nil
	}
	e := speakersError{code: errcode.SpeakerBusy, msg: "A requested speaker is already in a playback session."}
	if len(busy) == 0 {
		e.msg = "A playback session already plays on this target."
	}
	for _, b := range busy {
		if !slices.Contains(e.speakers, b.SpeakerID) {
			e.speakers = append(e.speakers, b.SpeakerID)
		}
		if !slices.Contains(sessions, b.SessionID) {
			sessions = append(sessions, b.SessionID)
		}
	}
	if len(sessions) == 1 {
		p, use, err := usableSession(ctx, q, c, sessions[0])
		if err != nil {
			return s.storeFailure(ctx, opStart, err)
		}
		if use {
			id := store.UUIDOf(p.ID)
			e.session = &id
		}
	}
	return e
}

// compensateStart undoes a start whose prepare failed (NFR-PLAY-001,
// FR-PLAY-002): every member that prepared, and every one whose outcome is
// unknown, is stopped. When every stop is confirmed or unreachable the
// session is deleted and forgotten. A member that explicitly refuses the
// cleanup keeps its reservation: the session stays in the terminal
// lifecycle stopping, with end reason source_error (no member started the
// source, D-207), with that member stop_unconfirmed, the others are
// released, and the audience of the session and of each kept speaker learns
// of it. Failures are logged; the start
// answers its prepare failure either way.
func (s *appServer) compensateStart(ctx context.Context, a admitted, ps []playback.Participant, results []playback.Result) {
	if a.mediaAdded {
		s.releaseMedia(ctx, a.session) // before the nodes stop, as every end does
	}
	var targets []nodes.Target
	for i, r := range results {
		if r.Outcome != playback.Refused {
			targets = append(targets, ps[i].Target)
		}
	}
	coord := s.coordinator()
	stops := coord.Stop(ctx, store.UUIDOf(a.session), targets)
	var kept []pgtype.UUID
	for _, r := range stops {
		if memberStopResult(r) == appapi.Refused { // only the node's documented 500, as in endSession
			kept = append(kept, pgtype.UUID{Bytes: r.SpeakerID, Valid: true})
			s.log.LogAttrs(ctx, slog.LevelWarn, "compensating stop refused", slog.String("speaker_id", r.SpeakerID.String()),
				slog.String("session_id", store.UUIDOf(a.session).String()), slog.String("error", r.Err.Error()))
		}
	}

	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	fail := func(err error) { s.storeFailure(ctx, opStart+" compensation", err) }
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		fail(err)
		return
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	switch _, err := q.LockPlaybackSession(dctx, a.session); {
	case errors.Is(err, pgx.ErrNoRows):
		s.sessions.Forget(store.UUIDOf(a.session)) // a concurrent end deleted it
		return
	case err != nil:
		fail(err)
		return
	}
	if len(kept) == 0 {
		if _, err := q.DeletePlaybackSession(dctx, a.session); err != nil {
			fail(err)
			return
		}
		if err := tx.Commit(dctx); err != nil {
			fail(err)
			return
		}
		s.sessions.Forget(store.UUIDOf(a.session))
		return
	}
	var released []pgtype.UUID
	for _, m := range a.members {
		if !slices.Contains(kept, m.ID) {
			released = append(released, m.ID)
		}
	}
	if _, err := q.DeleteSessionMembers(dctx, db.DeleteSessionMembersParams{SessionID: a.session, SpeakerIds: released}); err != nil {
		fail(err)
		return
	}
	// A released capture node no longer counts as taking part (BUG-097).
	if err := q.ClearReleasedCapture(dctx, db.ClearReleasedCaptureParams{ID: a.session, SpeakerIds: released}); err != nil {
		fail(err)
		return
	}
	reason := string(appapi.PlaybackSessionEndReasonSourceError)
	if _, err := q.SetSessionLifecycle(dctx, db.SetSessionLifecycleParams{
		ID: a.session, Lifecycle: string(appapi.PlaybackSessionLifecycleStopping), EndReason: &reason,
	}); err != nil {
		fail(err)
		return
	}
	if _, err := q.SetAllSessionMembersStatus(dctx, db.SetAllSessionMembersStatusParams{ID: a.session, MemberStatus: string(appapi.SessionMemberStatusStopUnconfirmed)}); err != nil {
		fail(err)
		return
	}
	aud, err := audience.Origin(dctx, q, a.origin)
	if err != nil {
		fail(err)
		return
	}
	busy, err := speakerAudiences(dctx, q, kept)
	if err != nil {
		fail(err)
		return
	}
	if err := tx.Commit(dctx); err != nil {
		fail(err)
		return
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(a.session)), aud)
	s.publishSpeakers(ctx, kept, busy)
}

// prepareFailure is the answer of a failed prepare (IR-PLAY-001,
// NFR-PLAY-002): 504 node_timeout when every failure was a timeout, else
// 502 node_refused, naming the failed members. Each cause is logged.
func (s *appServer) prepareFailure(ctx context.Context, failed []playback.Result) startAnswer {
	e := speakersError{}
	allTimeouts, code := s.nodeFailures(ctx, opStart, failed, &e.speakers)
	if allTimeouts {
		e.code, e.msg = errcode.NodeTimeout, "A speaker did not answer in time; the start was undone."
		return e
	}
	e.code, e.msg = errcode.NodeRefused, "A speaker refused to prepare the session"+nodeCode(code)+"; the start was undone."
	return e
}

// awaitPhone starts the source wait of a Bluetooth session that still waits
// for its phone. The capture node's source events count while the session
// starts, so a source they already moved keeps its status and deadline.
func (s *appServer) awaitPhone(ctx context.Context, q *db.Queries, id pgtype.UUID) error {
	row, err := q.GetPlaybackSession(ctx, id)
	if err != nil || row.PlaybackSession.SourceStatus != string(appapi.PlaybackSessionSourceStatusWaiting) {
		return err
	}
	deadline := s.now().Add(s.playbackCfg.SourceWait.Std())
	_, err = q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{
		ID: id, SourceStatus: string(appapi.PlaybackSessionSourceStatusWaiting), SourceDeadlineAt: &deadline,
	})
	return err
}

// activation is how activateStart ended.
type activation int

const (
	activated            activation = iota // the session is active
	activationSuperseded                   // a stop got there first
	activationFailed                       // the store failed
)

// activateStart makes a prepared session active (lifecycle active; a
// Bluetooth source waits for the phone until now + playback.source_wait,
// D-044, IR-PLAY-003; a file source writes its queue and is connected,
// activateFileQueue, whose refusal ends the start like a failed
// activation; both register their media before the commit, and a file
// plays its first item, startMedia, whose failure ends the start the same
// way), answers
// it and publishes playbackSession changed to
// the origin's audience and speaker changed for each member to that
// speaker's (BUG-124). Members stay starting until their authority
// (A5.9). Under the session lock it checks that the session is still
// starting: an end that got there first (stopPlayback, a removal) leaves it
// stopping or deletes it, and then the start answers 409 session_not_active
// and leaves the session to that end (FR-PLAY-002: nothing resumes a
// stopping session).
func (s *appServer) activateStart(ctx context.Context, a *admitted, source appapi.SourceKind) (startAnswer, activation) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	tx, err := s.pool.Begin(dctx)
	if err != nil {
		return s.storeFailure(ctx, opStart, err), activationFailed
	}
	defer store.RollbackLive(tx, dctx)
	q := s.queries.WithTx(tx)
	l, err := q.LockPlaybackSession(dctx, a.session)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return apiError{code: errcode.SessionNotActive, msg: "The session was stopped while it started."}, activationSuperseded
	case err != nil:
		return s.storeFailure(ctx, opStart, err), activationFailed
	case l.Lifecycle != string(appapi.PlaybackSessionLifecycleStarting):
		return apiError{code: errcode.SessionNotActive, msg: "The session was stopped while it started."}, activationSuperseded
	}
	if _, err := q.SetSessionLifecycle(dctx, db.SetSessionLifecycleParams{ID: a.session, Lifecycle: string(appapi.PlaybackSessionLifecycleActive)}); err != nil {
		return s.storeFailure(ctx, opStart, err), activationFailed
	}
	if a.file != nil {
		// A file has no source wait: connected at the first item (ADR 0054).
		answer, err := s.activateFileQueue(dctx, q, a.session, a.file)
		switch {
		case err != nil:
			return s.storeFailure(ctx, opStart, err), activationFailed
		case answer != nil:
			return answer, activationFailed
		}
	}
	if source == appapi.SourceKindBluetooth {
		if err := s.awaitPhone(dctx, q, a.session); err != nil {
			return s.storeFailure(ctx, opStart, err), activationFailed
		}
	}
	if source == appapi.SourceKindSpotify {
		// Spotify opened the session, so its source is there already.
		if _, err := q.SetSessionSourceStatus(dctx, db.SetSessionSourceStatusParams{ID: a.session, SourceStatus: string(appapi.PlaybackSessionSourceStatusConnected)}); err != nil {
			return s.storeFailure(ctx, opStart, err), activationFailed
		}
	}
	body, err := s.buildSession(dctx, q, a.session)
	if err != nil {
		return s.storeFailure(ctx, opStart, err), activationFailed
	}
	if a.file != nil && a.file.limited && body.File != nil {
		body.File.Limited = &a.file.limited // this answer only (D-251)
	}
	// Under the session lock, before the commit: a failure activates
	// nothing, and compensation releases what was registered. Both sources
	// register their stream and media clients (ADR 0077 point 6).
	if err := s.startMedia(dctx, a, int64(body.Incarnation)); err != nil {
		if errors.Is(err, audio.ErrNotReady) {
			// The engine became not ready after the check before admission
			// (a reconcile found another snapserver version): 503, as there.
			s.log.LogAttrs(ctx, slog.LevelError, "session media not started: audio engine not ready", slog.String("operation", opStart),
				slog.String("session_id", store.UUIDOf(a.session).String()), slog.String("reason", err.Error()))
			return errMediaNotReady, activationFailed
		}
		s.log.LogAttrs(ctx, slog.LevelError, "session media not started", slog.String("operation", opStart),
			slog.String("session_id", store.UUIDOf(a.session).String()), slog.String("error", err.Error()))
		return errMediaNotStarted, activationFailed
	}
	aud, err := audience.Origin(dctx, q, a.origin)
	if err != nil {
		return s.storeFailure(ctx, opStart, err), activationFailed
	}
	// Busy now for everyone with Use on a place that holds the speaker, the
	// users of the origin or not, as finishEnd tells them that it is free.
	members := candidateIDs(a.members)
	busy, err := speakerAudiences(dctx, q, members)
	if err != nil {
		return s.storeFailure(ctx, opStart, err), activationFailed
	}
	if err := tx.Commit(dctx); err != nil {
		// A Commit error can be ambiguous: the COMMIT may have landed (for
		// example the connection broke after the server applied it), so the
		// session may now be active. Compensating is still consistent: it
		// stops every member and deletes the session under its lock whatever
		// the lifecycle, and the client was answered no session.
		return s.storeFailure(ctx, opStart, err), activationFailed
	}
	if a.file != nil {
		s.details.add(a.session, a.file.library, a.file.items)
		s.prepareAgain(store.UUIDOf(a.session))
	}
	s.publish(ctx, events.Changed(events.ResourcePlaybackSession, store.UUIDOf(a.session)), aud)
	s.publishSpeakers(ctx, members, busy)
	return startedSession{body: body}, activated
}
