//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// Device tokens against real PostgreSQL, through the real HTTP stack
// (FR-AUTH-017, ADR 0161).

func (f *authFixture) createToken(username, password, name string) *http.Response {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": password, "name": name})
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/auth/device-tokens", string(body), stateChanging(""))
}

// deviceToken creates a device token and returns its ID and value.
func (f *authFixture) deviceToken(username, password, name string) (pgtype.UUID, string) {
	f.t.Helper()
	resp := f.createToken(username, password, name)
	raw, _ := io.ReadAll(resp.Body)
	var v appapi.IssuedDeviceToken
	if err := json.Unmarshal(raw, &v); resp.StatusCode != 201 || err != nil || v.Token == nil {
		f.t.Fatalf("createDeviceToken: %d, %v", resp.StatusCode, err) // the body holds the token
	}
	if len(*v.Token) != auth.TokenLength || len(resp.Cookies()) != 0 || resp.Header.Get("Cache-Control") != "no-store" {
		f.t.Errorf("createDeviceToken: %d characters, cookies %v, Cache-Control %q", len(*v.Token), resp.Cookies(), resp.Header.Get("Cache-Control"))
	}
	return pgtype.UUID{Bytes: v.Id, Valid: true}, *v.Token
}

// withToken sends a request with only the device token.
func (f *authFixture) withToken(method, path, body, token string) *http.Response {
	f.t.Helper()
	h := stateChanging("")
	maps.Copy(h, bearer(token))
	return do(f.t, f.loose, method, f.srv.URL+"/api/v1"+path, body, h)
}

func (f *authFixture) deviceTokens(d device) []appapi.DeviceToken {
	f.t.Helper()
	resp := f.get("/me/device-tokens", d)
	raw, _ := io.ReadAll(resp.Body)
	var v appapi.ListMyDeviceTokens200JSONResponse
	if err := json.Unmarshal(raw, &v); resp.StatusCode != 200 || err != nil {
		f.t.Fatalf("listMyDeviceTokens: %d %s", resp.StatusCode, raw)
	}
	noSecretFields(f.t, raw)
	return v.Items
}

// Verifies: FR-AUTH-017 (A program plays with its token; The token opens
// nothing else; Another user's token is not found; removal by the user and by
// the program itself), FR-APP-005 (the list has no credential), NFR-PERM-001
func TestDeviceTokenLifecycleWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	room := f.rdb.room("Kitchen")
	f.speaker("Shelf", room, true)
	f.rdb.roomGrant(f.bertID, room, false)
	sessions := f.authFixture.sessionCount(f.bertID)

	id, token := f.deviceToken("BERT", "bert password", "  Home Assistant ")
	if n := f.authFixture.sessionCount(f.bertID); n != sessions {
		t.Errorf("sessions %d -> %d, want none started", sessions, n)
	}
	list := f.deviceTokens(f.bert)
	if len(list) != 1 || [16]byte(list[0].Id) != id.Bytes || list[0].Name != "Home Assistant" || !list[0].LastUsedAt.Equal(list[0].CreatedAt) {
		t.Fatalf("list = %+v", list)
	}
	checkAnswer(t, f.withToken("GET", "/rooms", "", token), 200, "")
	started := f.withToken("POST", "/playback/sessions", startBody("room", room), token)
	checkAnswer(t, started, 201, "")

	// An administrator's token opens no more operations than any other, and
	// neither credential passes for the other.
	_, adminToken := f.deviceToken("anna", "anna password", "Script")
	for _, r := range []struct{ method, path, body string }{
		{"GET", "/users", ""},
		{"POST", "/me/password", passwordChange("anna password", "another-password")},
		{"GET", "/me/sessions", ""},
		{"GET", "/me/device-tokens", ""},
	} {
		checkAnswer(t, f.withToken(r.method, r.path, r.body, adminToken), 401, errcode.Unauthenticated)
	}
	checkAnswer(t, f.withToken("GET", "/rooms", "", f.bert.access), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/rooms", device{access: token}), 401, errcode.Unauthenticated)

	path := "/me/device-tokens/" + id.String()
	checkAnswer(t, f.send("DELETE", path, "", f.cara), 404, errcode.NotFound)
	checkAnswer(t, f.withToken("GET", "/rooms", "", token), 200, "")
	checkAnswer(t, f.send("DELETE", path, "", f.bert), 204, "")
	checkAnswer(t, f.withToken("GET", "/rooms", "", token), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("DELETE", path, "", f.bert), 404, errcode.NotFound)

	// What the program started goes on.
	resp := f.get("/playback/sessions", f.bert)
	if raw, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || !strings.Contains(string(raw), room.String()) {
		t.Errorf("the playback ended with the token: %d %s", resp.StatusCode, raw)
	}

	// The program gives its own token back.
	checkAnswer(t, f.withToken("POST", "/auth/device-tokens/revoke-current", "", adminToken), 204, "")
	checkAnswer(t, f.withToken("GET", "/rooms", "", adminToken), 401, errcode.Unauthenticated)
}

// Verifies: FR-AUTH-017 (Same checks and throttle as sign-in), NFR-AUTH-005
// (failures of both operations count together), NFR-SEC-003 (an unknown
// username is answered like a wrong password)
func TestCreateDeviceTokenSharesTheSignInThrottle(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("anna", "correct horse", false, nil)
	checkAnswer(t, f.createToken("ghost", "correct horse", "HA"), 401, errcode.InvalidCredentials)
	for i := range auth.ThrottleFailures {
		if i%2 == 0 {
			checkAnswer(t, f.createToken("anna", "wrong", "HA"), 401, errcode.InvalidCredentials)
		} else {
			checkAnswer(t, f.login("anna", "wrong", ""), 401, errcode.InvalidCredentials)
		}
	}
	checkAnswer(t, f.createToken("anna", "correct horse", "HA"), 429, errcode.Throttled)
	checkAnswer(t, f.login("anna", "correct horse", ""), 429, errcode.Throttled)
	f.clock.Advance(30 * time.Second)
	f.deviceToken("anna", "correct horse", "HA")
}

// Verifies: FR-AUTH-017 (A password change keeps the program connected; an
// administrator ending all sessions, both recoveries and the deletion of the
// account end its token and close its event stream), FR-AUTH-005, FR-AUTH-006
func TestWhatEndsADeviceToken(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	f.account("root", "root password", true, nil)
	admin, _ := f.signIn("root", "root password", "")
	const password = "first-password"
	tests := []struct {
		name  string
		act   func(acct appapi.AccountWithResetCode, d device) *http.Response
		keeps bool
	}{
		{"password change", func(_ appapi.AccountWithResetCode, d device) *http.Response {
			return f.send("POST", "/me/password", passwordChange(password, "second-password"), d)
		}, true},
		{"end of all sessions", func(a appapi.AccountWithResetCode, _ device) *http.Response {
			return f.post("/users/"+a.User.Id.String()+"/sessions/end", access(admin.access))
		}, false},
		{"recovery with the code", func(a appapi.AccountWithResetCode, _ device) *http.Response {
			return f.recoverWithCode(a.User.Username, a.ResetCode, "second-password")
		}, false},
		{"recovery with a link", func(a appapi.AccountWithResetCode, _ device) *http.Response {
			_, link := f.issueLink(admin, a.User)
			return f.recoverWithLink(link, "second-password")
		}, false},
		{"deletion", func(a appapi.AccountWithResetCode, _ device) *http.Response {
			return f.send("DELETE", "/users/"+a.User.Id.String(), "", admin)
		}, false},
	}
	for i, tc := range tests {
		username := "user" + strconv.Itoa(i)
		acct := f.signedUp(admin, username, password)
		d, _ := f.signIn(username, password, "")
		id, token := f.deviceToken(username, password, "HA")
		sub, err := f.app.events.Subscribe(events.Identity{UserID: acct.User.Id, SessionID: uuid.UUID(id.Bytes)}, "")
		if err != nil {
			t.Fatal(err)
		}
		if resp := tc.act(acct, d); resp.StatusCode/100 != 2 {
			t.Fatalf("%s: %d", tc.name, resp.StatusCode)
		}
		want := 401
		if tc.keeps {
			want = 200
		}
		if got := f.withToken("GET", "/rooms", "", token).StatusCode; got != want {
			t.Errorf("%s: the token answers %d, want %d", tc.name, got, want)
		}
		select {
		case <-sub.Done():
			if tc.keeps || sub.Reason() != events.ReasonSignedOut {
				t.Errorf("%s: the stream ended (%v)", tc.name, sub.Reason())
			}
		default:
			if !tc.keeps {
				t.Errorf("%s: the stream stays open", tc.name)
			}
		}
		sub.Close()
	}
}

// Verifies: FR-AUTH-017 (When an account holds ten device tokens, a new one
// ends the least recently used one, and its event stream closes)
func TestEleventhDeviceTokenEndsTheLeastRecentlyUsed(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	annaID := f.account("anna", "correct horse", false, nil)
	var ids []pgtype.UUID
	var tokens []string
	for i := range MaxDeviceTokensPerUser {
		id, token := f.deviceToken("anna", "correct horse", "HA "+strconv.Itoa(i))
		ids, tokens = append(ids, id), append(tokens, token)
		f.clock.Advance(time.Minute)
	}
	// The oldest is used again, so the second is now the least recently used.
	f.clock.Advance(time.Hour)
	anna, _ := f.signIn("anna", "correct horse", "")
	checkAnswer(t, f.withToken("GET", "/rooms", "", tokens[0]), 200, "")
	deadline := time.Now().Add(10 * time.Second)
	for f.deviceTokens(anna)[0].Name != "HA 0" { // written in the background
		if time.Now().After(deadline) {
			t.Fatal("the last use was not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	sub, err := f.app.events.Subscribe(events.Identity{UserID: uuid.UUID(annaID.Bytes), SessionID: uuid.UUID(ids[1].Bytes)}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	f.deviceToken("anna", "correct horse", "HA new")
	if n := len(f.deviceTokens(anna)); n != MaxDeviceTokensPerUser {
		t.Errorf("%d tokens, want %d", n, MaxDeviceTokensPerUser)
	}
	checkAnswer(t, f.withToken("GET", "/rooms", "", tokens[0]), 200, "")
	checkAnswer(t, f.withToken("GET", "/rooms", "", tokens[1]), 401, errcode.Unauthenticated)
	select {
	case <-sub.Done():
	default:
		t.Error("the stream of the ended token stays open")
	}
}
