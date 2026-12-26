package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// The router's request rules and session authentication, through the real
// HTTP stack over TLS with every request and response validated against
// app-api.yaml. Handlers are fakes that answer a fixed valid response and
// record what the router handed them; the session store is a fake.

const testOrigin = "https://motif.test"

// testClock is a settable clock.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func testKeyed(t testing.TB) *auth.KeyedHash {
	t.Helper()
	k, err := auth.NewKeyedHash(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func uuidOf(b byte) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{0x01, 0x93, 0xa5, 0xf2, 0x7c, 0x1e, 0x7b, 0x2a, 0x9f, 0, 0, 0, 0, 0, 0, b}, Valid: true}
}

var (
	aliceID        = uuidOf(1)
	adminID        = uuidOf(2)
	aliceSessionID = uuidOf(11)
	adminSessionID = uuidOf(12)
	otherSessionID = uuidOf(13)
)

// fakeSessions is a SessionStore over a map keyed by the access token's
// keyed hash.
type fakeSessions struct {
	mu      sync.Mutex
	byHMAC  map[string]Session
	err     error
	lookups int
}

func (f *fakeSessions) SessionByAccessHMAC(_ context.Context, h []byte) (Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.err != nil {
		return Session{}, f.err
	}
	s, ok := f.byHMAC[string(h)]
	if !ok {
		return Session{}, ErrNoSession
	}
	return s, nil
}

func (f *fakeSessions) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// fakeApp answers the operations the tests use with fixed valid responses
// and records the caller the router admitted.
type fakeApp struct {
	*appServer
	mu      sync.Mutex
	calls   map[string]int
	caller  Caller
	refresh string
}

func (f *fakeApp) record(ctx context.Context, op string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[op]++
	f.caller, _ = CallerFrom(ctx)
	f.refresh, _ = RefreshTokenFrom(ctx)
}

func (f *fakeApp) called(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[op]
}

// raw is a fixed response for any operation.
type raw struct {
	status int
	body   string
}

func (r raw) write(w http.ResponseWriter) error {
	if r.body != "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(r.status)
	_, err := io.WriteString(w, r.body)
	return err
}

func (r raw) VisitLoginResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r raw) VisitLogoutResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitRefreshSessionResponse(w http.ResponseWriter) error { return r.write(w) }
func (r raw) VisitListAvatarsResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r raw) VisitListUsersResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitGetUserResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r raw) VisitEndMySessionResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r raw) VisitListSpeakerOutputsResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r raw) VisitSelectSpeakerOutputResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r raw) VisitListLibrariesResponse(w http.ResponseWriter) error { return r.write(w) }

func (f *fakeApp) ListLibraries(ctx context.Context, _ appapi.ListLibrariesRequestObject) (appapi.ListLibrariesResponseObject, error) {
	f.record(ctx, "listLibraries")
	return raw{200, `{"items":[]}`}, nil
}

func (f *fakeApp) Login(ctx context.Context, _ appapi.LoginRequestObject) (appapi.LoginResponseObject, error) {
	f.record(ctx, "login")
	return raw{401, `{"error":{"code":"invalid_credentials","message":"Wrong username or password."}}`}, nil
}

func (f *fakeApp) Logout(ctx context.Context, _ appapi.LogoutRequestObject) (appapi.LogoutResponseObject, error) {
	f.record(ctx, "logout")
	return raw{204, ""}, nil
}

func (f *fakeApp) RefreshSession(ctx context.Context, _ appapi.RefreshSessionRequestObject) (appapi.RefreshSessionResponseObject, error) {
	f.record(ctx, "refreshSession")
	return raw{204, ""}, nil
}

func (f *fakeApp) ListAvatars(ctx context.Context, _ appapi.ListAvatarsRequestObject) (appapi.ListAvatarsResponseObject, error) {
	f.record(ctx, "listAvatars")
	return raw{200, `{"items":[]}`}, nil
}

func (f *fakeApp) ListUsers(ctx context.Context, _ appapi.ListUsersRequestObject) (appapi.ListUsersResponseObject, error) {
	f.record(ctx, "listUsers")
	return raw{200, `{"items":[]}`}, nil
}

func (f *fakeApp) GetUser(ctx context.Context, req appapi.GetUserRequestObject) (appapi.GetUserResponseObject, error) {
	f.record(ctx, "getUser")
	return raw{200, `{"id":"` + req.UserId.String() + `","username":"alice","avatar":null,"isAdmin":false,"createdAt":"2026-01-01T00:00:00Z"}`}, nil
}

func (f *fakeApp) EndMySession(ctx context.Context, _ appapi.EndMySessionRequestObject) (appapi.EndMySessionResponseObject, error) {
	f.record(ctx, "endMySession")
	return raw{204, ""}, nil
}

func (r raw) VisitGetRoomResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitDeleteRoomPlanResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r raw) VisitGetSpeakerGroupResponse(w http.ResponseWriter) error { return r.write(w) }
func (r raw) VisitDeleteSpeakerGroupResponse(w http.ResponseWriter) error {
	return r.write(w)
}

func (f *fakeApp) GetRoom(ctx context.Context, req appapi.GetRoomRequestObject) (appapi.GetRoomResponseObject, error) {
	f.record(ctx, "getRoom")
	return raw{200, `{"id":"` + req.RoomId.String() + `","name":"Kitchen","description":null,"members":[],"hasPlan":false,"playback":{"state":"idle"},"rights":{"use":true,"manage":false}}`}, nil
}

func (f *fakeApp) DeleteRoomPlan(ctx context.Context, _ appapi.DeleteRoomPlanRequestObject) (appapi.DeleteRoomPlanResponseObject, error) {
	f.record(ctx, "deleteRoomPlan")
	return raw{204, ""}, nil
}

func (f *fakeApp) GetSpeakerGroup(ctx context.Context, req appapi.GetSpeakerGroupRequestObject) (appapi.GetSpeakerGroupResponseObject, error) {
	f.record(ctx, "getSpeakerGroup")
	return raw{200, `{"id":"` + req.SpeakerGroupId.String() + `","name":"Downstairs","description":null,"members":[],"playback":{"state":"idle"},"rights":{"use":true,"manage":false}}`}, nil
}

func (f *fakeApp) DeleteSpeakerGroup(ctx context.Context, _ appapi.DeleteSpeakerGroupRequestObject) (appapi.DeleteSpeakerGroupResponseObject, error) {
	f.record(ctx, "deleteSpeakerGroup")
	return raw{200, `{"stoppedSession":null}`}, nil
}

func (r raw) VisitGetPlaybackSessionResponse(w http.ResponseWriter) error { return r.write(w) }

func (f *fakeApp) GetPlaybackSession(ctx context.Context, _ appapi.GetPlaybackSessionRequestObject) (appapi.GetPlaybackSessionResponseObject, error) {
	f.record(ctx, "getPlaybackSession")
	return raw{404, `{"error":{"code":"not_found","message":"No such resource."}}`}, nil
}

// noOutputs is a valid SpeakerOutputs body.
const noOutputs = `{"outputs":[],"selectedOutputId":null}`

func (f *fakeApp) ListSpeakerOutputs(ctx context.Context, _ appapi.ListSpeakerOutputsRequestObject) (appapi.ListSpeakerOutputsResponseObject, error) {
	f.record(ctx, "listSpeakerOutputs")
	return raw{200, noOutputs}, nil
}

func (f *fakeApp) SelectSpeakerOutput(ctx context.Context, _ appapi.SelectSpeakerOutputRequestObject) (appapi.SelectSpeakerOutputResponseObject, error) {
	f.record(ctx, "selectSpeakerOutput")
	return raw{200, noOutputs}, nil
}

// fakeImplemented are the operations fakeApp serves.
var fakeImplemented = map[string]bool{
	"login": true, "logout": true, "refreshSession": true, "listAvatars": true, "listUsers": true,
	"getUser": true, "endMySession": true, "listLibraries": true, "getReadiness": true,
	"listSpeakerOutputs": true, "selectSpeakerOutput": true,
	"getRoom": true, "deleteRoomPlan": true, "getSpeakerGroup": true, "deleteSpeakerGroup": true,
	"getPlaybackSession": true,
}

// Tokens of the fake sessions.
const (
	aliceAccess   = "alice-access-token-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	aliceExpired  = "alice-expired-token-aaaaaaaaaaaaaaaaaaaaaaaaaaa"
	aliceRefresh  = "alice-refresh-token-aaaaaaaaaaaaaaaaaaaaaaaaaaa"
	adminAccess   = "admin-access-token-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	unknownAccess = "unknown-token-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

type fixture struct {
	srv      *httptest.Server
	c        *http.Client // validates requests and responses
	loose    *http.Client // validates responses only
	sessions *fakeSessions
	rights   *fakeRights
	app      *fakeApp
	clock    *testClock
	handler  *Mux
}

func newFixture(t *testing.T, requests config.Requests) *fixture {
	t.Helper()
	return newFixtureWithOrigin(t, requests, testOrigin)
}

// newFixtureWithOrigin configures origin as the public origin.
func newFixtureWithOrigin(t *testing.T, requests config.Requests, origin string) *fixture {
	t.Helper()
	f := &fixture{clock: newTestClock()}
	keyed := testKeyed(t)
	now := f.clock.Now()
	f.sessions = &fakeSessions{byHMAC: map[string]Session{
		string(keyed.Sum(aliceAccess)):  {ID: aliceSessionID, UserID: aliceID, AccessExpiresAt: now.Add(15 * time.Minute)},
		string(keyed.Sum(aliceExpired)): {ID: otherSessionID, UserID: aliceID, AccessExpiresAt: now.Add(-time.Second)},
		string(keyed.Sum(adminAccess)):  {ID: adminSessionID, UserID: adminID, AccessExpiresAt: now.Add(15 * time.Minute), IsAdmin: true},
	}}
	f.rights = newFakeRights()
	opts := BrowserOptions{
		DB: fakePinger{}, Sessions: f.sessions, Rights: f.rights, Keyed: keyed, Origin: origin,
		Requests: requests, Now: f.clock.Now, Logger: discard(),
	}
	f.handler = newBrowser(opts, fakeImplemented, func(s *appServer) appapi.StrictServerInterface {
		f.app = &fakeApp{appServer: s, calls: map[string]int{}}
		return f.app
	})
	f.srv, f.c = tlsServer(t, f.handler, "app-api.yaml", nil)
	f.loose = newClient(t, f.srv, "")
	f.loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, f.loose.Transport, contracttest.Answers)
	return f
}

func access(token string) string  { return auth.AccessCookieName + "=" + token }
func refresh(token string) string { return auth.RefreshCookieName + "=" + token }

// stateChanging are the headers of a well-formed state-changing request.
func stateChanging(cookie string) map[string]string {
	h := map[string]string{"Origin": testOrigin, "Content-Type": "application/json"}
	if cookie != "" {
		h["Cookie"] = cookie
	}
	return h
}

func cookie(c string) map[string]string {
	if c == "" {
		return nil
	}
	return map[string]string{"Cookie": c}
}

func checkAnswer(t *testing.T, resp *http.Response, wantStatus int, wantCode errcode.Code) {
	t.Helper()
	if resp.StatusCode != wantStatus {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d %s, want %d %s", resp.StatusCode, body, wantStatus, wantCode)
	}
	if wantCode != "" {
		if e := decodeEnvelope(t, resp); e.Error.Code != string(wantCode) || e.Error.Message == "" {
			t.Errorf("envelope = %+v, want code %s", e, wantCode)
		}
	}
}

const loginBody = `{"username":"alice","password":"correct horse"}`

// One admission and at least one denial per rule kind of the App API.
//
// Verifies: NFR-PERM-001 (every rule kind denies a caller without the right),
// IR-AUTH-001 (403 is not 401; another user's account is 404),
// IR-AUTH-002 (expired versus revoked or unknown), FR-SEC-004 (only access
// credentials where access is required), NFR-AUTH-006 (missing credential)
func TestRuleKinds(t *testing.T) {
	f := newFixture(t, config.Requests{})
	alice := uuidString(aliceID)
	admin := uuidString(adminID)
	tests := []struct {
		name, method, path, body string
		header                   map[string]string
		wantStatus               int
		wantCode                 errcode.Code
		wantOp                   string // handler that must run; "" for a refusal
	}{
		{name: "public without credential", method: "POST", path: "/auth/login", body: loginBody, header: stateChanging(""), wantStatus: 401, wantCode: errcode.InvalidCredentials, wantOp: "login"},

		{name: "authenticated without cookie", method: "GET", path: "/avatars", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with unknown token", method: "GET", path: "/avatars", header: cookie(access(unknownAccess)), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with empty token", method: "GET", path: "/avatars", header: cookie(access("")), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with overlong token", method: "GET", path: "/avatars", header: cookie(access(strings.Repeat("a", 300))), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with expired token", method: "GET", path: "/avatars", header: cookie(access(aliceExpired)), wantStatus: 401, wantCode: errcode.AccessExpired},
		{name: "authenticated with refresh token as access cookie", method: "GET", path: "/avatars", header: cookie(access(aliceRefresh)), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with only the refresh cookie", method: "GET", path: "/avatars", header: cookie(refresh(aliceRefresh)), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated with bearer header", method: "GET", path: "/avatars", header: map[string]string{"Authorization": "Bearer"}, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "authenticated", method: "GET", path: "/avatars", header: cookie(access(aliceAccess)), wantStatus: 200, wantOp: "listAvatars"},

		{name: "admin without cookie", method: "GET", path: "/users", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "admin as standard user", method: "GET", path: "/users", header: cookie(access(aliceAccess)), wantStatus: 403, wantCode: errcode.Forbidden},
		{name: "admin with expired token", method: "GET", path: "/users", header: cookie(access(aliceExpired)), wantStatus: 401, wantCode: errcode.AccessExpired},
		{name: "admin", method: "GET", path: "/users", header: cookie(access(adminAccess)), wantStatus: 200, wantOp: "listUsers"},

		{name: "self_or_admin without cookie", method: "GET", path: "/users/" + alice, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "self_or_admin for another user", method: "GET", path: "/users/" + admin, header: cookie(access(aliceAccess)), wantStatus: 404, wantCode: errcode.NotFound},
		{name: "self_or_admin for a missing user", method: "GET", path: "/users/" + uuidString(uuidOf(99)), header: cookie(access(aliceAccess)), wantStatus: 404, wantCode: errcode.NotFound},
		{name: "self_or_admin with malformed id", method: "GET", path: "/users/not-a-uuid", header: cookie(access(aliceAccess)), wantStatus: 400, wantCode: errcode.InvalidRequest},
		{name: "self_or_admin for self", method: "GET", path: "/users/" + alice, header: cookie(access(aliceAccess)), wantStatus: 200, wantOp: "getUser"},
		{name: "self_or_admin for self in upper case", method: "GET", path: "/users/" + strings.ToUpper(alice), header: cookie(access(aliceAccess)), wantStatus: 200, wantOp: "getUser"},
		{name: "self_or_admin as administrator", method: "GET", path: "/users/" + alice, header: cookie(access(adminAccess)), wantStatus: 200, wantOp: "getUser"},

		{name: "custom without cookie", method: "POST", path: "/me/sessions/" + uuidString(otherSessionID) + "/end", header: stateChanging(""), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "custom with expired token", method: "POST", path: "/me/sessions/" + uuidString(otherSessionID) + "/end", header: stateChanging(access(aliceExpired)), wantStatus: 401, wantCode: errcode.AccessExpired},
		{name: "custom admits any signed-in caller", method: "POST", path: "/me/sessions/" + uuidString(otherSessionID) + "/end", header: stateChanging(access(aliceAccess)), wantStatus: 204, wantOp: "endMySession"},

		{name: "refresh without cookie", method: "POST", path: "/auth/refresh", header: stateChanging(""), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "refresh with only the access cookie", method: "POST", path: "/auth/refresh", header: stateChanging(access(aliceAccess)), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "refresh with empty cookie", method: "POST", path: "/auth/refresh", header: stateChanging(refresh("")), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "refresh", method: "POST", path: "/auth/refresh", header: stateChanging(refresh(aliceRefresh)), wantStatus: 204, wantOp: "refreshSession"},

		// Speaker rights (rights_test.go has the details).
		{name: "use:speaker without cookie", method: "GET", path: speakerOutputs(speakerUsable), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "use:speaker without the right", method: "GET", path: speakerOutputs(speakerHidden), header: cookie(access(aliceAccess)), wantStatus: 404, wantCode: errcode.NotFound},
		{name: "use:speaker", method: "GET", path: speakerOutputs(speakerUsable), header: cookie(access(aliceAccess)), wantStatus: 200, wantOp: "listSpeakerOutputs"},
		{name: "manage:speaker with Use only", method: "PUT", path: speakerOutputs(speakerUsable), body: selectBody, header: stateChanging(access(aliceAccess)), wantStatus: 403, wantCode: errcode.Forbidden},
		{name: "manage:speaker", method: "PUT", path: speakerOutputs(speakerManaged), body: selectBody, header: stateChanging(access(aliceAccess)), wantStatus: 200, wantOp: "selectSpeakerOutput"},

		// library_browse (FR-AUDIO-013, D-075): administrators, and users
		// with a Use grant on any playback target (alice);
		// TestLibraryBrowseRule has the refusals.
		{name: "library_browse without cookie", method: "GET", path: "/libraries", wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "library_browse as administrator", method: "GET", path: "/libraries", header: cookie(access(adminAccess)), wantStatus: 200, wantOp: "listLibraries"},
		{name: "library_browse with a target grant", method: "GET", path: "/libraries", header: cookie(access(aliceAccess)), wantStatus: 200, wantOp: "listLibraries"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := f.app.called(tc.wantOp)
			resp := do(t, f.c, tc.method, f.srv.URL+"/api/v1"+tc.path, tc.body, tc.header)
			checkAnswer(t, resp, tc.wantStatus, tc.wantCode)
			if tc.wantOp != "" && f.app.called(tc.wantOp) != before+1 {
				t.Errorf("handler %s did not run", tc.wantOp)
			}
		})
	}
}

func uuidString(u pgtype.UUID) string { return u.String() }

// The administrator grant is read with the session on every request, so a
// revoked grant takes effect on the next request (FR-PERM-011).
//
// Verifies: NFR-PERM-001 (admin rule uses the current grant)
func TestAdminGrantReadPerRequest(t *testing.T) {
	f := newFixture(t, config.Requests{})
	url := f.srv.URL + "/api/v1/users"
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(adminAccess))), 200, "")
	h := string(testKeyed(t).Sum(adminAccess))
	f.sessions.set(func() {
		s := f.sessions.byHMAC[h]
		s.IsAdmin = false
		f.sessions.byHMAC[h] = s
	})
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(adminAccess))), 403, errcode.Forbidden)
}

// An access token becomes access_expired exactly at access_expires_at.
//
// Verifies: IR-AUTH-002 (Expired versus revoked)
func TestAccessExpiresAtItsTime(t *testing.T) {
	f := newFixture(t, config.Requests{})
	url := f.srv.URL + "/api/v1/avatars"
	f.clock.Advance(15*time.Minute - time.Nanosecond)
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 200, "")
	f.clock.Advance(time.Nanosecond)
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 401, errcode.AccessExpired)
	// A revoked session (its row deleted) is unknown, a different code.
	h := string(testKeyed(t).Sum(aliceAccess))
	f.sessions.set(func() { delete(f.sessions.byHMAC, h) })
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 401, errcode.Unauthenticated)
}

// Verifies: NFR-AUTH-006 (Session store down: temporary unavailability, the
// server keeps running; a server-side failure is 500)
func TestSessionStoreFailures(t *testing.T) {
	f := newFixture(t, config.Requests{})
	url := f.srv.URL + "/api/v1/avatars"
	f.sessions.set(func() {
		f.sessions.err = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	})
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 503, errcode.DatabaseUnavailable)
	f.sessions.set(func() { f.sessions.err = &pgconn.PgError{Code: "XX000", Message: "internal"} })
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 500, errcode.InternalError)
	f.sessions.set(func() { f.sessions.err = errors.New("cannot scan") })
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 500, errcode.InternalError)
	f.sessions.set(func() { f.sessions.err = nil })
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 200, "")
}

// Verifies: IR-AUTH-001 (non-GET for state changes, Origin required),
// NFR-SEC-002 (only the interface's own origin), ADR 0011
func TestOriginRule(t *testing.T) {
	f := newFixture(t, config.Requests{})
	url := f.srv.URL + "/api/v1/auth/logout"
	session := access(aliceAccess)
	tests := []struct {
		name   string
		header map[string]string
		want   int
	}{
		{name: "no Origin", header: map[string]string{"Cookie": session}, want: 403},
		{name: "foreign Origin", header: map[string]string{"Cookie": session, "Origin": "https://evil.example"}, want: 403},
		{name: "Origin with other port", header: map[string]string{"Cookie": session, "Origin": testOrigin + ":444"}, want: 403},
		{name: "Origin null", header: map[string]string{"Cookie": session, "Origin": "null"}, want: 403},
		{name: "Origin with trailing slash", header: map[string]string{"Cookie": session, "Origin": testOrigin + "/"}, want: 403},
		{name: "own Origin", header: map[string]string{"Cookie": session, "Origin": testOrigin}, want: 204},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := f.app.called("logout")
			resp := do(t, f.c, "POST", url, "", tc.header)
			if tc.want == 204 {
				checkAnswer(t, resp, 204, "")
				return
			}
			checkAnswer(t, resp, 403, errcode.OriginRejected)
			if f.app.called("logout") != before {
				t.Error("refused request reached the handler")
			}
		})
	}
	// Two Origin headers are refused too.
	req, _ := http.NewRequestWithContext(t.Context(), "POST", url, nil)
	req.Header.Set("Cookie", session)
	req.Header.Add("Origin", testOrigin)
	req.Header.Add("Origin", testOrigin)
	resp, err := f.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	checkAnswer(t, resp, 403, errcode.OriginRejected)

	// A GET needs no Origin, and no response carries a permissive
	// cross-origin header.
	get := do(t, f.c, "GET", f.srv.URL+"/api/v1/avatars", "", map[string]string{"Cookie": session, "Origin": "https://evil.example"})
	checkAnswer(t, get, 200, "")
	if v := get.Header.Get("Access-Control-Allow-Origin") + get.Header.Get("Access-Control-Allow-Credentials"); v != "" {
		t.Errorf("cross-origin headers on a response: %q", v)
	}
}

// unsizedReader hides the length of a body, so the client sends it chunked.
type unsizedReader struct{ io.Reader }

// Verifies: NFR-SEC-001 (Oversized body: 413, and no more of it is read)
func TestBodyLimit(t *testing.T) {
	f := newFixture(t, config.Requests{MaxBodyBytes: 64})
	url := f.srv.URL + "/api/v1/auth/login"
	big := `{"username":"alice","password":"` + strings.Repeat("x", 100) + `"}`

	checkAnswer(t, do(t, f.loose, "POST", url, big, stateChanging("")), 413, errcode.BodyTooLarge)

	req, _ := http.NewRequestWithContext(t.Context(), "POST", url, unsizedReader{strings.NewReader(big)})
	for k, v := range stateChanging("") {
		req.Header.Set(k, v)
	}
	resp, err := f.loose.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	checkAnswer(t, resp, 413, errcode.BodyTooLarge)

	// A declared length above the limit is refused without reading the body:
	// the handler is called with a reader that would block forever.
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	rec := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/v1/auth/login", pr)
	r.ContentLength = 1 << 30
	for k, v := range stateChanging("") {
		r.Header.Set(k, v)
	}
	f.handler.ServeHTTP(rec, r)
	if rec.Code != 413 {
		t.Errorf("declared oversize: status %d", rec.Code)
	}

	if f.app.called("login") != 0 {
		t.Error("an oversized request reached the handler")
	}
	checkAnswer(t, do(t, f.c, "POST", url, loginBody, stateChanging("")), 401, errcode.InvalidCredentials)
}

// Verifies: NFR-SEC-001 (Flooding: one source gets 429 and others are served)
func TestUnauthenticatedRateLimit(t *testing.T) {
	f := newFixture(t, config.Requests{UnauthenticatedPerMinute: 2})
	url := f.srv.URL + "/api/v1/auth/login"
	checkAnswer(t, do(t, f.c, "POST", url, loginBody, stateChanging("")), 401, errcode.InvalidCredentials)
	checkAnswer(t, do(t, f.c, "POST", url, loginBody, stateChanging("")), 401, errcode.InvalidCredentials)
	resp := do(t, f.c, "POST", url, loginBody, stateChanging(""))
	checkAnswer(t, resp, 429, errcode.RateLimited)
	if ra := resp.Header.Get("Retry-After"); ra != "30" {
		t.Errorf("Retry-After = %q, want 30", ra)
	}
	// Refresh shares the bucket of login; refused requests count too.
	checkAnswer(t, do(t, f.c, "POST", f.srv.URL+"/api/v1/auth/refresh", "", stateChanging(refresh(aliceRefresh))), 429, errcode.RateLimited)
	// Signed-in users and public GETs of the address have buckets of their
	// own.
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/avatars", "", cookie(access(aliceAccess))), 200, "")
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/health/ready", "", nil), 200, "")

	// Public GETs from another source address, limited in their own bucket.
	serve := func(addr string) int {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/health/ready", nil)
		r.RemoteAddr = addr
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, r)
		return rec.Code
	}
	if got := serve("192.0.2.1:5000"); got != 200 {
		t.Errorf("other source: status %d", got)
	}
	if got := serve("192.0.2.1:5001"); got != 200 { // same address, other port
		t.Errorf("other source, second request: status %d", got)
	}
	if got := serve("192.0.2.1:5002"); got != 429 {
		t.Errorf("other source, third request: status %d, want 429", got)
	}
	// X-Forwarded-For is not trusted.
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/health/ready", nil)
	r.RemoteAddr = "192.0.2.1:5003"
	r.Header.Set("X-Forwarded-For", "198.51.100.7")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, r)
	if rec.Code != 429 {
		t.Errorf("X-Forwarded-For changed the source: status %d", rec.Code)
	}

	f.clock.Advance(30 * time.Second)
	checkAnswer(t, do(t, f.c, "POST", url, loginBody, stateChanging("")), 401, errcode.InvalidCredentials)
}

// Verifies: NFR-SEC-001 (Authenticated session limit: the session over the
// limit gets 429, other sessions are served)
func TestAuthenticatedRateLimit(t *testing.T) {
	f := newFixture(t, config.Requests{AuthenticatedPerMinute: 3})
	url := f.srv.URL + "/api/v1/avatars"
	for range 3 {
		checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 200, "")
	}
	resp := do(t, f.c, "GET", url, "", cookie(access(aliceAccess)))
	checkAnswer(t, resp, 429, errcode.RateLimited)
	if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || ra != 20 {
		t.Errorf("Retry-After = %q, want 20", resp.Header.Get("Retry-After"))
	}
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/users", "", cookie(access(adminAccess))), 200, "")
	f.clock.Advance(20 * time.Second)
	checkAnswer(t, do(t, f.c, "GET", url, "", cookie(access(aliceAccess))), 200, "")
}

// Requests whose access cookie is looked up and refused use up the
// credential-failure bucket of their address; once it is empty, requests
// with a cookie get 429 before any session lookup. Admitted sessions take
// nothing from it, cookie-less requests and login are not affected, and
// other addresses are served.
//
// Verifies: NFR-SEC-001 (Flooding)
func TestCredentialFloodIsRateLimited(t *testing.T) {
	const budget = 3
	f := newFixture(t, config.Requests{UnauthenticatedPerMinute: budget})
	avatars := f.srv.URL + "/api/v1/avatars"
	for range 5 { // admitted sessions do not use the address budget
		checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(aliceAccess))), 200, "")
	}
	for range 5 { // nor do sessions admitted by a rights lookup (library_browse)
		checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/libraries", "", cookie(access(aliceAccess))), 200, "")
	}
	lookups := func() int {
		f.sessions.mu.Lock()
		defer f.sessions.mu.Unlock()
		return f.sessions.lookups
	}
	before := lookups()
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(unknownAccess))), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(aliceExpired))), 401, errcode.AccessExpired)
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(unknownAccess))), 401, errcode.Unauthenticated)
	resp := do(t, f.c, "GET", avatars, "", cookie(access(unknownAccess)))
	checkAnswer(t, resp, 429, errcode.RateLimited)
	if resp.Header.Get("Retry-After") != "20" {
		t.Errorf("Retry-After = %q, want 20", resp.Header.Get("Retry-After"))
	}
	if got := lookups() - before; got > budget {
		t.Errorf("%d session lookups for %d refused requests, want at most %d", got, budget+1, budget)
	}
	// Cookie-less requests and login have buckets of their own.
	checkAnswer(t, do(t, f.c, "GET", avatars, "", nil), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.c, "POST", f.srv.URL+"/api/v1/auth/login", loginBody, stateChanging("")), 401, errcode.InvalidCredentials)
	// The check comes before the lookup, so a client of the same address
	// that sends a valid cookie waits too. Only clients that send cookies
	// from this address can cause this; a cross-site page cannot, because
	// the browser strips its cookies (SameSite=Strict).
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(aliceAccess))), 429, errcode.RateLimited)

	// Another address is served.
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/avatars", nil)
	r.RemoteAddr = "192.0.2.9:4000"
	r.Header.Set("Cookie", access(unknownAccess))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, r)
	if rec.Code != 401 {
		t.Errorf("other address: status %d, want 401", rec.Code)
	}
}

// Cookie-less requests to operations that need a session, which a cross-site
// page can make the user's browser send (SameSite=Strict strips the
// cookies), get 429 once their own bucket is empty, but never affect the
// signed-in user, login or refresh of the same address.
//
// Verifies: NFR-SEC-001 (Flooding: the flooding source gets 429 and others
// are served)
func TestCookielessFloodDoesNotBlockUsers(t *testing.T) {
	const budget = 3
	f := newFixture(t, config.Requests{UnauthenticatedPerMinute: budget})
	avatars := f.srv.URL + "/api/v1/avatars"
	for range budget {
		checkAnswer(t, do(t, f.c, "GET", avatars, "", nil), 401, errcode.Unauthenticated)
	}
	checkAnswer(t, do(t, f.c, "GET", avatars, "", nil), 429, errcode.RateLimited)
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/users", "", nil), 429, errcode.RateLimited)

	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(aliceAccess))), 200, "")
	checkAnswer(t, do(t, f.c, "POST", f.srv.URL+"/api/v1/auth/login", loginBody, stateChanging("")), 401, errcode.InvalidCredentials)
	checkAnswer(t, do(t, f.c, "POST", f.srv.URL+"/api/v1/auth/refresh", "", stateChanging(refresh(aliceRefresh))), 204, "")
	// An expired session still learns that it should refresh.
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access(aliceExpired))), 401, errcode.AccessExpired)
}
