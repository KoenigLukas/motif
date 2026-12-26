package httpapi

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// Verifies: IR-SEC-001 (a non-canonical API path gets the error envelope,
// not ServeMux's HTML redirect)
func TestNonCanonicalAPIPathsAreNotFound(t *testing.T) {
	handlers := map[string]http.Handler{
		"browser":    NewBrowser(BrowserOptions{DB: fakePinger{}, Logger: discard()}),
		"Client API": NewClient(ClientOptions{Logger: discard()}),
	}
	paths := map[string][]string{
		"browser":    {"/api/v1//me", "/api/v1/./x", "/api/v1/a/../me", "/api/v1/health/ready/", "/api//v1/me"},
		"Client API": {"/client/v1//registrations", "/client/v1/a/../registrations", "/client/v1/./x"},
	}
	for name, h := range handlers {
		for _, p := range paths[name] {
			t.Run(name+" "+p, func(t *testing.T) {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
				req.URL.Path = p
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				resp := rec.Result()
				t.Cleanup(func() { _ = resp.Body.Close() })
				if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Location") != "" {
					t.Errorf("status %d, Location %q, want 404 without a redirect", resp.StatusCode, resp.Header.Get("Location"))
				}
				if e := decodeEnvelope(t, resp); e.Error.Code != string(errcode.NotFound) {
					t.Errorf("envelope = %+v, want %s", e, errcode.NotFound)
				}
			})
		}
	}
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Every admitted operation that has no handler yet must answer with the
// status the router promises today (see authorize): App public 403, App
// non-public 401 without a session, every Client API operation 401. The test reads the rule
// kind from the contract with kin-openapi, not from the generated table, and
// names the operation that deviates. A handler added without registering it
// (implementApp) fails here too, instead of passing as 403.
//
// Verifies: NFR-PERM-001 (deny by default), IR-SEC-001
func TestUnimplementedOperationsDeclaredStatus(t *testing.T) {
	tests := []struct {
		table       operations.API
		contract    string
		implemented map[string]bool
		handler     http.Handler
		want        func(kind string) int
	}{
		{operations.App, "app-api.yaml", appImplemented, NewBrowser(BrowserOptions{DB: fakePinger{}, Origin: testOrigin, Requests: config.Requests{UnauthenticatedPerMinute: 100000}, Logger: discard()}), func(kind string) int {
			if kind == "public" {
				return http.StatusForbidden
			}
			return http.StatusUnauthorized
		}},
		{operations.Client, "client-api.yaml", clientImplemented, NewClient(ClientOptions{Logger: discard()}), func(string) int { return http.StatusUnauthorized }},
	}
	for _, tc := range tests {
		t.Run(tc.contract, func(t *testing.T) {
			doc := contracttest.Load(t, tc.contract).OpenAPI()
			for _, o := range tc.table.Operations {
				if tc.implemented[o.ID] {
					continue
				}
				op := doc.Paths.Find(o.Path).GetOperation(o.Method)
				if op == nil {
					t.Errorf("operation %s: not in %s", o.ID, tc.contract)
					continue
				}
				rule, _ := op.Extensions["x-motif-authorization"].(map[string]any)
				kind, _ := rule["kind"].(string)
				want := http.StatusForbidden // no rule: deny
				if kind != "" {
					want = tc.want(kind)
				}
				req := httptest.NewRequestWithContext(t.Context(), o.Method, "/", strings.NewReader(""))
				req.URL.Path = tc.table.BasePath + pathParam.ReplaceAllString(o.Path, "x")
				req.Header.Set("Origin", testOrigin) // the App API request rules
				rec := httptest.NewRecorder()
				tc.handler.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Errorf("operation %s (%s %s, rule %q): status %d, want %d", o.ID, o.Method, req.URL.Path, kind, rec.Code, want)
				}
			}
		})
	}
}
