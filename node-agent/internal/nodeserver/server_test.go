package nodeserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contracttest"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

const testSpeakerID = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b"

// fakeState is a Status source the test can change while the server runs.
type fakeState struct {
	mu sync.Mutex
	st Status
}

func (f *fakeState) get() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakeState) set(st Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st = st
}

type harness struct {
	node       *identity.Identity
	controller *identity.Identity
	state      *fakeState
	base       string
	// contract checks every answer the harness clients receive.
	contract *contracttest.Contract
	// serverFP is the SPKI fingerprint the server presented last.
	serverFP string
	mu       sync.Mutex
}

func mustIdentity(t *testing.T) *identity.Identity {
	t.Helper()
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// start runs a Server on a loopback port through ServeListener and stops
// it at the end of the test.
func start(t *testing.T, st Status) *harness {
	t.Helper()
	return startWith(t, st, func(*Options) {})
}

// usbDAC is the /proc/asound tree of a Pi with a USB DAC: analog and one USB output.
var usbDAC = os.DirFS("../outputs/testdata/pi4-trixie-usb-dac/asound")

// startWith is start with the options adjusted by tweak; by default the
// settings live in a fresh directory and the outputs are those of usbDAC.
func startWith(t *testing.T, st Status, tweak func(*Options)) *harness {
	t.Helper()
	h := &harness{node: mustIdentity(t), controller: mustIdentity(t), state: &fakeState{}, contract: loadNodeContract(t)}
	if st.PinnedControllerFingerprint == "pinned" {
		st.PinnedControllerFingerprint = h.controller.Fingerprint()
	}
	h.state.set(st)
	opts := Options{
		Identity: h.node, Status: h.state.get, AgentVersion: "1.2.3-test",
		Settings: settings.Open(t.TempDir(), nil), Outputs: usbDAC,
		// High enough that no test but the rate-limit test meets them.
		ControllerPerMinute: 1 << 20, OthersPerMinute: 1 << 20,
	}
	tweak(&opts)
	srv := New(opts)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.base = "https://" + ln.Addr().String() + BaseURL
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ServeListener(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("ServeListener after cancel: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("ServeListener did not return after cancel")
		}
	})
	return h
}

// client returns an HTTPS client presenting certs. It trusts any server
// certificate and records the server's fingerprint, which the tests check
// against the node identity. Every answer it receives is validated against
// node-api.yaml (contractTransport).
func (h *harness) client(certs ...tls.Certificate) *http.Client {
	return &http.Client{
		// Only a hang meets it: a handler may sync files, which takes seconds on a busy Docker host.
		Timeout: 30 * time.Second,
		Transport: &contractTransport{contract: h.contract, base: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			Certificates:       certs,
			InsecureSkipVerify: true, //nolint:gosec // the test pins the server key in VerifyConnection
			VerifyConnection: func(cs tls.ConnectionState) error {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.serverFP = identity.SPKIFingerprint(cs.PeerCertificates[0])
				return nil
			},
		}}},
	}
}

func (h *harness) do(t *testing.T, c *http.Client, method, path, contentType string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, h.base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("%s %s: Content-Type %q, want application/json", method, path, ct)
	}
	return resp.StatusCode, raw
}

// decodeError decodes the common.yaml envelope strictly.
func decodeError(t *testing.T, raw []byte) common.ErrorResponse {
	t.Helper()
	var e common.ErrorResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		t.Fatalf("error body %s: %v", raw, err)
	}
	if e.Error.Message == "" {
		t.Errorf("error body %s has no message", raw)
	}
	return e
}

func throwawayCert(t *testing.T) tls.Certificate {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "throwaway"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
}

type op struct {
	name, method, path string
	body               []byte
}

// stubOps are the operations this agent version does not build yet, and
// the operations of a Server without Sessions or TestMediaPath.
var stubOps = []op{
	{"prepareNodeSession", http.MethodPost, "/sessions", []byte(prepareJSON(nil))},
	{"stopNodeSession", http.MethodPost, "/sessions/" + testSpeakerID + "/stop", []byte(`{"idleVolume":30}`)},
	{"answerBluetoothPairing", http.MethodPost, "/sessions/" + testSpeakerID + "/bluetooth-pairing/" + testSpeakerID,
		[]byte(`{"accept":true,"session":{"sessionId":"` + testSpeakerID + `","runtimeId":"` + testSpeakerID + `","incarnation":1}}`)},
	{"controlBluetoothPlayback", http.MethodPost, "/sessions/" + testSpeakerID + "/bluetooth-control",
		[]byte(`{"action":"pause","session":{"sessionId":"` + testSpeakerID + `","runtimeId":"` + testSpeakerID + `","incarnation":1}}`)},
	{"testNodeMediaPath", http.MethodPost, "/media-path-test", []byte(mediaPathJSON(9))},
}

// builtOps are the operations that answer, besides getNodeStatus.
var builtOps = []op{
	{"listNodeOutputs", http.MethodGet, "/outputs", nil},
	{"selectNodeOutput", http.MethodPut, "/outputs/selected", []byte(`{"outputId":"analog"}`)},
	{"getNodeVolume", http.MethodGet, "/volume", nil},
	{"setNodeVolume", http.MethodPost, "/volume", []byte(`{"volume":40}`)},
	{"readNodeLogs", http.MethodGet, "/logs", nil},
}

func allOps() []op {
	return slices.Concat([]op{{"getNodeStatus", http.MethodGet, "/status", nil}}, builtOps, stubOps)
}

func contentTypeOf(o op) string {
	if o.body != nil {
		return "application/json"
	}
	return ""
}

// Verifies: FR-SEC-003, NFR-AUDIO-003, CON-DISC-001 (ADR 0015): only the
// pinned server control key may call the Node API; a missing or foreign
// key, including another node's identity, answers 401 unauthenticated.
func TestUnauthenticatedCallers(t *testing.T) {
	h := start(t, Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"})
	cases := []struct {
		name  string
		certs []tls.Certificate
	}{
		{"no client certificate", nil},
		{"throwaway certificate", []tls.Certificate{throwawayCert(t)}},
		{"another node's identity", []tls.Certificate{mustIdentity(t).TLSCertificate()}},
		{"the node's own identity", []tls.Certificate{h.node.TLSCertificate()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := h.client(tc.certs...)
			for _, o := range append(allOps(), op{"unknown route", http.MethodGet, "/nope", nil}) {
				code, raw := h.do(t, c, o.method, o.path, contentTypeOf(o), o.body)
				if code != http.StatusUnauthorized {
					t.Fatalf("%s: status %d, want 401 (%s)", o.name, code, raw)
				}
				e := decodeError(t, raw)
				if e.Error.Code != codeUnauthenticated || e.Error.Details != nil {
					t.Errorf("%s: body %s, want unauthenticated with no details", o.name, raw)
				}
			}
		})
	}
}

// Verifies: CON-DISC-001, ADR 0015: before a controller key is pinned
// (node not set up) nobody can call the Node API.
func TestNoPinYet(t *testing.T) {
	h := start(t, Status{})
	code, raw := h.do(t, h.client(h.controller.TLSCertificate()), http.MethodGet, "/status", "", nil)
	if code != http.StatusUnauthorized || decodeError(t, raw).Error.Code != codeUnauthenticated {
		t.Fatalf("status %d %s, want 401 unauthenticated", code, raw)
	}
}

// Verifies: FR-SEC-003: the pin is read per request, so a new pin after a
// fresh setup locks out the old controller at once.
func TestPinChange(t *testing.T) {
	h := start(t, Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"})
	c := h.client(h.controller.TLSCertificate())
	if code, raw := h.do(t, c, http.MethodGet, "/status", "", nil); code != http.StatusOK {
		t.Fatalf("before the change: status %d %s", code, raw)
	}
	h.state.set(Status{PinnedControllerFingerprint: mustIdentity(t).Fingerprint()})
	if code, raw := h.do(t, c, http.MethodGet, "/status", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("after the change: status %d %s, want 401", code, raw)
	}
}

// Verifies: FR-PLAY-012, NFR-AUDIO-003 (getNodeStatus, controller_any):
// the pinned controller reads the node's state; with no outputs and no
// session the output and session are null and the volume is 100.
func TestGetNodeStatus(t *testing.T) {
	cases := []struct {
		name string
		st   Status
		want map[string]any
	}{
		{
			"adopted and paired",
			Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"},
			map[string]any{
				"speakerId": testSpeakerID, "paired": true, "agentVersion": "1.2.3-test",
				"selectedOutputId": "analog", "volume": float64(100), "localSession": nil,
			},
		},
		{
			// Verifies: node-api.yaml: a node without a credential still
			// answers getNodeStatus (controller_any).
			"pinned, not registered, not paired",
			Status{PinnedControllerFingerprint: "pinned"},
			map[string]any{
				"speakerId": nil, "paired": false, "agentVersion": "1.2.3-test",
				"selectedOutputId": "analog", "volume": float64(100), "localSession": nil,
			},
		},
		{
			"pinned, registered, not paired",
			Status{SpeakerID: testSpeakerID, PinnedControllerFingerprint: "pinned"},
			map[string]any{
				"speakerId": testSpeakerID, "paired": false, "agentVersion": "1.2.3-test",
				"selectedOutputId": "analog", "volume": float64(100), "localSession": nil,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := start(t, tc.st)
			code, raw := h.do(t, h.client(h.controller.TLSCertificate()), http.MethodGet, "/status", "", nil)
			if code != http.StatusOK {
				t.Fatalf("status %d %s, want 200", code, raw)
			}
			// The NodeStatus schema: no unknown members, required ones present.
			var typed nodeapi.NodeStatus
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&typed); err != nil {
				t.Fatalf("body %s is not a NodeStatus: %v", raw, err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"speakerId", "paired", "selectedOutputId", "volume", "localSession"} {
				if _, ok := got[k]; !ok {
					t.Errorf("required member %q missing from %s", k, raw)
				}
			}
			if len(got) != len(tc.want) {
				t.Errorf("body %s, want exactly %v", raw, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

// Verifies: node-api.yaml "Transport and authentication": a node that holds
// no node credential answers every operation except getNodeStatus with 403
// forbidden.
func TestNotPairedIsForbidden(t *testing.T) {
	h := start(t, Status{SpeakerID: testSpeakerID, PinnedControllerFingerprint: "pinned"})
	c := h.client(h.controller.TLSCertificate())
	for _, o := range slices.Concat(builtOps, stubOps) {
		code, raw := h.do(t, c, o.method, o.path, contentTypeOf(o), o.body)
		if code != http.StatusForbidden {
			t.Fatalf("%s: status %d %s, want 403", o.name, code, raw)
		}
		if e := decodeError(t, raw); e.Error.Code != codeForbidden {
			t.Errorf("%s: code %q, want forbidden", o.name, e.Error.Code)
		}
	}
}

// Verifies: node-api.yaml "Request rules", FR-SEC-001: content type, the
// 64 KiB limit, strict decoding, and the unknown route.
func TestRequestRules(t *testing.T) {
	h := start(t, Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"})
	c := h.client(h.controller.TLSCertificate())
	big := []byte(`{"volume":40,"x":"` + strings.Repeat("a", MaxBodyBytes) + `"}`)
	cases := []struct {
		name, method, path, ct string
		body                   []byte
		status                 int
		code, field            string
	}{
		{"oversized body", http.MethodPost, "/volume", "application/json", big, http.StatusRequestEntityTooLarge, codeBodyTooLarge, ""},
		{"wrong content type", http.MethodPost, "/volume", "text/plain", []byte(`{"volume":40}`), http.StatusBadRequest, codeInvalidContentType, ""},
		{"missing content type", http.MethodPut, "/outputs/selected", "", []byte(`{"outputId":"a"}`), http.StatusBadRequest, codeInvalidContentType, ""},
		{"content type with charset", http.MethodPost, "/sessions/" + testSpeakerID + "/stop", "application/json; charset=utf-8", []byte(`{}`), http.StatusInternalServerError, codeInternalError, ""},
		{"unknown member", http.MethodPost, "/volume", "application/json", []byte(`{"volume":40,"extra":1}`), http.StatusBadRequest, codeValidationFailed, "/extra"},
		{"wrong type", http.MethodPost, "/volume", "application/json", []byte(`{"volume":"loud"}`), http.StatusBadRequest, codeValidationFailed, "/volume"},
		{"not JSON", http.MethodPost, "/volume", "application/json", []byte(`{"volume":`), http.StatusBadRequest, codeInvalidRequest, ""},
		{"trailing data", http.MethodPost, "/volume", "application/json", []byte(`{"volume":40} {}`), http.StatusBadRequest, codeInvalidRequest, ""},
		{"empty required body", http.MethodPost, "/volume", "application/json", nil, http.StatusBadRequest, codeInvalidRequest, ""},
		{"malformed path parameter", http.MethodPost, "/sessions/not-a-uuid/stop", "", nil, http.StatusBadRequest, codeInvalidRequest, ""},
		{"unknown route", http.MethodGet, "/nope", "", nil, http.StatusNotFound, codeNotFound, ""},
		{"wrong method", http.MethodDelete, "/status", "", nil, http.StatusNotFound, codeNotFound, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, raw := h.do(t, c, tc.method, tc.path, tc.ct, tc.body)
			if code != tc.status {
				t.Fatalf("status %d %s, want %d", code, raw, tc.status)
			}
			e := decodeError(t, raw)
			if e.Error.Code != tc.code {
				t.Errorf("code %q, want %q", e.Error.Code, tc.code)
			}
			if tc.field != "" {
				if e.Error.Details == nil || e.Error.Details.Fields == nil || len(*e.Error.Details.Fields) != 1 ||
					(*e.Error.Details.Fields)[0].Field != tc.field {
					t.Errorf("body %s does not name field %s", raw, tc.field)
				}
			}
		})
	}
}

// Verifies: ADR 0015, FR-SEC-002: the listener serves the node key over
// TLS 1.3 only.
func TestServerPresentsNodeIdentity(t *testing.T) {
	h := start(t, Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"})
	if code, raw := h.do(t, h.client(h.controller.TLSCertificate()), http.MethodGet, "/status", "", nil); code != http.StatusOK {
		t.Fatalf("status %d %s", code, raw)
	}
	h.mu.Lock()
	got := h.serverFP
	h.mu.Unlock()
	if got != h.node.Fingerprint() {
		t.Errorf("server fingerprint %s, want the node identity %s", got, h.node.Fingerprint())
	}

	old := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // only the version matters here
		Certificates:       []tls.Certificate{h.controller.TLSCertificate()},
	}}}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, h.base+"/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := old.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("a TLS 1.2 client was served")
	}
}

func TestServeShutsDownOnCancel(t *testing.T) {
	srv := New(Options{Identity: mustIdentity(t), Status: func() Status { return Status{} }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, "127.0.0.1:0") }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

// fakeNow is a clock the rate-limit test moves by hand.
type fakeNow struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeNow) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeNow) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// Verifies: NFR-SEC-001 (the Node API limits requests per source address:
// the pinned control key and other callers each have their own rate, the
// next request is refused 429 rate_limited with Retry-After and takes no
// token, and the rate comes back over the minute)
func TestRateLimitPerSource(t *testing.T) {
	clock := &fakeNow{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	h := startWith(t, Status{SpeakerID: testSpeakerID, Paired: true, PinnedControllerFingerprint: "pinned"}, func(o *Options) {
		o.ControllerPerMinute, o.OthersPerMinute, o.now = 3, 2, clock.now
	})
	controller := h.client(h.controller.TLSCertificate())
	stranger := h.client(throwawayCert(t))
	get := func(c *http.Client) (int, string, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, h.base+"/status", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		code := ""
		if resp.StatusCode >= 400 {
			code = decodeError(t, raw).Error.Code
		}
		return resp.StatusCode, code, resp.Header.Get("Retry-After")
	}
	for i := range 2 {
		if st, code, _ := get(stranger); st != http.StatusUnauthorized {
			t.Fatalf("stranger call %d: %d %s, want 401", i, st, code)
		}
	}
	if st, code, ra := get(stranger); st != http.StatusTooManyRequests || code != codeRateLimited || ra != "30" {
		t.Fatalf("stranger's third call: %d %s Retry-After %q, want 429 rate_limited 30", st, code, ra)
	}
	// The stranger's rate does not touch the controller's on the same address.
	for i := range 3 {
		if st, code, _ := get(controller); st != http.StatusOK {
			t.Fatalf("controller call %d: %d %s, want 200", i, st, code)
		}
	}
	if st, code, ra := get(controller); st != http.StatusTooManyRequests || code != codeRateLimited || ra != "20" {
		t.Fatalf("controller's fourth call: %d %s Retry-After %q, want 429 rate_limited 20", st, code, ra)
	}
	clock.add(19 * time.Second)
	if st, _, ra := get(controller); st != http.StatusTooManyRequests || ra != "1" {
		t.Fatalf("controller after 19 s: %d Retry-After %q, want 429 with 1 (a refused call takes no token)", st, ra)
	}
	clock.add(time.Second)
	if st, code, _ := get(controller); st != http.StatusOK {
		t.Fatalf("controller after 20 s: %d %s, want 200", st, code)
	}
}
