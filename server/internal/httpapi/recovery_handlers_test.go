package httpapi

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// Without a database, signup, both recoveries and the invitation and
// recovery-link administration still validate and refuse correctly. Their
// behavior with a database is tested against PostgreSQL in
// recovery_integration_test.go.
//
// Verifies: NFR-PERM-001 (each non-public operation of this task denies a
// caller without a session), FR-AUTH-010 (An invalid password is rejected in
// every password-setting flow: too short and with a space, as
// password_policy naming the rule), FR-AUTH-011 (missing or empty fields
// and a username breaking DR-AUTH-001 answer the bad-request status),
// NFR-AUTH-006 (no database: 503)
func TestSignupAndRecoveryWithoutDatabase(t *testing.T) {
	srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Origin: testOrigin, Logger: discard()}), "app-api.yaml", nil)
	loose := newClient(t, srv, "")
	loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, loose.Transport, contracttest.Answers)
	token := strings.Repeat("A", auth.TokenLength)
	invitation := "/api/v1/invitations/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/revoke"
	links := "/api/v1/users/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/recovery-links"
	signup := func(tok, user, pw string) string {
		b, _ := json.Marshal(map[string]string{"token": tok, "username": user, "password": pw})
		return string(b)
	}
	byCode := func(user, code, pw string) string {
		b, _ := json.Marshal(map[string]string{"username": user, "resetCode": code, "newPassword": pw})
		return string(b)
	}
	byLink := func(tok, pw string) string {
		b, _ := json.Marshal(map[string]string{"token": tok, "newPassword": pw})
		return string(b)
	}
	tests := []struct {
		name, method, path, body string
		loose                    bool // the request breaks the contract on purpose
		wantStatus               int
		wantCode                 errcode.Code
		wantFields               []FieldProblem
	}{
		{name: "listInvitations without session", method: "GET", path: "/api/v1/invitations", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "createInvitation without session", method: "POST", path: "/api/v1/invitations", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "revokeInvitation without session", method: "POST", path: invitation, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "issueRecoveryLink without session", method: "POST", path: links, wantStatus: 401, wantCode: errcode.Unauthenticated},

		{name: "signup without database", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "anna", "abcdefgh"), wantStatus: 503, wantCode: errcode.DatabaseUnavailable},
		{name: "signup password too short", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "anna", "abcdefg"), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/password", "too_short"}}},
		{name: "signup password with a space", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "anna", "abcd efgh"), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/password", "contains_space"}}},
		{name: "signup password with a trailing space", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "anna", "abcdefgh "), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/password", "contains_space"}}},
		{name: "signup username with invalid characters", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "an na", "abcdefgh"), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/username", "invalid_characters"}}},
		{name: "signup username too short", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "an", "abcdefgh"), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/username", "too_short"}}},
		{name: "signup with empty members", method: "POST", path: "/api/v1/auth/signup", body: signup("", "", ""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/token", "required"}, {"/username", "required"}, {"/password", "required"}}},
		{name: "signup with a short token", method: "POST", path: "/api/v1/auth/signup", body: signup("short", "anna", "abcdefgh"), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/token", "too_short"}}},
		{name: "signup with an overlong password", method: "POST", path: "/api/v1/auth/signup", body: signup(token, "anna", strings.Repeat("p", 257)), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/password", "too_long"}}},
		{name: "signup with JSON null", method: "POST", path: "/api/v1/auth/signup", body: "null", loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed},

		{name: "recoverWithResetCode without database", method: "POST", path: "/api/v1/auth/recover/reset-code", body: byCode("anna", "7K3M-Q9TB-X2HD-4WNE", "abcdefgh"), wantStatus: 503, wantCode: errcode.DatabaseUnavailable},
		{name: "recoverWithResetCode password too short", method: "POST", path: "/api/v1/auth/recover/reset-code", body: byCode("anna", "7K3M-Q9TB-X2HD-4WNE", "abcdefg"), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/newPassword", "too_short"}}},
		{name: "recoverWithResetCode password with a space", method: "POST", path: "/api/v1/auth/recover/reset-code", body: byCode("anna", "7K3M-Q9TB-X2HD-4WNE", "abcd efgh"), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/newPassword", "contains_space"}}},
		{name: "recoverWithResetCode with empty members", method: "POST", path: "/api/v1/auth/recover/reset-code", body: byCode("", "", ""), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/username", "required"}, {"/resetCode", "required"}, {"/newPassword", "required"}}},
		{name: "recoverWithResetCode with an overlong code", method: "POST", path: "/api/v1/auth/recover/reset-code", body: byCode("anna", strings.Repeat("A", 65), "abcdefgh"), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/resetCode", "too_long"}}},

		{name: "recoverWithLink without database", method: "POST", path: "/api/v1/auth/recover/link", body: byLink(token, "abcdefgh"), wantStatus: 503, wantCode: errcode.DatabaseUnavailable},
		{name: "recoverWithLink password too short", method: "POST", path: "/api/v1/auth/recover/link", body: byLink(token, "abcdefg"), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/newPassword", "too_short"}}},
		{name: "recoverWithLink password with a space", method: "POST", path: "/api/v1/auth/recover/link", body: byLink(token, "abcdefgh "), loose: true, wantStatus: 400, wantCode: errcode.PasswordPolicy,
			wantFields: []FieldProblem{{"/newPassword", "contains_space"}}},
		{name: "recoverWithLink with an overlong token", method: "POST", path: "/api/v1/auth/recover/link", body: byLink(strings.Repeat("A", 129), "abcdefgh"), loose: true, wantStatus: 400, wantCode: errcode.ValidationFailed,
			wantFields: []FieldProblem{{"/token", "too_long"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := c
			if tc.loose {
				client = loose
			}
			header := stateChanging("")
			if tc.method == "GET" {
				header = nil
			}
			resp := do(t, client, tc.method, srv.URL+tc.path, tc.body, header)
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d %s, want %d", resp.StatusCode, raw, tc.wantStatus)
			}
			var body struct {
				Error struct {
					Code    string `json:"code"`
					Details *struct {
						Fields []struct{ Field, Problem string } `json:"fields"`
					} `json:"details"`
				} `json:"error"`
			}
			if err := json.Unmarshal(raw, &body); err != nil || body.Error.Code != string(tc.wantCode) {
				t.Fatalf("body %s, want code %s", raw, tc.wantCode)
			}
			if tc.wantFields == nil {
				return
			}
			var got []FieldProblem
			if body.Error.Details != nil {
				for _, f := range body.Error.Details.Fields {
					got = append(got, FieldProblem{f.Field, f.Problem})
				}
			}
			if len(got) != len(tc.wantFields) {
				t.Fatalf("details.fields = %v, want %v", got, tc.wantFields)
			}
			for i := range got {
				if got[i] != tc.wantFields[i] {
					t.Errorf("details.fields = %v, want %v", got, tc.wantFields)
				}
			}
		})
	}
}

// A new password breaking the policy is refused before the throttle is
// asked, so it is no credential failure: any number of them leave the
// username's streak untouched.
//
// Verifies: NFR-AUTH-005 (only evaluated credential failures affect the
// failure count)
func TestRecoveryPolicyFailureIsNoCredentialFailure(t *testing.T) {
	clock := newTestClock()
	throttle := auth.NewThrottle(clock.Now)
	srv, _ := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Origin: testOrigin, Throttle: throttle, Now: clock.Now, Logger: discard()}), "", nil)
	loose := newClient(t, srv, "")
	for range 2 * auth.ThrottleFailures {
		checkAnswer(t, do(t, loose, "POST", srv.URL+"/api/v1/auth/recover/reset-code",
			`{"username":"anna","resetCode":"7K3M-Q9TB-X2HD-4WNE","newPassword":"short"}`, stateChanging("")), 400, errcode.PasswordPolicy)
	}
	for range auth.ThrottleFailures {
		a, _, ok := throttle.Begin("anna")
		if !ok {
			t.Fatal("the username is throttled after policy failures")
		}
		a.Fail()
	}
	if _, wait, ok := throttle.Begin("ANNA"); ok || wait != auth.ThrottleFirstPause {
		t.Errorf("after five failures: admitted %v, wait %s; want a pause of %s", ok, wait, auth.ThrottleFirstPause)
	}
}
