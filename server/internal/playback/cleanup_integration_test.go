//go:build integration

package playback

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

// cleanupNodes is a node fake for the old-runtime cleanup: per speaker an
// error to answer or a block until the call's bound ends; it records every
// stop with its session ID.
type cleanupNodes struct {
	timeout time.Duration
	mu      sync.Mutex
	fail    map[uuid.UUID]error
	block   map[uuid.UUID]bool
	stops   []string // "session/speaker"
	// blocked counts the blocked calls in flight; maxBlocked is its peak, so
	// a test can tell one shared fan-out from calls made one after another.
	blocked, maxBlocked int
}

func (f *cleanupNodes) Timeout() time.Duration { return f.timeout }

func (f *cleanupNodes) GetStatus(context.Context, nodes.Target) (nodeapi.NodeStatus, error) {
	return nodeapi.NodeStatus{Paired: true}, nil
}

func (f *cleanupNodes) ListOutputs(context.Context, nodes.Target) (nodes.Outputs, error) {
	return nodes.Outputs{}, nil
}

func (f *cleanupNodes) PrepareSession(context.Context, nodes.Target, nodeapi.PrepareSessionRequest) (nodeapi.LocalSession, error) {
	return nodeapi.LocalSession{}, nil
}

func (f *cleanupNodes) StopSession(ctx context.Context, t nodes.Target, session uuid.UUID, _ *int) (nodeapi.StopSessionResult, error) {
	f.mu.Lock()
	f.stops = append(f.stops, session.String()+"/"+t.SpeakerID.String())
	block, err := f.block[t.SpeakerID], f.fail[t.SpeakerID]
	if block {
		f.blocked++
		f.maxBlocked = max(f.maxBlocked, f.blocked)
	}
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		f.mu.Lock()
		f.blocked--
		f.mu.Unlock()
		return nodeapi.StopSessionResult{}, &nodes.CallError{Kind: nodes.FailTimeout, Err: ctx.Err()}
	}
	return nodeapi.StopSessionResult{}, err
}

func (f *cleanupNodes) takeStops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.stops
	f.stops = nil
	slices.Sort(s)
	return s
}

type cleanupDB struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (d cleanupDB) speaker(name string) pgtype.UUID {
	d.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	var id pgtype.UUID
	if err := d.pool.QueryRow(d.t.Context(), `
		INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, adopted_at, updated_at)
		VALUES (uuidv7(), $1, 'adopted', '192.0.2.10', 8445, $2, now(), now())
		RETURNING id`, "sha256:"+hex.EncodeToString(b), name).Scan(&id); err != nil {
		d.t.Fatal(err)
	}
	return id
}

// session stores a session of runtime with origin speaker origin and the
// given members; it returns the session ID or the insert error.
func (d cleanupDB) session(runtime, origin pgtype.UUID, members ...pgtype.UUID) (pgtype.UUID, error) {
	ctx := d.t.Context()
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return pgtype.UUID{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at)
		VALUES (uuidv7(), $1, 1, $2, 'file', 'Session', 'active', 'connected', 'server', now())
		RETURNING id`, runtime, origin).Scan(&id); err != nil {
		return pgtype.UUID{}, err
	}
	for _, m := range members {
		if _, err := tx.Exec(ctx, `INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at) VALUES ($1, $2, 'playing', 50, 'speaker', $2, now())`, id, m); err != nil {
			return pgtype.UUID{}, err
		}
	}
	return id, tx.Commit(ctx)
}

func (d cleanupDB) mustSession(runtime, origin pgtype.UUID, members ...pgtype.UUID) pgtype.UUID {
	d.t.Helper()
	id, err := d.session(runtime, origin, members...)
	if err != nil {
		d.t.Fatal(err)
	}
	return id
}

// state is a session's lifecycle and incarnation; found false when the row
// is gone.
func (d cleanupDB) state(id pgtype.UUID) (lifecycle string, incarnation int64, found bool) {
	d.t.Helper()
	err := d.pool.QueryRow(d.t.Context(), `SELECT lifecycle, incarnation FROM playback_sessions WHERE id = $1`, id).Scan(&lifecycle, &incarnation)
	if err != nil {
		return "", 0, false
	}
	return lifecycle, incarnation, true
}

// members lists "speaker=status" of a session's members, sorted.
func (d cleanupDB) members(id pgtype.UUID) []string {
	d.t.Helper()
	rows, err := d.pool.Query(d.t.Context(), `SELECT speaker_id, member_status FROM session_members WHERE session_id = $1`, id)
	if err != nil {
		d.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s pgtype.UUID
		var status string
		if err := rows.Scan(&s, &status); err != nil {
			d.t.Fatal(err)
		}
		out = append(out, uid(s)+"="+status)
	}
	slices.Sort(out)
	return out
}

func uid(id pgtype.UUID) string { return uuid.UUID(id.Bytes).String() }

func stopOf(session, speaker pgtype.UUID) string { return uid(session) + "/" + uid(speaker) }

func newRuntime(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := NewRuntimeID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Verifies: FR-PLAY-011 (Backend restart: old sessions end rather than being
// resurrected; every automatic end follows FR-PLAY-002, including its
// reachable-refusal retention), NFR-PLAY-001 (unreachable cleanup releases
// the reservation; the cleanup is bounded by one node-call limit),
// FR-PLAY-002 (the old sessions' media is left to the start sweep, ADR 0073),
// FR-PLAY-012 (no rejoin after backend-runtime replacement: the old
// session's rows, and with them any authority the old runtime gave, are gone)
func TestEndOldRuntimeSessionsWithPostgreSQL(t *testing.T) {
	pool := storetest.MigratedPool(t)
	d := cleanupDB{t: t, pool: pool}
	deck, porch, hall, attic, den := d.speaker("Deck"), d.speaker("Porch"), d.speaker("Hall"), d.speaker("Attic"), d.speaker("Den")
	before, current := newRuntime(t), newRuntime(t)

	confirmed := d.mustSession(before, deck, deck)           // its node confirms
	unreachable := d.mustSession(before, porch, porch, hall) // Porch confirms, Hall never answers
	refused := d.mustSession(before, attic, attic)           // Attic answers its documented 500
	ours := d.mustSession(current, den, den)                 // this runtime's: untouched
	cave := d.speaker("Cave")
	second := d.mustSession(before, cave, cave) // a second old session with a node that never answers

	nodeFake := &cleanupNodes{
		timeout: time.Second,
		block:   map[uuid.UUID]bool{hall.Bytes: true, cave.Bytes: true},
		fail: map[uuid.UUID]error{attic.Bytes: &nodes.CallError{
			Kind: nodes.FailNodeError, Operation: "stopNodeSession", Status: http.StatusInternalServerError, Code: "cleanup_failed",
		}},
	}
	// The old sessions' media is not released here: the audio manager's
	// start sweep covers it (FEAT-040.8r D-4), so the cleanup never waits on
	// snapserver (CleanupOptions has no media at all).
	res, err := EndOldRuntimeSessions(t.Context(), CleanupOptions{Pool: pool, Nodes: nodeFake, RuntimeID: current})
	if err != nil {
		t.Fatalf("cleanup error: %v", err)
	}
	if res != (CleanupResult{Deleted: 3, Retained: 1}) {
		t.Errorf("result = %+v, want 3 deleted, 1 retained", res)
	}
	// One stop per member of every old session, all in one parallel
	// fan-out: two blocked nodes in two sessions hold the cleanup for one
	// node-call limit together, not one each. Checked by both blocked calls
	// being in flight at once, not by wall time, which includes the database
	// steps and fails under load (TI-010).
	want := []string{stopOf(confirmed, deck), stopOf(unreachable, porch), stopOf(unreachable, hall), stopOf(refused, attic), stopOf(second, cave)}
	slices.Sort(want)
	if got := nodeFake.takeStops(); !slices.Equal(got, want) {
		t.Errorf("stops = %v, want %v", got, want)
	}
	nodeFake.mu.Lock()
	peak := nodeFake.maxBlocked
	nodeFake.mu.Unlock()
	if peak != 2 {
		t.Errorf("blocked stops in flight at once = %d, want 2: one shared fan-out across the old sessions", peak)
	}

	for _, id := range []pgtype.UUID{confirmed, unreachable, second} {
		if _, _, found := d.state(id); found {
			t.Errorf("old session %s still stored", uid(id))
		}
		if m := d.members(id); len(m) != 0 {
			t.Errorf("old session %s still holds members %v", uid(id), m)
		}
	}
	// The refusing member stays reserved in the terminal session; its
	// incarnation moved on, so no old authority can be renewed.
	if lc, inc, found := d.state(refused); !found || lc != "stopping" || inc <= 1 {
		t.Errorf("refused session = %q incarnation %d found %v, want stopping with a new incarnation", lc, inc, found)
	}
	if got, want := d.members(refused), []string{uid(attic) + "=stop_unconfirmed"}; !slices.Equal(got, want) {
		t.Errorf("refused session members = %v, want %v", got, want)
	}
	// This runtime's session is untouched.
	if lc, inc, found := d.state(ours); !found || lc != "active" || inc != 1 {
		t.Errorf("current session = %q incarnation %d found %v, want active 1", lc, inc, found)
	}
	if got, want := d.members(ours), []string{uid(den) + "=playing"}; !slices.Equal(got, want) {
		t.Errorf("current session members = %v, want %v", got, want)
	}

	// The freed speakers can start a new session; the refusing one is still
	// reserved (UNIQUE session_members.speaker_id).
	if _, err := d.session(current, deck, deck, porch, hall); err != nil {
		t.Errorf("new session on the freed speakers: %v", err)
	}
	if _, err := d.session(current, attic, attic); err == nil {
		t.Error("a new session reserved the speaker that refused cleanup")
	}

	// The next start retries the retained session (its node now confirms)
	// and ends the sessions of the runtime before it.
	nodeFake.mu.Lock()
	nodeFake.fail = nil
	nodeFake.mu.Unlock()
	res, err = EndOldRuntimeSessions(t.Context(), CleanupOptions{Pool: pool, Nodes: nodeFake, RuntimeID: newRuntime(t)})
	if err != nil {
		t.Fatalf("second cleanup error: %v", err)
	}
	if res != (CleanupResult{Deleted: 3}) {
		t.Errorf("second result = %+v, want 3 deleted", res)
	}
	var left int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM playback_sessions`).Scan(&left); err != nil || left != 0 {
		t.Errorf("sessions left = %d, %v", left, err)
	}
}
