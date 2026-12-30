package controlclient

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contracttest"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

const (
	speakerID  = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b"
	pairCode   = "7KQ2-M9XD"
	credential = "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde" //nolint:gosec // a test value of 43 base64url characters
)

// seen is what the test server recorded of one request.
type seen struct {
	method, path, contentType, auth, body string
	clientFP                              string
}

// testServer is a Client API stand-in on its own TLS key, which swap
// replaces, so one client can meet a second server key at the same address.
// It checks every request it receives against client-api.yaml and fails the
// test on a violation (CON-SYS-001).
type testServer struct {
	*httptest.Server
	t        testing.TB
	contract *contracttest.Contract
	cert     atomic.Pointer[tls.Certificate]
	fp       atomic.Value // string
	hits     atomic.Int32

	mu   sync.Mutex
	last seen
	h    http.HandlerFunc
	raw  http.HandlerFunc
}

func newKey(t *testing.T) *identity.Identity {
	t.Helper()
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newServer(t *testing.T, h http.HandlerFunc) *testServer {
	t.Helper()
	ts := &testServer{h: h, t: t, contract: contracttest.LoadContract(t, "client-api.yaml")}
	ts.swap(t)
	ts.Server = httptest.NewUnstartedServer(http.HandlerFunc(ts.serve))
	// GetConfigForClient, not GetCertificate: without SNI (an IP address)
	// tls would use httptest's own certificate instead.
	ts.TLS = &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return &tls.Config{
				MinVersion:   tls.VersionTLS13,
				ClientAuth:   tls.RequireAnyClientCert,
				Certificates: []tls.Certificate{*ts.cert.Load()},
			}, nil
		},
	}
	ts.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshakes are expected
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

// swap gives the server a fresh control key.
func (ts *testServer) swap(t *testing.T) {
	t.Helper()
	id := newKey(t)
	c := id.TLSCertificate()
	ts.cert.Store(&c)
	ts.fp.Store(id.Fingerprint())
}

func (ts *testServer) fingerprint() string { return ts.fp.Load().(string) }

func (ts *testServer) handle(h http.HandlerFunc) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.h = h
}

func (ts *testServer) seen() seen {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.last
}

// handleRaw sets a handler that gets the request body unread (a stream).
func (ts *testServer) handleRaw(h http.HandlerFunc) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.raw = h
}

func (ts *testServer) serve(w http.ResponseWriter, r *http.Request) {
	ts.hits.Add(1)
	ts.mu.Lock()
	raw := ts.raw
	ts.mu.Unlock()
	if err := ts.contract.CheckRequest(r); err != nil {
		ts.t.Errorf("%v", err)
	}
	if raw != nil {
		raw(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s := seen{method: r.Method, path: r.URL.Path, contentType: r.Header.Get("Content-Type"),
		auth: r.Header.Get("Authorization"), body: string(body)}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		s.clientFP = identity.SPKIFingerprint(r.TLS.PeerCertificates[0])
	}
	ts.mu.Lock()
	ts.last = s
	h := ts.h
	ts.mu.Unlock()
	h(w, r)
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func errBody(code string) string {
	return fmt.Sprintf(`{"error":{"code":%q,"message":"m"}}`, code)
}

func newClient(t *testing.T, ts *testServer, node *identity.Identity, pin string, onPin func(string) error) *Client {
	t.Helper()
	// Long for a host that is many times too slow (BUG-080); a test of the limit sets its own.
	c, err := New(Options{BaseURL: ts.URL, Identity: node, PinnedFingerprint: pin, OnPin: onPin, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var registered = fmt.Sprintf(`{"speakerId":%q,"adoptionState":"pending","heartbeatIntervalSeconds":10}`, speakerID)

// Verifies: ADR 0015, CON-DISC-001 (configured pin; the node certificate as the client certificate)
// Verifies: FR-DISC-001 (registration sends nodeApiPort, no credential)
func TestConfiguredPinAcceptedWithNodeCertificate(t *testing.T) {
	ts := newServer(t, reply(http.StatusOK, registered))
	node := newKey(t)
	c := newClient(t, ts, node, strings.ToUpper(ts.fingerprint()[:7])+ts.fingerprint()[7:], nil)

	got, err := c.Register(t.Context(), 7443)
	if err != nil {
		t.Fatal(err)
	}
	want := RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionPending, HeartbeatIntervalSeconds: 10}
	if got != want {
		t.Fatalf("Register = %+v, want %+v", got, want)
	}
	s := ts.seen()
	if s.clientFP != node.Fingerprint() {
		t.Errorf("client certificate %s, want the node identity %s", s.clientFP, node.Fingerprint())
	}
	if s.method != http.MethodPost || s.path != "/client/v1/registrations" {
		t.Errorf("request %s %s", s.method, s.path)
	}
	if s.contentType != "application/json" || s.body != `{"nodeApiPort":7443}` {
		t.Errorf("content type %q, body %q", s.contentType, s.body)
	}
	if s.auth != "" {
		t.Errorf("registration sent Authorization %q", s.auth)
	}
	if c.Pin() != ts.fingerprint() {
		t.Errorf("Pin() = %q", c.Pin())
	}
}

// Verifies: ADR 0015, CON-DISC-001 (a configured pin refuses any other key before a request is sent)
func TestConfiguredPinMismatch(t *testing.T) {
	ts := newServer(t, reply(http.StatusOK, registered))
	other := newKey(t).Fingerprint()
	c := newClient(t, ts, newKey(t), other, func(string) error {
		t.Error("OnPin called with a configured pin")
		return nil
	})

	_, err := c.Register(t.Context(), 7443)
	if !errors.Is(err, ErrPinMismatch) {
		t.Fatalf("err = %v, want ErrPinMismatch", err)
	}
	var pe *PinMismatchError
	if !errors.As(err, &pe) || pe.Seen != ts.fingerprint() || pe.Pinned != other {
		t.Fatalf("PinMismatchError = %+v", pe)
	}
	if n := ts.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the handler", n)
	}
}

// Verifies: ADR 0015, CON-DISC-001 (trust on first use pins once; a later different key fails)
func TestTrustOnFirstUse(t *testing.T) {
	ts := newServer(t, reply(http.StatusOK, registered))
	var calls []string
	c := newClient(t, ts, newKey(t), "", func(fp string) error {
		if ts.hits.Load() != 0 {
			t.Error("OnPin called after the request reached the server")
		}
		calls = append(calls, fp)
		return nil
	})
	first := ts.fingerprint()
	for range 3 {
		if _, err := c.Register(t.Context(), 7443); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 1 || calls[0] != first {
		t.Fatalf("OnPin calls = %v, want once with %s", calls, first)
	}
	if c.Pin() != first {
		t.Fatalf("Pin() = %q, want %q", c.Pin(), first)
	}

	ts.swap(t) // the same address now presents another key
	hits := ts.hits.Load()
	_, err := c.Register(t.Context(), 7443)
	var pe *PinMismatchError
	if !errors.Is(err, ErrPinMismatch) || !errors.As(err, &pe) || pe.Seen != ts.fingerprint() || pe.Pinned != first {
		t.Fatalf("err = %v, want a mismatch of %s against %s", err, ts.fingerprint(), first)
	}
	if ts.hits.Load() != hits {
		t.Fatal("a request reached the server with the other key")
	}
	if len(calls) != 1 || c.Pin() != first {
		t.Fatalf("the pin changed: calls %v, pin %q", calls, c.Pin())
	}
}

// Verifies: FR-DISC-001, FR-DISC-002 (registerNode answers mapped to the adoption state)
func TestRegisterAnswers(t *testing.T) {
	result := func(st, extra string) string {
		return fmt.Sprintf(`{"speakerId":%q,"adoptionState":%q,"heartbeatIntervalSeconds":7%s}`, speakerID, st, extra)
	}
	tests := []struct {
		name    string
		h       http.HandlerFunc
		want    RegisterResult
		status  int
		code    string
		wantErr bool
	}{
		{name: "pending", h: reply(200, result("pending", "")),
			want: RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionPending, HeartbeatIntervalSeconds: 7}},
		{name: "adopted, pairing open", h: reply(200, result("adopted", `,"pairingComplete":false`)),
			want: RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionAdopted, HeartbeatIntervalSeconds: 7}},
		{name: "adopted, pairing complete", h: reply(200, result("adopted", `,"pairingComplete":true`)),
			want: RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionAdopted, HeartbeatIntervalSeconds: 7, PairingComplete: true}},
		{name: "rejected", h: reply(200, result("rejected", "")),
			want: RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionRejected, HeartbeatIntervalSeconds: 7}},
		{name: "unknown state", h: reply(200, result("lost", "")), wantErr: true},
		{name: "400", h: reply(400, errBody("validation_failed")), status: 400, code: "validation_failed", wantErr: true},
		{name: "401", h: reply(401, errBody("unauthenticated")), status: 401, code: "unauthenticated", wantErr: true},
		{name: "429", h: reply(429, errBody("rate_limited")), status: 429, code: "rate_limited", wantErr: true},
		{name: "503", h: reply(503, errBody("database_unavailable")), status: 503, code: "database_unavailable", wantErr: true},
		{name: "502 without envelope", h: reply(502, "<html>"), status: 502, wantErr: true},
	}
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts.handle(tt.h)
			got, err := c.Register(t.Context(), 1)
			if !tt.wantErr {
				if err != nil || got != tt.want {
					t.Fatalf("Register = %+v, %v; want %+v", got, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Register = %+v, want an error", got)
			}
			checkAPIError(t, err, tt.status, tt.code)
		})
	}
	ts.handle(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "1800")
		reply(429, errBody("rate_limited"))(w, r)
	})
	_, err := c.Register(t.Context(), 1)
	if d, ok := RetryAfterOf(err); !ok || d != 30*time.Minute {
		t.Errorf("Retry-After of a refused registration = %v %v, want 30m", d, ok)
	}
	if IsUnauthorized(errors.New("x")) || IsNotFound(nil) || IsCredentialClaimed(nil) {
		t.Error("a helper matched a non-API error")
	}
}

// Verifies: FR-DISC-004 (only a 404 with the not_found envelope means the
// server no longer knows the node; a bare 404 is retried, not terminal)
func TestIsNotFoundNeedsTheEnvelope(t *testing.T) {
	if !IsNotFound(&APIError{Status: 404, Code: CodeNotFound}) {
		t.Error("404 not_found not reported")
	}
	if IsNotFound(&APIError{Status: 404}) || IsNotFound(&APIError{Status: 404, Code: "other"}) {
		t.Error("a 404 without the not_found code was reported")
	}
}

// checkAPIError checks err against an *APIError of status and code, or
// that it is none when status is 0.
func checkAPIError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var ae *APIError
	if status == 0 {
		if errors.As(err, &ae) {
			t.Fatalf("err = %v, want no APIError", err)
		}
		return
	}
	if !errors.As(err, &ae) || ae.Status != status || ae.Code != code {
		t.Fatalf("err = %v (%+v), want APIError %d %q", err, ae, status, code)
	}
	if IsUnauthorized(err) != (status == 401) || IsNotFound(err) != (status == 404 && code == CodeNotFound) ||
		IsCredentialClaimed(err) != (status == 409 && code == CodeCredentialAlreadyClaimed) {
		t.Fatalf("helpers disagree with %d %q", status, code)
	}
}

// Verifies: FR-DISC-002 (a fresh pairing code; errors of requestPairingCode; the code stays out of logs)
func TestRequestPairingCode(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)

	ts.handle(reply(201, fmt.Sprintf(`{"code":%q,"expiresAt":"2026-11-27T10:10:00Z"}`, pairCode)))
	got, err := c.RequestPairingCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Code != pairCode || !got.ExpiresAt.Equal(time.Date(2026, 11, 27, 10, 10, 0, 0, time.UTC)) {
		t.Fatalf("code = %#v", got)
	}
	s := ts.seen()
	if s.method != http.MethodPost || s.path != "/client/v1/pairing-codes" || s.auth != "" {
		t.Fatalf("request %s %s auth %q", s.method, s.path, s.auth)
	}
	var buf strings.Builder
	slog.New(slog.NewTextHandler(&buf, nil)).Info("code", "code", got)
	for _, out := range []string{fmt.Sprint(got), fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got), buf.String()} {
		if strings.Contains(out, pairCode) {
			t.Errorf("pairing code in %q", out)
		}
	}

	for _, tt := range []struct {
		status int
		code   string
	}{{401, "unauthenticated"}, {404, "not_found"}, {409, CodeSpeakerNotPending}, {429, "rate_limited"}, {500, "internal_error"}} {
		ts.handle(reply(tt.status, errBody(tt.code)))
		_, err := c.RequestPairingCode(t.Context())
		checkAPIError(t, err, tt.status, tt.code)
	}
	// A 201 without a code body is not a success.
	ts.handle(reply(201, `{"code":"`+pairCode+`"`))
	if _, err := c.RequestPairingCode(t.Context()); err == nil || strings.Contains(err.Error(), pairCode) {
		t.Fatalf("err = %v, want a decode error without the code", err)
	}
}

// Verifies: FR-DISC-002 (BUG-166: how long a code is valid comes from the
// server's clock alone)
func TestPairingCodeValidity(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	for date, want := range map[string]time.Duration{
		"Fri, 27 Nov 2026 10:00:00 GMT": 10*time.Minute - time.Second,
		"Fri, 27 Nov 2026 11:00:00 GMT": 0,
		"yesterday":                     0,
	} {
		ts.handle(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Date", date)
			reply(201, fmt.Sprintf(`{"code":%q,"expiresAt":"2026-11-27T10:10:00Z"}`, pairCode))(w, r)
		})
		got, err := c.RequestPairingCode(t.Context())
		if err != nil || got.ValidFor != want {
			t.Errorf("answer of %s: valid for %v, %v, want %v", date, got.ValidFor, err, want)
		}
	}
}

// Verifies: IR-DISC-001 (the credential is delivered only by the pairing exchange, sent without a credential)
// Verifies: NFR-DISC-003 (409 credential_already_claimed is told apart; the credential stays out of logs)
func TestIssueCredential(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)

	ts.handle(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		reply(201, fmt.Sprintf(`{"speakerId":%q,"credential":%q,"heartbeatIntervalSeconds":10}`, speakerID, credential))(w, r)
	})
	got, err := c.IssueCredential(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != credential || got.SpeakerID != speakerID || got.HeartbeatIntervalSeconds != 10 {
		t.Fatalf("credential = %+v", got)
	}
	s := ts.seen()
	if s.method != http.MethodPost || s.path != "/client/v1/pairing/credential" || s.auth != "" {
		t.Fatalf("request %s %s auth %q", s.method, s.path, s.auth)
	}
	var buf strings.Builder
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("issued", "credential", got)
	for _, out := range []string{fmt.Sprint(got), fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got), buf.String()} {
		if strings.Contains(out, credential) {
			t.Errorf("credential in %q", out)
		}
	}

	for _, tt := range []struct {
		status int
		code   string
	}{{401, "unauthenticated"}, {404, "not_found"}, {409, CodeSpeakerNotAdopted}, {409, CodeCredentialAlreadyClaimed}, {429, "rate_limited"}, {503, "database_unavailable"}} {
		ts.handle(reply(tt.status, errBody(tt.code)))
		_, err := c.IssueCredential(t.Context())
		checkAPIError(t, err, tt.status, tt.code)
	}
}

// Verifies: FR-DISC-004 (heartbeat with the credential as bearer; its errors)
// Verifies: NFR-DISC-003 (the credential is sent only as Authorization: Bearer and never in an error)
func TestHeartbeat(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)

	ts.handle(reply(200, fmt.Sprintf(`{"speakerId":%q,"adoptionState":"adopted","heartbeatIntervalSeconds":12}`, speakerID)))
	got, err := c.Heartbeat(t.Context(), credential)
	if err != nil {
		t.Fatal(err)
	}
	want := HeartbeatResult{SpeakerID: speakerID, AdoptionState: state.AdoptionAdopted, HeartbeatIntervalSeconds: 12}
	if got != want {
		t.Fatalf("Heartbeat = %+v, want %+v", got, want)
	}
	s := ts.seen()
	if s.method != http.MethodPost || s.path != "/client/v1/heartbeats" || s.auth != "Bearer "+credential {
		t.Fatalf("request %s %s auth %q", s.method, s.path, s.auth)
	}
	if s.contentType != "application/json" || s.body != "{}" {
		t.Fatalf("content type %q, body %q", s.contentType, s.body)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.body), &body); err != nil || len(body) != 0 {
		t.Fatalf("body %q", s.body)
	}

	for _, tt := range []struct {
		status int
		code   string
	}{{400, "validation_failed"}, {401, "unauthenticated"}, {404, "not_found"}, {429, "rate_limited"}, {500, "internal_error"}, {503, "database_unavailable"}} {
		ts.handle(reply(tt.status, errBody(tt.code)))
		_, err := c.Heartbeat(t.Context(), credential)
		checkAPIError(t, err, tt.status, tt.code)
		if strings.Contains(err.Error(), credential) {
			t.Fatalf("credential in %q", err)
		}
	}

	ts.handle(reply(200, fmt.Sprintf(`{"speakerId":%q,"adoptionState":"pending","heartbeatIntervalSeconds":12}`, speakerID)))
	if _, err := c.Heartbeat(t.Context(), credential); err == nil {
		t.Fatal("a heartbeat answer other than adopted was accepted")
	}
	hits := ts.hits.Load()
	if _, err := c.Heartbeat(t.Context(), ""); err == nil || ts.hits.Load() != hits {
		t.Fatal("a heartbeat without a credential was sent")
	}
}
