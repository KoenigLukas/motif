package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// recordingTB collects the failures of the validating transport.
type recordingTB struct {
	testing.TB
	failures []string
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recordingTB) Helper() {}

// The validation wrapper itself must catch a response that breaks the
// contract, or every API test using it would pass vacuously.
func TestValidatingTransportCatchesViolations(t *testing.T) {
	bad := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/health/ready" {
			_, _ = io.WriteString(w, `{"ready":"yes"}`)
			return
		}
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"x"}}`)
	})
	srv := httptest.NewTLSServer(bad)
	t.Cleanup(srv.Close)
	for _, path := range []string{"/api/v1/health/ready", "/api/v1/me", "/api/v1/undocumented"} {
		rec := &recordingTB{TB: t}
		c := newClient(t, srv, "")
		c.Transport = contracttest.Load(t, "app-api.yaml").Transport(rec, c.Transport, contracttest.Both)
		resp := do(t, c, http.MethodGet, srv.URL+path, "", nil)
		_ = resp.Body.Close()
		if len(rec.failures) == 0 {
			t.Errorf("GET %s: contract violation not reported", path)
		}
	}
}

// The undeclared answers of the request rules are accepted only for the
// requests they can answer.
func TestValidatingTransportGlobalAnswers(t *testing.T) {
	answer := func(status int, code string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":"`+code+`","message":"x"}}`)
		})
	}
	tests := []struct {
		name, method, path, body string
		handler                  http.Handler
		wantReported             bool
	}{
		{"origin_rejected on GET", "GET", "/api/v1/avatars", "", answer(403, "origin_rejected"), true},
		{"invalid_content_type on GET", "GET", "/api/v1/avatars", "", answer(400, "invalid_content_type"), true},
		{"body_too_large without body", "POST", "/api/v1/auth/logout", "", answer(413, "body_too_large"), true},
		{"validation_failed without body", "POST", "/api/v1/auth/logout", "", answer(400, "validation_failed"), true},
		{"wrong code for status", "GET", "/api/v1/avatars", "", answer(429, "throttled"), true},
		{"body_too_large with body", "POST", "/api/v1/auth/logout", "{}", answer(413, "body_too_large"), false},
		{"invalid_content_type with body", "POST", "/api/v1/auth/logout", "{}", answer(400, "invalid_content_type"), false},
		{"rate_limited on GET", "GET", "/api/v1/avatars", "", answer(429, "rate_limited"), false},
		{"database_unavailable on GET", "GET", "/api/v1/avatars", "", answer(503, "database_unavailable"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tc.handler)
			t.Cleanup(srv.Close)
			rec := &recordingTB{TB: t}
			c := newClient(t, srv, "")
			c.Transport = contracttest.Load(t, "app-api.yaml").Transport(rec, c.Transport, contracttest.Answers)
			resp := do(t, c, tc.method, srv.URL+tc.path, tc.body, nil)
			_ = resp.Body.Close()
			if got := len(rec.failures) > 0; got != tc.wantReported {
				t.Errorf("reported = %v (%v), want %v", got, rec.failures, tc.wantReported)
			}
		})
	}
}
