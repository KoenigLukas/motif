package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// Without a database the sign-in and own-session operations still validate
// and refuse correctly. The behavior with a database is tested against
// PostgreSQL in auth_integration_test.go.
//
// Verifies: NFR-PERM-001 (each non-public operation of this task denies a
// caller without a session), NFR-AUTH-006 (no database: 503)
func TestSignInOperationsWithoutDatabase(t *testing.T) {
	srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Origin: testOrigin, Logger: discard()}), "app-api.yaml", nil)
	loose := newClient(t, srv, "")
	loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, loose.Transport, contracttest.Answers)
	session := "/api/v1/me/sessions/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/end"
	tests := []struct {
		name, method, path, body string
		header                   map[string]string
		loose                    bool // the request breaks the contract on purpose
		wantStatus               int
		wantCode                 errcode.Code
	}{
		{name: "getMe without session", method: "GET", path: "/api/v1/me", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "listMySessions without session", method: "GET", path: "/api/v1/me/sessions", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "endMySession without session", method: "POST", path: session, header: stateChanging(""), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "endMyOtherSessions without session", method: "POST", path: "/api/v1/me/sessions/end-others", header: stateChanging(""), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "logout without session", method: "POST", path: "/api/v1/auth/logout", header: stateChanging(""), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "logout with an unknown token", method: "POST", path: "/api/v1/auth/logout", header: stateChanging(access(unknownAccess)), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "refresh without cookie", method: "POST", path: "/api/v1/auth/refresh", header: stateChanging(""), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "refresh without database", method: "POST", path: "/api/v1/auth/refresh", header: stateChanging(refresh(aliceRefresh)), wantStatus: 503, wantCode: errcode.DatabaseUnavailable},

		{name: "login with empty password", method: "POST", path: "/api/v1/auth/login", body: `{"username":"alice","password":""}`, header: stateChanging(""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed},
		{name: "login without password", method: "POST", path: "/api/v1/auth/login", body: `{"username":"alice"}`, header: stateChanging(""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed},
		{name: "login with empty username", method: "POST", path: "/api/v1/auth/login", body: `{"username":"","password":"correct horse"}`, header: stateChanging(""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed},
		{name: "login with overlong username", method: "POST", path: "/api/v1/auth/login", body: `{"username":"` + strings.Repeat("a", 65) + `","password":"correct horse"}`, header: stateChanging(""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed},
		{name: "login with overlong password", method: "POST", path: "/api/v1/auth/login", body: `{"username":"alice","password":"` + strings.Repeat("p", 257) + `"}`, header: stateChanging(""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed},
		{name: "login without database", method: "POST", path: "/api/v1/auth/login", body: loginBody, header: stateChanging(""), wantStatus: 503, wantCode: errcode.DatabaseUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := c
			if tc.loose {
				client = loose
			}
			checkAnswer(t, do(t, client, tc.method, srv.URL+tc.path, tc.body, tc.header), tc.wantStatus, tc.wantCode)
		})
	}
}

// Verifies: NFR-AUTH-005 (Retry-After is whole seconds, rounded up, at
// least one)
func TestRetrySeconds(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{{"0s", 1}, {"1ns", 1}, {"1s", 1}, {"1000.4ms", 1}, {"1001ms", 2}, {"30s", 30}, {"15m", 900}} {
		d, err := time.ParseDuration(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := retryAfterSeconds(d); got != tc.want {
			t.Errorf("retryAfterSeconds(%s) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
