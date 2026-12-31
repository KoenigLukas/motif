package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// fakePinger is a database that is reachable or not.
type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

type envelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeEnvelope(t *testing.T, resp *http.Response) envelope {
	t.Helper()
	var e envelope
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
		t.Fatalf("body is not the error envelope: %v", err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	return e
}

func do(t *testing.T, c *http.Client, method, url, body string, header map[string]string) *http.Response {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	permRecord(t, c, req, resp)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// Verifies: FR-OPS-008 (Readiness endpoint: unauthenticated, success and failure)
func TestGetReadiness(t *testing.T) {
	tests := []struct {
		name       string
		db         Pinger
		wantStatus int
		want       string
	}{
		{name: "database reachable", db: fakePinger{}, wantStatus: 200, want: `{"database":"reachable","ready":true}`},
		{name: "database unreachable", db: fakePinger{err: errors.New("down")}, wantStatus: 503, want: `{"database":"unreachable","ready":false}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: tc.db, Logger: discard()}), "app-api.yaml", nil)
			resp := do(t, c, http.MethodGet, srv.URL+"/api/v1/health/ready", "", nil)
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.wantStatus || strings.TrimSpace(string(body)) != tc.want {
				t.Errorf("got %d %s, want %d %s", resp.StatusCode, body, tc.wantStatus, tc.want)
			}
			if resp.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", resp.Header.Get("Cache-Control"))
			}
		})
	}
}

// Verifies: NFR-PERM-001 (deny by default), IR-SEC-001, IR-SEC-003
func TestUnimplementedOperationsAreDenied(t *testing.T) {
	permRecPause(t) // a server without a session store is no denial test of the real rules
	srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Origin: testOrigin, Logger: discard()}), "app-api.yaml", nil)
	tests := []struct {
		name, method, path, body string
		header                   map[string]string
		wantStatus               int
		wantCode                 errcode.Code
	}{
		// Without a session store every operation that needs a credential answers 401.
		{name: "authenticated without cookie", method: "GET", path: "/api/v1/me", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with unknown cookie", method: "GET", path: "/api/v1/me", header: map[string]string{"Cookie": "__Host-motif_access=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "admin", method: "GET", path: "/api/v1/users", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "refresh", method: "POST", path: "/api/v1/auth/refresh", header: map[string]string{"Origin": testOrigin}, wantStatus: 401, wantCode: errcode.Unauthenticated},
		// The rule is checked before the path parameter is parsed.
		{name: "item route with malformed id", method: "GET", path: "/api/v1/speakers/not-a-uuid", wantStatus: 401, wantCode: errcode.Unauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := do(t, c, tc.method, srv.URL+tc.path, tc.body, tc.header)
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if e := decodeEnvelope(t, resp); e.Error.Code != string(tc.wantCode) || e.Error.Message == "" {
				t.Errorf("envelope = %+v, want code %s", e, tc.wantCode)
			}
		})
	}

	// A public operation that is not implemented yet is refused. The case
	// uses the first such operation at run time, so it keeps testing the
	// rule while public operations get implemented. Its request is sent
	// without the body the operation may require, so only the answer is
	// validated against the contract.
	t.Run("public not implemented", func(t *testing.T) {
		o, ok := firstUnimplementedPublic()
		if !ok {
			t.Skip("every public App API operation is implemented; nothing left to refuse")
		}
		loose := newClient(t, srv, "")
		loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, loose.Transport, contracttest.Answers)
		path := operations.App.BasePath + pathParam.ReplaceAllString(o.Path, unknownID)
		resp := do(t, loose, o.Method, srv.URL+path, "", map[string]string{"Origin": testOrigin})
		if resp.StatusCode != 403 {
			t.Errorf("%s: status = %d, want 403", o.ID, resp.StatusCode)
		}
		if e := decodeEnvelope(t, resp); e.Error.Code != string(errcode.Forbidden) || e.Error.Message == "" {
			t.Errorf("%s: envelope = %+v, want code forbidden", o.ID, e)
		}
	})
}

// unknownID stands in for path parameters of operations without a handler.
const unknownID = "0190a8c0-0000-7000-8000-000000000001"

// firstUnimplementedPublic returns the first public App API operation that
// has no handler yet.
func firstUnimplementedPublic() (operations.Operation, bool) {
	for _, o := range operations.App.Operations {
		if o.Authorization != nil && o.Authorization.Kind == "public" && !appImplemented[o.ID] {
			return o, true
		}
	}
	return operations.Operation{}, false
}

// Verifies: NFR-PERM-001 (an operation without an x-motif-authorization rule answers 403 for every caller)
func TestOperationWithoutRuleIsForbidden(t *testing.T) {
	api := operations.API{BasePath: "/x", Operations: []operation{
		{ID: "ruleless", Handler: "Ruleless", Method: "GET", Path: "/ruleless"},
		{ID: "open", Handler: "Open", Method: "GET", Path: "/open", Authorization: &operations.Authorization{Kind: "public"}},
	}}
	m := newMux(api, map[string]bool{"ruleless": true, "open": true}, errcode.Forbidden, publicOnly{}, discard())
	called := map[string]bool{}
	for _, o := range api.Operations {
		m.HandleFunc(o.Pattern(api.BasePath), func(w http.ResponseWriter, _ *http.Request) {
			called[o.ID] = true
			w.WriteHeader(http.StatusNoContent)
		})
	}
	// An operation the table does not know is denied too.
	m.HandleFunc("GET /x/unknown", func(http.ResponseWriter, *http.Request) { called["unknown"] = true })

	for path, want := range map[string]int{"/x/ruleless": 403, "/x/unknown": 403, "/x/open": 204} {
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", path, rec.Code, want)
		}
	}
	if called["ruleless"] || called["unknown"] || !called["open"] {
		t.Errorf("handlers called: %v", called)
	}
}

type operation = operations.Operation

// publicOnly admits rule kind public only.
type publicOnly struct{}

func (publicOnly) Admit(w http.ResponseWriter, r *http.Request, op operations.Operation) *http.Request {
	if op.Authorization.Kind == "public" {
		return r
	}
	WriteError(w, errcode.Unauthenticated, "Authentication is required.")
	return nil
}

func TestWebBundleWithSPAFallback(t *testing.T) {
	bundle := fstest.MapFS{
		"index.html":    {Data: []byte("<p>index</p>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Bundle: bundle, Logger: discard()}), "", nil)
	for path, want := range map[string]string{
		"/": "<p>index</p>", "/index.html": "<p>index</p>", "/rooms/123": "<p>index</p>",
		"/assets/app.js": "console.log(1)", "/assets/": "<p>index</p>",
	} {
		resp := do(t, c, http.MethodGet, srv.URL+path, "", nil)
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || string(body) != want {
			t.Errorf("GET %s = %d %q, want 200 %q", path, resp.StatusCode, body, want)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Strict-Transport-Security") != "" {
			t.Errorf("GET %s: security headers %v", path, resp.Header)
		}
	}
}

// clientCert is a self-signed node key, as node setup would create it.
func clientCert(t *testing.T) tls.Certificate {
	t.Helper()
	dir := t.TempDir()
	if _, err := keys.Init(keys.InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(dir+"/"+keys.ControlCertFile, dir+"/"+keys.ControlKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// Verifies: NFR-PERM-001 (Client API deny by default), ADR 0015 (no handshake failure without a client certificate)
func TestClientAPIDenied(t *testing.T) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert}
	srv, c := tlsServer(t, NewClient(ClientOptions{Logger: discard()}), "client-api.yaml", tlsCfg)

	withCert := newClient(t, srv, "client-api.yaml", clientCert(t))

	registration := `{"nodeApiPort":8445}`
	tests := []struct {
		name       string
		client     *http.Client
		path, body string
		wantStatus int
		wantCode   errcode.Code
	}{
		{name: "node_key without certificate", client: c, path: "/client/v1/registrations", body: registration, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node needs the credential", client: withCert, path: "/client/v1/heartbeats", body: `{}`, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node_key_adopted without certificate", client: c, path: "/client/v1/pairing/credential", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node_key_adopted, unknown key", client: withCert, path: "/client/v1/pairing/credential", wantStatus: 404, wantCode: errcode.NotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := do(t, tc.client, http.MethodPost, srv.URL+tc.path, tc.body, map[string]string{"Content-Type": "application/json"})
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if e := decodeEnvelope(t, resp); e.Error.Code != string(tc.wantCode) {
				t.Errorf("code = %q, want %s", e.Error.Code, tc.wantCode)
			}
		})
	}
}

// Verifies: IR-SEC-001 (a panicking handler still yields one enveloped answer)
func TestPanicRecovery(t *testing.T) {
	h := recoverPanics("boom", discard(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"internal_error"`) {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

// Verifies: NFR-OPS-004 (the request log does not show a request the client
// cancelled as a fault of the server, BUG-131)
func TestRequestLogOfCancelledRequest(t *testing.T) {
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name         string
		ctx          context.Context
		answer, want int
	}{
		{"client gone", gone, 500, 499},
		{"a fault", t.Context(), 500, 500},
		{"answered before the client left", gone, 200, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := logRequests("listRooms", "GET /api/v1/rooms", slog.New(slog.NewJSONHandler(&logs, nil)), nil,
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.answer) }))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(tc.ctx, http.MethodGet, "/", nil))
			if rec.Code != tc.answer {
				t.Errorf("answered %d, want %d", rec.Code, tc.answer)
			}
			if want := fmt.Sprintf(`"status":%d`, tc.want); !strings.Contains(logs.String(), want) {
				t.Errorf("log lacks %s: %s", want, logs.String())
			}
		})
	}
}

// Verifies: NFR-OPS-002 (request logs carry the operationId, never cookies, query strings or raw paths)
func TestRequestLogHasNoSecrets(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Logger: log}), "", nil)
	const secret = "SECRETCOOKIEVALUE"
	do(t, c, http.MethodGet, srv.URL+"/api/v1/speakers/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b?password=hunter2", "",
		map[string]string{"Cookie": "__Host-motif_access=" + secret, "Authorization": "Bearer " + secret})
	do(t, c, http.MethodGet, srv.URL+"/users/alice?token="+secret, "", nil)
	out := logs.String()
	for _, bad := range []string{secret, "hunter2", "alice", "0193a5f2"} {
		if strings.Contains(out, bad) {
			t.Errorf("log contains %q:\n%s", bad, out)
		}
	}
	for _, want := range []string{`"operationId":"getSpeaker"`, `"route":"GET /api/v1/speakers/{speakerId}"`, `"status":401`} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %s:\n%s", want, out)
		}
	}
}
