//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// The caller's avatar and password against real PostgreSQL, through the
// real HTTP stack over TLS with every request and response validated
// against app-api.yaml (authFixture). Requests that break the request
// schema on purpose go through f.loose, which validates responses only.

func (f *authFixture) storedAvatar(user pgtype.UUID) *string {
	f.t.Helper()
	var avatar *string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT avatar FROM users WHERE id = $1`, user).Scan(&avatar); err != nil {
		f.t.Fatal(err)
	}
	return avatar
}

func (f *authFixture) storedHash(user pgtype.UUID) string {
	f.t.Helper()
	var hash string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT password_hash FROM users WHERE id = $1`, user).Scan(&hash); err != nil {
		f.t.Fatal(err)
	}
	return hash
}

func (f *authFixture) sendLoose(method, path, body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.loose, method, f.srv.URL+"/api/v1"+path, body, stateChanging(access(d.access)))
}

func passwordChange(current, next string) string {
	b, _ := json.Marshal(map[string]string{"currentPassword": current, "newPassword": next})
	return string(b)
}

// Verifies: FR-AUTH-008 (the caller's profile with its avatar), D-105,
// D-108 (only keys of the built-in set; null clears), IR-AUTH-001
// (malformed request 400 validation_failed naming the field),
// NFR-PERM-001 (no credential 401)
func TestUpdateMeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "anna password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")

	resp := f.send("PATCH", "/me", `{"avatar":"rabbit"}`, anna)
	checkAnswer(t, resp, 200, "")
	raw, _ := io.ReadAll(resp.Body)
	noSecretFields(t, raw)
	var me appapi.Me
	if err := json.Unmarshal(raw, &me); err != nil {
		t.Fatal(err)
	}
	if me.Avatar == nil || *me.Avatar != "rabbit" || me.Username != "anna" || me.SessionCount != 1 || me.UserGroups != nil {
		t.Errorf("profile = %s, want anna with avatar star, one session, no user groups", raw)
	}
	if a := f.storedAvatar(annaID); a == nil || *a != "rabbit" {
		t.Errorf("stored avatar = %v, want star", a)
	}

	// A key outside the set, valid by pattern or not, changes nothing.
	for _, body := range []string{`{"avatar":"rocket"}`, `{"avatar":"Not A Key"}`} {
		checkFields(t, f.sendLoose("PATCH", "/me", body, anna), []fieldJSON{{"/avatar", ProblemUnknownValue}})
	}
	checkFields(t, f.sendLoose("PATCH", "/me", `{}`, anna), []fieldJSON{{"/avatar", ProblemRequired}})
	if a := f.storedAvatar(annaID); a == nil || *a != "rabbit" {
		t.Errorf("stored avatar after refusals = %v, want star", a)
	}

	// null clears the avatar.
	resp = f.send("PATCH", "/me", `{"avatar":null}`, anna)
	checkAnswer(t, resp, 200, "")
	me = appapi.Me{}
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if me.Avatar != nil || f.storedAvatar(annaID) != nil {
		t.Errorf("avatar after null = %v / %v, want cleared", me.Avatar, f.storedAvatar(annaID))
	}
	// Every key of the set is accepted.
	for _, a := range avatars {
		checkAnswer(t, f.send("PATCH", "/me", `{"avatar":"`+a.key+`"}`, anna), 200, "")
	}

	// An administrator gets the user groups, as in getMe.
	f.account("bert", "bert password", true, nil)
	bert, _ := f.signIn("bert", "bert password", "")
	resp = f.send("PATCH", "/me", `{"avatar":"frog"}`, bert)
	checkAnswer(t, resp, 200, "")
	me = appapi.Me{}
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if me.UserGroups == nil || len(*me.UserGroups) != 1 {
		t.Errorf("administrator's userGroups = %v, want the default group", me.UserGroups)
	}

	checkAnswer(t, f.send("PATCH", "/me", `{"avatar":"rabbit"}`, device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-AUTH-008, D-105 (listAvatars needs a session),
// NFR-PERM-001 (no credential 401)
func TestListAvatarsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("anna", "anna password", false, nil)
	anna, _ := f.signIn("anna", "anna password", "")
	resp := f.get("/avatars", anna)
	checkAnswer(t, resp, 200, "")
	var list appapi.ListAvatars200JSONResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != len(avatars) {
		t.Errorf("items = %+v", list.Items)
	}
	checkAnswer(t, f.get("/avatars", device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-AUTH-007 (Password change ends other sessions: device 1
// still works, device 2 is rejected; Wrong current password: rejected and
// the old password still signs in), FR-AUTH-010 (an invalid new password
// is rejected with a policy error and nothing changes; "abcdefgh" passes),
// IR-AUTH-001 (wrong current password 403 wrong_password, malformed
// request 400), NFR-AUTH-001 (stored as Argon2id), NFR-PERM-001 (no
// credential 401)
func TestChangeMyPasswordWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "old password", false, nil)
	bertID := f.account("bert", "bert password", false, nil)
	device1, _ := f.signIn("anna", "old password", "")
	device2, _ := f.signIn("anna", "old password", "")
	bert, _ := f.signIn("bert", "bert password", "")
	before := f.storedHash(annaID)

	// Wrong current password: refused, nothing changes.
	checkAnswer(t, f.send("POST", "/me/password", passwordChange("wrong password", "abcdefgh"), device1), 403, errcode.WrongPassword)
	if f.storedHash(annaID) != before {
		t.Fatal("the hash changed after a wrong current password")
	}
	checkAnswer(t, f.get("/me", device2), 200, "")

	// Policy violations: password_policy naming /newPassword, nothing changes.
	for _, tc := range []struct{ password, problem string }{
		{"abcdefg", string(auth.ProblemTooShort)},
		{"abcd efgh", string(auth.ProblemContainsSpace)},
		{"abcdefgh ", string(auth.ProblemContainsSpace)},
		{"", string(auth.ProblemTooShort)},
		{strings.Repeat("p", 257), string(auth.ProblemTooLong)},
	} {
		resp := f.sendLoose("POST", "/me/password", passwordChange("old password", tc.password), device1)
		if resp.StatusCode != 400 {
			t.Fatalf("%q: status %d", tc.password, resp.StatusCode)
		}
		d := decodeDetailed(t, mustRead(t, resp))
		if d.Error.Code != string(errcode.PasswordPolicy) || d.Error.Details == nil ||
			len(d.Error.Details.Fields) != 1 || d.Error.Details.Fields[0] != (fieldJSON{"/newPassword", tc.problem}) {
			t.Errorf("%q: answer %+v, want password_policy /newPassword %s", tc.password, d, tc.problem)
		}
	}
	// Missing or malformed members: validation_failed.
	for _, tc := range []struct {
		body string
		want []fieldJSON
	}{
		// Both members are writeOnly, so the handler names each of them.
		{`{}`, []fieldJSON{{"/currentPassword", "required"}, {"/newPassword", "required"}}},
		{`{"newPassword":"abcdefgh"}`, []fieldJSON{{"/currentPassword", "required"}}},
		{`{"currentPassword":"","newPassword":"abcdefgh"}`, []fieldJSON{{"/currentPassword", "required"}}},
		{`{"currentPassword":"old password"}`, []fieldJSON{{"/newPassword", "required"}}},
		{passwordChange(strings.Repeat("p", 257), "abcdefgh"), []fieldJSON{{"/currentPassword", "too_long"}}},
		{`{"currentPassword":"old password","newPassword":"abcdefgh","x":1}`, []fieldJSON{{"/x", "unknown_member"}}},
	} {
		checkFields(t, f.sendLoose("POST", "/me/password", tc.body, device1), tc.want)
	}
	if f.storedHash(annaID) != before {
		t.Fatal("the hash changed after a refused request")
	}
	checkAnswer(t, f.get("/me", device2), 200, "")
	f.signIn("anna", "old password", "") // the old password still signs in (a third session)

	checkAnswer(t, f.send("POST", "/me/password", passwordChange("old password", "abcdefgh"), device{}), 401, errcode.Unauthenticated)

	// Success: the eight-character password passes; device 1 stays, every
	// other session of anna ends, bert's session is untouched.
	resp := f.send("POST", "/me/password", passwordChange("old password", "abcdefgh"), device1)
	checkAnswer(t, resp, 204, "")
	if len(resp.Cookies()) != 0 {
		t.Errorf("the change touched the cookies: %v", resp.Cookies())
	}
	if h := f.storedHash(annaID); h == before || !strings.HasPrefix(h, "$argon2id$") {
		t.Errorf("stored hash %q, want a new Argon2id hash", h)
	}
	checkAnswer(t, f.get("/me", device1), 200, "")
	checkAnswer(t, f.refreshDevice(&device1), 204, "")
	checkAnswer(t, f.get("/me", device1), 200, "")
	checkAnswer(t, f.get("/me", device2), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/auth/refresh", refresh(device2.refresh)), 401, errcode.Unauthenticated)
	if n := f.sessionCount(annaID); n != 1 {
		t.Errorf("anna's sessions = %d, want 1", n)
	}
	if n := f.sessionCount(bertID); n != 1 {
		t.Errorf("bert's sessions = %d, want 1", n)
	}
	checkAnswer(t, f.get("/me", bert), 200, "")
	checkAnswer(t, f.login("anna", "old password", ""), 401, errcode.InvalidCredentials)
	f.signIn("anna", "abcdefgh", "")
}

func mustRead(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// checkThrottled checks a 429 throttled answer with a Retry-After header.
func checkThrottled(t *testing.T, resp *http.Response) {
	t.Helper()
	if resp.Header.Get("Retry-After") == "" {
		t.Errorf("throttled answer without Retry-After")
	}
	checkAnswer(t, resp, 429, errcode.Throttled)
}

// Wrong current passwords count toward the per-username throttle that
// sign-in shares; a committed change clears the streak; a malformed stored
// hash fails closed.
//
// Verifies: NFR-AUTH-005 (Wrong current passwords count toward the pause:
// three password changes and two self-deletions with a wrong current
// password pause the username, then a correct password change, a
// self-deletion and a login are refused with 429 throttled and nothing
// changes; a success clears the streak), FR-AUTH-007, FR-AUTH-013, ADR 0010
// (malformed hash fails closed)
func TestChangeMyPasswordFailsClosedAndThrottles(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	bertID := f.account("bert", "bert password", false, nil)
	bert, _ := f.signIn("bert", "bert password", "")
	before := f.storedHash(bertID)
	for range 3 {
		checkAnswer(t, f.send("POST", "/me/password", passwordChange("wrong password", "abcdefgh"), bert), 403, errcode.WrongPassword)
	}
	for range auth.ThrottleFailures - 3 {
		checkAnswer(t, f.send("POST", "/me/delete", `{"currentPassword":"wrong password"}`, bert), 403, errcode.WrongPassword)
	}
	checkThrottled(t, f.send("POST", "/me/password", passwordChange("bert password", "abcdefgh"), bert))
	checkThrottled(t, f.send("POST", "/me/delete", `{"currentPassword":"bert password"}`, bert))
	checkThrottled(t, f.login("bert", "bert password", ""))
	if f.storedHash(bertID) != before || !f.userExists(bertID) {
		t.Error("the paused account changed")
	}

	// A committed change clears a streak of sign-in failures.
	f.account("dora", "dora password", false, nil)
	dora, _ := f.signIn("dora", "dora password", "")
	for range auth.ThrottleFailures - 1 {
		checkAnswer(t, f.login("dora", "wrong password", ""), 401, errcode.InvalidCredentials)
	}
	checkAnswer(t, f.send("POST", "/me/password", passwordChange("dora password", "dora-new-password"), dora), 204, "")
	for range auth.ThrottleFailures - 1 {
		checkAnswer(t, f.login("dora", "wrong password", ""), 401, errcode.InvalidCredentials)
	}
	f.signIn("dora", "dora-new-password", "")

	carlID := f.account("carl", "carl password", false, nil)
	carl, _ := f.signIn("carl", "carl password", "")
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET password_hash = 'not-a-phc-string' WHERE id = $1`, carlID); err != nil {
		t.Fatal(err)
	}
	// A malformed stored hash counts as a throttle failure.
	for range auth.ThrottleFailures {
		checkAnswer(t, f.send("POST", "/me/password", passwordChange("carl password", "abcdefgh"), carl), 403, errcode.WrongPassword)
	}
	checkThrottled(t, f.send("POST", "/me/password", passwordChange("carl password", "abcdefgh"), carl))
	if h := f.storedHash(carlID); h != "not-a-phc-string" {
		t.Errorf("stored hash = %q, want it unchanged", h)
	}
}
