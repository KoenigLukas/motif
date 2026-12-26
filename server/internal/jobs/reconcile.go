package jobs

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// ReconcileCaller is the part of nodes.Caller the NodeReconciler uses; tests
// pass a fake.
type ReconcileCaller interface {
	GetStatus(ctx context.Context, t nodes.Target) (nodeapi.NodeStatus, error)
	SetVolume(ctx context.Context, t nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error)
	StopSession(ctx context.Context, t nodes.Target, sessionID uuid.UUID, idleVolume *int) (nodeapi.StopSessionResult, error)
}

// ReconcileOptions configures a NodeReconciler.
type ReconcileOptions struct {
	Pool *pgxpool.Pool
	// Caller calls the node's Node API; every call is bounded by its
	// node-call limit.
	Caller ReconcileCaller
	// Events is the live-update hub; speaker changes go to it.
	Events *events.Hub
	// Rejoin, when set, takes over a speaker that is a member (not the
	// capture node) of an active session (Rejoiner.Trigger, ADR 0078 point
	// 2); it must not block.
	Rejoin func(speakerID uuid.UUID)
	// EndRetries, when set, takes over the stopping session that still holds
	// the speaker, so its end completes (BUG-088).
	EndRetries *playback.EndRetries
	// Now is the clock of updated_at; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// NodeReconciler brings a speaker that came back online in line with its
// node (ADR 0075 point 6; FR-PLAY-008, FR-AUDIO-005, DR-AUDIO-001,
// IR-AUDIO-001). Its Changed method is chained into the liveness tracker's
// callback by internal/server, so it runs on every offline-to-online change,
// which includes the first heartbeat after a server start (liveness starts
// empty). Changed only starts a background run and returns: the heartbeat
// answer never waits on the node call.
//
// A run reads getNodeStatus and then:
//
//   - the node wins the output: speakers.output_method follows the node's
//     selectedOutputId (null too); when it changed, the speaker's audience
//     gets "speaker changed" after the commit;
//   - the server wins the volume: when the node holds no local session, the
//     server has no live session with the speaker, and the node's volume
//     differs from speakers.saved_volume, setNodeVolume sends saved_volume
//     in the idle form (no binding);
//   - a stopping session that still holds the speaker, because the speaker
//     refused its cleanup before (FR-PLAY-002), is handed to the end-retry
//     job, which asks the speaker to stop again (BUG-088);
//   - a speaker that is a member, not the capture node, of an active session
//     is handed to the rejoin (Rejoin, ADR 0078 points 2 and 3) after the
//     output step, which reconciles the node's session with it;
//   - otherwise a node session that is not the speaker's live session on
//     this server (ended, of an earlier runtime, never granted) is stopped
//     with stopNodeSession (D-048 "Stop unconfirmed", ADR 0078 point 5);
//     the speaker's own session (it is a member, the capture node or the
//     origin speaker) is never stopped, and session state is never touched;
//   - an answer naming another speaker is logged as a contract violation
//     and changes nothing; a speaker removed meanwhile is ignored.
//
// Failures are logged at warn with the speaker and the failure kind; there
// is no retry, the next return tries again. At most one run per speaker is
// active: a return during a run makes it run once more afterwards.
type NodeReconciler struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	caller  ReconcileCaller
	rejoin  func(speakerID uuid.UUID)
	ends    *playback.EndRetries
	events  *events.Hub
	now     func() time.Time
	log     *slog.Logger

	mu      sync.Mutex
	ctx     context.Context // the job context; nil until Start
	closed  bool            // Wait was called: no run starts
	running map[uuid.UUID]bool
	again   map[uuid.UUID]bool
	wg      sync.WaitGroup
}

// NewNodeReconciler returns a reconciler; it starts nothing before Start.
func NewNodeReconciler(o ReconcileOptions) *NodeReconciler {
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Logger = logging.OrDiscard(o.Logger)
	r := &NodeReconciler{pool: o.Pool, caller: o.Caller, rejoin: o.Rejoin, ends: o.EndRetries, events: o.Events, now: o.Now, log: o.Logger,
		running: map[uuid.UUID]bool{}, again: map[uuid.UUID]bool{}}
	if o.Pool != nil {
		r.queries = db.New(o.Pool)
	}
	return r
}

// Start lets Changed begin runs, bounded by ctx (the server's job context).
func (r *NodeReconciler) Start(ctx context.Context) {
	r.mu.Lock()
	r.ctx = ctx
	r.mu.Unlock()
}

// Wait stops new runs and waits for the running ones; cancel the context
// given to Start first so they end promptly.
func (r *NodeReconciler) Wait() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wg.Wait()
}

// Changed is the liveness callback (nodes.Options.Changed). Only a change to
// online does anything, and only in the background.
func (r *NodeReconciler) Changed(speakerID uuid.UUID, online bool) {
	if !online || r == nil || r.pool == nil || r.caller == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx == nil || r.closed || r.ctx.Err() != nil {
		return
	}
	if r.running[speakerID] {
		r.again[speakerID] = true // coalesced into one more run
		return
	}
	r.running[speakerID] = true
	ctx := r.ctx
	r.wg.Go(func() { r.loop(ctx, speakerID) })
}

func (r *NodeReconciler) loop(ctx context.Context, speakerID uuid.UUID) {
	for {
		// A panic ends this run only; it is logged (supervise.Recover).
		_ = supervise.Recover(r.log, "node reconcile", func() error { r.reconcile(ctx, speakerID); return nil })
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

// reconcile is one run for the speaker.
func (r *NodeReconciler) reconcile(ctx context.Context, speakerID uuid.UUID) {
	id := pgtype.UUID{Bytes: speakerID, Valid: true}
	sp := slog.String("speaker_id", speakerID.String())
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	row, err := r.queries.GetSpeakerNodeTarget(dctx, id)
	cancel()
	if errors.Is(err, pgx.ErrNoRows) {
		return // removed or no longer adopted
	} else if err != nil {
		r.storeFailed(ctx, sp, err)
		return
	}
	t := nodes.Target{SpeakerID: speakerID, Address: row.Address, Port: int(row.NodeApiPort), Identity: row.NodeIdentity}

	st, err := r.caller.GetStatus(ctx, t)
	if err != nil {
		r.callFailed(ctx, sp, "getNodeStatus", err)
		return
	}
	if st.SpeakerId == nil || *st.SpeakerId != speakerID {
		got := "null"
		if st.SpeakerId != nil {
			got = st.SpeakerId.String()
		}
		r.log.LogAttrs(ctx, slog.LevelWarn, "node status names another speaker; nothing reconciled",
			sp, slog.String("kind", nodes.FailContractViolation.String()), slog.String("reported_speaker_id", got))
		return
	}

	saved, gone, err := r.followOutput(ctx, id, st.SelectedOutputId)
	switch {
	case err != nil:
		r.storeFailed(ctx, sp, err)
		return
	case gone:
		return // removed during the node call
	}

	if r.ends != nil {
		dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
		sid, err := r.queries.StoppingSessionOfSpeaker(dctx, id)
		cancel()
		switch {
		case err == nil:
			r.ends.Add(store.UUIDOf(sid))
		case !errors.Is(err, pgx.ErrNoRows):
			r.storeFailed(ctx, sp, err)
			return
		}
	}
	if r.rejoin != nil {
		member, err := r.activeReceiver(ctx, id)
		if err != nil {
			r.storeFailed(ctx, sp, err)
			return
		}
		if member {
			// The rejoin reconciles the node's session with the member's
			// (ADR 0078 point 3): it stops another session, prepares a lost
			// one or sets the level of the same one.
			r.rejoin(speakerID)
			return
		}
	}
	if st.LocalSession != nil {
		r.checkSession(ctx, sp, t, id, st.LocalSession.Session.SessionId)
		return // the volume of a session is the session's (FR-AUDIO-009)
	}
	dctx, cancel = context.WithTimeout(ctx, store.QueryTimeout)
	busy, err := r.queries.SpeakerInLiveSession(dctx, id)
	if err == nil && !busy {
		// Read saved_volume again, so an update since followOutput is
		// the one sent.
		var cur db.GetAdoptedSpeakerRow
		if cur, err = r.queries.GetAdoptedSpeaker(dctx, id); err == nil {
			saved = int(cur.SavedVolume)
		} else if errors.Is(err, pgx.ErrNoRows) {
			cancel()
			return // removed meanwhile
		}
	}
	cancel()
	switch {
	case err != nil:
		r.storeFailed(ctx, sp, err)
		return
	case busy, st.Volume == saved:
		return // a server session sets the level; or nothing to do
	}
	if _, err := r.caller.SetVolume(ctx, t, nodeapi.VolumeRequest{Volume: saved}); err != nil {
		r.callFailed(ctx, sp, "setNodeVolume", err)
		return
	}
	r.log.LogAttrs(ctx, slog.LevelInfo, "saved volume sent to the returning node", sp,
		slog.Int("node_volume", st.Volume), slog.Int("saved_volume", saved))
}

// ReconcileNow runs one reconciliation of the speaker on the calling
// goroutine, outside Changed's coalescing. It is the entry point of the
// integration tests in internal/httpapi; the server never calls it.
func (r *NodeReconciler) ReconcileNow(ctx context.Context, speakerID uuid.UUID) {
	r.reconcile(ctx, speakerID)
}

// followOutput stores the node's selected output in output_method when it
// differs and publishes "speaker changed" after the commit. It returns the
// speaker's saved volume; gone is true when the speaker is no longer adopted.
func (r *NodeReconciler) followOutput(ctx context.Context, id pgtype.UUID, selected *string) (saved int, gone bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer store.RollbackLive(tx, ctx)
	q := r.queries.WithTx(tx)
	if _, err := q.LockAdoptedSpeaker(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return 0, true, nil
	} else if err != nil {
		return 0, false, err
	}
	cur, err := q.GetAdoptedSpeaker(ctx, id)
	if err != nil {
		return 0, false, err
	}
	if sameOutput(cur.OutputMethod, selected) {
		return int(cur.SavedVolume), false, nil
	}
	n, err := q.SetSpeakerOutputMethod(ctx, db.SetSpeakerOutputMethodParams{ID: id, OutputMethod: selected, Now: r.now()})
	switch {
	case err != nil:
		return 0, false, err
	case n == 0:
		return 0, true, nil
	}
	aud, err := audience.Speaker(ctx, q, id)
	if err != nil {
		return 0, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	r.events.PublishLogged(ctx, r.log, events.Changed(events.ResourceSpeaker, store.UUIDOf(id)), aud)
	return int(cur.SavedVolume), false, nil
}

// activeReceiver reports whether the speaker is a member of an active
// session that is not its capture node, in a status the rejoin brings back
// (rejoinable): the members the rejoin takes over. Any other member
// (stop_unconfirmed, or one of a session that itself starts) is left to
// checkSession, which stops a node session that is not its own.
func (r *NodeReconciler) activeReceiver(ctx context.Context, id pgtype.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()
	sid, err := r.queries.SessionOfMember(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	row, err := r.queries.GetPlaybackSession(ctx, sid)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	p := row.PlaybackSession
	if p.Lifecycle != string(appapi.PlaybackSessionLifecycleActive) || p.CaptureSpeakerID == id {
		return false, nil
	}
	member, err := r.queries.GetSessionMemberStatus(ctx, db.GetSessionMemberStatusParams{SessionID: sid, SpeakerID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return rejoinable(member), nil
}

// ownSession reports whether the node's session is a live session whose
// capture node or origin speaker is the speaker, a member or not.
func (r *NodeReconciler) ownSession(ctx context.Context, id pgtype.UUID, nodeSession uuid.UUID) (bool, error) {
	row, err := r.queries.GetPlaybackSession(ctx, pgtype.UUID{Bytes: nodeSession, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	p := row.PlaybackSession
	return playback.LiveLifecycle(p.Lifecycle) &&
		((p.CaptureSpeakerID.Valid && p.CaptureSpeakerID == id) || (p.OriginSpeakerID.Valid && p.OriginSpeakerID == id)), nil
}

func sameOutput(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// checkSession stops a node session that is not the speaker's live session on
// this server (ADR 0078 point 5). The speaker's own session (it is a member,
// the capture node or the origin speaker of a live session row with that ID)
// is left alone. When the speaker is idle on the
// server the stop carries its saved volume as idleVolume; when it is in
// another live session it carries none and that session is not disturbed.
// A failed stop is logged; the node's next return tries again.
func (r *NodeReconciler) checkSession(ctx context.Context, sp slog.Attr, t nodes.Target, id pgtype.UUID, nodeSession uuid.UUID) {
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	sid, err := r.queries.SessionOfSpeaker(dctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		cancel()
		r.storeFailed(ctx, sp, err)
		return
	}
	known := err == nil && uuid.UUID(sid.Bytes) == nodeSession
	if !known {
		// The speaker's node session is also known when the speaker is the
		// capture node or origin of that live session without being its
		// member.
		if known, err = r.ownSession(dctx, id, nodeSession); err != nil {
			cancel()
			r.storeFailed(ctx, sp, err)
			return
		}
	}
	if known {
		cancel()
		return
	}
	// A member of an active session was handed to the rejoin before
	// (reconcile); this stop never disturbs the speaker's own session.
	var idle *int
	busy, err := r.queries.SpeakerInLiveSession(dctx, id)
	if err == nil && !busy {
		var cur db.GetAdoptedSpeakerRow
		if cur, err = r.queries.GetAdoptedSpeaker(dctx, id); err == nil {
			v := int(cur.SavedVolume)
			idle = &v
		}
	}
	cancel()
	if errors.Is(err, pgx.ErrNoRows) {
		return // removed meanwhile
	} else if err != nil {
		r.storeFailed(ctx, sp, err)
		return
	}
	if _, err := r.caller.StopSession(ctx, t, nodeSession, idle); err != nil {
		r.callFailed(ctx, sp, "stopNodeSession", err)
		return
	}
	r.log.LogAttrs(ctx, slog.LevelInfo, "unknown session stopped on the returning node", sp,
		slog.String("session_id", nodeSession.String()), slog.Bool("idle_volume_sent", idle != nil))
}

func (r *NodeReconciler) callFailed(ctx context.Context, sp slog.Attr, op string, err error) {
	ce := nodes.CallErrorOf(op, err)
	level := slog.LevelWarn
	if ctx.Err() != nil {
		level = slog.LevelDebug // shutdown
	}
	r.log.LogAttrs(ctx, level, "returning node not reconciled", sp,
		slog.String("operation", op), slog.String("kind", ce.Kind.String()), slog.Int("status", ce.Status),
		slog.String("code", ce.Code), slog.String("error", ce.Error()))
}

func (r *NodeReconciler) storeFailed(ctx context.Context, sp slog.Attr, err error) {
	level := slog.LevelWarn
	if ctx.Err() != nil {
		level = slog.LevelDebug // shutdown
	}
	r.log.LogAttrs(ctx, level, "returning node not reconciled", sp, slog.String("error", err.Error()))
}
