//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// fakeReconcileCaller answers getNodeStatus with a fixed status and records
// the calls. onStatus, when set, runs inside GetStatus (to block it, or to
// change the database during the node call).
type fakeReconcileCaller struct {
	mu        sync.Mutex
	status    nodeapi.NodeStatus
	statusErr error
	volumeErr error
	stopErr   error
	stops     []stopCall
	onStatus  func()
	statuses  int
	volumes   []nodeapi.VolumeRequest
	targets   []nodes.Target
}

func (c *fakeReconcileCaller) GetStatus(_ context.Context, t nodes.Target) (nodeapi.NodeStatus, error) {
	c.mu.Lock()
	c.statuses++
	c.targets = append(c.targets, t)
	st, err, hook := c.status, c.statusErr, c.onStatus
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	return st, err
}

func (c *fakeReconcileCaller) SetVolume(_ context.Context, t nodes.Target, req nodeapi.VolumeRequest) (nodeapi.NodeVolume, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.volumes = append(c.volumes, req)
	c.targets = append(c.targets, t)
	return nodeapi.NodeVolume{Volume: req.Volume}, c.volumeErr
}

type stopCall struct {
	session uuid.UUID
	idle    *int
}

func (c *fakeReconcileCaller) StopSession(_ context.Context, t nodes.Target, session uuid.UUID, idle *int) (nodeapi.StopSessionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stops = append(c.stops, stopCall{session, idle})
	c.targets = append(c.targets, t)
	if c.stopErr != nil {
		return nodeapi.StopSessionResult{}, c.stopErr
	}
	return nodeapi.StopSessionResult{SessionId: session, Result: nodeapi.Cleared}, nil
}

func (c *fakeReconcileCaller) stopCalls() []stopCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]stopCall(nil), c.stops...)
}

func (c *fakeReconcileCaller) counts() (statuses int, volumes []nodeapi.VolumeRequest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statuses, append([]nodeapi.VolumeRequest(nil), c.volumes...)
}

// syncBuffer is a log sink safe for the reconcile goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// reconcileFixture is a speaker "Deck" (output analog, saved volume 100)
// with bert holding Use on it and erin nothing, and a reconciler with a fake
// node.
type reconcileFixture struct {
	*speakerFixture
	deck   pgtype.UUID
	node   *fakeReconcileCaller
	rec    *jobs.NodeReconciler
	logBuf *syncBuffer
}

func newReconcileFixture(t *testing.T) *reconcileFixture {
	t.Helper()
	f := &reconcileFixture{speakerFixture: newSpeakerFixture(t), logBuf: &syncBuffer{}}
	f.deck = f.rdb.speaker("Deck", "adopted", pgtype.UUID{})
	f.rdb.exec(`UPDATE speakers SET output_method = 'analog' WHERE id = $1`, f.deck)
	f.rdb.speakerGrant(f.bertID, f.deck, false)
	f.node = &fakeReconcileCaller{}
	f.node.status = f.status("analog", 100)
	f.rec = f.reconciler(nil)
	received(f.adminSub)
	received(f.bertSub)
	received(f.erinSub)
	return f
}

// reconciler returns a reconciler of the fixture's server on its fake node
// that hands members of active sessions to rejoin (nil: none).
func (f *reconcileFixture) reconciler(rejoin func(speakerID uuid.UUID)) *jobs.NodeReconciler {
	return jobs.NewNodeReconciler(jobs.ReconcileOptions{
		Pool: f.pool, Caller: f.node, Events: f.app.events, Rejoin: rejoin,
		Logger: slog.New(slog.NewTextHandler(f.logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
}

// status is an idle, paired node status of Deck.
func (f *reconcileFixture) status(output string, volume int) nodeapi.NodeStatus {
	id := uuid.UUID(f.deck.Bytes)
	st := nodeapi.NodeStatus{SpeakerId: &id, Paired: true, Volume: volume}
	if output != "" {
		st.SelectedOutputId = &output
	}
	return st
}

func (f *reconcileFixture) stored() (output *string, updatedAt time.Time) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), `SELECT output_method, updated_at FROM speakers WHERE id = $1`, f.deck).Scan(&output, &updatedAt); err != nil {
		f.t.Fatal(err)
	}
	return output, updatedAt
}

func (f *reconcileFixture) wantOutput(want string) {
	f.t.Helper()
	got, _ := f.stored()
	if got == nil || *got != want {
		f.t.Errorf("output_method = %v, want %s", got, want)
	}
}

func (f *reconcileFixture) noEvents() {
	f.t.Helper()
	expect(f.t, "anna", f.adminSub)
	expect(f.t, "bert", f.bertSub)
	expect(f.t, "erin", f.erinSub)
}

func (f *reconcileFixture) run() { f.rec.ReconcileNow(f.t.Context(), uuid.UUID(f.deck.Bytes)) }

// Verifies: FR-PLAY-008 (the output the node reports on its return is the
// stored selection: output_method follows selectedOutputId and the speaker's
// audience gets speaker changed; an equal output changes nothing and
// publishes nothing), ADR 0075 point 6 (the node wins the output)
func TestNodeReconcileOutputFollowsNodeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newReconcileFixture(t)
	f.node.status = f.status("hdmi", 100)
	f.run()
	f.wantOutput("hdmi")
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeaker, f.deck))
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeaker, f.deck))
	expect(t, "erin", f.erinSub)
	if _, v := f.node.counts(); len(v) != 0 {
		t.Errorf("setNodeVolume sent %v with equal volumes", v)
	}
	if tg := f.node.targets[0]; tg.Address.String() != "192.0.2.10" || tg.Port != 7443 || tg.SpeakerID != uuid.UUID(f.deck.Bytes) {
		t.Errorf("target = %+v, want the recorded address and port", tg)
	}

	// The same output again: no update, no event.
	_, before := f.stored()
	f.run()
	f.wantOutput("hdmi")
	if _, after := f.stored(); !after.Equal(before) {
		t.Errorf("updated_at moved from %v to %v for an equal output", before, after)
	}
	f.noEvents()

	// A node without a selection: output_method follows to null.
	f.node.status = f.status("", 100)
	f.run()
	if got, _ := f.stored(); got != nil {
		t.Errorf("output_method = %q, want null", *got)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeaker, f.deck))
	received(f.bertSub)
}

func (f *reconcileFixture) nodeSession(session uuid.UUID) {
	st := f.status("analog", 75)
	st.LocalSession = &nodeapi.LocalSession{Session: common.SessionBinding{SessionId: session, RuntimeId: session, Incarnation: 1}, Role: nodeapi.Output, State: nodeapi.Playing}
	f.node.status = st
}

// Verifies: FR-PLAY-002 (Stop unconfirmed: an unknown node session is stopped
// with the saved volume as idleVolume; a failed stop is logged and retried at
// the next return), NFR-PLAY-001, ADR 0078 point 5
func TestNodeReconcileStopsUnknownSessionWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newReconcileFixture(t)
	f.rdb.exec(`UPDATE speakers SET saved_volume = 40 WHERE id = $1`, f.deck)
	unknown := uuid.MustParse("0190a8c0-0000-7000-8000-0000000000aa")
	f.nodeSession(unknown)

	f.node.stopErr = &nodes.CallError{Kind: nodes.FailNodeError, Operation: "stopNodeSession", Status: 500, Code: "cleanup_failed"}
	f.run()
	if sc := f.node.stopCalls(); len(sc) != 1 || sc[0].idle == nil || *sc[0].idle != 40 {
		t.Fatalf("stops = %+v, want one with idleVolume 40", sc)
	}
	if !strings.Contains(f.logBuf.String(), "operation=stopNodeSession") || !strings.Contains(f.logBuf.String(), "code=cleanup_failed") {
		t.Errorf("failed stop not logged:\n%s", f.logBuf)
	}

	f.node.stopErr = nil // the next return retries
	f.run()
	if sc := f.node.stopCalls(); len(sc) != 2 || sc[1].session != unknown || sc[1].idle == nil || *sc[1].idle != 40 {
		t.Fatalf("stops = %+v, want the retry", sc)
	}
	if _, v := f.node.counts(); len(v) != 0 {
		t.Errorf("setNodeVolume = %v; the stop carries the volume", v)
	}
}

// Verifies: FR-SPKR-004 (a speaker removed during the node call is left
// alone: no update, no event, no volume call)
func TestNodeReconcileRemovedSpeakerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newReconcileFixture(t)
	f.rdb.exec(`UPDATE speakers SET saved_volume = 40 WHERE id = $1`, f.deck)
	f.node.status = f.status("hdmi", 75)
	f.node.onStatus = func() { f.rdb.exec(`DELETE FROM speakers WHERE id = $1`, f.deck) }
	f.run()
	f.noEvents()
	if _, v := f.node.counts(); len(v) != 0 {
		t.Errorf("setNodeVolume = %v for a removed speaker", v)
	}
	// Removed before the run: not even a status call.
	f.node.onStatus = nil
	f.run()
	if n, _ := f.node.counts(); n != 1 {
		t.Errorf("getNodeStatus calls = %d, want 1", n)
	}
}
