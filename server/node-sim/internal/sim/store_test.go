package sim

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// syncBuffer is a log sink safe for the node goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newStoreManager(t *testing.T, f *fakeServer, dir string, log *slog.Logger) (*Manager, error) {
	t.Helper()
	m, err := NewManager(ManagerConfig{ServerURL: f.srv.URL, IntervalUnit: 200 * time.Millisecond, NodeAPIPortBase: -1, StateDir: dir, Logger: log})
	if err == nil {
		t.Cleanup(m.Close)
	}
	return m, err
}

func mustStoreManager(t *testing.T, f *fakeServer, dir string) *Manager {
	t.Helper()
	m, err := newStoreManager(t, f, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func readRec(t *testing.T, dir, id string) nodeRecord {
	t.Helper()
	r, err := readRecord(filepath.Join(dir, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Verifies: FR-DISC-002, FR-DISC-003, D-028 (FEAT-019: an adopted node comes
// back after a restart with its key, credential and port, and needs no new
// adoption)
func TestStateSurvivesRestart(t *testing.T) {
	f := newFakeServer(t)
	f.set(func() { f.adoption = "adopted"; f.pairingDone = true })
	// An existing 0755 directory, as a Compose volume from the image has; the
	// manager makes it 0700.
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // the 0755 directory a Compose volume has, on purpose
		t.Fatal(err)
	}
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	m, err := newStoreManager(t, f, dir, log)
	if err != nil {
		t.Fatal(err)
	}
	n := newNodeT(t, m)
	waitFor(t, n, simclient.StateOnline)
	key := f.cert.Load()
	if r := apiCall(t, n, key, "PUT", "/outputs/selected", `{"outputId":"hdmi"}`); r.status != 200 {
		t.Fatalf("select output: %d %s", r.status, r.raw)
	}
	if r := apiCall(t, n, key, "POST", "/volume", `{"volume":42}`); r.status != 200 {
		t.Fatalf("set volume: %d %s", r.status, r.raw)
	}
	before := n.State()
	m.Close()

	if info, err := os.Stat(filepath.Join(dir, n.ID()+".json")); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v, want 0600", info.Mode().Perm())
	}
	if info, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("state dir mode %v, want 0700", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(filepath.Join(dir, n.ID()+".json"))
	if !strings.Contains(string(raw), `"format": 1`) {
		t.Fatalf("no format member: %s", raw)
	}
	registers := f.count("registerNode")

	m2, err := newStoreManager(t, f, dir, log)
	if err != nil {
		t.Fatal(err)
	}
	if !m2.HasNodes() || len(m2.List()) != 1 {
		t.Fatalf("restored %d nodes, want 1", len(m2.List()))
	}
	n2, err := m2.Get(before.SimID)
	if err != nil {
		t.Fatal(err)
	}
	saved := readRec(t, dir, before.SimID)
	// The node's own count: the server counts a request when it arrives, so its
	// count runs ahead and may still take the closed manager's last beat (BUG-081).
	eventually(t, "heartbeats after restore", func() bool { return n2.State().HeartbeatsSent >= 2 })
	st := n2.State()
	if st.Identity != before.Identity || st.SpeakerID != before.SpeakerID || !st.CredentialPresent ||
		st.AdoptionState != "adopted" || !st.PairingComplete || st.ServerFingerprint != f.fingerprint() ||
		st.SelectedOutput != "hdmi" || st.NodeAPIPort != before.NodeAPIPort {
		t.Fatalf("restored state differs:\n got %+v\nwant %+v", st, before)
	}
	if len(st.ReceivedCalls) != 0 || st.PairingCode != nil {
		t.Fatalf("volatile state not reset: %+v", st)
	}
	if got := f.count("registerNode"); got != registers {
		t.Fatalf("registerNode called %d more times after restore", got-registers)
	}
	if r := apiCall(t, n2, key, "GET", "/volume", ""); r.status != 200 || r.body["volume"] != float64(42) {
		t.Fatalf("volume after restore: %d %s", r.status, r.raw)
	}
	// Neither the credential nor the private key reaches the process log.
	if out := logs.String(); strings.Contains(out, saved.Credential) || strings.Contains(out, "PRIVATE KEY") {
		t.Fatal("process log holds the credential or the private key")
	}

	// A new node gets a port that is not one of the restored ones.
	n3 := newNodeT(t, m2)
	if n3.State().NodeAPIPort == st.NodeAPIPort {
		t.Fatal("new node reuses a restored port")
	}
}

// Verifies: FEAT-019 (a corrupt file stops the start, naming the file; leftover temp files go)
func TestCorruptStateFileFailsStart(t *testing.T) {
	f := newFakeServer(t)
	dir := t.TempDir()
	tmp := filepath.Join(dir, "x.json.123.tmp")
	if err := os.WriteFile(tmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := mustStoreManager(t, f, dir)
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("leftover temp file kept")
	}
	n := newNodeT(t, m)
	m.Close()
	bad := filepath.Join(dir, n.ID()+".json")
	if err := os.WriteFile(bad, []byte(`{"format":1,`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newStoreManager(t, f, dir, nil); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("corrupt file: err %v, want one naming %s", err, bad)
	}
	rec := nodeRecord{Format: 2, SimID: n.ID()}
	raw, _ := json.Marshal(rec)
	if err := os.WriteFile(bad, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newStoreManager(t, f, dir, nil); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Fatalf("unknown format: err %v", err)
	}
}
