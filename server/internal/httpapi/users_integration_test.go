//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// User administration and account deletion against real PostgreSQL, through
// the real HTTP stack over TLS with every request and response validated
// against app-api.yaml (authFixture).

const unknownUserID = "0190a8c0-0000-7000-8000-000000000999"

func (f *authFixture) send(method, path, body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, method, f.srv.URL+"/api/v1"+path, body, stateChanging(access(d.access)))
}

func (f *authFixture) setAdmin(d device, user pgtype.UUID, isAdmin bool) *http.Response {
	f.t.Helper()
	body := `{"isAdmin":false}`
	if isAdmin {
		body = `{"isAdmin":true}`
	}
	return f.send("PUT", "/users/"+user.String()+"/administrator", body, d)
}

func (f *authFixture) isAdmin(user pgtype.UUID) bool {
	f.t.Helper()
	var admin bool
	if err := f.pool.QueryRow(f.t.Context(), `SELECT is_admin FROM users WHERE id = $1`, user).Scan(&admin); err != nil {
		f.t.Fatal(err)
	}
	return admin
}

// rows counts the rows of query with the single argument user.
func (f *authFixture) rows(query string, user pgtype.UUID) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), query, user).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *authFixture) userExists(user pgtype.UUID) bool {
	return f.rows(`SELECT count(*) FROM users WHERE id = $1`, user) == 1
}

// noSecretFields fails when a JSON object anywhere in raw has a member that
// names a password, hash, reset code or token.
func noSecretFields(t *testing.T, raw []byte) {
	t.Helper()
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, val := range v {
				if l := strings.ToLower(k); strings.Contains(l, "password") || strings.Contains(l, "hash") ||
					strings.Contains(l, "reset") || strings.Contains(l, "token") || strings.Contains(l, "credential") {
					t.Errorf("response has the secret field %q", k)
				}
				walk(val)
			}
		case []any:
			for _, val := range v {
				walk(val)
			}
		}
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	walk(v)
}

// Verifies: FR-AUTH-008 (Listing hides secrets: three accounts with id,
// username, avatar and user groups, no secret field; ordered by username),
// FR-APP-008, NFR-PERM-001 (standard user 403, no credential 401)
func TestListUsersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("carl", "carl password", false, nil)
	f.account("Bert", "bert password", false, nil)
	f.account("anna", "anna password", true, nil)
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET reset_code_hmac = '\x01' WHERE username = 'carl'`); err != nil {
		t.Fatal(err)
	}
	admin, _ := f.signIn("anna", "anna password", "")

	resp := f.get("/users", admin)
	checkAnswer(t, resp, 200, "")
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	raw, _ := io.ReadAll(resp.Body)
	noSecretFields(t, raw)
	var list appapi.ListUsers200JSONResponse
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range list.Items {
		names = append(names, u.Username)
		if u.UserGroups == nil || len(*u.UserGroups) != 1 || (*u.UserGroups)[0].Name != "Default" {
			t.Errorf("%s: userGroups = %v, want the default group", u.Username, u.UserGroups)
		}
	}
	if strings.Join(names, ",") != "anna,Bert,carl" {
		t.Errorf("order = %v, want anna, Bert, carl", names)
	}
	if !list.Items[0].IsAdmin || list.Items[1].IsAdmin {
		t.Errorf("isAdmin flags: %+v", list.Items)
	}

	bert, _ := f.signIn("Bert", "bert password", "")
	checkAnswer(t, f.get("/users", bert), 403, errcode.Forbidden)
	checkAnswer(t, f.get("/users", device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-AUTH-008 (A standard user reads their own profile without
// user groups or credential fields; another user's profile is refused;
// administrators read any profile with user groups), IR-AUTH-001 (unknown
// ID 404, malformed ID 400), NFR-PERM-001 (no credential 401)
func TestGetUserWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	bertID := f.account("bert", "bert password", false, nil)
	carlID := f.account("carl", "carl password", false, nil)
	f.account("anna", "anna password", true, nil)
	bert, _ := f.signIn("bert", "bert password", "")
	admin, _ := f.signIn("anna", "anna password", "")

	resp := f.get("/users/"+bertID.String(), bert)
	checkAnswer(t, resp, 200, "")
	raw, _ := io.ReadAll(resp.Body)
	noSecretFields(t, raw)
	var own map[string]any
	if err := json.Unmarshal(raw, &own); err != nil {
		t.Fatal(err)
	}
	if own["id"] != bertID.String() || own["username"] != "bert" || own["isAdmin"] != false {
		t.Errorf("own profile = %s", raw)
	}
	if _, ok := own["userGroups"]; ok {
		t.Errorf("a standard user's own profile has userGroups: %s", raw)
	}
	// Another user's profile answers exactly as an unknown one (FR-PERM-004).
	checkAnswer(t, f.get("/users/"+carlID.String(), bert), 404, errcode.NotFound)
	checkAnswer(t, f.get("/users/"+unknownUserID, bert), 404, errcode.NotFound)

	resp = f.get("/users/"+carlID.String(), admin)
	checkAnswer(t, resp, 200, "")
	var carl appapi.User
	if err := json.NewDecoder(resp.Body).Decode(&carl); err != nil {
		t.Fatal(err)
	}
	if carl.Username != "carl" || carl.UserGroups == nil || len(*carl.UserGroups) != 1 {
		t.Errorf("administrator's view of carl = %+v, want user groups", carl)
	}
	checkAnswer(t, f.get("/users/"+unknownUserID, admin), 404, errcode.NotFound)
	checkAnswer(t, f.get("/users/not-a-uuid", admin), 400, errcode.InvalidRequest)
	checkAnswer(t, f.get("/users/"+bertID.String(), device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-PERM-012 (Last administrator keeps the right; Granting a
// second administrator; Administrator status cannot be set on a group: no
// such operation exists), FR-PERM-011 (the new status applies from the next
// request), FR-PERM-001 (Self-escalation is impossible), FR-APP-014,
// IR-AUTH-001 (unknown ID 404), NFR-PERM-001 (standard user 403, no
// credential 401)
func TestSetAdministratorStatusWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "anna password", true, nil)
	bertID := f.account("bert", "bert password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	bert, _ := f.signIn("bert", "bert password", "")

	// The only administrator cannot revoke her own grant.
	checkAnswer(t, f.setAdmin(anna, annaID, false), 409, errcode.LastAdministrator)
	if !f.isAdmin(annaID) {
		t.Fatal("anna lost the administrator grant")
	}

	// Bert cannot make himself an administrator.
	checkAnswer(t, f.setAdmin(bert, bertID, true), 403, errcode.Forbidden)
	checkAnswer(t, f.send("PUT", "/users/"+bertID.String()+"/administrator", `{"isAdmin":true}`, device{}), 401, errcode.Unauthenticated)
	if f.isAdmin(bertID) {
		t.Fatal("bert escalated himself")
	}
	checkAnswer(t, f.get("/users", bert), 403, errcode.Forbidden)

	// Anna grants Bert; his next request is an administrator's.
	resp := f.setAdmin(anna, bertID, true)
	checkAnswer(t, resp, 200, "")
	var u appapi.User
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		t.Fatal(err)
	}
	if !u.IsAdmin || u.Username != "bert" || u.UserGroups == nil {
		t.Errorf("updated account = %+v", u)
	}
	checkAnswer(t, f.get("/users", bert), 200, "")
	checkAnswer(t, f.setAdmin(anna, bertID, true), 200, "") // idempotent

	// With two administrators, anna may revoke her own grant; then bert is
	// the last one.
	checkAnswer(t, f.setAdmin(anna, annaID, false), 200, "")
	checkAnswer(t, f.get("/users", anna), 403, errcode.Forbidden)
	checkAnswer(t, f.setAdmin(bert, bertID, false), 409, errcode.LastAdministrator)
	checkAnswer(t, f.setAdmin(bert, annaID, false), 200, "") // already standard: no change
	if !f.isAdmin(bertID) || f.isAdmin(annaID) {
		t.Error("administrator grants after the revocations are wrong")
	}

	checkAnswer(t, f.setAdmin(bert, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, true), 404, errcode.NotFound)

	// No operation sets administrator status on a user group: the path is
	// no route (checked without the contract validator, which knows no such
	// operation).
	raw := f.srv.Client()
	resp = do(t, raw, "PUT", f.srv.URL+"/api/v1/user-groups/"+unknownUserID+"/administrator", `{"isAdmin":true}`, stateChanging(access(bert.access)))
	checkAnswer(t, resp, 404, errcode.NotFound)
}

// waitForLockWaiters waits until n database sessions wait for a row lock.
func (f *authFixture) waitForLockWaiters(n int) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := f.pool.QueryRow(f.t.Context(),
			`SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`).Scan(&waiting); err != nil {
			f.t.Fatal(err)
		}
		if waiting >= n {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("%d sessions wait for a lock, want %d", waiting, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Two administrators each remove the other's (or their own) administrator
// grant or account at the same moment. Both requests are held on the
// administrator rows until a test transaction that locked them first ends,
// so they run against the same state; exactly one may succeed.
//
// Verifies: FR-PERM-012, FR-AUTH-009 (data-model.md users: revoking or
// deleting locks all admin rows first and refuses removing the last one,
// under concurrency)
func TestConcurrentLastAdministratorRemoval(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		action func(f *authFixture, d device, self, other pgtype.UUID) *http.Response
	}{
		{name: "two revocations of each other", action: func(f *authFixture, d device, _, other pgtype.UUID) *http.Response {
			return f.setAdmin(d, other, false)
		}},
		{name: "two revocations of oneself", action: func(f *authFixture, d device, self, _ pgtype.UUID) *http.Response {
			return f.setAdmin(d, self, false)
		}},
		{name: "two deletions of each other", action: func(f *authFixture, d device, _, other pgtype.UUID) *http.Response {
			return f.send("DELETE", "/users/"+other.String(), "", d)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newAuthFixture(t, auth.HasherOptions{})
			annaID := f.account("anna", "anna password", true, nil)
			bertID := f.account("bert", "bert password", true, nil)
			anna, _ := f.signIn("anna", "anna password", "")
			bert, _ := f.signIn("bert", "bert password", "")

			hold, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := hold.Exec(t.Context(), `SELECT id FROM users WHERE is_admin ORDER BY id FOR NO KEY UPDATE`); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			answers := make([]*http.Response, 2)
			wg.Go(func() { answers[0] = tc.action(f, anna, annaID, bertID) })
			wg.Go(func() { answers[1] = tc.action(f, bert, bertID, annaID) })
			f.waitForLockWaiters(2)
			if err := hold.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			wg.Wait()

			ok, refused := 0, 0
			for _, resp := range answers {
				b, _ := io.ReadAll(resp.Body)
				switch {
				case resp.StatusCode == 200 || resp.StatusCode == 204:
					ok++
				case resp.StatusCode == 409 && strings.Contains(string(b), `"last_administrator"`):
					refused++
				default:
					t.Errorf("answer %d %s", resp.StatusCode, b)
				}
			}
			if ok != 1 || refused != 1 {
				t.Errorf("%d succeeded and %d were refused, want one each", ok, refused)
			}
			var admins int
			if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE is_admin`).Scan(&admins); err != nil || admins != 1 {
				t.Errorf("administrators left = %d (%v), want 1", admins, err)
			}
		})
	}
}

// Verifies: FR-AUTH-009 (Deleted user loses access immediately: both
// credentials of every session are rejected and no permission data,
// group membership or recovery link remains; Last administrator is
// protected), FR-PERM-011 (A direct administrator grant applies to account
// management; a standard user's deletion request is forbidden),
// IR-AUTH-001 (Forbidden is not unauthenticated; Consistent not-found for
// get, delete and administrator logout), FR-APP-008, NFR-PERM-001
func TestDeleteUserWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "anna password", true, nil)
	bertID := f.account("Bert", "bert password", false, nil)
	carlID := f.account("carl", "carl password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	bert1, _ := f.signIn("Bert", "bert password", "")
	bert2, _ := f.signIn("Bert", "bert password", "")
	carl, _ := f.signIn("carl", "carl password", "")

	// Bert's own permission data: a room grant, a recovery link and an
	// invitation he redeemed.
	if _, err := f.pool.Exec(t.Context(), `
		WITH r AS (INSERT INTO rooms (id, name, created_at, updated_at) VALUES (uuidv7(), 'Kitchen', now(), now()) RETURNING id)
		INSERT INTO room_grants (permission_set_id, room_id, can_manage)
		SELECT ps.id, r.id, false FROM permission_sets ps, r WHERE ps.user_id = $1`, bertID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `
		INSERT INTO recovery_links (id, user_id, token_hmac, created_by, created_at, expires_at)
		VALUES (uuidv7(), $1, '\x02', $2, now(), now() + interval '1 day')`, bertID, annaID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `
		INSERT INTO invitations (id, token_hmac, created_by, created_at, expires_at, redeemed_at, redeemed_user_id)
		VALUES (uuidv7(), '\x03', $2, now(), now() + interval '7 days', now(), $1)`, bertID, annaID); err != nil {
		t.Fatal(err)
	}

	// A standard user may not delete another account.
	checkAnswer(t, f.send("DELETE", "/users/"+bertID.String(), "", carl), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", "/users/"+bertID.String(), "", device{}), 401, errcode.Unauthenticated)
	if !f.userExists(bertID) {
		t.Fatal("bert was deleted by a refused request")
	}

	checkAnswer(t, f.send("DELETE", "/users/"+bertID.String(), "", anna), 204, "")
	for _, d := range []device{bert1, bert2} {
		checkAnswer(t, f.get("/me", d), 401, errcode.Unauthenticated)
		checkAnswer(t, f.post("/auth/refresh", refresh(d.refresh)), 401, errcode.Unauthenticated)
	}
	checkAnswer(t, f.login("Bert", "bert password", ""), 401, errcode.InvalidCredentials)
	for table, query := range map[string]string{
		"users":              `SELECT count(*) FROM users WHERE id = $1`,
		"auth_sessions":      `SELECT count(*) FROM auth_sessions WHERE user_id = $1`,
		"permission_sets":    `SELECT count(*) FROM permission_sets WHERE user_id = $1`,
		"user_group_members": `SELECT count(*) FROM user_group_members WHERE user_id = $1`,
		"recovery_links":     `SELECT count(*) FROM recovery_links WHERE user_id = $1`,
		"invitations":        `SELECT count(*) FROM invitations WHERE redeemed_user_id = $1`,
	} {
		if n := f.rows(query, bertID); n != 0 {
			t.Errorf("%s rows of the deleted account = %d, want 0", table, n)
		}
	}
	var grants, invitations int
	if err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM room_grants), (SELECT count(*) FROM invitations)`).Scan(&grants, &invitations); err != nil {
		t.Fatal(err)
	}
	if grants != 0 || invitations != 1 {
		t.Errorf("room grants = %d, invitations = %d; want the grant gone and the invitation kept", grants, invitations)
	}
	checkAnswer(t, f.get("/me", carl), 200, "")

	// Consistent not-found for get, delete and administrator logout.
	for _, resp := range []*http.Response{
		f.get("/users/"+unknownUserID, anna),
		f.send("DELETE", "/users/"+unknownUserID, "", anna),
		f.post("/users/"+unknownUserID+"/sessions/end", access(anna.access)),
		f.send("DELETE", "/users/"+bertID.String(), "", anna), // already deleted
	} {
		checkAnswer(t, resp, 404, errcode.NotFound)
	}

	// The only administrator cannot delete her own account.
	checkAnswer(t, f.send("DELETE", "/users/"+annaID.String(), "", anna), 409, errcode.LastAdministrator)
	if !f.userExists(annaID) {
		t.Fatal("the last administrator was deleted")
	}

	// With a second administrator she can, and her session ends with it.
	checkAnswer(t, f.setAdmin(anna, carlID, true), 200, "")
	checkAnswer(t, f.send("DELETE", "/users/"+annaID.String(), "", anna), 204, "")
	checkAnswer(t, f.get("/me", anna), 401, errcode.Unauthenticated)
	if f.userExists(annaID) {
		t.Error("anna still exists")
	}
	checkAnswer(t, f.get("/users", carl), 200, "")
}

// Verifies: FR-AUTH-005 (Administrator logs out another user: requests from
// both devices are rejected; a non-administrator is forbidden and changes
// nothing; unknown target 404; it applies to the caller's own account
// too), FR-APP-008 (End another user's sessions), NFR-PERM-001
func TestEndUserSessionsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "anna password", true, nil)
	bertID := f.account("bert", "bert password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	annaOther, _ := f.signIn("anna", "anna password", "")
	bert1, _ := f.signIn("bert", "bert password", "")
	bert2, _ := f.signIn("bert", "bert password", "")

	checkAnswer(t, f.post("/users/"+annaID.String()+"/sessions/end", access(bert1.access)), 403, errcode.Forbidden)
	checkAnswer(t, f.post("/users/"+bertID.String()+"/sessions/end", ""), 401, errcode.Unauthenticated)
	if n := f.sessionCount(annaID); n != 2 {
		t.Fatalf("anna's sessions after the refused request = %d, want 2", n)
	}

	checkAnswer(t, f.post("/users/"+bertID.String()+"/sessions/end", access(anna.access)), 204, "")
	for _, d := range []device{bert1, bert2} {
		checkAnswer(t, f.get("/me", d), 401, errcode.Unauthenticated)
		checkAnswer(t, f.post("/auth/refresh", refresh(d.refresh)), 401, errcode.Unauthenticated)
	}
	checkAnswer(t, f.get("/me", anna), 200, "")
	f.signIn("bert", "bert password", "") // the account itself is kept
	checkAnswer(t, f.post("/users/"+unknownUserID+"/sessions/end", access(anna.access)), 404, errcode.NotFound)

	// The administrator's own account: every session ends, this one too.
	resp := f.post("/users/"+annaID.String()+"/sessions/end", access(anna.access))
	checkAnswer(t, resp, 204, "")
	if len(resp.Cookies()) != 0 {
		t.Errorf("endUserSessions set cookies: %v", resp.Cookies())
	}
	checkAnswer(t, f.get("/me", anna), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", annaOther), 401, errcode.Unauthenticated)
	if n := f.sessionCount(annaID); n != 0 {
		t.Errorf("anna's sessions = %d, want 0", n)
	}
}

// Verifies: FR-AUTH-013 (Self-deletion: both sessions are rejected for
// access and refresh; Incorrect password confirmation: refused, the account
// and its session stay valid; an administrator is refused), FR-AUTH-009
// (the deletion effects apply), IR-AUTH-001 (wrong current password 403,
// malformed request 400), ADR 0010 (a malformed stored hash fails closed),
// NFR-PERM-001 (no credential 401), NFR-AUTH-005 (Wrong current passwords
// count toward the pause: a paused username's self-deletion is refused with
// 429 throttled and the account stays; an administrator still gets 409)
func TestDeleteMyAccountWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "anna password", true, nil)
	bertID := f.account("bert", "bert password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	bert1, _ := f.signIn("bert", "bert password", "")
	bert2, _ := f.signIn("bert", "bert password", "")

	checkAnswer(t, f.send("POST", "/me/delete", `{"currentPassword":"wrong password"}`, bert1), 403, errcode.WrongPassword)
	checkAnswer(t, f.get("/me", bert1), 200, "")
	checkAnswer(t, f.refreshDevice(&bert2), 204, "")
	if !f.userExists(bertID) {
		t.Fatal("bert was deleted with a wrong password")
	}
	checkAnswer(t, f.send("POST", "/me/delete", `{"currentPassword":"bert password"}`, device{}), 401, errcode.Unauthenticated)
	resp := do(t, f.loose, "POST", f.srv.URL+"/api/v1/me/delete", `{}`, stateChanging(access(bert1.access)))
	checkAnswer(t, resp, 400, errcode.ValidationFailed)

	// An administrator cannot delete herself here, even the right password.
	checkAnswer(t, f.send("POST", "/me/delete", `{"currentPassword":"anna password"}`, anna), 409, errcode.AdministratorSelfDelete)
	if !f.userExists(annaID) {
		t.Fatal("the administrator deleted herself")
	}

	resp = f.send("POST", "/me/delete", `{"currentPassword":"bert password"}`, bert1)
	checkAnswer(t, resp, 204, "")
	sessionCookies(t, resp, -1)
	for _, d := range []device{bert1, bert2} {
		checkAnswer(t, f.get("/me", d), 401, errcode.Unauthenticated)
		checkAnswer(t, f.post("/auth/refresh", refresh(d.refresh)), 401, errcode.Unauthenticated)
	}
	for table, query := range map[string]string{
		"users":              `SELECT count(*) FROM users WHERE id = $1`,
		"auth_sessions":      `SELECT count(*) FROM auth_sessions WHERE user_id = $1`,
		"permission_sets":    `SELECT count(*) FROM permission_sets WHERE user_id = $1`,
		"user_group_members": `SELECT count(*) FROM user_group_members WHERE user_id = $1`,
	} {
		if n := f.rows(query, bertID); n != 0 {
			t.Errorf("%s rows of the deleted account = %d, want 0", table, n)
		}
	}

	// A malformed stored hash fails closed.
	carlID := f.account("carl", "carl password", false, nil)
	carl, _ := f.signIn("carl", "carl password", "")
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET password_hash = 'not-a-phc-string' WHERE id = $1`, carlID); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.send("POST", "/me/delete", `{"currentPassword":"carl password"}`, carl), 403, errcode.WrongPassword)
	if !f.userExists(carlID) {
		t.Error("carl was deleted although his stored hash is malformed")
	}

	// Failed sign-ins pause the self-deletion; an administrator still gets
	// 409 before the throttle.
	emmaID := f.account("emma", "emma password", false, nil)
	emma, _ := f.signIn("emma", "emma password", "")
	for range auth.ThrottleFailures {
		checkAnswer(t, f.login("emma", "wrong password", ""), 401, errcode.InvalidCredentials)
		checkAnswer(t, f.login("anna", "wrong password", ""), 401, errcode.InvalidCredentials)
	}
	checkThrottled(t, f.send("POST", "/me/delete", `{"currentPassword":"emma password"}`, emma))
	if !f.userExists(emmaID) {
		t.Error("emma was deleted while paused")
	}
	checkThrottled(t, f.login("anna", "anna password", ""))
	checkAnswer(t, f.send("POST", "/me/delete", `{"currentPassword":"anna password"}`, anna), 409, errcode.AdministratorSelfDelete)
}

// check400 checks a 400 answer with one of the codes: a missing body is
// answered by the generated decoder (invalid_request) today, and may be
// answered by a required-member request rule (validation_failed) later.
func check400(t *testing.T, resp *http.Response, codes ...errcode.Code) {
	t.Helper()
	if resp.StatusCode != 400 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d %s, want 400", resp.StatusCode, b)
	}
	e := decodeEnvelope(t, resp)
	for _, c := range codes {
		if e.Error.Code == string(c) {
			return
		}
	}
	t.Errorf("envelope = %+v, want one of %v", e, codes)
}
