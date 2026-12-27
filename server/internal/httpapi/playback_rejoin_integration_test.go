//go:build integration

package httpapi

import (
	"context"
	"crypto/tls"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// The rejoin of a lost member (ADR 0078 points 2 to 7) against real
// PostgreSQL, on the authority fixture of client_playback_integration_test.go,
// with a hand-written fake of the nodes the Rejoiner calls.

// fakeRejoinCaller answers per speaker: getNodeStatus with status[id] (paired,
// idle, analog, volume 40 when unset) or statusErr; it records every call.
// onStatus and onPrepare, when set, run inside the call.
type fakeRejoinCaller struct {
	mu         sync.Mutex
	status     map[uuid.UUID]nodeapi.NodeStatus
	statusErr  error
	prepareErr error
	stopErr    error
	stopOnce   error // of the next stop only
	volumeErr  error
	onStatus   func()
	onPrepare  func()
	statuses   int
	inflight   int
	maxFlight  int
	prepares   []nodeapi.PrepareSessionRequest
	stops      []stopCall
	volumes    []nodeapi.VolumeRequest
}

func (c *fakeRejoinCaller) Timeout() time.Duration { return 2 * time.Second }

func (c *fakeRejoinCaller) GetStatus(_ context.Context, t nodes.Target) (nodeapi.NodeStatus, error) {
	c.mu.Lock()
	c.statuses++
	c.inflight++
	c.maxFlight = max(c.maxFlight, c.inflight)
	st, ok := c.status[t.SpeakerID]
	err, hook := c.statusErr, c.onStatus
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	c.mu.Lock()
	c.inflight--
	c.mu.Unlock()
	if !ok {
		id, analog := t.SpeakerID, "analog"
		st = nodeapi.NodeStatus{SpeakerId: &id, Paired: true, Volume: 40, SelectedOutputId: &analog}
	}
	return st, err
}

func (c *fakeRejoinCaller) ListOutputs(context.Context, nodes.Target) (nodes.Outputs, error) {
	analog := "analog"
	return nodes.Outputs{Items: []nodes.Output{{ID: analog}}, Selected: &analog}, nil
}

func (c *fakeRejoinCaller) PrepareSession(_ context.Context, _ nodes.Target, req nodeapi.PrepareSessionRequest) (nodeapi.LocalSession, error) {
	c.mu.Lock()
	c.prepares = append(c.prepares, req)
	err, hook := c.prepareErr, c.onPrepare
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return nodeapi.LocalSession{}, err
	}
	return nodeapi.LocalSession{Session: req.Session, Role: req.Role, State: nodeapi.Prepared}, nil
}

func (c *fakeRejoinCaller) StopSession(_ context.Context, _ nodes.Target, session uuid.UUID, idle *int) (nodeapi.StopSessionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stops = append(c.stops, stopCall{session, idle})
	if err := c.stopOnce; err != nil {
		c.stopOnce = nil
		return nodeapi.StopSessionResult{}, err
	}
	if c.stopErr != nil {
		return nodeapi.StopSessionResult{}, c.stopErr
	}
	return nodeapi.StopSessionResult{SessionId: session, Result: nodeapi.Cleared}, nil
}

func (c *fakeRejoinCaller) SetVolume(_ context.Context, _ nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.volumes = append(c.volumes, req)
	if c.volumeErr != nil {
		return nodeapi.NodeVolume{}, c.volumeErr
	}
	return nodeapi.NodeVolume{Volume: req.Volume}, nil
}

// calls returns the counts of the recorded calls.
func (c *fakeRejoinCaller) calls() (statuses int, prepares []nodeapi.PrepareSessionRequest, stops []stopCall, volumes []nodeapi.VolumeRequest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statuses, append([]nodeapi.PrepareSessionRequest(nil), c.prepares...), append([]stopCall(nil), c.stops...), append([]nodeapi.VolumeRequest(nil), c.volumes...)
}

// rejoinFixture is a Bluetooth group session of Deck, Grill and Shed whose
// members all play, with a Rejoiner on a fake node and a Client API whose
// local_session_cleared trigger is recorded.
type rejoinFixture struct {
	*authorityFixture
	node      *fakeRejoinCaller
	rj        *jobs.Rejoiner
	s         sessionJSON
	sid       uuid.UUID
	sessionPG pgtype.UUID
	capture   pgtype.UUID
	receivers []pgtype.UUID
	triggered chan uuid.UUID
}

const testRejoinInterval = time.Second

func newRejoinFixture(t *testing.T) *rejoinFixture {
	t.Helper()
	f := &rejoinFixture{authorityFixture: newAuthorityFixture(t), node: &fakeRejoinCaller{status: map[uuid.UUID]nodeapi.NodeStatus{}}, triggered: make(chan uuid.UUID, 16)}
	h := NewClient(ClientOptions{
		Pool: f.pool, Keyed: f.keyed, Liveness: f.app.liveness, Events: f.app.events, Now: f.clock.Now,
		RuntimeID: f.app.runtimeID, PlaybackSessions: f.app.sessions, Deadlines: f.deadlines,
		Playback: config.Playback{AuthorityValidity: config.Duration(testValidity), AuthorityRenewWithin: config.Duration(testRenewWithin)},
		Nodes:    config.Nodes{AdoptedPerMinute: 1_000_000}, Logger: discard(),
		Rejoin: func(id uuid.UUID) { f.triggered <- id },
	})
	f.client, _ = tlsServer(t, h, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	f.rj = f.rejoiner(f.node)
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	shed := f.speaker("Shed", pgtype.UUID{})
	party := f.rdb.speakerGroup("Party", deck, grill, shed)
	f.s = decodeStarted(t, f.start("speakerGroup", party, f.admin))
	f.sid = uuid.MustParse(f.s.ID)
	f.sessionPG = pgtype.UUID{Bytes: f.sid, Valid: true}
	f.capture = f.capture0()
	for _, id := range []pgtype.UUID{deck, grill, shed} {
		f.granted(f.renew(id, f.s.ID, f.runtime()))
		if id != f.capture {
			f.receivers = append(f.receivers, id)
		}
	}
	received(f.adminSub)
	return f
}

// rejoiner returns a Rejoiner of the fixture's server on node.
func (f *authorityFixture) rejoiner(node *fakeRejoinCaller) *jobs.Rejoiner {
	return jobs.NewRejoiner(jobs.RejoinOptions{
		Pool: f.pool, RuntimeID: f.app.runtimeID, Caller: node, Audio: config.Audio{MediaHost: "motif.local", MediaPort: 1704},
		Media: f.media, PlaybackSessions: f.app.sessions, Liveness: f.app.liveness, Events: f.app.events,
		Interval: testRejoinInterval, Now: f.clock.Now, Logger: discard(),
	})
}

func (f *rejoinFixture) capture0() pgtype.UUID { return f.authorityFixture.capture(f.s.ID) }

// lose makes the receiver recovering through its node's local_session_cleared.
func (f *rejoinFixture) lose(id pgtype.UUID) {
	f.t.Helper()
	f.clock.Advance(time.Second)
	checkAnswer(f.t, f.event(id, f.s.ID, f.state(f.s.ID).incarnation, "local_session_cleared", uuid.NewString(), ""), 204, "")
	if st := f.state(f.s.ID); st.members[id] != "recovering" {
		f.t.Fatalf("after local_session_cleared the member is %s", st.members[id])
	}
	received(f.adminSub)
}

func (f *rejoinFixture) attempt(id pgtype.UUID) { f.rj.AttemptNow(f.t.Context(), store.UUIDOf(id)) }

func (f *rejoinFixture) member(id pgtype.UUID) string { return f.state(f.s.ID).members[id] }

func (f *rejoinFixture) mediaClientID(id pgtype.UUID) string {
	f.t.Helper()
	var m string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT transport->'mediaClientIds'->>$2 FROM playback_sessions WHERE id = $1`, f.sessionPG, store.UUIDOf(id).String()).Scan(&m); err != nil {
		f.t.Fatal(err)
	}
	return m
}

// Verifies: FR-PLAY-012 (a lost receiver whose node holds no session is
// prepared again with the session's binding at its current incarnation, its
// output, its media client ID and the level individual × master, and stays
// recovering until its next grant makes it playing), FR-AUDIO-010 (the
// master changed while it was away: individual 80, master 50 -> 40),
// ADR 0078 points 2, 3 and 7 (local_session_cleared triggers the rejoin)
func TestRejoinPreparesLostMemberWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	rec := f.receivers[0]
	f.lose(rec)
	select {
	case got := <-f.triggered:
		if got != store.UUIDOf(rec) {
			t.Errorf("triggered %s, want the receiver", got)
		}
	default:
		t.Error("local_session_cleared did not trigger the rejoin")
	}
	f.rdb.exec(`UPDATE session_members SET individual_volume = 80 WHERE session_id = $1 AND speaker_id = $2`, f.sessionPG, rec)
	f.rdb.exec(`UPDATE playback_sessions SET master_volume = 50 WHERE id = $1`, f.sessionPG)
	inc := f.state(f.s.ID).incarnation

	f.attempt(rec)
	_, prepares, stops, _ := f.node.calls()
	if len(prepares) != 1 || len(stops) != 0 {
		t.Fatalf("prepares %d, stops %v; want one prepare", len(prepares), stops)
	}
	p := prepares[0]
	want := common.SessionBinding{SessionId: f.sid, RuntimeId: store.UUIDOf(f.app.runtimeID), Incarnation: inc}
	if p.Session != want || p.Role != nodeapi.Output || p.SourceKind != nodeapi.Bluetooth || p.OutputId != "analog" || p.Volume != 40 ||
		p.Transport.MediaClientId != f.mediaClientID(rec) || p.Transport.Host != "motif.local" || p.Transport.Port != 1704 || p.Transport.Session != want {
		t.Errorf("prepare = %+v, want binding %+v at 40", p, want)
	}
	if st := f.member(rec); st != "recovering" {
		t.Errorf("after the prepare the member is %s, want recovering until its grant", st)
	}
	if _, ok := f.app.sessions.PreparedAt(f.sid, store.UUIDOf(rec)); !ok {
		t.Error("the rejoin's prepare was not recorded for the stale-clear fence")
	}
	f.granted(f.renew(rec, f.s.ID, f.runtime()))
	if st := f.member(rec); st != "playing" {
		t.Errorf("after its grant the member is %s", st)
	}
}

// Verifies: NFR-PLAY-001 (a prepare that finishes after a concurrent stop
// ended the session is undone with stopNodeSession; no registry state is
// created again), ADR 0078 point 4
func TestRejoinCompensatesAfterStopWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	rec := f.receivers[0]
	f.lose(rec)
	f.node.onPrepare = func() { decodeStop(t, f.stop(f.s.ID, "", f.admin)) }
	f.attempt(rec)
	f.waitGone(f.s.ID)
	_, prepares, stops, _ := f.node.calls()
	if len(prepares) != 1 || len(stops) != 1 || stops[0].session != f.sid {
		t.Fatalf("prepares %d, stops %+v; want the prepare undone", len(prepares), stops)
	}
	if _, ok := f.app.sessions.PreparedAt(f.sid, store.UUIDOf(rec)); ok {
		t.Error("the rejoin recreated registry state of an ended session")
	}
}

// Verifies: NFR-AUDIO-006 and ADR 0078 points 2 and 3 (no rejoin of a
// stopping session's member, of the capture node, of a skipped speaker, or of
// an offline member; none of them gets a node call)
func TestRejoinEligibilityWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	rec := f.receivers[0]

	// The capture node: its loss ends the session, it is never rejoined.
	f.attempt(f.capture)
	// A skipped speaker of a session (offline at its start): no member.
	attic := f.speaker("Attic", pgtype.UUID{})
	grp := f.rdb.speakerGroup("Upstairs", attic, f.speaker("Loft", pgtype.UUID{}))
	f.app.liveness.Forget(store.UUIDOf(attic))
	up := decodeStarted(t, f.start("speakerGroup", grp, f.admin))
	if len(up.SkippedSpeakerIDs) != 1 {
		t.Fatalf("skipped = %v, want Attic", up.SkippedSpeakerIDs)
	}
	f.online(attic)
	f.attempt(attic)
	// An offline member.
	f.lose(rec)
	f.app.liveness.Forget(store.UUIDOf(rec))
	f.attempt(rec)
	if statuses, prepares, _, _ := f.node.calls(); statuses != 0 || len(prepares) != 0 {
		t.Fatalf("capture, skipped or offline speaker got node calls: %d status reads, %d prepares", statuses, len(prepares))
	}

	// A stopping session (the capture node refuses the stop).
	f.online(rec)
	f.nodes[f.capture].failStop(refuse(500, "cleanup_failed"))
	decodeStop(t, f.stop(f.s.ID, "", f.admin))
	if lc, _ := f.retained(f.s.ID); lc != "stopping" {
		t.Fatalf("lifecycle %s, want stopping", lc)
	}
	f.attempt(rec)
	if statuses, prepares, _, _ := f.node.calls(); statuses != 0 || len(prepares) != 0 {
		t.Errorf("a stopping session's member got node calls: %d status reads, %d prepares", statuses, len(prepares))
	}
}

// Verifies: FR-PLAY-002 and NFR-PLAY-001 (the returning node's session is
// the speaker's own when the speaker is the capture node or origin of that
// live session without being its member: it is not stopped), ADR 0078
// points 2 and 5, FR-PLAY-013 (a member of an active session is handed to
// the rejoin, one just added too; a
// speaker in no session is not)
func TestNodeReconcileHandOverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newReconcileFixture(t)
	var handed []uuid.UUID
	var mu sync.Mutex
	f.rec = f.reconciler(func(id uuid.UUID) { mu.Lock(); handed = append(handed, id); mu.Unlock() })
	grill := f.rdb.speaker("Grill", "adopted", pgtype.UUID{})

	// Deck is the capture node of a live session it is no member of.
	capture := f.rdb.id(`
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, capture_speaker_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, $2, 'bluetooth', 'Grill', 'active', 'connected', 'server', now())
		RETURNING id`, grill, f.deck)
	f.nodeSession(uuid.UUID(capture.Bytes))
	f.run()
	if sc := f.node.stopCalls(); len(sc) != 0 {
		t.Fatalf("the capture node's own session was stopped: %+v", sc)
	}
	f.rdb.exec(`DELETE FROM playback_sessions WHERE id = $1`, capture)

	// Deck is the origin of a live session it is no member of.
	origin := f.rdb.id(`
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Deck', 'active', 'connected', 'server', now())
		RETURNING id`, f.deck)
	f.nodeSession(uuid.UUID(origin.Bytes))
	f.run()
	if sc := f.node.stopCalls(); len(sc) != 0 {
		t.Fatalf("the origin speaker's own session was stopped: %+v", sc)
	}
	if len(handed) != 0 {
		t.Fatalf("a non-member was handed to the rejoin: %v", handed)
	}

	// Once a member, Deck is handed over instead of reconciled here.
	f.rdb.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at) VALUES ($1, $2, 'recovering', 50, 'speaker', $2, now())`, origin, f.deck)
	f.nodeSession(uuid.MustParse("0190a8c0-0000-7000-8000-0000000000aa"))
	f.run()
	if sc := f.node.stopCalls(); len(sc) != 0 {
		t.Errorf("a member's other session was stopped by the reconciler, not the rejoin: %+v", sc)
	}
	mu.Lock()
	if len(handed) != 1 || handed[0] != uuid.UUID(f.deck.Bytes) {
		t.Errorf("handed = %v, want Deck once", handed)
	}
	handed = nil
	mu.Unlock()

	// Review D-5: a member in a status the rejoin does not bring back
	// (stop_unconfirmed), or of a session that itself starts, is not handed
	// over; a node session that is not its own is stopped here, without
	// idleVolume (it is in a session).
	for status, lifecycle := range map[string]string{"stop_unconfirmed": "active", "starting": "starting"} {
		f.rdb.exec(`UPDATE session_members SET member_status = $3 WHERE session_id = $1 AND speaker_id = $2`, origin, f.deck, status)
		f.rdb.exec(`UPDATE playback_sessions SET lifecycle = $2 WHERE id = $1`, origin, lifecycle)
		before := len(f.node.stopCalls())
		f.run()
		sc := f.node.stopCalls()
		if len(sc) != before+1 || sc[before].session != uuid.MustParse("0190a8c0-0000-7000-8000-0000000000aa") || sc[before].idle != nil {
			t.Errorf("%s member: stops %+v, want the unknown session stopped without idleVolume", status, sc)
		}
		// Its own session is left alone.
		f.nodeSession(uuid.UUID(origin.Bytes))
		f.run()
		if n := len(f.node.stopCalls()); n != before+1 {
			t.Errorf("%s member: its own session was stopped", status)
		}
		f.nodeSession(uuid.MustParse("0190a8c0-0000-7000-8000-0000000000aa"))
	}
	mu.Lock()
	if len(handed) != 0 {
		t.Errorf("a member the rejoin does not bring back was handed over: %v", handed)
	}
	mu.Unlock()

	// A member just added to the playing session (FR-PLAY-013) is.
	f.rdb.exec(`UPDATE session_members SET member_status = 'starting' WHERE session_id = $1 AND speaker_id = $2`, origin, f.deck)
	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'active' WHERE id = $1`, origin)
	f.run()
	mu.Lock()
	if len(handed) != 1 {
		t.Errorf("handed = %v, want the added member once", handed)
	}
	handed = nil
	mu.Unlock()
	f.rdb.exec(`DELETE FROM playback_sessions WHERE id = $1`, origin)

	// Review D-6 (b): Deck the capture node and a member of an active
	// session is kept out of the rejoin, and its node session is its own.
	both := f.rdb.id(`
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, capture_speaker_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, $1, 'bluetooth', 'Deck', 'active', 'connected', 'server', now())
		RETURNING id`, f.deck)
	f.rdb.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at) VALUES ($1, $2, 'playing', 50, 'speaker', $2, now())`, both, f.deck)
	before := len(f.node.stopCalls())
	f.nodeSession(uuid.UUID(both.Bytes))
	f.run()
	mu.Lock()
	defer mu.Unlock()
	if len(handed) != 0 {
		t.Errorf("the capture node member was handed to the rejoin: %v", handed)
	}
	if n := len(f.node.stopCalls()); n != before {
		t.Errorf("the capture node's own session was stopped")
	}
}

// putMember makes the speaker a starting member of the session as
// addPlaybackTarget does: out of the session it was in, a new media client
// ID, the incarnation raised. It returns the media client ID. This is the
// only place these tests insert a member of a started session.
func (f *authorityFixture) putMember(session string, speaker pgtype.UUID) string {
	f.t.Helper()
	client := strings.ReplaceAll(uuid.NewString(), "-", "")
	f.rdb.exec(`DELETE FROM session_members WHERE speaker_id = $1`, speaker)
	f.rdb.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at) VALUES ($1, $2, 'starting', 40, 'speaker', $2, now())`, session, speaker)
	f.rdb.exec(`UPDATE playback_sessions SET incarnation = incarnation + 1,
		transport = jsonb_set(transport, ARRAY['mediaClientIds', $2::text], to_jsonb($3::text)) WHERE id = $1`, session, speaker.String(), client)
	return client
}

// holds makes the fake node of the speaker report the session at a volume.
func (c *fakeRejoinCaller) holds(speaker pgtype.UUID, session string, volume int) {
	id, analog := store.UUIDOf(speaker), "analog"
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status[id] = nodeapi.NodeStatus{SpeakerId: &id, Paired: true, Volume: volume, SelectedOutputId: &analog,
		LocalSession: &nodeapi.LocalSession{Session: common.SessionBinding{SessionId: uuid.MustParse(session)}, Role: nodeapi.Output, State: nodeapi.Prepared}}
}

// Verifies: FR-PLAY-013 (a speaker added to a playing session is prepared
// for it with its own media client ID and plays with its first grant), FR-PLAY-012
// (a node that refuses shows output_fault; a later attempt recovers it)
func TestRejoinPreparesAddedMemberWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	for _, refused := range []bool{false, true} {
		name := map[bool]string{false: "Attic", true: "Loft"}[refused]
		added := f.speaker(name, pgtype.UUID{})
		client := f.putMember(f.s.ID, added)
		silent := "starting" // the status between the prepare and the grant
		if refused {
			f.node.prepareErr = &nodes.CallError{Kind: nodes.FailNodeError, Operation: "prepareNodeSession", Status: 409, Code: "output_unavailable"}
			f.attempt(added)
			if st := f.member(added); st != "output_fault" {
				t.Errorf("%s: after the refusal the member is %s", name, st)
			}
			if len(received(f.adminSub)) == 0 {
				t.Errorf("%s: the fault was not published", name)
			}
			f.node.prepareErr, silent = nil, "recovering"
		}
		f.attempt(added)
		_, prepares, stops, _ := f.node.calls()
		p := prepares[len(prepares)-1]
		if p.Session.SessionId != f.sid || p.Transport.MediaClientId != client || p.Volume != 40 || len(stops) != 0 {
			t.Errorf("%s: prepare = %+v, stops %v; want session %s and client %s at 40", name, p, stops, f.sid, client)
		}
		if st := f.member(added); st != silent {
			t.Errorf("%s: after the prepare the member is %s, want %s until its grant", name, st, silent)
		}
		f.granted(f.renew(added, f.s.ID, f.runtime()))
		if st := f.member(added); st != "playing" {
			t.Errorf("%s: after its grant the member is %s", name, st)
		}
	}
	if _, prepares, _, _ := f.node.calls(); len(prepares) != 3 {
		t.Errorf("prepares = %d, want one for Attic and two for Loft", len(prepares))
	}
}

// Verifies: NFR-PLAY-001 (the start prepares its members: the rejoin calls
// no node while the session starts, and neither prepares, stops nor sets a
// node of the active session that waits for its first grant), FR-PLAY-013
func TestRejoinLeavesOrdinaryStartAloneWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck, grill := f.speaker("Deck", pgtype.UUID{}), f.speaker("Grill", pgtype.UUID{})
	s := decodeStarted(t, f.start("speakerGroup", f.rdb.speakerGroup("Party", deck, grill), f.admin))
	receiver := deck
	if f.capture(s.ID) == deck {
		receiver = grill
	}
	node := &fakeRejoinCaller{status: map[uuid.UUID]nodeapi.NodeStatus{}}
	rj := f.rejoiner(node)
	for _, lifecycle := range []string{"starting", "active"} {
		f.rdb.exec(`UPDATE playback_sessions SET lifecycle = $2 WHERE id = $1`, s.ID, lifecycle)
		volume, _ := f.nodes[receiver].lastPrepare()["volume"].(float64)
		node.holds(receiver, s.ID, int(volume))
		rj.AttemptNow(t.Context(), store.UUIDOf(receiver))
		statuses, prepares, stops, volumes := node.calls()
		if lifecycle == "starting" && statuses != 0 {
			t.Error("a member of a starting session got a node call")
		}
		if len(prepares) != 0 || len(stops) != 0 || len(volumes) != 0 {
			t.Errorf("%s session: prepares %v, stops %v, volumes %v; want none", lifecycle, prepares, stops, volumes)
		}
		if st := f.state(s.ID).members[receiver]; st != "starting" {
			t.Errorf("%s session: the member is %s", lifecycle, st)
		}
	}
}

// Verifies: FR-PLAY-013 and NFR-PLAY-001 (an attempt overtaken by a move of
// its speaker changes nothing of the new membership, stops what it prepared,
// never stops the new session, and the new membership is served at once, not
// after a backoff)
func TestRejoinOvertakenByMoveWithPostgreSQL(t *testing.T) {
	t.Parallel()
	busy := &nodes.CallError{Kind: nodes.FailNodeError, Operation: "prepareNodeSession", Status: 409, Code: "speaker_busy"}
	for _, tc := range []struct {
		name string
		// refuse answers the overtaken prepare with speaker_busy.
		refuse bool
		// holdsNew makes the node hold the new session already when the
		// overtaken attempt reads its status.
		holdsNew bool
		// back moves the speaker out and into the same session again.
		back bool
		// kept makes the node keep what the overtaken attempt prepared: the
		// stop that undoes it times out.
		kept           bool
		stops, prepare int
	}{
		{name: "prepared for the old session", stops: 1, prepare: 2},
		{name: "refused for the old session", refuse: true, prepare: 2},
		{name: "node holds the new session", holdsNew: true},
		{name: "added to the same session again", back: true, stops: 1, prepare: 2},
		{name: "added to the same session again, its undo not confirmed", back: true, kept: true, stops: 2, prepare: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRejoinFixture(t)
			den := f.rdb.speakerGroup("Den", f.speaker("Attic", pgtype.UUID{}), f.speaker("Loft", pgtype.UUID{}))
			target := decodeStarted(t, f.start("speakerGroup", den, f.admin)).ID
			if tc.back {
				target = f.s.ID
			}
			added := f.speaker("Barn", pgtype.UUID{})
			f.putMember(f.s.ID, added)

			cancel := f.startWithoutSweep(t)

			var client string
			move := func() {
				f.node.mu.Lock()
				f.node.onStatus, f.node.onPrepare, f.node.prepareErr = nil, nil, nil
				f.node.mu.Unlock()
				client = f.putMember(target, added)
				if tc.kept {
					f.node.stopOnce = &nodes.CallError{Kind: nodes.FailTimeout, Operation: "stopNodeSession"}
					f.node.holds(added, target, 40)
				}
			}
			if tc.holdsNew {
				f.node.holds(added, target, 40)
				f.node.onStatus = move
			} else {
				f.node.onPrepare = move
			}
			if tc.refuse {
				f.node.prepareErr = busy
			}
			f.attempt(added)
			waitFor(t, "the attempt for the new membership", func() bool {
				statuses, _, _, _ := f.node.calls()
				_, prepared := f.app.sessions.PreparedAt(uuid.MustParse(target), store.UUIDOf(added))
				return statuses == 2 && (prepared || tc.holdsNew)
			})
			cancel()
			f.rj.Wait()

			_, prepares, stops, _ := f.node.calls()
			if len(stops) != tc.stops || slices.ContainsFunc(stops, func(s stopCall) bool { return s.session != f.sid }) {
				t.Errorf("stops = %+v, want %d of the old session", stops, tc.stops)
			}
			if len(prepares) != tc.prepare {
				t.Fatalf("prepares = %+v, want %d", prepares, tc.prepare)
			}
			if tc.prepare > 0 {
				if p := prepares[len(prepares)-1]; p.Session.SessionId != uuid.MustParse(target) || p.Transport.MediaClientId != client {
					t.Errorf("last prepare = %+v, want session %s and client %s", p, target, client)
				}
			}
			if st := f.state(target).members[added]; st != "starting" {
				t.Errorf("the new membership is %s, want starting", st)
			}
			if _, ok := f.app.sessions.PreparedAt(f.sid, store.UUIDOf(added)); ok && !tc.back {
				t.Error("the overtaken prepare was recorded for the session the speaker left")
			}
		})
	}
}

// startWithoutSweep runs a Rejoiner whose sweep does not come within the test:
// only an attempt itself can start the next one. The test may cancel it early.
func (f *rejoinFixture) startWithoutSweep(t *testing.T) context.CancelFunc {
	f.rj = jobs.NewRejoiner(jobs.RejoinOptions{
		Pool: f.pool, RuntimeID: f.app.runtimeID, Caller: f.node, PlaybackSessions: f.app.sessions,
		Liveness: f.app.liveness, Events: f.app.events, Interval: time.Hour, Logger: discard(),
	})
	ctx, cancel := context.WithCancel(t.Context())
	f.rj.Start(ctx)
	t.Cleanup(func() { cancel(); f.rj.Wait() })
	return cancel
}

// Verifies: FR-AUDIO-010 (a master volume stored while a speaker joins
// reaches its node although the answer of the prepare was lost)
func TestRejoinSendsLevelAfterLostAnswerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	added := f.speaker("Barn", pgtype.UUID{})
	f.putMember(f.s.ID, added)
	f.startWithoutSweep(t)
	f.node.prepareErr = &nodes.CallError{Kind: nodes.FailTimeout, Operation: "prepareNodeSession"}
	f.node.onPrepare = func() {
		f.rdb.exec(`UPDATE playback_sessions SET master_volume = 50 WHERE id = $1`, f.sessionPG)
		f.node.holds(added, f.s.ID, 40)
	}
	f.rj.Trigger(store.UUIDOf(added))
	waitFor(t, "the level 40 x 50 % at the node", func() bool {
		_, _, _, volumes := f.node.calls()
		return len(volumes) > 0 && volumes[len(volumes)-1].Volume == 20
	})
}

// Verifies: FR-PLAY-013 and FR-PLAY-012 (when the recheck after a prepare
// fails, so that nothing is undone, the next attempt stops the node of a
// member that left and came back before it prepares it, and leaves the node of
// an unchanged member alone)
func TestRejoinAfterUnsettledPrepareWithPostgreSQL(t *testing.T) {
	t.Parallel()
	for _, back := range []bool{true, false} {
		t.Run(fmt.Sprintf("back %t", back), func(t *testing.T) {
			f := newRejoinFixture(t)
			added := f.speaker("Barn", pgtype.UUID{})
			client := f.putMember(f.s.ID, added)
			var transport string
			f.node.onPrepare = func() {
				f.node.mu.Lock()
				f.node.onPrepare = nil
				f.node.mu.Unlock()
				if err := f.pool.QueryRow(t.Context(), `SELECT transport::text FROM playback_sessions WHERE id = $1`, f.sessionPG).Scan(&transport); err != nil {
					t.Error(err)
				}
				f.rdb.exec(`UPDATE playback_sessions SET transport = '[]' WHERE id = $1`, f.sessionPG)
			}
			f.attempt(added)
			f.rdb.exec(`UPDATE playback_sessions SET transport = $2::jsonb WHERE id = $1`, f.sessionPG, transport)
			f.node.holds(added, f.s.ID, 40)
			want := 0
			if back {
				client, want = f.putMember(f.s.ID, added), 1
			}
			f.attempt(added)
			f.attempt(added) // the record is gone: nothing more to stop
			_, prepares, stops, _ := f.node.calls()
			if len(stops) != want || len(prepares) != 1+want || prepares[len(prepares)-1].Transport.MediaClientId != client {
				t.Errorf("prepares = %+v, stops = %+v; want %d more of each, the last with client %s", prepares, stops, want, client)
			}
		})
	}
}
