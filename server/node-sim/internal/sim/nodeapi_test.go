package sim

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

type apiResp struct {
	status  int
	header  http.Header
	body    map[string]any
	raw     string
	peerFP  string
	version uint16
}

func (r apiResp) errCode() string {
	e, _ := r.body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func (r apiResp) fields() []string {
	e, _ := r.body["error"].(map[string]any)
	d, _ := e["details"].(map[string]any)
	fs, _ := d["fields"].([]any)
	var out []string
	for _, f := range fs {
		m := f.(map[string]any)
		out = append(out, fmt.Sprint(m["field"], ":", m["problem"]))
	}
	return out
}

// apiCallErr calls the node's Node API with the client key `key` (nil: no
// client certificate) over TLS 1.3 on loopback, validating what check selects
// of the exchange against node-api.yaml.
func apiCallErr(t testing.TB, n *Node, key *tls.Certificate, method, path, ctype, body string, timeout time.Duration, check contracttest.Check) (apiResp, error) {
	t.Helper()
	st := n.State()
	host := st.Address
	if host == "" {
		host = "127.0.0.1"
	}
	var res apiResp
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true, //nolint:gosec // test: the node key is checked through VerifyConnection
			VerifyConnection: func(cs tls.ConnectionState) error {
				res.peerFP = fingerprintSPKI(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
				res.version = cs.Version
				return nil
			},
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				if key == nil {
					return &tls.Certificate{}, nil
				}
				return key, nil
			},
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "https://"+net.JoinHostPort(host, strconv.Itoa(st.NodeAPIPort))+"/node/v1"+path, rd)
	if err != nil {
		return res, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := (&http.Client{Transport: contracttest.Load(t, "node-api.yaml").Transport(t, tr, check)}).Do(req)
	if err != nil {
		return res, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	res.status, res.header, res.raw = resp.StatusCode, resp.Header, string(raw)
	_ = json.Unmarshal(raw, &res.body)
	return res, nil
}

// apiCall makes a request that follows node-api.yaml; the request and the
// answer are both checked against it.
func apiCall(t *testing.T, n *Node, key *tls.Certificate, method, path, body string) apiResp {
	t.Helper()
	return apiCallChecked(t, n, key, method, path, body, contracttest.Both)
}

// apiCallBad makes a request that breaks node-api.yaml on purpose; only the
// answer is checked.
func apiCallBad(t *testing.T, n *Node, key *tls.Certificate, method, path, body string) apiResp {
	t.Helper()
	return apiCallChecked(t, n, key, method, path, body, contracttest.Answers)
}

func apiCallChecked(t *testing.T, n *Node, key *tls.Certificate, method, path, body string, check contracttest.Check) apiResp {
	t.Helper()
	r, err := apiCallErr(t, n, key, method, path, "application/json", body, 5*time.Second, check)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// adopted returns a fake server, manager and an adopted online node.
func adopted(t *testing.T) (*fakeServer, *Manager, *Node, *tls.Certificate) {
	t.Helper()
	f := newFakeServer(t)
	f.set(func() { f.adoption = "adopted" })
	m := newTestManager(t, f, "")
	n := newNodeT(t, m)
	waitFor(t, n, simclient.StateOnline)
	return f, m, n, f.cert.Load()
}

func receivedWith(n *Node, op string) []simclient.JournalEntry {
	var out []simclient.JournalEntry
	for _, e := range n.State().ReceivedCalls {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// Verifies: FR-PLAY-008, IR-PLAY-001, IR-PLAY-002, FR-SEC-001, IR-AUDIO-001
func TestNodeAPIOutputsVolumeAndValidation(t *testing.T) {
	_, _, n, key := adopted(t)

	r := apiCall(t, n, key, "GET", "/outputs", "")
	outs, _ := r.body["outputs"].([]any)
	if r.status != 200 || len(outs) != 2 || r.body["selectedOutputId"] != "analog" || !strings.Contains(r.raw, `"label":"Analog jack"`) || !strings.Contains(r.raw, `"id":"hdmi"`) {
		t.Fatalf("outputs: %d %s", r.status, r.raw)
	}
	r = apiCall(t, n, key, "PUT", "/outputs/selected", `{"outputId":"hdmi"}`)
	if r.status != 200 || r.body["selectedOutputId"] != "hdmi" || n.State().SelectedOutput != "hdmi" {
		t.Fatalf("select: %d %s", r.status, r.raw)
	}
	r = apiCall(t, n, key, "PUT", "/outputs/selected", `{"outputId":"nope"}`)
	if r.status != 400 || r.errCode() != "output_unknown" || n.State().SelectedOutput != "hdmi" {
		t.Fatalf("unknown output: %d %s", r.status, r.raw)
	}
	if !strings.Contains(r.raw, "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b") {
		t.Fatalf("error does not name the speaker: %s", r.raw)
	}

	bad := []struct {
		path, method, body string
		code               string
		field              string
	}{
		{"/outputs/selected", "PUT", `{}`, "validation_failed", "/outputId:required"},
		{"/outputs/selected", "PUT", `{"outputId":5}`, "validation_failed", "/outputId:invalid_type"},
		{"/outputs/selected", "PUT", `{"outputId":"a b"}`, "validation_failed", "/outputId:invalid_format"},
		{"/outputs/selected", "PUT", `{"outputId":"hdmi","x":1}`, "validation_failed", "/x:unknown_member"},
		{"/outputs/selected", "PUT", `[1]`, "invalid_request", ""},
		{"/outputs/selected", "PUT", `{`, "invalid_request", ""},
		{"/volume", "POST", `{}`, "validation_failed", "/volume:required"},
		{"/volume", "POST", `{"volume":101}`, "validation_failed", "/volume:out_of_range"},
		{"/volume", "POST", `{"volume":-1}`, "validation_failed", "/volume:out_of_range"},
		{"/volume", "POST", `{"volume":"50"}`, "validation_failed", "/volume:invalid_type"},
		{"/volume", "POST", `{"volume":5.5}`, "validation_failed", "/volume:invalid_type"},
		{"/volume", "POST", `{"volume":5,"extra":true}`, "validation_failed", "/extra:unknown_member"},
		{"/volume", "POST", `{"volume":5,"session":{"sessionId":"x"}}`, "validation_failed", "/session/sessionId:invalid_format"},
		{"/logs?limit=0", "GET", ``, "validation_failed", "limit:out_of_range"},
		{"/logs?limit=abc", "GET", ``, "invalid_request", ""},
	}
	for _, b := range bad {
		r := apiCallBad(t, n, key, b.method, b.path, b.body)
		if r.status != 400 || r.errCode() != b.code {
			t.Errorf("%s %s %s: %d %s", b.method, b.path, b.body, r.status, r.raw)
			continue
		}
		if b.field != "" && !strings.Contains(strings.Join(r.fields(), ","), b.field) {
			t.Errorf("%s %s: fields %v lack %s", b.method, b.body, r.fields(), b.field)
		}
	}
	if n.State().SelectedOutput != "hdmi" {
		t.Fatal("a refused request changed the output")
	}
	if r, err := apiCallErr(t, n, key, "PUT", "/outputs/selected", "text/plain", `{"outputId":"analog"}`, 5*time.Second, contracttest.Answers); err != nil || r.status != 400 || r.errCode() != "invalid_content_type" {
		t.Fatalf("content type: %+v %v", r, err)
	}
	huge := `{"outputId":"` + strings.Repeat("a", 70<<10) + `"}`
	if r := apiCallBad(t, n, key, "PUT", "/outputs/selected", huge); r.status != 413 || r.errCode() != "body_too_large" {
		t.Fatalf("large body: %d %.80s", r.status, r.raw)
	}

	if r := apiCall(t, n, key, "GET", "/volume", ""); r.status != 200 || r.body["volume"] != float64(100) {
		t.Fatalf("initial volume: %s", r.raw)
	}
	if r := apiCall(t, n, key, "POST", "/volume", `{"volume":40}`); r.status != 200 || r.body["volume"] != float64(40) {
		t.Fatalf("set volume: %s", r.raw)
	}
	if r := apiCall(t, n, key, "GET", "/volume", ""); r.body["volume"] != float64(40) {
		t.Fatalf("volume not stored: %s", r.raw)
	}
	// No session on the node: a binding matches nothing.
	binding := `{"volume":10,"session":{"sessionId":"0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b","runtimeId":"0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c","incarnation":1}}`
	if r := apiCall(t, n, key, "POST", "/volume", binding); r.status != 409 || r.errCode() != "session_not_active" {
		t.Fatalf("idle with binding: %d %s", r.status, r.raw)
	}
	if r := apiCall(t, n, key, "GET", "/volume", ""); r.body["volume"] != float64(40) {
		t.Fatal("refused volume change was applied")
	}
	// answerBluetoothPairing validates its body (A5.2; the full cases are in authority_test.go).
	if r := apiCallBad(t, n, key, "POST", "/sessions/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/bluetooth-pairing/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c", `{}`); r.status != 400 {
		t.Fatalf("pairing answer: %d", r.status)
	}
	// A path outside node-api.yaml: nothing to check it against.
	if r, err := apiCallErr(t, n, key, "GET", "/nothing", "", "", 5*time.Second, contracttest.Off); err != nil || r.status != 404 {
		t.Fatalf("unknown path: %d %v", r.status, err)
	}
	if got := receivedWith(n, "setNodeVolume"); len(got) < 3 || got[0].Direction != "received" || got[len(got)-2].Status != 200 || got[0].Time.IsZero() {
		t.Fatalf("journal: %+v", got)
	}
}

// Verifies: FR-DISC-004, FR-DISC-003 (lifecycle on the Node API listener)
func TestLifecycleOnNodeAPI(t *testing.T) {
	f, m, n, key := adopted(t)
	port := n.State().NodeAPIPort

	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOffline}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	if _, err := apiCallErr(t, n, key, "GET", "/status", "", "", 2*time.Second, contracttest.Both); err == nil {
		t.Fatal("offline node accepted a connection")
	}
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOnline}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	if r := apiCall(t, n, key, "GET", "/status", ""); r.status != 200 {
		t.Fatalf("online again: %d", r.status)
	}
	waitFor(t, n, simclient.StateOnline)

	// Silent: no heartbeats, the Node API keeps answering.
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionSilent}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	if r := apiCall(t, n, key, "GET", "/status", ""); r.status != 200 {
		t.Fatalf("silent node: %d", r.status)
	}
	// Offline from silent, then straight to silent again reopens the listener.
	_ = n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOffline}, m.NextAddress)
	_ = n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionSilent}, m.NextAddress)
	if r := apiCall(t, n, key, "GET", "/status", ""); r.status != 200 {
		t.Fatalf("offline then silent: %d", r.status)
	}
	_ = n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOnline}, m.NextAddress)

	// Change address: the listener moves with the node.
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionChangeAddress, Address: "127.0.0.3"}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	if r := apiCall(t, n, key, "GET", "/status", ""); r.status != 200 {
		t.Fatalf("new address: %d", r.status)
	}
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
		_ = c.Close()
		t.Fatal("old address still listens")
	}
	waitFor(t, n, simclient.StateOnline)
	f.mu.Lock()
	last := f.remoteIPs[len(f.remoteIPs)-1]
	f.mu.Unlock()
	if last != "127.0.0.3" {
		t.Fatalf("Client API calls come from %s", last)
	}

	// Restart keeps identity, outputs and volume and reopens the listener.
	apiCall(t, n, key, "PUT", "/outputs/selected", `{"outputId":"hdmi"}`)
	id := n.State().Identity
	if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionRestart}, m.NextAddress); err != nil {
		t.Fatal(err)
	}
	if r := apiCall(t, n, key, "GET", "/status", ""); r.status != 200 || r.body["selectedOutputId"] != "hdmi" || r.peerFP != id {
		t.Fatalf("after restart: %s", r.raw)
	}
}

// freePort returns a TCP port on loopback that was free a moment ago. Tests
// never use fixed ports: parallel runs share the network (ADR 0040).
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}
