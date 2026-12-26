package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contracttest"
	"github.com/KoenigLukas/motif/node-agent/internal/discovery"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

const (
	testSpeaker    = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b"
	testCode       = "7KQ2-M9XD"
	testCredential = "node-credential-secret-value" //nolint:gosec // a fake, not a credential
)

// fakeClientAPI is a TLS Client API: the node stays pending until a pairing
// code was asked for, then is adopted. It asks for the node certificate and
// checks every request against client-api.yaml (CON-SYS-001).
type fakeClientAPI struct {
	*httptest.Server
	adopted atomic.Bool
}

func newFakeClientAPI(t *testing.T) *fakeClientAPI {
	t.Helper()
	f := &fakeClientAPI{}
	reply := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /client/v1/registrations", func(w http.ResponseWriter, _ *http.Request) {
		st := "pending"
		if f.adopted.Load() {
			st = "adopted"
		}
		reply(w, 200, fmt.Sprintf(`{"speakerId":%q,"adoptionState":%q,"heartbeatIntervalSeconds":1}`, testSpeaker, st))
	})
	mux.HandleFunc("POST /client/v1/pairing-codes", func(w http.ResponseWriter, _ *http.Request) {
		f.adopted.Store(true)
		reply(w, 201, fmt.Sprintf(`{"code":%q,"expiresAt":%q}`, testCode, time.Now().Add(10*time.Minute).UTC().Format(time.RFC3339)))
	})
	mux.HandleFunc("POST /client/v1/pairing/credential", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		reply(w, 201, fmt.Sprintf(`{"speakerId":%q,"credential":%q,"heartbeatIntervalSeconds":1}`, testSpeaker, testCredential))
	})
	mux.HandleFunc("POST /client/v1/heartbeats", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, fmt.Sprintf(`{"speakerId":%q,"adoptionState":"adopted","heartbeatIntervalSeconds":1}`, testSpeaker))
	})
	f.Server = httptest.NewUnstartedServer(contracttest.LoadContract(t, "client-api.yaml").CheckRequests(t, mux))
	f.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
	f.StartTLS()
	t.Cleanup(f.Close)
	return f
}

func (f *fakeClientAPI) fingerprint() string { return identity.SPKIFingerprint(f.Certificate()) }

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// node is one temporary state directory and its configuration file.
type node struct {
	state, cfg string
	port       int
}

func newNode(t *testing.T) node {
	t.Helper()
	n := node{state: filepath.Join(t.TempDir(), "state"), port: freePort(t)}
	if err := os.Mkdir(n.state, 0o700); err != nil {
		t.Fatal(err)
	}
	n.cfg = cfgFile(t, fmt.Sprintf("state_dir: %s\nnode_api:\n  port: %d\n  bind: 127.0.0.1\n", n.state, n.port))
	return n
}

func (n node) run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(context.Background(), append(args, "-config", n.cfg), nil, &out, &errb)
	return code, out.String(), errb.String()
}

func (n node) status(t *testing.T) (nodeStatus, string) {
	t.Helper()
	code, out, errs := n.run(t, "status")
	if code != ExitOK {
		t.Fatalf("status exit %d: %s", code, errs)
	}
	var s nodeStatus
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("status output %q: %v", out, err)
	}
	return s, out
}

// Verifies: FR-DISC-001, FR-DISC-002, FR-DISC-006, NFR-OPS-002 (setup prints
// the identity, the server fingerprint, the code and the adoption, exactly)
func TestSetupAdopts(t *testing.T) {
	api := newFakeClientAPI(t)
	n := newNode(t)
	code, out, errs := n.run(t, "setup", "-server", api.URL)
	if code != ExitOK {
		t.Fatalf("exit %d, stderr %s", code, errs)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("stdout %q, want 4 lines", out)
	}
	res := []string{
		`^Key of this speaker: (sha256:[0-9a-f]{4}(?: [0-9a-f]{4}){15})$`,
		`^Key of this server: (sha256:[0-9a-f]{4}(?: [0-9a-f]{4}){15})$`,
		`^Pairing code: ` + testCode + ` \(expires \d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ\)$`,
		`^Adopted: speaker ` + testSpeaker + `$`,
	}
	var m [][]string
	for i, re := range res {
		g := regexp.MustCompile(re).FindStringSubmatch(lines[i])
		if g == nil {
			t.Fatalf("line %d %q does not match %s", i+1, lines[i], re)
		}
		m = append(m, g)
	}
	speakerKey, serverKey := strings.ReplaceAll(m[0][1], " ", ""), strings.ReplaceAll(m[1][1], " ", "")
	if serverKey != api.fingerprint() {
		t.Errorf("key of the server %s, want %s", serverKey, api.fingerprint())
	}
	for _, s := range []string{out, errs} {
		if strings.Contains(s, testCredential) {
			t.Error("credential printed")
		}
	}
	if strings.Contains(errs, testCode) {
		t.Errorf("pairing code in the log: %s", errs)
	}

	s, raw := n.status(t)
	if s.Identity != speakerKey || s.SpeakerID != testSpeaker || s.AdoptionState != "adopted" || !s.Paired ||
		s.NeedsSetup || s.ServerURL != api.URL || s.ServerFingerprint != api.fingerprint() {
		t.Errorf("status %+v", s)
	}
	if strings.Contains(raw, testCredential) || strings.Contains(raw, "credential") {
		t.Errorf("status shows the credential: %s", raw)
	}
}

// Verifies: FR-DISC-006, D-028 (setup refuses an existing identity without
// -force, and -force makes a new node)
func TestSetupRefusesWithoutForceThenForces(t *testing.T) {
	api := newFakeClientAPI(t)
	n := newNode(t)
	if code, _, errs := n.run(t, "setup", "-server", api.URL); code != ExitOK {
		t.Fatalf("first setup: %d %s", code, errs)
	}
	first, _ := n.status(t)

	code, out, errs := n.run(t, "setup", "-server", api.URL)
	if code != ExitUsage || out != "" || !strings.Contains(errs, "-force") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
	if s, _ := n.status(t); s.Identity != first.Identity || !s.Paired {
		t.Errorf("a refused setup changed the node: %+v", s)
	}

	code, out, errs = n.run(t, "setup", "-server", api.URL, "-force", "-server-fingerprint", strings.ToUpper(api.fingerprint()[:7])+keyGroups(api.fingerprint())[7:])
	if code != ExitOK {
		t.Fatalf("forced setup: %d %s", code, errs)
	}
	if s, _ := n.status(t); s.Identity == first.Identity || s.Identity == "" || !s.Paired {
		t.Errorf("forced setup kept the identity: %+v (was %s)", s, first.Identity)
	}
	if !strings.HasPrefix(out, "Key of this speaker: ") || !strings.Contains(out, "Key of this server: "+keyGroups(api.fingerprint())) {
		t.Errorf("stdout %q", out)
	}
}

// Verifies: ADR 0072 point 1 (a held lock stops setup, run and leaves status)
func TestBusyStateDirectory(t *testing.T) {
	n := newNode(t)
	dir, err := state.Open(n.state)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := dir.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, cmd := range [][]string{{"setup", "-server", "https://x.example"}, {"run"}} {
		code, _, errs := n.run(t, cmd...)
		if code != ExitFailure || !strings.Contains(errs, "stop the motif-node service first") {
			t.Errorf("%v: exit %d, stderr %q", cmd, code, errs)
		}
	}
	if code, _, errs := n.run(t, "status"); code != ExitOK {
		t.Errorf("status while locked: %d %s", code, errs)
	}
}

// startRun starts `run` and returns a stop function giving its exit status.
func startRun(t *testing.T, n node) (stop func() int, out *syncBuffer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out = &syncBuffer{}
	var errb syncBuffer
	done := make(chan int, 1)
	go func() { done <- Run(ctx, []string{"run", "-config", n.cfg}, nil, out, &errb) }()
	stopped := false
	stop = func() int {
		cancel()
		select {
		case c := <-done:
			stopped = true
			return c
		case <-time.After(10 * time.Second):
			t.Fatalf("run did not stop; stderr %s", errb.String())
			return -1
		}
	}
	t.Cleanup(func() {
		if !stopped {
			cancel()
			<-done
		}
	})
	return stop, out
}

// probe calls getNodeStatus with the server's key as the client certificate.
func probe(t *testing.T, n node, cert tls.Certificate) (int, string) {
	t.Helper()
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{
			Certificates:       []tls.Certificate{cert},
			InsecureSkipVerify: true, //nolint:gosec // the test talks to its own listener
		},
	}}
	url := fmt.Sprintf("https://127.0.0.1:%d/node/v1/status", n.port)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := c.Get(url)
		if err == nil {
			defer func() { _ = resp.Body.Close() }()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(b)
		}
		if time.Now().After(deadline) {
			t.Fatalf("Node API not reachable: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Verifies: CON-OPS-006, FR-DISC-001 (run serves getNodeStatus to the pinned
// server and logs neither code nor credential)
func TestRunServesNodeAPI(t *testing.T) {
	api := newFakeClientAPI(t)
	n := newNode(t)
	if code, _, errs := n.run(t, "setup", "-server", api.URL); code != ExitOK {
		t.Fatalf("setup: %d %s", code, errs)
	}
	stop, out := startRun(t, n)
	code, body := probe(t, n, api.TLS.Certificates[0])
	if code != http.StatusOK || !strings.Contains(body, testSpeaker) || !strings.Contains(body, `"paired":true`) {
		t.Fatalf("getNodeStatus: %d %s", code, body)
	}
	if code := stop(); code != ExitOK {
		t.Errorf("exit %d", code)
	}
	if s := out.String(); !strings.Contains(s, `"msg":"stopped"`) || strings.Contains(s, testCredential) || strings.Contains(s, testCode) {
		t.Errorf("log %q", s)
	}
}

// Verifies: ADR 0072 point 5 (a needs-setup node keeps serving the Node API)
func TestRunSurvivesNeedsSetup(t *testing.T) {
	api := newFakeClientAPI(t)
	n := newNode(t)
	if code, _, errs := n.run(t, "setup", "-server", api.URL); code != ExitOK {
		t.Fatalf("setup: %d %s", code, errs)
	}
	dir, err := state.Open(n.state)
	if err != nil {
		t.Fatal(err)
	}
	st, _, err := dir.Load()
	if err != nil {
		t.Fatal(err)
	}
	st.NeedsSetup, st.NeedsSetupReason, st.Paired, st.Credential = true, "removed", false, ""
	if err := dir.Save(st); err != nil {
		t.Fatal(err)
	}
	stop, out := startRun(t, n)
	if code, body := probe(t, n, api.TLS.Certificates[0]); code != http.StatusOK || !strings.Contains(body, `"paired":false`) {
		t.Fatalf("getNodeStatus: %d %s", code, body)
	}
	// Still serving after the lifecycle gave up.
	time.Sleep(200 * time.Millisecond)
	if code, _ := probe(t, n, api.TLS.Certificates[0]); code != http.StatusOK {
		t.Errorf("the Node API stopped: %d", code)
	}
	if !strings.Contains(out.String(), "needs a fresh setup") {
		t.Errorf("log %q", out.String())
	}
	if code := stop(); code != ExitOK {
		t.Errorf("exit %d", code)
	}
	s, _ := n.status(t)
	if !s.NeedsSetup || s.NeedsSetupReason != "removed" || s.Paired {
		t.Errorf("status %+v", s)
	}
}

// announced is a DNS-SD entry for a server at rawURL (https://ip:port).
func announced(t *testing.T, instance, rawURL, api string) discovery.Entry {
	t.Helper()
	ap, err := netip.ParseAddrPort(strings.TrimPrefix(rawURL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	return discovery.Entry{
		Instance: instance, Host: "server.local", Port: int(ap.Port()), Addrs: []netip.Addr{ap.Addr()},
		Text: map[string]string{"path": discovery.TXTPath, "api": api},
	}
}

func browsing(t *testing.T, rounds ...[]discovery.Entry) {
	t.Helper()
	old := browseServers
	t.Cleanup(func() { browseServers = old })
	n := 0
	browseServers = func(context.Context, time.Duration) ([]discovery.Entry, error) {
		r := rounds[min(n, len(rounds)-1)]
		n++
		return r, nil
	}
}

// Verifies: FR-DISC-006, CON-DISC-002, ADR 0022 (setup without -server
// uses the one compatible server DNS-SD finds, ignoring one that announces
// another Client API, and shows its fingerprint as with -server)
func TestSetupFindsTheServer(t *testing.T) {
	api := newFakeClientAPI(t)
	n := newNode(t)
	browsing(t, []discovery.Entry{announced(t, "motif old", "https://192.0.2.9:8443", "0"), announced(t, "motif test", api.URL, "1")})
	code, out, errs := n.run(t, "setup")
	if code != ExitOK {
		t.Fatalf("exit %d, stderr %s", code, errs)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 6 || !strings.HasPrefix(lines[0], "Searching for the server by DNS-SD (_motif-client._tcp)") ||
		lines[1] != "Found server: motif test at "+api.URL || lines[3] != "Key of this server: "+keyGroups(api.fingerprint()) {
		t.Fatalf("stdout %q", out)
	}
	if s, _ := n.status(t); s.ServerURL != api.URL || !s.Paired {
		t.Errorf("status %+v", s)
	}
}

// Verifies: FR-DISC-006, CON-DISC-002 (several servers: setup registers
// with none, lists them and asks for -server; no identity is made)
func TestSetupSeveralServers(t *testing.T) {
	n := newNode(t)
	browsing(t, []discovery.Entry{
		announced(t, "motif a", "https://192.0.2.1:8443", "1"),
		announced(t, "motif b", "https://192.0.2.2:8443", "1"),
		announced(t, "motif old", "https://192.0.2.9:8443", "0"),
	})
	code, out, errs := n.run(t, "setup")
	if code != ExitUsage {
		t.Fatalf("exit %d, stderr %s", code, errs)
	}
	for _, want := range []string{
		"Found several servers; run setup with -server and the address of one:",
		"  motif a: https://192.0.2.1:8443\n", "  motif b: https://192.0.2.2:8443\n",
		"  motif old: https://192.0.2.9:8443 (announces another Client API)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q lacks %q", out, want)
		}
	}
	if strings.Contains(out, "Key of this speaker") {
		t.Errorf("an identity was made: %q", out)
	}
	if _, err := os.Stat(filepath.Join(n.state, identity.KeyFile)); !os.IsNotExist(err) {
		t.Errorf("identity file: %v", err)
	}
}

// Verifies: FR-DISC-006 (no server yet: setup says so once and keeps
// searching until interrupted)
func TestSetupKeepsSearching(t *testing.T) {
	n := newNode(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := browseServers
	t.Cleanup(func() { browseServers = old })
	rounds := 0
	browseServers = func(context.Context, time.Duration) ([]discovery.Entry, error) {
		rounds++
		if rounds == 2 {
			cancel()
		}
		return nil, nil
	}
	var out, errb bytes.Buffer
	code := Run(ctx, []string{"setup", "-config", n.cfg}, nil, &out, &errb)
	if code != ExitFailure || strings.Count(out.String(), "No server found yet; still searching") != 1 ||
		!strings.Contains(errb.String(), "interrupted while searching") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

// Verifies: NFR-DISC-005 (setup shows when it tries a refused registration
// again, D-249)
func TestReporterShowsTheNextTry(t *testing.T) {
	var out strings.Builder
	(&reporter{out: &out}).Refused(time.Date(2026, 12, 24, 15, 30, 0, 0, time.FixedZone("CET", 3600)))
	if !strings.HasPrefix(out.String(), "The server takes no new speaker now; next try at 2026-12-24T14:30:00Z. ") {
		t.Fatalf("stdout %q", out.String())
	}
}
