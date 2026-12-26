package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// DefaultRejoinMaxBackoff caps the delay between the retries of a member
// whose node refused its rejoin (ADR 0078 point 6).
const DefaultRejoinMaxBackoff = 60 * time.Second

// RejoinCaller is the part of nodes.Caller the Rejoiner uses; tests pass a
// fake.
type RejoinCaller interface {
	playback.NodeCaller
	SetVolume(ctx context.Context, t nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error)
}

// RejoinMedia is the part of SessionMedia the Rejoiner uses: the media
// client volume of a file session's member (D-184).
type RejoinMedia interface {
	SetVolume(ctx context.Context, sessionID, speakerID uuid.UUID, percent int, muted bool) error
}

// RejoinOptions configures a Rejoiner.
type RejoinOptions struct {
	Pool *pgxpool.Pool
	// RuntimeID marks this process's sessions; only they are rejoined.
	RuntimeID pgtype.UUID
	// Caller calls the node's Node API; every call is bounded by its
	// node-call limit.
	Caller RejoinCaller
	// Audio gives the media endpoint sent in prepareNodeSession.
	Audio config.Audio
	// Media sets the media client volume of a file session's member; nil
	// means none.
	Media RejoinMedia
	// PlaybackSessions is the registry the renewals record their grants in;
	// the rejoin records its prepares there for the local_session_cleared
	// fence (ADR 0078 point 4).
	PlaybackSessions *playback.Registry
	// Liveness tells whether the member's node is online.
	Liveness *nodes.Liveness
	// Events is the live-update hub; playbackSession changes go to it.
	Events *events.Hub
	// Interval is the retry interval, the heartbeat interval; zero or less
	// means config.DefaultHeartbeatInterval.
	Interval time.Duration
	// MaxBackoff caps the retry delay after a refusal; zero or less means
	// DefaultRejoinMaxBackoff.
	MaxBackoff time.Duration
	// Now is the clock of the retry backoff; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// Rejoiner brings a lost member of a live session back into it (ADR 0078
// points 2 to 7; FR-PLAY-012, FR-PLAY-011, NFR-PLAY-001, FR-AUDIO-010) and a
// speaker just added to a playing session into it (ADR 0126 point 1,
// FR-PLAY-013). Its triggers are the adding of a speaker
// (BrowserOptions.Rejoin), the speaker coming back online (NodeReconciler
// hands over), a lapse (LapseOptions.OnLapse) and its own sweep every
// Interval, which retries every recovering member whose node is online (a
// receiver's local_session_cleared makes it recovering), every member that
// stays starting (see starting) and, with backoff, the members a refusal
// made output_fault. Trigger only starts a background attempt; at
// most one runs per speaker, and a trigger during it is coalesced into one
// more attempt afterwards.
//
// An attempt checks under the session lock that the session is active and
// of this runtime and that the speaker is a member (skipped speakers are
// none) in starting, playing, recovering or output_fault that is not the
// session's capture node, adopted and online. It then reads getNodeStatus
// with no lock held:
//
//   - no local session: prepareNodeSession with the session's binding at its
//     current incarnation, the stored output, the level individual × master
//     (playback.OutputVolume) and the member's media client ID from the
//     session's transport;
//   - the same session: setNodeVolume with the binding only when the node's
//     level differs; no prepare. When the speaker was taken out of this
//     session and added again before its node cleared it
//     (Registry.SetUncleared), or an overtaken attempt could not undo its
//     prepare (unstopped), it is stopped and prepared like another one;
//   - another session: stopNodeSession for it first, then the prepare; not
//     when the speaker left the planned session meanwhile, since the node may
//     then hold its new one.
//
// After a prepare the session is checked again under its lock: when it is
// no longer live (or the speaker no member, or a member again with another
// media client ID), the node is stopped again (NFR-PLAY-001) and one more
// attempt serves the session the speaker is in now, if any; an output_fault
// or playing member becomes recovering, and a level changed since the plan
// starts one more attempt. The member stays silent until its node's next
// grant makes it playing through RenewPlaybackAuthority. A documented
// refusal (see refusal) of the prepare, the stop or the setNodeVolume makes
// the member output_fault (published) and is retried with backoff, doubling
// from Interval up to MaxBackoff; stale_incarnation is retried at once when
// the incarnation moved; an unreachable node or another error leaves the
// member as it is, retried by the sweep. Retries never end while the
// session lives.
type Rejoiner struct {
	pool       *pgxpool.Pool
	queries    *db.Queries
	runtimeID  pgtype.UUID
	caller     RejoinCaller
	coord      *playback.Coordinator
	media      RejoinMedia
	sessions   *playback.Registry
	liveness   *nodes.Liveness
	events     *events.Hub
	interval   time.Duration
	maxBackoff time.Duration
	now        func() time.Time
	log        *slog.Logger

	mu      sync.Mutex
	ctx     context.Context // the job context; nil until Start
	closed  bool            // Wait was called: no attempt starts
	running map[uuid.UUID]bool
	again   map[uuid.UUID]bool
	faults  map[uuid.UUID]rejoinFault
	// starting is the active session in which a sweep or an attempt saw each
	// speaker starting. A normal start leaves its members starting in an
	// active session until their first grant, on nodes it has just prepared;
	// so the sweep retries a starting member only from its second sighting,
	// and calls no node after a start whose members play by then.
	starting map[uuid.UUID]uuid.UUID
	// unstopped is, per speaker, the last prepare that may have to be undone
	// and was not confirmed to be (notUndone). It lives here and not in the
	// registry, which must get no state of an ended session.
	unstopped map[uuid.UUID]unstoppedPrepare
	wg        sync.WaitGroup
}

// rejoinFault is the retry backoff of a member a refusal made output_fault,
// in the session that refused: it says nothing about the speaker's
// membership of another one.
type rejoinFault struct {
	session uuid.UUID
	delay   time.Duration
	next    time.Time
}

// unstoppedPrepare is a prepare whose node may still hold the session with
// the media client ID of a membership that is over. A node reports only the
// session ID, so nothing else tells it from the present membership's.
type unstoppedPrepare struct {
	session uuid.UUID
	client  string
}

// NewRejoiner returns a rejoiner; nothing runs before Start.
func NewRejoiner(o RejoinOptions) *Rejoiner {
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Logger = logging.OrDiscard(o.Logger)
	if o.Interval <= 0 {
		o.Interval = config.DefaultHeartbeatInterval
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = DefaultRejoinMaxBackoff
	}
	r := &Rejoiner{
		pool: o.Pool, runtimeID: o.RuntimeID, caller: o.Caller, media: o.Media, sessions: o.PlaybackSessions, liveness: o.Liveness, events: o.Events,
		interval: o.Interval, maxBackoff: o.MaxBackoff, now: o.Now, log: o.Logger,
		running: map[uuid.UUID]bool{}, again: map[uuid.UUID]bool{}, faults: map[uuid.UUID]rejoinFault{},
		starting: map[uuid.UUID]uuid.UUID{}, unstopped: map[uuid.UUID]unstoppedPrepare{},
	}
	if o.Pool != nil {
		r.queries = db.New(o.Pool)
	}
	if o.Caller != nil {
		r.coord = playback.NewCoordinator(o.Caller, playback.WithMedia(o.Audio.MediaHost, o.Audio.MediaPort))
	}
	return r
}

// Start lets triggers begin attempts and runs the retry sweep every
// Interval until ctx (the server's job context) ends.
func (r *Rejoiner) Start(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ctx = ctx
	r.wg.Go(func() { supervise.Loop(ctx, r.log, "rejoin sweep", r.sweepLoop) })
}

// sweepLoop runs the retry sweep every Interval until ctx ends.
func (r *Rejoiner) sweepLoop(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := r.sweep(ctx); err != nil && ctx.Err() == nil {
				r.log.LogAttrs(ctx, slog.LevelWarn, "rejoin sweep failed", slog.String("error", err.Error()))
			}
		}
	}
}

// Wait stops new attempts and waits for the running ones and the sweep;
// cancel the context given to Start first.
func (r *Rejoiner) Wait() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wg.Wait()
}

// OnLapse is the lapse job's hook (LapseOptions.OnLapse).
func (r *Rejoiner) OnLapse(_, speakerID uuid.UUID) { r.Trigger(speakerID) }

// Trigger starts a rejoin attempt for the speaker in the background, or
// coalesces it into one more attempt after the running one.
func (r *Rejoiner) Trigger(speakerID uuid.UUID) {
	if r == nil || r.pool == nil || r.caller == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx == nil || r.closed || r.ctx.Err() != nil {
		return
	}
	if r.running[speakerID] {
		r.again[speakerID] = true
		return
	}
	r.running[speakerID] = true
	ctx := r.ctx
	r.wg.Go(func() { r.loop(ctx, speakerID) })
}

func (r *Rejoiner) loop(ctx context.Context, speakerID uuid.UUID) {
	for {
		// A panic ends this attempt only; it is logged (supervise.Recover),
		// and the sweep tries the member again.
		_ = supervise.Recover(r.log, "rejoin attempt", func() error { r.attempt(ctx, speakerID); return nil })
		r.mu.Lock()
		if !r.again[speakerID] || ctx.Err() != nil || r.closed {
			delete(r.running, speakerID)
			delete(r.again, speakerID)
			r.mu.Unlock()
			return
		}
		delete(r.again, speakerID)
		r.mu.Unlock()
	}
}

// sweep triggers the retries: every recovering member of this runtime's
// active sessions whose node is online, every starting one seen before,
// every output_fault member a refusal left whose backoff is over, and every
// member whose node may hold an undone prepare (unstopped).
func (r *Rejoiner) sweep(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	rows, err := r.queries.ListPlaybackSessions(dctx)
	if err != nil {
		return err
	}
	capture := map[pgtype.UUID]pgtype.UUID{}
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, s := range rows {
		p := s.PlaybackSession
		if p.RuntimeID == r.runtimeID && p.Lifecycle == string(appapi.PlaybackSessionLifecycleActive) {
			capture[p.ID] = p.CaptureSpeakerID
			ids = append(ids, p.ID)
		}
	}
	var members []db.ListSessionMembersRow
	if len(ids) > 0 {
		if members, err = r.queries.ListSessionMembers(dctx, ids); err != nil {
			return err
		}
	}
	for _, id := range r.due(members, capture, r.now()) {
		r.Trigger(id)
	}
	return nil
}

// due picks the speakers the sweep triggers among the members of the active
// sessions, whose capture nodes capture names. It drops the fault records of
// speakers that are no such member of the refusing session any more and the
// unstopped prepares of sessions that are over (a speaker that only left the
// session may come back to it), and remembers the starting members for the
// next sweep. The lock is released by defer, so a panic here (the sweep runs under supervise.Loop) leaves it free
// for the restarted sweep.
func (r *Rejoiner) due(members []db.ListSessionMembersRow, capture map[pgtype.UUID]pgtype.UUID, now time.Time) []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	var due []uuid.UUID
	kept, starting := map[uuid.UUID]bool{}, map[uuid.UUID]uuid.UUID{}
	for _, m := range members {
		speaker, session := store.UUIDOf(m.SpeakerID), store.UUIDOf(m.SessionID)
		if c := capture[m.SessionID]; c.Valid && c == m.SpeakerID {
			continue // a lost capture node ends its session
		}
		f, faulted := r.faults[speaker]
		faulted = faulted && f.session == session
		u, unstopped := r.unstopped[speaker]
		unstopped = unstopped && u.session == session
		switch m.MemberStatus {
		case string(appapi.SessionMemberStatusStarting):
			starting[speaker] = session
			if r.starting[speaker] != session && !unstopped {
				continue // first sighting: likely a start waiting for its first grant
			}
		case string(appapi.SessionMemberStatusRecovering):
		case string(appapi.SessionMemberStatusOutputFault):
			if !faulted && !unstopped {
				continue // the node's own output_fault; its output_recovered ends it
			}
		case string(appapi.SessionMemberStatusPlaying):
			if !unstopped {
				continue
			}
		default:
			continue
		}
		if faulted {
			kept[speaker] = true
		}
		if (!faulted || !now.Before(f.next)) && r.liveness.Online(speaker) {
			due = append(due, speaker)
		}
	}
	for id := range r.faults {
		if !kept[id] {
			delete(r.faults, id)
		}
	}
	for id, u := range r.unstopped {
		if _, active := capture[pgtype.UUID{Bytes: u.session, Valid: true}]; !active {
			delete(r.unstopped, id)
		}
	}
	r.starting = starting
	return due
}

// rejoinPlan is what an eligible attempt sends the node.
type rejoinPlan struct {
	session     uuid.UUID
	binding     common.SessionBinding
	source      nodeapi.PrepareSessionRequestSourceKind
	file        bool // server-side media (playback.HasServerMedia): set the media client volume
	participant playback.Participant
	starting    bool // the member's status is starting
	// uncleared is set when the node may hold the session of an earlier
	// membership of the speaker (Registry.SetUncleared); 0: it does not.
	uncleared uint64
	// sentAt is when the prepare was sent; zero before.
	sentAt time.Time
}

// attempt is one rejoin attempt for the speaker.
func (r *Rejoiner) attempt(ctx context.Context, speakerID uuid.UUID) {
	sp := slog.String("speaker_id", speakerID.String())
	plan, ok, err := r.plan(ctx, speakerID)
	switch {
	case err != nil:
		r.failed(ctx, slog.LevelWarn, "rejoin not attempted", sp, slog.String("error", err.Error()))
		return
	case !ok:
		r.clearFault(speakerID)
		return
	}
	if plan.starting {
		// Whatever comes of this attempt, the next sweep retries the member.
		r.mu.Lock()
		r.starting[speakerID] = plan.session
		r.mu.Unlock()
	}
	ss := slog.String("session_id", plan.session.String())
	t := plan.participant.Target
	level := plan.participant.Volume
	if plan.file && r.media != nil {
		// The media client takes the session level before it is moved back
		// onto the stream (ADR 0073 point 7; the level may have changed while
		// the member was away, FR-AUDIO-010).
		if err := r.media.SetVolume(ctx, plan.session, speakerID, level, false); err != nil {
			r.failed(ctx, slog.LevelWarn, "media client volume not set for the rejoin", sp, ss, slog.String("error", err.Error()))
		}
	}
	st, err := r.caller.GetStatus(ctx, t)
	if err != nil {
		r.callFailed(ctx, sp, ss, "getNodeStatus", err)
		return
	}
	if st.SpeakerId == nil || *st.SpeakerId != speakerID {
		r.failed(ctx, slog.LevelWarn, "node status names another speaker; no rejoin", sp, ss,
			slog.String("kind", nodes.FailContractViolation.String()))
		return
	}
	holdsOld := r.holdsUnstopped(plan, speakerID, st.LocalSession)
	if ls := st.LocalSession; ls != nil {
		if ls.Session.SessionId == plan.session && plan.uncleared == 0 && !holdsOld {
			// The node still holds the session: only the level (FR-AUDIO-010).
			if st.Volume != level {
				b := plan.binding
				if _, err := r.caller.SetVolume(ctx, t, nodeapi.VolumeRequest{Session: &b, Volume: level}); err != nil {
					// The level not applied is a visible fault (FR-PLAY-012).
					switch refusal("setNodeVolume", err) {
					case refusalFault:
						r.fault(ctx, plan, speakerID, "setNodeVolume", err)
					case refusalStale:
						r.stale(ctx, plan, speakerID, "setNodeVolume", err)
					default:
						r.callFailed(ctx, sp, ss, "setNodeVolume", err)
					}
					return
				}
			}
			r.mu.Lock()
			f, faulted := r.faults[speakerID]
			r.mu.Unlock()
			if faulted && f.session == plan.session {
				r.settle(ctx, plan, speakerID, true) // the refusal is over
			}
			return
		}
		// Another session (ended, of an earlier runtime, the one the speaker
		// was taken out of), or this one from before the speaker was taken out
		// of it and added again, with a media client ID that is no longer
		// known: stopped first. When the speaker left the planned
		// session since the plan, the node may hold its new one, which is not
		// this attempt's to stop.
		planned, err := r.stillPlanned(ctx, plan, speakerID)
		switch {
		case err != nil:
			r.failed(ctx, slog.LevelWarn, "rejoin not attempted", sp, ss, slog.String("error", err.Error()))
			return
		case !planned:
			r.clearFault(speakerID)
			r.retryNow(speakerID)
			return
		}
		if _, err := r.caller.StopSession(ctx, t, ls.Session.SessionId, nil); err != nil {
			if refusal("stopNodeSession", err) == refusalFault {
				r.fault(ctx, plan, speakerID, "stopNodeSession", err)
				return
			}
			r.callFailed(ctx, sp, ss, "stopNodeSession", err)
			return
		}
		r.undone(speakerID)
		st.LocalSession = nil
	}
	if plan.uncleared != 0 {
		// Before the prepare: the node renews as soon as it is prepared.
		r.sessions.ConfirmCleared(plan.session, speakerID, plan.uncleared)
	}
	plan.sentAt = r.now()
	err = r.coord.PrepareFrom(ctx, plan.binding, plan.source, plan.participant, st)
	if err == nil {
		r.settle(ctx, plan, speakerID, true)
		return
	}
	switch refusal("prepareNodeSession", err) {
	case refusalFault:
		r.fault(ctx, plan, speakerID, "prepareNodeSession", err)
	case refusalStale:
		r.stale(ctx, plan, speakerID, "prepareNodeSession", err)
	default:
		// The node may have prepared: undo it when the session ended
		// meanwhile; the sweep retries otherwise.
		r.callFailed(ctx, sp, ss, "prepareNodeSession", err)
		r.settle(ctx, plan, speakerID, false)
	}
}

// AttemptNow runs one rejoin attempt for the speaker on the calling
// goroutine, outside Trigger's coalescing. It is the entry point of the
// integration tests in internal/httpapi; the server never calls it.
func (r *Rejoiner) AttemptNow(ctx context.Context, speakerID uuid.UUID) {
	r.attempt(ctx, speakerID)
}

// nodeRefusal is how the rejoin treats a failed node call (ADR 0078 point 6).
type nodeRefusal int

const (
	// refusalNone: unreachable, a timeout, a contract violation or an answer
	// that is no documented refusal. The member stays as it is, logged, and
	// the sweep retries a recovering one.
	refusalNone nodeRefusal = iota
	// refusalFault: a documented refusal; the member becomes output_fault and
	// is retried with backoff.
	refusalFault
	// refusalStale: stale_incarnation; retried at once when the session's
	// incarnation moved since the plan.
	refusalStale
)

// refusal classifies a failed node call of the rejoin by its operation and
// the node's error code. A refused prepare is output_unavailable,
// output_unknown, media_client_version_mismatch or speaker_busy; a refused
// stop of another session cleanup_failed or internal_error (its documented
// 500s). A refused setNodeVolume is any node error except
// stale_incarnation and session_not_active (the node lost the session
// meanwhile: the sweep prepares it again): the level is not applied
// (FR-PLAY-012 "Failed recovery stays silent").
func refusal(op string, err error) nodeRefusal {
	var ce *nodes.CallError
	if !errors.As(err, &ce) || ce.Kind != nodes.FailNodeError {
		return refusalNone
	}
	code := errcode.Code(ce.Code)
	if code == errcode.StaleIncarnation && op != "stopNodeSession" {
		return refusalStale
	}
	var fault bool
	switch op {
	case "prepareNodeSession":
		fault = slices.Contains([]errcode.Code{errcode.OutputUnavailable, errcode.OutputUnknown, errcode.MediaClientVersionMismatch, errcode.SpeakerBusy}, code)
	case "stopNodeSession":
		fault = code == errcode.CleanupFailed || code == errcode.InternalError
	case "setNodeVolume":
		fault = code != errcode.SessionNotActive
	}
	if fault {
		return refusalFault
	}
	return refusalNone
}

// rejoinable reports whether a member of an active session in status is one
// the rejoin brings in (ADR 0078 point 3, ADR 0126 point 1); NodeReconciler
// hands over only these.
func rejoinable(status string) bool {
	switch status {
	case string(appapi.SessionMemberStatusStarting), string(appapi.SessionMemberStatusPlaying),
		string(appapi.SessionMemberStatusRecovering), string(appapi.SessionMemberStatusOutputFault):
		return true
	}
	return false
}

// plan checks eligibility under the session lock and reads what the
// prepare needs. ok is false when the speaker is not to be rejoined.
func (r *Rejoiner) plan(ctx context.Context, speakerID uuid.UUID) (rejoinPlan, bool, error) {
	if !r.liveness.Online(speakerID) {
		return rejoinPlan{}, false, nil
	}
	id := pgtype.UUID{Bytes: speakerID, Valid: true}
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	sid, err := r.queries.SessionOfMember(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return rejoinPlan{}, false, nil // no member: skipped, removed or idle
	} else if err != nil {
		return rejoinPlan{}, false, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return rejoinPlan{}, false, err
	}
	defer store.RollbackLive(tx, ctx)
	q := r.queries.WithTx(tx)
	l, err := q.LockPlaybackSession(ctx, sid)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return rejoinPlan{}, false, nil
	case err != nil:
		return rejoinPlan{}, false, err
	case l.RuntimeID != r.runtimeID || l.Lifecycle != string(appapi.PlaybackSessionLifecycleActive):
		return rejoinPlan{}, false, nil // starting (its start prepares the members), stopping or an earlier runtime
	}
	member, err := q.GetSessionMemberStatus(ctx, db.GetSessionMemberStatusParams{SessionID: sid, SpeakerID: id})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return rejoinPlan{}, false, nil
	case err != nil:
		return rejoinPlan{}, false, err
	}
	if !rejoinable(member) {
		return rejoinPlan{}, false, nil
	}
	row, err := q.GetPlaybackSession(ctx, sid)
	if err != nil {
		return rejoinPlan{}, false, err
	}
	p := row.PlaybackSession
	if p.CaptureSpeakerID.Valid && p.CaptureSpeakerID == id {
		return rejoinPlan{}, false, nil // a lost capture node ends the session
	}
	target, err := q.GetSpeakerNodeTarget(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return rejoinPlan{}, false, nil // no longer adopted
	} else if err != nil {
		return rejoinPlan{}, false, err
	}
	speaker, err := q.GetAdoptedSpeaker(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return rejoinPlan{}, false, nil
	} else if err != nil {
		return rejoinPlan{}, false, err
	}
	level, ok, err := memberLevel(ctx, q, p, id)
	if err != nil || !ok {
		return rejoinPlan{}, false, err
	}
	var doc playback.SessionTransport
	if err := json.Unmarshal(p.Transport, &doc); err != nil || doc.MediaClientIDs[speakerID.String()] == "" {
		return rejoinPlan{}, false, errors.New("the session's transport has no media client ID for the member")
	}
	part := playback.Participant{
		Target:        nodes.Target{SpeakerID: speakerID, Address: target.Address, Port: int(target.NodeApiPort), Identity: target.NodeIdentity},
		Role:          nodeapi.Output,
		Volume:        level,
		MediaClientID: doc.MediaClientIDs[speakerID.String()],
	}
	if speaker.OutputMethod != nil {
		part.OutputID = *speaker.OutputMethod
	}
	// Read before the node's status: a mark removed after this read makes the
	// attempt stop and prepare once more than needed, never too seldom.
	var uncleared uint64
	if r.sessions != nil {
		uncleared = r.sessions.Uncleared(store.UUIDOf(sid), speakerID)
	}
	return rejoinPlan{
		uncleared:   uncleared,
		session:     store.UUIDOf(sid),
		binding:     common.SessionBinding{SessionId: store.UUIDOf(sid), RuntimeId: store.UUIDOf(l.RuntimeID), Incarnation: int(l.Incarnation)},
		source:      nodeapi.PrepareSessionRequestSourceKind(p.Source),
		file:        playback.HasServerMedia(p.Source),
		participant: part,
		starting:    member == string(appapi.SessionMemberStatusStarting),
	}, true, nil
}

// plannedMember is the member an attempt was planned for, read again under
// the session lock.
type plannedMember struct {
	// ok is false when the session is no longer live or of this runtime, or
	// the speaker is not the member it was at the plan: it left, or left and
	// came back, which gives it another media client ID (ADR 0126 point 1).
	ok      bool
	status  string
	session db.PlaybackSession
}

// lockPlanned locks the plan's session in the caller's transaction and reads
// the planned member again: whatever a finished node call changes is fenced
// by it.
func (r *Rejoiner) lockPlanned(ctx context.Context, q *db.Queries, plan rejoinPlan, speakerID uuid.UUID) (plannedMember, error) {
	sid, id := pgtype.UUID{Bytes: plan.session, Valid: true}, pgtype.UUID{Bytes: speakerID, Valid: true}
	l, err := q.LockPlaybackSession(ctx, sid)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return plannedMember{}, nil
	case err != nil:
		return plannedMember{}, err
	case l.RuntimeID != r.runtimeID || !playback.LiveLifecycle(l.Lifecycle):
		return plannedMember{}, nil
	}
	status, err := q.GetSessionMemberStatus(ctx, db.GetSessionMemberStatusParams{SessionID: sid, SpeakerID: id})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return plannedMember{}, nil
	case err != nil:
		return plannedMember{}, err
	}
	row, err := q.GetPlaybackSession(ctx, sid)
	if err != nil {
		return plannedMember{}, err
	}
	var doc playback.SessionTransport
	if err := json.Unmarshal(row.PlaybackSession.Transport, &doc); err != nil {
		return plannedMember{}, err
	}
	return plannedMember{
		ok:     doc.MediaClientIDs[speakerID.String()] == plan.participant.MediaClientID,
		status: status, session: row.PlaybackSession,
	}, nil
}

// stillPlanned reports whether the speaker is still the plan's member.
func (r *Rejoiner) stillPlanned(ctx context.Context, plan rejoinPlan, speakerID uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer store.RollbackLive(tx, ctx)
	m, err := r.lockPlanned(ctx, r.queries.WithTx(tx), plan, speakerID)
	return m.ok, err
}

// memberLevel reads the member's output level, individual × master
// (playback.OutputVolume, FR-AUDIO-010), of session p; take
// LockPlaybackSession first. ok is false when the speaker is no member.
func memberLevel(ctx context.Context, q *db.Queries, p db.PlaybackSession, id pgtype.UUID) (level int, ok bool, err error) {
	vols, err := q.SessionVolumeTargets(ctx, p.ID)
	if err != nil {
		return 0, false, err
	}
	for _, v := range vols {
		if v.ID != id {
			continue
		}
		var master *int
		if p.MasterVolume != nil {
			m := int(*p.MasterVolume)
			master = &m
		}
		return playback.OutputVolume(int(v.IndividualVolume), master), true, nil
	}
	return 0, false, nil
}

// settled is afterPrepare's result.
type settled struct {
	// live is false when the speaker is no longer the plan's member
	// (plannedMember.ok).
	live bool
	// aud is set when the member changed.
	aud *events.Audience
	// moved is true when the member's level changed since the plan.
	moved bool
}

// settle rechecks the session under its lock after a prepare (prepared) or
// a prepare of unknown outcome: when it is no longer live, of this runtime,
// or the speaker not the member it was, the node is stopped again
// (NFR-PLAY-001) and one more attempt starts at once, which prepares the node
// for the session the speaker moved to, if any (FR-PLAY-013). When that stop
// is not confirmed, or the recheck fails so that none is sent, the prepare is
// remembered (notUndone) and the next attempt stops it. After
// a confirmed prepare an output_fault member becomes recovering, and so does
// a playing member whose node held no or another session (ADR 0078 points 3
// and 7). A level changed since the plan (a volume change that the node,
// not yet prepared, refused) starts one more attempt at once: the node now
// holds the session, so that attempt sends the bound setNodeVolume and the
// media client volume (FR-AUDIO-010).
func (r *Rejoiner) settle(ctx context.Context, plan rejoinPlan, speakerID uuid.UUID, prepared bool) {
	sp, ss := slog.String("speaker_id", speakerID.String()), slog.String("session_id", plan.session.String())
	res, err := r.afterPrepare(ctx, plan, speakerID, prepared)
	if err != nil {
		// Whether the membership is still the plan's is unknown, so no stop is
		// sent.
		r.notUndone(plan, speakerID)
		r.failed(ctx, slog.LevelWarn, "rejoin not settled", sp, ss, slog.String("error", err.Error()))
		return
	}
	live, aud := res.live, res.aud
	if !live {
		for _, res := range r.coord.Stop(ctx, plan.session, []nodes.Target{plan.participant.Target}) {
			if res.Outcome == playback.Done {
				r.undone(speakerID)
			} else {
				r.notUndone(plan, speakerID)
				r.failed(ctx, slog.LevelWarn, "stop after a rejoin into an ended session not confirmed", sp, ss, slog.String("error", res.Err.Error()))
			}
		}
		r.clearFault(speakerID)
		r.retryNow(speakerID)
		return
	}
	if !prepared {
		if res.moved {
			// The node may have prepared with the old level although its answer
			// was lost: one more attempt reads what it holds and corrects it.
			r.retryNow(speakerID)
		}
		return
	}
	r.clearFault(speakerID)
	if aud != nil {
		r.publish(ctx, plan.session, *aud)
	}
	r.log.LogAttrs(ctx, slog.LevelInfo, "member prepared again for its session", sp, ss)
	if res.moved {
		r.log.LogAttrs(ctx, slog.LevelInfo, "member level changed during the rejoin; sent again", sp, ss)
		r.retryNow(speakerID)
	}
}

// afterPrepare is settle's transaction.
func (r *Rejoiner) afterPrepare(ctx context.Context, plan rejoinPlan, speakerID uuid.UUID, prepared bool) (settled, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	sid, id := pgtype.UUID{Bytes: plan.session, Valid: true}, pgtype.UUID{Bytes: speakerID, Valid: true}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return settled{live: true}, err
	}
	defer store.RollbackLive(tx, ctx)
	q := r.queries.WithTx(tx)
	m, err := r.lockPlanned(ctx, q, plan, speakerID)
	switch {
	case err != nil:
		return settled{live: true}, err
	case !m.ok:
		return settled{}, nil
	}
	if !plan.sentAt.IsZero() && r.sessions != nil {
		// Under the lock with the session live: an ended session never gets
		// registry state again (Registry.Forget runs after its deletion).
		r.sessions.SetPrepared(plan.session, speakerID, plan.sentAt)
	}
	level, ok, err := memberLevel(ctx, q, m.session, id)
	if err != nil {
		return settled{live: true}, err
	}
	res := settled{live: true, moved: ok && level != plan.participant.Volume}
	switch {
	case !prepared:
		return res, nil
	case m.status == string(appapi.SessionMemberStatusOutputFault):
	case m.status == string(appapi.SessionMemberStatusPlaying) && !plan.sentAt.IsZero() && !r.grantedSince(plan, speakerID):
		// The node held no or another session, so it is silent until its
		// next grant (ADR 0078 points 3 and 7).
	default:
		return res, nil
	}
	aud, err := r.setMember(ctx, q, sid, id, appapi.SessionMemberStatusRecovering)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return settled{live: true}, err
	}
	res.aud = &aud
	return res, nil
}

// grantedSince reports whether the member's node was granted after the
// rejoin's prepare: a renewal that won the lock made it playing for this
// prepare already.
func (r *Rejoiner) grantedSince(plan rejoinPlan, speakerID uuid.UUID) bool {
	if r.sessions == nil {
		return false
	}
	at, ok := r.sessions.GrantedAt(plan.session, speakerID)
	return ok && at.After(plan.sentAt)
}

// stale handles stale_incarnation: the session's incarnation moved since the
// plan, so one more attempt starts at once with the current one; otherwise
// the member stays as it is for the sweep.
func (r *Rejoiner) stale(ctx context.Context, plan rejoinPlan, speakerID uuid.UUID, op string, cause error) {
	sp, ss := slog.String("speaker_id", speakerID.String()), slog.String("session_id", plan.session.String())
	r.callFailed(ctx, sp, ss, op, cause)
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	row, err := r.queries.GetPlaybackSession(dctx, pgtype.UUID{Bytes: plan.session, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return
	case err != nil:
		r.failed(ctx, slog.LevelWarn, "rejoin retry not checked", sp, ss, slog.String("error", err.Error()))
		return
	}
	if row.PlaybackSession.Incarnation != int64(plan.binding.Incarnation) {
		r.retryNow(speakerID)
	}
}

// retryNow starts one more attempt for the speaker: after the running one,
// or at once.
func (r *Rejoiner) retryNow(speakerID uuid.UUID) {
	r.mu.Lock()
	if r.running[speakerID] {
		r.again[speakerID] = true
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	r.Trigger(speakerID)
}

// fault records a refusal: the member becomes output_fault (FR-PLAY-012)
// when it is starting, playing or recovering in a live session, published,
// and its retry backs off. When the speaker left the plan's session
// meanwhile, the refusal says nothing about where it is now: no backoff
// stays, and one more attempt starts at once.
func (r *Rejoiner) fault(ctx context.Context, plan rejoinPlan, speakerID uuid.UUID, op string, cause error) {
	sp, ss := slog.String("speaker_id", speakerID.String()), slog.String("session_id", plan.session.String())
	r.callFailed(ctx, sp, ss, op, cause)
	r.mu.Lock()
	f := r.faults[speakerID]
	if f.session != plan.session {
		f = rejoinFault{session: plan.session}
	}
	f.delay = min(max(2*f.delay, r.interval), r.maxBackoff)
	f.next = r.now().Add(f.delay)
	r.faults[speakerID] = f
	r.mu.Unlock()
	planned, aud, err := r.markFault(ctx, plan, speakerID)
	switch {
	case err != nil:
		r.failed(ctx, slog.LevelWarn, "output fault not recorded", sp, ss, slog.String("error", err.Error()))
		return
	case !planned:
		r.clearFault(speakerID)
		r.retryNow(speakerID)
		return
	}
	if aud != nil {
		r.publish(ctx, plan.session, *aud)
	}
}

// markFault is fault's transaction. planned is false when the speaker is no
// longer the plan's member; aud is set when the member changed.
func (r *Rejoiner) markFault(ctx context.Context, plan rejoinPlan, speakerID uuid.UUID) (planned bool, aud *events.Audience, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), store.QueryTimeout)
	defer cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return true, nil, err
	}
	defer store.RollbackLive(tx, ctx)
	q := r.queries.WithTx(tx)
	m, err := r.lockPlanned(ctx, q, plan, speakerID)
	switch {
	case err != nil:
		return true, nil, err
	case !m.ok:
		return false, nil, nil
	case !rejoinable(m.status) || m.status == string(appapi.SessionMemberStatusOutputFault):
		return true, nil, nil
	}
	a, err := r.setMember(ctx, q, pgtype.UUID{Bytes: plan.session, Valid: true}, pgtype.UUID{Bytes: speakerID, Valid: true}, appapi.SessionMemberStatusOutputFault)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return true, nil, err
	}
	return true, &a, nil
}

// setMember sets the member status inside the caller's transaction and
// returns the audience of the session's origin.
func (r *Rejoiner) setMember(ctx context.Context, q *db.Queries, sid, id pgtype.UUID, status appapi.SessionMemberStatus) (events.Audience, error) {
	if _, err := q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{SessionID: sid, SpeakerID: id, MemberStatus: string(status)}); err != nil {
		return nil, err
	}
	row, err := q.GetPlaybackSession(ctx, sid)
	if err != nil {
		return nil, err
	}
	p := row.PlaybackSession
	return audience.Origin(ctx, q, playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID))
}

func (r *Rejoiner) publish(ctx context.Context, session uuid.UUID, aud events.Audience) {
	r.events.PublishLogged(ctx, r.log, events.Changed(events.ResourcePlaybackSession, session), aud)
}

func (r *Rejoiner) clearFault(speakerID uuid.UUID) {
	r.mu.Lock()
	delete(r.faults, speakerID)
	r.mu.Unlock()
}

// notUndone remembers the plan's prepare: its membership may be over, and the
// node was not confirmed to have let go of it.
func (r *Rejoiner) notUndone(plan rejoinPlan, speakerID uuid.UUID) {
	r.mu.Lock()
	r.unstopped[speakerID] = unstoppedPrepare{session: plan.session, client: plan.participant.MediaClientID}
	r.mu.Unlock()
}

// undone forgets it: the node confirmed a stop.
func (r *Rejoiner) undone(speakerID uuid.UUID) {
	r.mu.Lock()
	delete(r.unstopped, speakerID)
	r.mu.Unlock()
}

// holdsUnstopped reports whether the plan's session on the node is the one of
// an earlier membership that was not undone (notUndone). The record is
// forgotten when the node no longer holds that session, or when the prepare
// turns out to be of the plan's own membership.
func (r *Rejoiner) holdsUnstopped(plan rejoinPlan, speakerID uuid.UUID, ls *nodeapi.LocalSession) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.unstopped[speakerID]
	if !ok {
		return false
	}
	if ls == nil || ls.Session.SessionId != u.session || u == (unstoppedPrepare{session: plan.session, client: plan.participant.MediaClientID}) {
		delete(r.unstopped, speakerID)
		return false
	}
	return u.session == plan.session
}

func (r *Rejoiner) callFailed(ctx context.Context, sp, ss slog.Attr, op string, err error) {
	ce := nodes.CallErrorOf(op, err)
	r.failed(ctx, slog.LevelWarn, "rejoin node call failed", sp, ss,
		slog.String("operation", op), slog.String("kind", ce.Kind.String()), slog.Int("status", ce.Status),
		slog.String("code", ce.Code), slog.String("error", ce.Error()))
}

// failed logs at level, or at debug during shutdown.
func (r *Rejoiner) failed(ctx context.Context, level slog.Level, msg string, attrs ...slog.Attr) {
	if ctx.Err() != nil {
		level = slog.LevelDebug
	}
	r.log.LogAttrs(ctx, level, msg, attrs...)
}
