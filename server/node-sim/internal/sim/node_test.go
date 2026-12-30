package sim

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const testCred = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" // 43 characters

// fakeServer is a Client API with scripted behavior, served over TLS 1.3.
type fakeServer struct {
	mu          sync.Mutex
	adoption    string // state answered by registerNode
	failBeats   int    // heartbeats still answered 500
	hangBeats   int    // heartbeats still never answered
	logCount    int    // uploadNodeLogs calls received
	logLimit    int    // answer 429 beyond this many calls (0: no limit)
	logScript   []int  // statuses to answer the next uploads with
	logCalls    []logCall
	calls       []string
	identities  map[string]bool
	remoteIPs   []string
	bearers     []string
	codeCount   int
	credCount   int
	pairingDone bool
	auth        authFake   // renewPlaybackAuthority and reportSessionEvent (authority_test.go)
	up          uploadFake // uploadCaptureAudio (capture_test.go)
	covers      coverFake  // uploadBluetoothCover (phone_test.go)

	cert atomic.Pointer[tls.Certificate]
	fp   atomic.Value // current server key fingerprint
	srv  *httptest.Server
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	// By default no authority is granted (500), so a prepared session stays muted.
	f := &fakeServer{adoption: "pending", identities: map[string]bool{}, auth: authFake{status: 500}}
	f.setKey(t)
	// node-sim's requests and the fake's answers must both follow client-api.yaml.
	api := clientapi.HandlerWithOptions(f, clientapi.StdHTTPServerOptions{BaseURL: "/client/v1"})
	f.srv = httptest.NewUnstartedServer(contracttest.Load(t, "client-api.yaml").Handler(t, api, contracttest.Both))
	// Only GetCertificate, so the test can swap the server key at any time.
	f.srv.Listener = tls.NewListener(f.srv.Listener, &tls.Config{
		MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequestClientCert,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return f.cert.Load(), nil
		},
	})
	f.srv.Start()
	f.srv.URL = "https://" + f.srv.Listener.Addr().String()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) setKey(t *testing.T) {
	t.Helper()
	id, err := newIdentity()
	if err != nil {
		t.Fatal(err)
	}
	f.cert.Store(&id.cert)
	f.fp.Store(id.fingerprint)
}

func (f *fakeServer) fingerprint() string { return f.fp.Load().(string) }

func (f *fakeServer) set(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }

func (f *fakeServer) enter(r *http.Request, op string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, op)
	if len(r.TLS.PeerCertificates) > 0 {
		f.identities[fingerprintSPKI(r.TLS.PeerCertificates[0].RawSubjectPublicKeyInfo)] = true
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	f.remoteIPs = append(f.remoteIPs, host)
	f.bearers = append(f.bearers, r.Header.Get("Authorization"))
}

func (f *fakeServer) count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeServer) RegisterNode(w http.ResponseWriter, r *http.Request) {
	f.enter(r, "registerNode")
	f.mu.Lock()
	state, done := f.adoption, f.pairingDone
	f.mu.Unlock()
	res := map[string]any{"speakerId": "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", "adoptionState": state, "heartbeatIntervalSeconds": 1}
	if state == "adopted" {
		res["pairingComplete"] = done
	}
	reply(w, 200, res)
}

func (f *fakeServer) RequestPairingCode(w http.ResponseWriter, r *http.Request) {
	f.enter(r, "requestPairingCode")
	f.mu.Lock()
	state := f.adoption
	f.codeCount++
	n := f.codeCount
	f.mu.Unlock()
	if state != "pending" {
		reply(w, 409, map[string]any{"error": map[string]any{"code": "speaker_not_pending", "message": "x"}})
		return
	}
	code := "7KQ2-M9X" + string(rune('A'+n%8))
	reply(w, 201, clientapi.PairingCode{Code: code, ExpiresAt: time.Now().Add(10 * time.Minute).UTC()})
}

func (f *fakeServer) IssueNodeCredential(w http.ResponseWriter, r *http.Request) {
	f.enter(r, "issueNodeCredential")
	f.mu.Lock()
	state := f.adoption
	f.credCount++
	f.mu.Unlock()
	if state != "adopted" {
		reply(w, 409, map[string]any{"error": map[string]any{"code": "speaker_not_adopted", "message": "x"}})
		return
	}
	id := openapi_types.UUID{}
	_ = id.UnmarshalText([]byte("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b"))
	reply(w, 201, clientapi.IssuedCredential{SpeakerId: id, Credential: testCred, HeartbeatIntervalSeconds: 1})
}

func (f *fakeServer) SendHeartbeat(w http.ResponseWriter, r *http.Request) {
	f.enter(r, "sendHeartbeat")
	f.mu.Lock()
	fail := f.failBeats > 0
	if fail {
		f.failBeats--
	}
	hang := f.hangBeats > 0
	if hang {
		f.hangBeats--
	}
	f.mu.Unlock()
	if hang {
		select {
		case <-r.Context().Done():
			noAnswer()
		case <-time.After(5 * time.Second):
		}
		return
	}
	if fail {
		reply(w, 500, map[string]any{"error": map[string]any{"code": "internal_error", "message": "x"}})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testCred {
		reply(w, 401, map[string]any{"error": map[string]any{"code": "unauthenticated", "message": "x"}})
		return
	}
	reply(w, 200, map[string]any{"speakerId": "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", "adoptionState": "adopted", "heartbeatIntervalSeconds": 1})
}

// logCall is one uploadNodeLogs call the fake server received.
type logCall struct {
	size   int
	lines  []string
	bearer string
	status int
}

// UploadNodeLogs enforces the limits of FR-OPS-014: 401 without the right
// bearer, 413 over 64 KiB, 429 over logLimit submissions; logScript answers
// first.
func (f *fakeServer) UploadNodeLogs(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var batch struct {
		Lines []struct {
			Text string `json:"text"`
		} `json:"lines"`
	}
	_ = json.Unmarshal(body, &batch)
	f.mu.Lock()
	f.logCount++
	status := 204
	switch {
	case len(f.logScript) > 0:
		status, f.logScript = f.logScript[0], f.logScript[1:]
	case r.Header.Get("Authorization") != "Bearer "+testCred:
		status = 401
	case len(body) > 64<<10:
		status = 413
	case f.logLimit > 0 && f.logCount > f.logLimit:
		status = 429
	}
	c := logCall{size: len(body), bearer: r.Header.Get("Authorization"), status: status}
	for _, l := range batch.Lines {
		c.lines = append(c.lines, l.Text)
	}
	f.logCalls = append(f.logCalls, c)
	f.mu.Unlock()
	if status == 204 {
		w.WriteHeader(204)
		return
	}
	if status == 429 {
		w.Header().Set("Retry-After", "1")
	}
	code := map[int]string{401: "unauthenticated", 413: "body_too_large", 429: "rate_limited"}[status]
	if code == "" {
		code = "internal_error"
	}
	reply(w, status, map[string]any{"error": map[string]any{"code": code, "message": "x"}})
}

// testWait is how long a test waits for something that happens in milliseconds.
// It is long for a host that is many times too slow (BUG-081, BUG-083).
const testWait = 30 * time.Second

func newTestManager(t *testing.T, f *fakeServer, pin string) *Manager {
	t.Helper()
	return newTestManagerUnit(t, f, pin, 200*time.Millisecond)
}

// newTestManagerUnit is newTestManager with its own "second": the fake server
// always answers a heartbeat period of one second, so unit is the period.
func newTestManagerUnit(t *testing.T, f *fakeServer, pin string, unit time.Duration) *Manager {
	t.Helper()
	m, err := NewManager(ManagerConfig{ServerURL: f.srv.URL, ServerFingerprint: pin, IntervalUnit: unit, NodeAPIPortBase: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func waitFor(t *testing.T, n *Node, state string) simclient.State {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for time.Now().Before(deadline) {
		if ok, err := n.Reached(state); err != nil {
			t.Fatal(err)
		} else if ok {
			return n.State()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state %q not reached; state: %+v", state, n.State())
	return simclient.State{}
}

func newNodeT(t *testing.T, m *Manager) *Node {
	t.Helper()
	n, err := m.Create(NodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Verifies: FR-DISC-001, FR-DISC-002, IR-DISC-001, NFR-DISC-001, ADR 0015
func TestRegistrationPairingAndHeartbeats(t *testing.T) {
	f := newFakeServer(t)
	m := newTestManager(t, f, "")
	n := newNodeT(t, m)

	st := waitFor(t, n, simclient.StatePairingCode)
	if st.AdoptionState != "pending" || st.PairingCode == nil || !strings.Contains(st.PairingCode.Code, "-") {
		t.Fatalf("unexpected pending state: %+v", st)
	}
	if st.ServerFingerprint != f.fingerprint() {
		t.Fatalf("server key not pinned on first answer: %q", st.ServerFingerprint)
	}
	if st.NodeAPIPort == 0 || st.SelectedOutput != "analog" || len(st.Outputs) != 2 {
		t.Fatalf("defaults wrong: %+v", st)
	}
	if st.CredentialPresent {
		t.Fatal("credential before adoption")
	}

	f.set(func() { f.adoption = "adopted" })
	st = waitFor(t, n, simclient.StateOnline)
	if !st.CredentialPresent || st.AdoptionState != "adopted" {
		t.Fatalf("not adopted with credential: %+v", st)
	}
	waitHeartbeats(t, n, 3)

	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.identities[st.Identity] || len(f.identities) != 1 {
		t.Fatalf("server saw identities %v, want only %s", f.identities, st.Identity)
	}
	for i, c := range f.calls {
		if c == "sendHeartbeat" && f.bearers[i] != "Bearer "+testCred {
			t.Fatalf("heartbeat without bearer: %q", f.bearers[i])
		}
		if c != "sendHeartbeat" && f.bearers[i] != "" {
			t.Fatalf("%s carried a bearer before the credential existed", c)
		}
	}
	if f.credCount != 1 {
		t.Fatalf("pairing exchange ran %d times, want once", f.credCount)
	}
	if !strings.HasPrefix(st.Identity, "sha256:") || len(st.Identity) != len("sha256:")+64 {
		t.Fatalf("identity format: %q", st.Identity)
	}
}

func waitHeartbeats(t *testing.T, n *Node, want int) {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for time.Now().Before(deadline) {
		if n.State().HeartbeatsSent >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("fewer than %d heartbeats: %+v", want, n.State())
}

// Verifies: FR-DISC-003, ADR 0015
func TestServerKeyPin(t *testing.T) {
	t.Run("configured pin refuses a different key", func(t *testing.T) {
		f := newFakeServer(t)
		m := newTestManager(t, f, fingerprintOfOther(t))
		n := newNodeT(t, m)
		time.Sleep(500 * time.Millisecond)
		st := n.State()
		if st.AdoptionState != "" || st.HeartbeatsSent != 0 || !strings.Contains(st.LastError, "does not match the pinned") {
			t.Fatalf("pin not enforced: %+v", st)
		}
		if f.count("registerNode") != 0 {
			t.Fatal("request reached a server with the wrong key")
		}
		if len(st.SentCalls) == 0 || st.SentCalls[0].Status != 0 || st.SentCalls[0].Error == "" {
			t.Fatalf("refused handshake not journaled: %+v", st.SentCalls)
		}
	})
	t.Run("configured pin accepts the right key", func(t *testing.T) {
		f := newFakeServer(t)
		m := newTestManager(t, f, f.fingerprint())
		waitFor(t, newNodeT(t, m), simclient.StatePending)
	})
	t.Run("key recorded on first answer refuses a changed key", func(t *testing.T) {
		f := newFakeServer(t)
		f.set(func() { f.adoption = "adopted" })
		m := newTestManager(t, f, "")
		n := newNodeT(t, m)
		waitFor(t, n, simclient.StateOnline)
		pinned := n.State().ServerFingerprint
		f.setKey(t)
		before := f.count("sendHeartbeat")
		time.Sleep(600 * time.Millisecond)
		st := n.State()
		if st.Online || st.ServerFingerprint != pinned || f.count("sendHeartbeat") > before+1 {
			t.Fatalf("changed server key accepted: %+v", st)
		}
	})
}

func fingerprintOfOther(t *testing.T) string {
	t.Helper()
	id, err := newIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id.fingerprint
}

// Verifies: FR-DISC-003
func TestLifecycleSilentOfflineOnlineAndChangeAddress(t *testing.T) {
	f := newFakeServer(t)
	f.set(func() { f.adoption = "adopted" })
	m := newTestManager(t, f, "")
	n := newNodeT(t, m)
	waitFor(t, n, simclient.StateOnline)

	for _, action := range []string{simclient.ActionSilent, simclient.ActionOffline} {
		if err := n.Lifecycle(simclient.LifecycleRequest{Action: action}, m.NextAddress); err != nil {
			t.Fatal(err)
		}
		time.Sleep(250 * time.Millisecond)
		before := f.count("sendHeartbeat")
		time.Sleep(400 * time.Millisecond)
		if f.count("sendHeartbeat") != before || n.State().Online || n.State().Mode != action {
			t.Fatalf("%s: heartbeats continued or state wrong: %+v", action, n.State())
		}
	}
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOnline}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	waitFor(t, n, simclient.StateOnline)
	identity := n.State().Identity

	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionChangeAddress, Address: "127.0.0.2"}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	waitFor(t, n, simclient.StateOnline)
	f.mu.Lock()
	last := f.remoteIPs[len(f.remoteIPs)-1]
	f.mu.Unlock()
	if last != "127.0.0.2" || n.State().Identity != identity || !n.State().CredentialPresent {
		t.Fatalf("address change: remote %s, state %+v", last, n.State())
	}
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: "bogus"}, m.NextAddress); err == nil {
		t.Fatal("unknown action accepted")
	}
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionChangeAddress, Address: "nope"}, m.NextAddress); err == nil {
		t.Fatal("bad address accepted")
	}
}
