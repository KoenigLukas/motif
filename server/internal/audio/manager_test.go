package audio

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

const (
	clientA = "0123456789abcdef0123456789abcdef"
	clientB = "fedcba9876543210fedcba9876543210"
	foreign = "ffffffffffffffffffffffffffffffff"
)

func newTestManager(t *testing.T) (*Manager, *fakeSnap) {
	t.Helper()
	f, c := newFakeSnap(t)
	m := NewManager(c, config.Audio{FIFODir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	m.FastPoll, m.SlowPoll = 5*time.Millisecond, 20*time.Millisecond
	return m, f
}

// started is a manager past its version check and start sweep.
func started(t *testing.T) (*Manager, *fakeSnap) {
	t.Helper()
	m, f := newTestManager(t)
	if err := m.startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Ready(); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	return m, f
}

func wantCalls(t *testing.T, f *fakeSnap, want ...string) {
	t.Helper()
	if got := f.takeCalls(); !reflect.DeepEqual(got, want) {
		t.Errorf("snapserver calls\n got %q\nwant %q", got, want)
	}
}

func addSession(t *testing.T, m *Manager, id string, members map[string]Member) {
	t.Helper()
	if err := m.AddSession(context.Background(), id, members); err != nil {
		t.Fatal(err)
	}
}

// Verifies: CON-AUDIO-001 (start sweep), ADR 0073 point 7
func TestStartSweep(t *testing.T) {
	m, f := newTestManager(t)
	dir := m.cfg.FIFODir
	for _, n := range []string{"session-old1", "session-old2", "decoder.sock", "other"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.addStreamDirect("session-old1")
	f.addStreamDirect("radio")
	f.connect(clientA)
	f.connect(foreign)
	f.mu.Lock()
	f.groups[0].stream = "session-old1"
	f.mu.Unlock()
	f.disconnect(foreign)

	if err := m.Ready(); err == nil {
		t.Fatal("ready before start")
	}
	if err := m.startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Ready(); err != nil {
		t.Fatalf("Ready = %v", err)
	}
	wantCalls(t, f,
		"Group.SetStream g-"+clientA+" lobby",
		"Server.DeleteClient "+clientA,
		"Server.DeleteClient "+foreign,
		"Stream.RemoveStream session-old1",
		"Stream.RemoveStream radio",
	)
	if !f.hasStream(LobbyStream) || f.hasStream("radio") || f.hasClient(clientA) {
		t.Error("sweep left state behind")
	}
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if !reflect.DeepEqual(left, []string{"decoder.sock", "other"}) {
		t.Errorf("files left = %v", left)
	}
}

// Verifies: CON-AUDIO-001 (version mismatch refuses sessions, no sweep)
func TestStartVersionMismatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		down    bool
		want    string
	}{
		{"mismatch", "0.30.0", false, `version "0.30.0"`},
		{"unreachable", "0.31.0", true, "unreachable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f := newTestManager(t)
			f.version, f.down = tc.version, tc.down
			f.addStreamDirect("session-old")
			fifo := filepath.Join(m.cfg.FIFODir, "session-old")
			if err := os.WriteFile(fifo, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- m.Start(ctx) }()
			waitFor(t, func() bool { e := m.Ready(); return e != nil && strings.Contains(e.Error(), tc.want) })
			if err := m.AddSession(context.Background(), "s1", nil); err == nil {
				t.Error("AddSession accepted while not ready")
			}
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Start = %v", err)
			}
			wantCalls(t, f)
			if _, err := os.Stat(fifo); err != nil {
				t.Errorf("FIFO swept despite mismatch: %v", err)
			}
		})
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Verifies: NFR-AUDIO-005 (volume before audio), IR-AUDIO-002, ADR 0071
func TestAdmissionOrder(t *testing.T) {
	m, f := started(t)
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 35, Muted: true}})
	wantCalls(t, f, "Stream.AddStream session-s1")
	if m.Admitted("s1", "sp1") {
		t.Fatal("admitted before reconcile")
	}
	m.reconcile(context.Background())
	wantCalls(t, f,
		"Client.SetVolume "+clientA+" 35 true",
		"Group.SetStream g-"+clientA+" session-s1",
	)
	if !m.Admitted("s1", "sp1") {
		t.Error("not admitted")
	}
	// A further reconcile changes nothing.
	m.reconcile(context.Background())
	wantCalls(t, f)
}

// Verifies: NFR-AUDIO-005 (the server sets the session volume again before a
// reconnecting client plays: lobby, then Client.SetVolume, then the session)
func TestVolumeCorrectedBeforePlay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		percent int
		muted   bool
	}{
		{"reports 100, reconnects within one poll", 100, false},
		{"reports mute", 40, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f := started(t)
			ctx := context.Background()
			f.connect(clientA)
			addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 40}})
			m.reconcile(ctx)
			f.takeCalls()
			// No poll sees the disconnect: snapserver keeps the group on the session.
			f.disconnect(clientA)
			f.clientSetsVolume(clientA, tc.percent, tc.muted)
			f.connect(clientA)
			m.reconcile(ctx)
			wantCalls(t, f,
				"Group.SetStream g-"+clientA+" lobby",
				"Client.SetVolume "+clientA+" 40 false",
				"Group.SetStream g-"+clientA+" session-s1",
			)
			if p, mu := f.volume(clientA); p != 40 || mu || f.groupStream(clientA) != "session-s1" || !m.Admitted("s1", "sp1") {
				t.Errorf("volume %d %t on %q", p, mu, f.groupStream(clientA))
			}
			m.reconcile(ctx)
			wantCalls(t, f)
			// While held the client is in lobby: only the volume is set.
			if _, err := m.Hold(ctx, "s1"); err != nil {
				t.Fatal(err)
			}
			f.takeCalls()
			f.clientSetsVolume(clientA, tc.percent, tc.muted)
			m.reconcile(ctx)
			wantCalls(t, f, "Client.SetVolume "+clientA+" 40 false")
			if f.groupStream(clientA) != LobbyStream {
				t.Error("held client left lobby")
			}
		})
	}
}

// Verifies: NFR-AUDIO-005, CON-AUDIO-001 (a member is admitted only in a group
// of its own; no other client hears its session)
func TestSharedGroupSplit(t *testing.T) {
	t.Run("foreign client joins a member's group", func(t *testing.T) {
		m, f := started(t)
		ctx := context.Background()
		f.connect(clientA)
		addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 30}})
		m.reconcile(ctx)
		f.takeCalls()
		f.joinGroup(foreign, clientA)
		m.reconcile(ctx)
		wantCalls(t, f,
			"Group.SetStream g-"+clientA+" lobby",
			"Group.SetClients g-"+clientA+" "+clientA,
			"Client.SetVolume "+clientA+" 30 false",
			"Group.SetStream g-"+clientA+" session-s1",
		)
		if f.groupStream(foreign) != LobbyStream || f.groupStream(clientA) != "session-s1" || !m.Admitted("s1", "sp1") {
			t.Errorf("foreign on %q, member on %q", f.groupStream(foreign), f.groupStream(clientA))
		}
		m.reconcile(ctx)
		wantCalls(t, f)
	})
	t.Run("members of two sessions in one group", func(t *testing.T) {
		m, f := started(t)
		ctx := context.Background()
		f.connect(clientA)
		f.joinGroup(clientB, clientA)
		addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 10}})
		addSession(t, m, "s2", map[string]Member{"sp2": {MediaClientID: clientB, VolumePercent: 20}})
		f.takeCalls()
		m.reconcile(ctx)
		m.reconcile(ctx)
		wantCalls(t, f,
			"Group.SetClients g-"+clientA+" "+clientA,
			"Client.SetVolume "+clientA+" 10 false",
			"Group.SetStream g-"+clientA+" session-s1",
			"Client.SetVolume "+clientB+" 20 false",
			"Group.SetStream g-new-"+clientB+" session-s2",
		)
	})
	t.Run("resume leaves a shared group in lobby", func(t *testing.T) {
		m, f := started(t)
		ctx := context.Background()
		f.connect(clientA)
		addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}})
		m.reconcile(ctx)
		hold, err := m.Hold(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		f.joinGroup(foreign, clientA)
		f.takeCalls()
		if err := m.Resume(ctx, "s1", hold); err != nil {
			t.Fatal(err)
		}
		wantCalls(t, f)
		m.reconcile(ctx)
		wantCalls(t, f,
			"Group.SetClients g-"+clientA+" "+clientA,
			"Client.SetVolume "+clientA+" 0 false",
			"Group.SetStream g-"+clientA+" session-s1",
		)
		if f.groupStream(foreign) != LobbyStream {
			t.Error("foreign client hears the session")
		}
	})
}

// Verifies: CON-AUDIO-001 (an unknown client receives silence; records it did not issue are deleted)
func TestForeignClient(t *testing.T) {
	m, f := started(t)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}})
	f.connect(foreign)
	f.mu.Lock()
	f.groups[0].stream = "session-s1" // someone moved it onto the session
	f.mu.Unlock()
	f.takeCalls()
	m.reconcile(context.Background())
	wantCalls(t, f, "Group.SetStream g-"+foreign+" lobby")
	m.reconcile(context.Background())
	wantCalls(t, f)
	f.disconnect(foreign)
	m.reconcile(context.Background())
	wantCalls(t, f, "Server.DeleteClient "+foreign)
	if f.hasClient(foreign) {
		t.Error("foreign client kept")
	}
	// A registered client that disconnects is kept and re-admitted on reconnect.
	f.connect(clientA)
	m.reconcile(context.Background())
	f.disconnect(clientA)
	f.takeCalls()
	m.reconcile(context.Background())
	wantCalls(t, f, "Group.SetStream g-"+clientA+" lobby")
	if m.Admitted("s1", "sp1") || !f.hasClient(clientA) {
		t.Error("disconnected member still admitted or deleted")
	}
	f.connect(clientA)
	m.reconcile(context.Background())
	wantCalls(t, f, "Client.SetVolume "+clientA+" 0 false", "Group.SetStream g-"+clientA+" session-s1")
}

// Verifies: NFR-AUDIO-002, NFR-AUTH-003 (the reconcile neither deletes nor
// logs a media path test's client; its test deletes the record, and a session
// goes on beside it)
func TestMediaPathTestClient(t *testing.T) {
	m, f := started(t)
	var logs bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}})
	f.connect(clientA)
	m.reconcile(t.Context())
	f.takeCalls()

	m.BeginTest(foreign)
	want := func(what string, w TestStatus) {
		t.Helper()
		if got, err := m.TestStatus(t.Context(), foreign); err != nil || got != w {
			t.Errorf("%s: %+v, %v, want %+v", what, got, err, w)
		}
	}
	want("before it connects", TestStatus{Version: RequiredVersion})
	f.connect(foreign)
	m.reconcile(t.Context())
	want("connected", TestStatus{Version: RequiredVersion, Connected: true})
	wantCalls(t, f)
	f.mu.Lock()
	f.groups[1].stream = "session-s1" // someone moved it onto the session
	f.mu.Unlock()
	m.reconcile(t.Context())
	wantCalls(t, f, "Group.SetStream g-"+foreign+" lobby")
	f.disconnect(foreign)
	m.reconcile(t.Context())
	want("disconnected", TestStatus{Version: RequiredVersion})
	wantCalls(t, f)
	for range 2 { // the second time snapserver no longer knows it
		if err := m.EndTest(t.Context(), foreign); err != nil {
			t.Fatal(err)
		}
	}
	m.reconcile(t.Context())
	if f.hasClient(foreign) || f.groupStream(clientA) != "session-s1" {
		t.Errorf("test client kept %t, session on %q", f.hasClient(foreign), f.groupStream(clientA))
	}
	if strings.Contains(logs.String(), foreign) {
		t.Errorf("the test's ID was logged:\n%s", logs.String())
	}
	// A record left behind (snapserver failed at the end of the test) is an
	// unknown client's again.
	f.connect(foreign)
	f.disconnect(foreign)
	f.takeCalls()
	m.reconcile(t.Context())
	wantCalls(t, f, "Server.DeleteClient "+foreign)
}

// Verifies: ADR 0073 point 6 (controls hop to lobby first)
func TestHoldResume(t *testing.T) {
	m, f := started(t)
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 50}, "sp2": {MediaClientID: clientB}})
	m.reconcile(context.Background())
	f.takeCalls()
	ctx := context.Background()
	hold, err := m.Hold(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientA+" lobby")
	m.reconcile(ctx)
	wantCalls(t, f)
	// A member that connects while held is admitted to lobby.
	f.connect(clientB)
	m.reconcile(ctx)
	wantCalls(t, f, "Client.SetVolume "+clientB+" 0 false")
	if !m.Admitted("s1", "sp2") || f.groupStream(clientB) != LobbyStream {
		t.Error("held member not parked in lobby")
	}
	// A held client that reconnects stays in lobby.
	f.disconnect(clientA)
	m.reconcile(ctx)
	f.connect(clientA)
	m.reconcile(ctx)
	f.takeCalls()
	if f.groupStream(clientA) != LobbyStream {
		t.Error("reconnecting held client left lobby")
	}
	if err := m.Resume(ctx, "s1", hold); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Group.SetStream g-"+clientA+" session-s1", "Group.SetStream g-"+clientB+" session-s1")
	if _, err := m.Hold(ctx, "nope"); err == nil {
		t.Error("Hold of unknown session succeeded")
	}
}

// Verifies: FR-PLAY-002 (release on ending), CON-AUDIO-001 (lobby before delete)
func TestRemoveSession(t *testing.T) {
	m, f := started(t)
	ctx := context.Background()
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}, "sp2": {MediaClientID: clientB}})
	m.reconcile(ctx)
	fifo := m.FIFOPath("s1")
	if err := os.WriteFile(fifo, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	if err := m.RemoveSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f,
		"Group.SetStream g-"+clientA+" lobby",
		"Server.DeleteClient "+clientA,
		"Server.DeleteClient "+clientB,
		"Stream.RemoveStream session-s1",
	)
	if _, err := os.Stat(fifo); !os.IsNotExist(err) {
		t.Errorf("FIFO kept: %v", err)
	}
	if m.Admitted("s1", "sp1") || f.hasStream("session-s1") {
		t.Error("session kept")
	}
	// Idempotent: the session is no longer registered, so no snapserver call.
	if err := m.RemoveSession(ctx, "s1"); err != nil {
		t.Fatalf("second RemoveSession = %v", err)
	}
	wantCalls(t, f)
}

// Verifies: CON-AUDIO-001 (the engine restarts: streams added again, members admitted again)
func TestEngineRestart(t *testing.T) {
	m, f := started(t)
	ctx := context.Background()
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 70}})
	m.reconcile(ctx)
	f.restart()
	f.connect(clientA) // reconnects before the next poll, on lobby
	f.takeCalls()
	m.reconcile(ctx)
	wantCalls(t, f,
		"Stream.AddStream session-s1",
		"Client.SetVolume "+clientA+" 70 false",
		"Group.SetStream g-"+clientA+" session-s1",
	)
	if !m.Admitted("s1", "sp1") || f.groupStream(clientA) != "session-s1" {
		t.Error("not admitted again after restart")
	}
}

// Verifies: NFR-AUDIO-005, ADR 0071 (volume through snapserver)
func TestSetVolume(t *testing.T) {
	m, f := started(t)
	ctx := context.Background()
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 10}})
	f.takeCalls()
	// Not connected: remembered, applied at admission.
	if err := m.SetVolume(ctx, "s1", "sp1", 45, true); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f)
	f.connect(clientA)
	m.reconcile(ctx)
	wantCalls(t, f, "Client.SetVolume "+clientA+" 45 true", "Group.SetStream g-"+clientA+" session-s1")
	// Connected: applied at once.
	if err := m.SetVolume(ctx, "s1", "sp1", 80, false); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "Client.SetVolume "+clientA+" 80 false")
	if p, mu := f.volume(clientA); p != 80 || mu {
		t.Errorf("volume %d %t", p, mu)
	}
	if err := m.SetVolume(ctx, "s1", "nobody", 1, false); err == nil {
		t.Error("SetVolume for an unknown member succeeded")
	}
}

// Verifies: FR-AUDIO-003 (BUG-164: the first song waits for the speakers of its
// session, but not for one that does not come)
func TestJoinedWaitsForTheSpeakers(t *testing.T) {
	for _, tc := range []struct {
		name      string
		connected []string
		after     time.Duration // of the second look
		want      [2]bool
	}{
		{"both are there", []string{clientA, clientB}, 0, [2]bool{true, true}},
		{"one is missing", []string{clientA}, joinSpread, [2]bool{false, true}},
		{"nobody has come yet", nil, joinWait - time.Millisecond, [2]bool{false, false}},
		{"nobody comes", nil, joinWait, [2]bool{false, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f := started(t)
			now := time.Now()
			m.now = func() time.Time { return now }
			for _, c := range tc.connected {
				f.connect(c)
			}
			addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}, "sp2": {MediaClientID: clientB}})
			for look, want := range tc.want {
				now = now.Add(time.Duration(look) * tc.after)
				m.reconcile(context.Background())
				got := false
				select {
				case <-m.Joined("s1"):
					got = true
				default:
				}
				if got != want {
					t.Errorf("look %d: joined = %v, want %v", look, got, want)
				}
			}
		})
	}
	m, _ := started(t)
	if m.Joined("unknown") != nil {
		t.Error("an unknown session has speakers to wait for")
	}
}

// Verifies: NFR-AUDIO-005 (a speaker that is awaited is looked for often, for a
// bounded time, also after it was lost)
func TestIntervalWhileASpeakerIsAwaited(t *testing.T) {
	m, f := started(t)
	m.FastPoll, m.AdmitPoll = 500*time.Millisecond, 50*time.Millisecond
	now := time.Now()
	m.now = func() time.Time { return now }
	look := func(what string, want time.Duration) {
		t.Helper()
		m.reconcile(context.Background())
		if got := m.interval(); got != want {
			t.Errorf("%s: next look in %s, want %s", what, got, want)
		}
	}
	look("no session", m.SlowPoll)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}})
	look("not connected yet", m.AdmitPoll)
	now = now.Add(admitWindow)
	look("never connected", m.FastPoll)
	f.connect(clientA)
	look("connected", m.FastPoll)
	now = now.Add(time.Hour)
	f.disconnect(clientA)
	look("lost", m.AdmitPoll)
}

// The manager is safe for concurrent use (run with -race).
func TestConcurrentUse(t *testing.T) {
	m, f := started(t)
	ctx := context.Background()
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA}})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 10 {
				switch (i + j) % 6 {
				case 0:
					m.reconcile(ctx)
				case 1:
					_ = m.SetVolume(ctx, "s1", "sp1", j, false)
				case 2:
					_, _ = m.Hold(ctx, "s1")
				case 3:
					_ = m.Resume(ctx, "s1", HoldID(j))
				case 4:
					_ = m.AddMembers("s1", map[string]Member{"sp2": {MediaClientID: clientB}})
				case 5:
					_ = m.RemoveMembers(ctx, "s1", map[string]string{"sp2": clientB})
				}
				_ = m.Admitted("s1", "sp1")
				_ = m.interval()
			}
		}()
	}
	wg.Wait()
}

// lockedBuffer is a log sink safe for concurrent writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Verifies: NFR-OPS-004 (a panic in the reconcile loop is logged and the
// manager restarts without a second start sweep: the live session keeps its
// stream and its admitted client)
func TestStartRestartSkipsSweep(t *testing.T) {
	m, f := newTestManager(t)
	var logs lockedBuffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		supervise.Loop(ctx, log, "audio manager", func(ctx context.Context) { _ = m.Start(ctx) })
	}()
	until := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	until("the start sweep", func() bool { return m.Ready() == nil })
	f.connect(clientA)
	addSession(t, m, "s1", map[string]Member{"sp1": {MediaClientID: clientA, VolumePercent: 35}})
	until("admission", func() bool { return m.Admitted("s1", "sp1") })
	f.takeCalls()

	m.mu.Lock()
	m.sessions["broken"] = nil // the next reconcile panics while it holds mu
	m.mu.Unlock()
	m.poke()
	until("a panic, a restart and a second panic", func() bool {
		return strings.Count(logs.String(), "background goroutine panicked") >= 2
	})
	m.mu.Lock()
	delete(m.sessions, "broken")
	m.mu.Unlock()
	cancel()
	<-done

	for _, c := range f.takeCalls() {
		if strings.HasPrefix(c, "Server.DeleteClient") || strings.HasPrefix(c, "Stream.RemoveStream") || strings.HasSuffix(c, " lobby") {
			t.Errorf("the restart swept: %q", c)
		}
	}
	if !f.hasStream("session-s1") || !m.Admitted("s1", "sp1") || f.groupStream(clientA) != "session-s1" {
		t.Error("the live session lost its stream or client")
	}
}
