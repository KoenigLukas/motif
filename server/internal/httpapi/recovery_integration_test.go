//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Invitations, signup and both recovery paths against real PostgreSQL,
// through the real HTTP stack over TLS with every request and response
// validated against app-api.yaml (authFixture).

const (
	invitationLifetime   = 7 * 24 * time.Hour // the contract's default (D-044)
	recoveryLinkLifetime = 24 * time.Hour     // the contract's default (D-044)
)

// newRecoveryFixture is an authFixture with the invitation and recovery
// link lifetimes set (testAuthConfig leaves them zero). They are set
// before the first request.
func newRecoveryFixture(t *testing.T) *authFixture {
	t.Helper()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.app.auth.InvitationLifetime = config.Duration(invitationLifetime)
	f.app.auth.RecoveryLinkLifetime = config.Duration(recoveryLinkLifetime)
	return f
}

// invite issues an invitation as admin and returns its answer and the
// token from its link.
func (f *authFixture) invite(admin device) (appapi.CreateInvitation201JSONResponse, string) {
	f.t.Helper()
	resp := f.post("/invitations", access(admin.access))
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		f.t.Fatalf("createInvitation: %d %s", resp.StatusCode, raw)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		f.t.Errorf("createInvitation Cache-Control = %q, want no-store", cc)
	}
	var inv appapi.CreateInvitation201JSONResponse
	if err := json.Unmarshal(raw, &inv); err != nil {
		f.t.Fatal(err)
	}
	prefix := testOrigin + signupLinkPath
	if !strings.HasPrefix(inv.Link, prefix) {
		f.t.Fatalf("link %q, want prefix %q", inv.Link, prefix)
	}
	return inv, strings.TrimPrefix(inv.Link, prefix)
}

func (f *authFixture) signup(token, username, password string) *http.Response {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"token": token, "username": username, "password": password})
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/auth/signup", string(body), stateChanging(""))
}

// signedUp creates a standard account through an invitation of admin and
// signup, and returns the account and its reset code.
func (f *authFixture) signedUp(admin device, username, password string) appapi.AccountWithResetCode {
	f.t.Helper()
	_, token := f.invite(admin)
	resp := f.signup(token, username, password)
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		f.t.Fatalf("signup %s: %d %s", username, resp.StatusCode, raw)
	}
	var acct appapi.AccountWithResetCode
	if err := json.Unmarshal(raw, &acct); err != nil {
		f.t.Fatal(err)
	}
	return acct
}

func (f *authFixture) recoverWithCode(username, code, newPassword string) *http.Response {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "resetCode": code, "newPassword": newPassword})
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/auth/recover/reset-code", string(body), stateChanging(""))
}

func (f *authFixture) recoverWithLink(token, newPassword string) *http.Response {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"token": token, "newPassword": newPassword})
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/auth/recover/link", string(body), stateChanging(""))
}

// issueLink issues a recovery link as admin and returns its token.
func (f *authFixture) issueLink(admin device, user appapi.User) (appapi.IssuedLink, string) {
	f.t.Helper()
	resp := f.post("/users/"+user.Id.String()+"/recovery-links", access(admin.access))
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		f.t.Fatalf("issueRecoveryLink: %d %s", resp.StatusCode, raw)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		f.t.Errorf("issueRecoveryLink Cache-Control = %q, want no-store", cc)
	}
	var link appapi.IssuedLink
	if err := json.Unmarshal(raw, &link); err != nil {
		f.t.Fatal(err)
	}
	prefix := testOrigin + recoveryLinkPath
	if !strings.HasPrefix(link.Link, prefix) {
		f.t.Fatalf("link %q, want prefix %q", link.Link, prefix)
	}
	return link, strings.TrimPrefix(link.Link, prefix)
}

// resetCode reads a reset code answer.
func resetCodeOf(t *testing.T, resp *http.Response) string {
	t.Helper()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("recovery: %d %s", resp.StatusCode, raw)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("recovery Cache-Control = %q, want no-store", cc)
	}
	if len(resp.Cookies()) != 0 {
		t.Errorf("recovery set cookies %v, want none", resp.Cookies())
	}
	var r appapi.ResetCodeOnly
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if _, ok := auth.NormalizeResetCode(r.ResetCode); !ok || len(r.ResetCode) != auth.ResetCodeLength {
		t.Errorf("reset code %q is not in the reset code format", r.ResetCode)
	}
	return r.ResetCode
}

func (f *authFixture) userCount() int { return f.tableCount("users") }

// tableCount counts the rows of a table the test names (optionally with a
// WHERE clause).
func (f *authFixture) tableCount(table string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *authFixture) passwordHash(user pgtype.UUID) string {
	f.t.Helper()
	var h string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT password_hash FROM users WHERE id = $1`, user).Scan(&h); err != nil {
		f.t.Fatal(err)
	}
	return h
}

func uid(u appapi.User) pgtype.UUID { return pgtype.UUID{Bytes: u.Id, Valid: true} }

func (f *authFixture) invitations(admin device) []appapi.Invitation {
	f.t.Helper()
	resp := f.get("/invitations", admin)
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		f.t.Fatalf("listInvitations: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), `"link"`) {
		f.t.Errorf("listInvitations returns links: %s", raw)
	}
	noSecretFields(f.t, raw)
	var list appapi.ListInvitations200JSONResponse
	if err := json.Unmarshal(raw, &list); err != nil {
		f.t.Fatal(err)
	}
	return list.Items
}

// Verifies: FR-AUTH-014 (An administrator issues and revokes an unused
// link: a local signup link with its expiration time, default 7 days;
// signup with a revoked link is refused and creates no account; An unused
// invitation expires; An ordinary user cannot manage invitations: each
// request is refused and no invitation changes state), D-007, D-044,
// FR-APP-008, NFR-AUTH-002 (only the token's keyed hash is stored),
// NFR-PERM-001 (standard user 403, no credential 401)
func TestInvitationsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	annaID := f.account("anna", "anna-password", true, nil)
	f.account("bert", "bert-password", false, nil)
	admin, _ := f.signIn("anna", "anna-password", "")
	bert, _ := f.signIn("bert", "bert-password", "")

	first, firstToken := f.invite(admin)
	if len(firstToken) != auth.TokenLength {
		t.Errorf("token %q: length %d, want %d", firstToken, len(firstToken), auth.TokenLength)
	}
	now := f.clock.Now()
	if first.State != "valid" || !first.CreatedAt.Equal(now) || !first.ExpiresAt.Equal(now.Add(invitationLifetime)) {
		t.Errorf("invitation %+v, want valid, created now and expiring in 7 days", first)
	}
	if first.CreatedBy == nil || first.CreatedBy.Username != "anna" || first.CreatedBy.Id.String() != annaID.String() || first.RedeemedBy != nil {
		t.Errorf("createdBy %+v redeemedBy %+v, want anna and none", first.CreatedBy, first.RedeemedBy)
	}
	var stored []byte
	if err := f.pool.QueryRow(t.Context(), `SELECT token_hmac FROM invitations WHERE id = $1`, first.Id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !f.keyed.Equal(firstToken, stored) {
		t.Error("token_hmac is not the keyed hash of the token")
	}

	f.clock.Advance(time.Minute)
	second, secondToken := f.invite(admin)
	if firstToken == secondToken {
		t.Fatal("two invitations share a token")
	}
	list := f.invitations(admin)
	if len(list) != 2 || list[0].Id != second.Id || list[1].Id != first.Id {
		t.Fatalf("list %+v, want the newest first", list)
	}

	// A standard user and a caller without session change nothing.
	path := "/invitations/" + second.Id.String() + "/revoke"
	checkAnswer(t, f.get("/invitations", bert), 403, errcode.Forbidden)
	checkAnswer(t, f.post("/invitations", access(bert.access)), 403, errcode.Forbidden)
	checkAnswer(t, f.post(path, access(bert.access)), 403, errcode.Forbidden)
	checkAnswer(t, f.get("/invitations", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/invitations", ""), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post(path, ""), 401, errcode.Unauthenticated)
	if list := f.invitations(admin); len(list) != 2 || list[0].State != "valid" {
		t.Fatalf("after refused requests: %+v", list)
	}

	// Revoke, revoke again (no change), and signup is refused.
	resp := f.post(path, access(admin.access))
	checkAnswer(t, resp, 200, "")
	var revoked appapi.Invitation
	if err := json.NewDecoder(resp.Body).Decode(&revoked); err != nil {
		t.Fatal(err)
	}
	if revoked.State != "revoked" {
		t.Errorf("revoked state %s", revoked.State)
	}
	var revokedAt time.Time
	if err := f.pool.QueryRow(t.Context(), `SELECT revoked_at FROM invitations WHERE id = $1`, second.Id).Scan(&revokedAt); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	checkAnswer(t, f.post(path, access(admin.access)), 200, "")
	var again time.Time
	if err := f.pool.QueryRow(t.Context(), `SELECT revoked_at FROM invitations WHERE id = $1`, second.Id).Scan(&again); err != nil || !again.Equal(revokedAt) {
		t.Errorf("second revocation changed revoked_at: %v -> %v (%v)", revokedAt, again, err)
	}
	users := f.userCount()
	checkAnswer(t, f.signup(secondToken, "carl", "carl-password"), 400, errcode.InvitationInvalid)
	if f.userCount() != users {
		t.Error("signup with a revoked invitation created an account")
	}

	// The first one expires after 7 days; an expired one cannot be revoked.
	f.clock.Advance(invitationLifetime)
	admin, _ = f.signIn("anna", "anna-password", "") // the access token expired meanwhile
	if list := f.invitations(admin); list[1].State != "expired" {
		t.Errorf("after 7 days: state %s, want expired", list[1].State)
	}
	checkAnswer(t, f.signup(firstToken, "carl", "carl-password"), 400, errcode.InvitationInvalid)
	checkAnswer(t, f.post("/invitations/"+first.Id.String()+"/revoke", access(admin.access)), 400, errcode.InvitationInvalid)
	if f.userCount() != users {
		t.Error("signup with an expired invitation created an account")
	}

	// A redeemed one cannot be revoked; an unknown one is not found.
	third, thirdToken := f.invite(admin)
	checkAnswer(t, f.signup(thirdToken, "carl", "carl-password"), 201, "")
	checkAnswer(t, f.post("/invitations/"+third.Id.String()+"/revoke", access(admin.access)), 400, errcode.InvitationInvalid)
	checkAnswer(t, f.post("/invitations/"+unknownUserID+"/revoke", access(admin.access)), 404, errcode.NotFound)
	list = f.invitations(admin)
	if list[0].State != "redeemed" || list[0].RedeemedBy == nil || list[0].RedeemedBy.Username != "carl" {
		t.Errorf("redeemed invitation %+v", list[0])
	}

	// Deleting the issuing administrator leaves createdBy null.
	if _, err := f.pool.Exec(t.Context(), `UPDATE invitations SET created_by = NULL`); err != nil {
		t.Fatal(err)
	}
	for _, inv := range f.invitations(admin) {
		if inv.CreatedBy != nil {
			t.Errorf("createdBy %+v, want null", inv.CreatedBy)
		}
	}
}

// Verifies: FR-AUTH-011 (Invited signup creates a standard account: member
// of the default user group, the response shows the reset code and no
// session exists, the invitation is marked used; The invitee corrects a
// failed signup), FR-AUTH-002 (Duplicate username with different case: the
// "username taken" error and the number of accounts is unchanged),
// FR-AUTH-012 (A reset code is disclosed once, account registration; stored
// only as its keyed hash), FR-AUTH-010 (registration rejects a policy
// violation and creates nothing; an eight-character password passes),
// D-043 (no session at signup)
func TestSignupWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("admin", "admin-password", true, nil)
	f.account("Anna", "anna-password", false, nil)
	admin, _ := f.signIn("admin", "admin-password", "")
	inv, token := f.invite(admin)
	users := f.userCount()

	// Refusals keep the invitation valid and create nothing.
	checkAnswer(t, f.signup(token, "anna", "abcdefgh"), 409, errcode.UsernameTaken)
	resp := do(t, f.loose, "POST", f.srv.URL+"/api/v1/auth/signup", `{"token":"`+token+`","username":"bert","password":"abcdefg"}`, stateChanging(""))
	checkAnswer(t, resp, 400, errcode.PasswordPolicy)
	resp = do(t, f.loose, "POST", f.srv.URL+"/api/v1/auth/signup", `{"token":"`+token+`","username":"b","password":"abcdefgh"}`, stateChanging(""))
	checkAnswer(t, resp, 400, errcode.ValidationFailed)
	checkAnswer(t, f.signup(strings.Repeat("x", auth.TokenLength), "bert", "abcdefgh"), 400, errcode.InvitationInvalid)
	if f.userCount() != users || f.tableCount("permission_sets WHERE user_id IS NOT NULL") != users {
		t.Fatal("a refused signup created an account or permission data")
	}

	resp = f.signup(token, "Bert", "abcdefgh") // eight characters pass the policy
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		t.Fatalf("signup: %d %s", resp.StatusCode, raw)
	}
	if len(resp.Cookies()) != 0 {
		t.Errorf("signup set cookies %v (D-043)", resp.Cookies())
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var acct appapi.AccountWithResetCode
	if err := json.Unmarshal(raw, &acct); err != nil {
		t.Fatal(err)
	}
	if acct.User.Username != "Bert" || acct.User.IsAdmin || acct.User.UserGroups != nil || acct.User.Avatar != nil {
		t.Errorf("user %+v, want the standard account Bert without userGroups", acct.User)
	}
	bertID := uid(acct.User)
	if f.sessionCount(bertID) != 0 {
		t.Error("signup created a session (D-043)")
	}
	var codeHMAC []byte
	if err := f.pool.QueryRow(t.Context(), `SELECT reset_code_hmac FROM users WHERE id = $1`, bertID).Scan(&codeHMAC); err != nil {
		t.Fatal(err)
	}
	if !f.keyed.Equal(acct.ResetCode, codeHMAC) || len(acct.ResetCode) != auth.ResetCodeLength {
		t.Errorf("reset code %q is not stored as its keyed hash", acct.ResetCode)
	}
	if strings.Contains(f.passwordHash(bertID), "abcdefgh") || !strings.HasPrefix(f.passwordHash(bertID), "$argon2id$") {
		t.Error("password is not stored as an Argon2id hash")
	}
	if n := f.rows(`SELECT count(*) FROM user_group_members m JOIN user_groups g ON g.id = m.group_id WHERE g.is_default AND m.user_id = $1`, bertID); n != 1 {
		t.Errorf("default-group memberships = %d, want 1", n)
	}
	if n := f.rows(`SELECT count(*) FROM user_group_members WHERE user_id = $1`, bertID); n != 1 {
		t.Errorf("group memberships = %d, want only the default group", n)
	}
	if n := f.rows(`SELECT count(*) FROM permission_sets WHERE user_id = $1`, bertID); n != 1 {
		t.Errorf("permission sets = %d, want 1", n)
	}
	if n := f.rows(`SELECT (SELECT count(*) FROM speaker_grants g JOIN permission_sets p ON p.id = g.permission_set_id WHERE p.user_id = $1)
		+ (SELECT count(*) FROM room_grants g JOIN permission_sets p ON p.id = g.permission_set_id WHERE p.user_id = $1)
		+ (SELECT count(*) FROM speaker_group_grants g JOIN permission_sets p ON p.id = g.permission_set_id WHERE p.user_id = $1)`, bertID); n != 0 {
		t.Errorf("direct grants = %d, want none", n)
	}
	list := f.invitations(admin)
	if list[0].Id != inv.Id || list[0].State != "redeemed" || list[0].RedeemedBy == nil || list[0].RedeemedBy.Username != "Bert" {
		t.Errorf("invitation after signup: %+v", list[0])
	}
	// The invitation is single use; the reset code is never shown again.
	checkAnswer(t, f.signup(token, "carl", "carl-password"), 400, errcode.InvitationInvalid)
	_, me := f.signIn("bert", "abcdefgh", "")
	if body, _ := json.Marshal(me); strings.Contains(string(body), acct.ResetCode) {
		t.Error("getMe discloses the reset code")
	}
	usersResp := f.get("/users/"+bertID.String(), admin)
	if body, _ := io.ReadAll(usersResp.Body); strings.Contains(string(body), acct.ResetCode) {
		t.Error("getUser discloses the reset code")
	}
}

// Verifies: FR-AUTH-006 (Successful recovery rotates the code: a new code
// C2, login with the new password, the existing session rejected, a second
// request with C1 rejected; outstanding recovery links invalidated; No
// partial reset state: a wrong code leaves the old password working; a
// policy violation keeps the old reset code valid), FR-AUTH-012 (A reset
// code is disclosed once, recovery using an existing code), FR-AUTH-010
// (password recovery rejects a policy violation and changes nothing)
func TestRecoverWithResetCodeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("admin", "admin-password", true, nil)
	admin, _ := f.signIn("admin", "admin-password", "")
	acct := f.signedUp(admin, "Anna", "old-password")
	annaID := uid(acct.User)
	c1 := acct.ResetCode
	session, _ := f.signIn("anna", "old-password", "")
	_, linkToken := f.issueLink(admin, acct.User)

	// A wrong code changes nothing.
	checkAnswer(t, f.recoverWithCode("Anna", "0000-0000-0000-0000", "new-password"), 401, errcode.InvalidCredentials)
	f.signIn("Anna", "old-password", "")
	// A policy violation changes nothing and keeps C1 valid.
	resp := do(t, f.loose, "POST", f.srv.URL+"/api/v1/auth/recover/reset-code",
		`{"username":"Anna","resetCode":"`+c1+`","newPassword":"new pass"}`, stateChanging(""))
	checkAnswer(t, resp, 400, errcode.PasswordPolicy)
	checkAnswer(t, f.get("/me", session), 200, "")

	// C1 typed in lower case without dashes is still C1.
	typed := strings.ToLower(strings.ReplaceAll(c1, "-", ""))
	c2 := resetCodeOf(t, f.recoverWithCode("ANNA", typed, "new-password"))
	if c2 == c1 {
		t.Fatal("the reset code was not replaced")
	}
	f.signIn("Anna", "new-password", "")
	checkAnswer(t, f.login("Anna", "old-password", ""), 401, errcode.InvalidCredentials)
	checkAnswer(t, f.get("/me", session), 401, errcode.Unauthenticated)
	checkAnswer(t, f.recoverWithCode("Anna", c1, "third-password"), 401, errcode.InvalidCredentials)
	checkAnswer(t, f.recoverWithLink(linkToken, "third-password"), 400, errcode.RecoveryLinkInvalid)
	if n := f.rows(`SELECT count(*) FROM recovery_links WHERE user_id = $1 AND revoked_at IS NOT NULL`, annaID); n != 1 {
		t.Errorf("revoked recovery links = %d, want 1", n)
	}
	// C2 works once.
	c3 := resetCodeOf(t, f.recoverWithCode("anna", c2, "third-password"))
	if c3 == c2 || c3 == c1 {
		t.Error("the reset code was not replaced")
	}
	f.signIn("anna", "third-password", "")
}

// Verifies: NFR-SEC-003 (Enumeration: a user name that does not exist and
// one that does with a wrong code answer the same status and body),
// FR-AUTH-006 (an unknown username and a wrong code answer one generic
// recovery error and change nothing)
func TestRecoveryFailuresAreIndistinguishable(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("admin", "admin-password", true, nil)
	f.account("nocode", "nocode-password", false, nil) // no reset code (NULL)
	admin, _ := f.signIn("admin", "admin-password", "")
	acct := f.signedUp(admin, "anna", "anna-password")
	before := f.passwordHash(uid(acct.User))

	read := func(resp *http.Response) (int, string) {
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	wrongStatus, wrongBody := read(f.recoverWithCode("anna", "0000-0000-0000-0000", "new-password"))
	unknownStatus, unknownBody := read(f.recoverWithCode("ghost", "0000-0000-0000-0000", "new-password"))
	malformedStatus, malformedBody := read(f.recoverWithCode("anna", "not a code", "new-password"))
	nullStatus, nullBody := read(f.recoverWithCode("nocode", "0000-0000-0000-0000", "new-password"))
	if wrongStatus != 401 || !strings.Contains(wrongBody, `"invalid_credentials"`) {
		t.Fatalf("wrong code: %d %s", wrongStatus, wrongBody)
	}
	for name, a := range map[string][2]any{
		"unknown username": {unknownStatus, unknownBody},
		"malformed code":   {malformedStatus, malformedBody},
		"no reset code":    {nullStatus, nullBody},
	} {
		if a[0] != wrongStatus || a[1] != wrongBody {
			t.Errorf("%s: %v %v, want %d %s", name, a[0], a[1], wrongStatus, wrongBody)
		}
	}
	if f.passwordHash(uid(acct.User)) != before {
		t.Error("a failed recovery changed the password")
	}
}

// Verifies: NFR-AUTH-005 (Throttling after repeated failures: failures of
// login and recovery for one username count together; both a correct login
// and a valid recovery within 30 seconds are rejected with 429 and
// Retry-After; a login for another account succeeds in the same period; a
// correct login after 30 seconds succeeds; a successful recovery clears the
// streak)
func TestRecoveryThrottleSharedWithLogin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		logins, recoveries int
	}{
		{name: "three logins and two recoveries", logins: 3, recoveries: 2},
		{name: "four logins and one recovery", logins: 4, recoveries: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRecoveryFixture(t)
			f.account("admin", "admin-password", true, nil)
			f.account("carl", "carl-password", false, nil)
			admin, _ := f.signIn("admin", "admin-password", "")
			acct := f.signedUp(admin, "Anna", "anna-password")

			for range tc.logins {
				checkAnswer(t, f.login("anna", "wrong-password", ""), 401, errcode.InvalidCredentials)
			}
			for range tc.recoveries {
				checkAnswer(t, f.recoverWithCode("ANNA", "0000-0000-0000-0000", "new-password"), 401, errcode.InvalidCredentials)
			}
			for name, resp := range map[string]*http.Response{
				"login":    f.login("Anna", "anna-password", ""),
				"recovery": f.recoverWithCode("Anna", acct.ResetCode, "new-password"),
			} {
				if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "30" {
					t.Errorf("%s during the pause: %d, Retry-After %q; want 429 and 30", name, resp.StatusCode, resp.Header.Get("Retry-After"))
				}
				if e := decodeEnvelope(t, resp); e.Error.Code != string(errcode.Throttled) {
					t.Errorf("%s: code %s, want throttled", name, e.Error.Code)
				}
			}
			f.signIn("carl", "carl-password", "")
			f.clock.Advance(auth.ThrottleFirstPause)
			f.signIn("Anna", "anna-password", "")

			// A successful recovery clears the streak too.
			for range auth.ThrottleFailures - 1 {
				checkAnswer(t, f.login("anna", "wrong-password", ""), 401, errcode.InvalidCredentials)
			}
			resetCodeOf(t, f.recoverWithCode("anna", acct.ResetCode, "new-password"))
			for range auth.ThrottleFailures - 1 {
				checkAnswer(t, f.login("anna", "wrong-password", ""), 401, errcode.InvalidCredentials)
			}
			f.signIn("anna", "new-password", "")
		})
	}
}

// Verifies: FR-AUTH-015 (Successful administrator-assisted recovery: sign in
// with the new password; both sessions, the old reset code and the used link
// rejected; a new reset code; Expired recovery link: refused, password and
// sessions remain valid; An administrator cannot recover another
// administrator through a link: refused and no link issued; Promotion
// prevents redemption of an outstanding link: refused and the account
// unchanged; a policy failure preserves the account, the sessions and the
// link), D-012, D-044 (default lifetime 24 hours), FR-AUTH-012 (A reset code
// is disclosed once, recovery using an administrator link), FR-APP-008,
// NFR-AUTH-002 (only the token's keyed hash is stored), NFR-PERM-001
// (standard user 403, no credential 401)
func TestRecoveryLinksWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("admin", "admin-password", true, nil)
	other := f.account("other", "other-password", true, nil)
	admin, _ := f.signIn("admin", "admin-password", "")
	acct := f.signedUp(admin, "anna", "old-password")
	annaID := uid(acct.User)
	phone, _ := f.signIn("anna", "old-password", "")
	laptop, _ := f.signIn("anna", "old-password", "")

	// Refusals issue nothing.
	checkAnswer(t, f.post("/users/"+other.String()+"/recovery-links", access(admin.access)), 409, errcode.AdministratorRecovery)
	checkAnswer(t, f.post("/users/"+unknownUserID+"/recovery-links", access(admin.access)), 404, errcode.NotFound)
	checkAnswer(t, f.post("/users/"+annaID.String()+"/recovery-links", access(phone.access)), 403, errcode.Forbidden)
	checkAnswer(t, f.post("/users/"+annaID.String()+"/recovery-links", ""), 401, errcode.Unauthenticated)
	if n := f.tableCount("recovery_links"); n != 0 {
		t.Fatalf("recovery links after refusals = %d, want 0", n)
	}

	link, token := f.issueLink(admin, acct.User)
	if len(token) != auth.TokenLength || !link.ExpiresAt.Equal(f.clock.Now().Add(recoveryLinkLifetime)) {
		t.Errorf("link %+v: want a %d-character token expiring in 24 hours", link, auth.TokenLength)
	}
	var stored []byte
	if err := f.pool.QueryRow(t.Context(), `SELECT token_hmac FROM recovery_links WHERE user_id = $1`, annaID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !f.keyed.Equal(token, stored) {
		t.Error("token_hmac is not the keyed hash of the token")
	}
	_, spareToken := f.issueLink(admin, acct.User)

	// A policy failure keeps everything.
	resp := do(t, f.loose, "POST", f.srv.URL+"/api/v1/auth/recover/link", `{"token":"`+token+`","newPassword":"short"}`, stateChanging(""))
	checkAnswer(t, resp, 400, errcode.PasswordPolicy)
	checkAnswer(t, f.get("/me", phone), 200, "")
	checkAnswer(t, f.recoverWithLink(strings.Repeat("x", auth.TokenLength), "new-password"), 400, errcode.RecoveryLinkInvalid)

	code := resetCodeOf(t, f.recoverWithLink(token, "new-password"))
	if code == acct.ResetCode {
		t.Fatal("the reset code was not replaced")
	}
	f.signIn("anna", "new-password", "")
	checkAnswer(t, f.get("/me", phone), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", laptop), 401, errcode.Unauthenticated)
	checkAnswer(t, f.recoverWithCode("anna", acct.ResetCode, "third-password"), 401, errcode.InvalidCredentials)
	checkAnswer(t, f.recoverWithLink(token, "third-password"), 400, errcode.RecoveryLinkInvalid)
	checkAnswer(t, f.recoverWithLink(spareToken, "third-password"), 400, errcode.RecoveryLinkInvalid)
	f.signIn("anna", "new-password", "")
	if n := f.rows(`SELECT count(*) FROM recovery_links WHERE user_id = $1 AND consumed_at IS NOT NULL AND revoked_at IS NULL`, annaID); n != 1 {
		t.Errorf("consumed links = %d, want 1", n)
	}
	if n := f.rows(`SELECT count(*) FROM recovery_links WHERE user_id = $1 AND revoked_at IS NOT NULL AND consumed_at IS NULL`, annaID); n != 1 {
		t.Errorf("revoked links = %d, want 1", n)
	}
	resetCodeOf(t, f.recoverWithCode("anna", code, "fourth-password")) // the new code works

	// An expired link changes nothing.
	_, expired := f.issueLink(admin, acct.User)
	f.signIn("anna", "fourth-password", "")
	f.clock.Advance(recoveryLinkLifetime)
	admin, _ = f.signIn("admin", "admin-password", "") // the access token expired meanwhile
	sessions := f.sessionCount(annaID)
	checkAnswer(t, f.recoverWithLink(expired, "fifth-password"), 400, errcode.RecoveryLinkInvalid)
	if f.sessionCount(annaID) != sessions || sessions == 0 {
		t.Errorf("sessions %d -> %d: an expired link ended sessions", sessions, f.sessionCount(annaID))
	}
	f.signIn("anna", "fourth-password", "")

	// A promotion after issuance prevents redemption.
	_, promoted := f.issueLink(admin, acct.User)
	checkAnswer(t, f.setAdmin(admin, annaID, true), 200, "")
	hash := f.passwordHash(annaID)
	checkAnswer(t, f.recoverWithLink(promoted, "sixth-password"), 400, errcode.RecoveryLinkInvalid)
	if f.passwordHash(annaID) != hash || !f.isAdmin(annaID) {
		t.Error("the promoted account changed")
	}
}

// Verifies: FR-AUTH-014 (D-271 "Two open invitations are told apart": the
// trimmed note is shown to administrators by create, list and revoke, and a
// blank or too long one is refused and issues nothing)
func TestInvitationNoteWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("anna", "anna-password", true, nil)
	admin, _ := f.signIn("anna", "anna-password", "")
	create := func(body string) *http.Response {
		t.Helper()
		return do(t, f.loose, "POST", f.srv.URL+"/api/v1/invitations", body, stateChanging(access(admin.access))) // some bodies break the contract
	}
	for _, note := range []string{"   ", strings.Repeat("a", 101)} {
		if resp := create(`{"note":"` + note + `"}`); resp.StatusCode != 400 {
			t.Errorf("note of %d characters = %d", len(note), resp.StatusCode)
		}
	}
	var mum, plain appapi.Invitation
	for body, into := range map[string]*appapi.Invitation{`{"note":"  for Mum "}`: &mum, `{}`: &plain} {
		resp := create(body)
		if resp.StatusCode != 201 {
			t.Fatalf("createInvitation %s = %d", body, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
			t.Fatal(err)
		}
	}
	if storedText(mum.Note) != "for Mum" || plain.Note != nil {
		t.Errorf("created notes %q and %v", storedText(mum.Note), plain.Note)
	}
	list := f.invitations(admin)
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	for _, inv := range list {
		if want := map[bool]string{true: "for Mum"}[inv.Id == mum.Id]; storedText(inv.Note) != want {
			t.Errorf("listed note %q, want %q", storedText(inv.Note), want)
		}
	}
	resp := f.post("/invitations/"+mum.Id.String()+"/revoke", access(admin.access))
	var revoked appapi.Invitation
	if err := json.NewDecoder(resp.Body).Decode(&revoked); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || storedText(revoked.Note) != "for Mum" {
		t.Errorf("revoked = %d %+v", resp.StatusCode, revoked)
	}
}
