package httpapi

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
)

// fakeTokens is a DeviceTokenStore over a map keyed by the token's keyed
// hash. touched gets one value per write.
type fakeTokens struct {
	mu       sync.Mutex
	byHMAC   map[string]DeviceToken
	lookups  int
	touchErr error
	touched  chan pgtype.UUID
}

func (f *fakeTokens) DeviceTokenByHMAC(_ context.Context, h []byte) (DeviceToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	t, ok := f.byHMAC[string(h)]
	if !ok {
		return DeviceToken{}, ErrNoDeviceToken
	}
	return t, nil
}

func (f *fakeTokens) TouchDeviceToken(_ context.Context, id pgtype.UUID, now, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	defer func() { f.touched <- id }()
	if f.touchErr != nil {
		return f.touchErr
	}
	for h, t := range f.byHMAC {
		if t.ID == id {
			t.LastUsedAt = now
			f.byHMAC[h] = t
		}
	}
	return nil
}

const (
	adminToken = "admin-device-token-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	aliceToken = "alice-device-token-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

var (
	adminTokenID = uuidOf(21)
	aliceTokenID = uuidOf(22)
)

// tokenFixture is a browser listener with one session and one device token
// each of alice and of an administrator. Its operations are not implemented,
// so an admitted request is answered 403 without a handler.
type tokenFixture struct {
	h        *Mux
	tokens   *fakeTokens
	sessions *fakeSessions
	clock    *testClock
}

func newTokenFixture(t *testing.T, requests config.Requests) *tokenFixture {
	t.Helper()
	f := &tokenFixture{clock: newTestClock()}
	keyed, now := testKeyed(t), f.clock.Now()
	f.sessions = &fakeSessions{byHMAC: map[string]Session{
		string(keyed.Sum(aliceAccess)): {ID: aliceSessionID, UserID: aliceID, AccessExpiresAt: now.Add(15 * time.Minute)},
	}}
	f.tokens = &fakeTokens{touched: make(chan pgtype.UUID, 8), byHMAC: map[string]DeviceToken{
		string(keyed.Sum(adminToken)): {ID: adminTokenID, UserID: adminID, LastUsedAt: now, IsAdmin: true},
		string(keyed.Sum(aliceToken)): {ID: aliceTokenID, UserID: aliceID, LastUsedAt: now},
	}}
	f.h = newBrowser(BrowserOptions{
		DB: fakePinger{}, Sessions: f.sessions, DeviceTokens: f.tokens, Rights: newFakeRights(), Keyed: keyed,
		Origin: testOrigin, Requests: requests, Now: f.clock.Now, Logger: discard(),
	}, map[string]bool{}, func(s *appServer) appapi.StrictServerInterface { return s })
	return f
}

// request sends one request of op and returns its status.
func (f *tokenFixture) request(t *testing.T, op operations.Operation, header map[string]string) int {
	t.Helper()
	path := pathParam.ReplaceAllString(op.Path, uuid.NewString())
	r := httptest.NewRequestWithContext(t.Context(), op.Method, "/api/v1"+path, http.NoBody)
	r.Header.Set("Origin", testOrigin)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, r)
	return rec.Code
}

func appOperation(t *testing.T, id string) operations.Operation {
	t.Helper()
	op, ok := operations.App.ByID(id)
	if !ok {
		t.Fatalf("no operation %s", id)
	}
	return op
}

// The token is an administrator's, so no right hides a wrong admission.
//
// Verifies: FR-AUTH-017 (The token opens nothing else), NFR-PERM-001
func TestDeviceTokenIsAdmittedOnlyWhereTheContractNamesIt(t *testing.T) {
	f := newTokenFixture(t, config.Requests{UnauthenticatedPerMinute: 1_000_000, AuthenticatedPerMinute: 1_000_000})
	accepted, refused := 0, 0
	for _, op := range operations.App.Operations {
		if op.Authorization.Kind == "public" {
			continue // needs no credential
		}
		before := f.tokens.lookups
		status := f.request(t, op, bearer(adminToken))
		looked := f.tokens.lookups != before
		if op.DeviceToken {
			accepted++
			if status == http.StatusUnauthorized || !looked {
				t.Errorf("%s names deviceToken but answers a valid one %d", op.ID, status)
			}
			if got := f.request(t, op, bearer(unknownAccess)); got != http.StatusUnauthorized {
				t.Errorf("%s with an unknown token = %d, want 401", op.ID, got)
			}
			continue
		}
		refused++
		if status != http.StatusUnauthorized || looked {
			t.Errorf("%s does not name deviceToken: a valid one = %d (looked up: %v), want 401 without a lookup", op.ID, status, looked)
		}
	}
	if accepted < 20 || refused < 40 {
		t.Errorf("%d operations accept a device token and %d refuse it: the table looks wrong", accepted, refused)
	}
}

// Verifies: FR-AUTH-017 (a request is judged by its cookie alone, except where
// only the token is accepted; neither credential passes for the other),
// FR-SEC-004
func TestDeviceTokenBesideACookie(t *testing.T) {
	f := newTokenFixture(t, config.Requests{})
	tests := []struct {
		name, op string
		header   map[string]string
		admitted bool
	}{
		{"token", "listRooms", bearer(aliceToken), true},
		{"scheme without case", "listRooms", map[string]string{"Authorization": "bearer " + aliceToken}, true},
		{"other scheme", "listRooms", map[string]string{"Authorization": "Basic " + aliceToken}, false},
		{"unknown cookie and valid token", "listRooms", with(bearer(aliceToken), access(unknownAccess)), false},
		{"valid cookie and unknown token", "listRooms", with(bearer(unknownAccess), access(aliceAccess)), true},
		{"access token as bearer", "listRooms", bearer(aliceAccess), false},
		{"device token as cookie", "listRooms", cookie(access(aliceToken)), false},
		{"revoke with a session only", "revokeCurrentDeviceToken", cookie(access(aliceAccess)), false},
		{"revoke with both", "revokeCurrentDeviceToken", with(bearer(aliceToken), access(unknownAccess)), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := f.request(t, appOperation(t, tc.op), tc.header)
			if admitted := got != http.StatusUnauthorized; admitted != tc.admitted {
				t.Errorf("status %d, want admitted %v", got, tc.admitted)
			}
		})
	}
}

// with adds a Cookie header to h.
func with(h map[string]string, cookies string) map[string]string {
	out := maps.Clone(h)
	out["Cookie"] = cookies
	return out
}

// Verifies: NFR-SEC-001 (Flooding: unknown device tokens use up the
// credential-failure bucket and are then refused without a lookup; each token
// has the limit of a session of its own)
func TestDeviceTokenRateLimits(t *testing.T) {
	const budget = 3
	f := newTokenFixture(t, config.Requests{UnauthenticatedPerMinute: budget, AuthenticatedPerMinute: 2})
	rooms := appOperation(t, "listRooms")
	want := func(what string, header map[string]string, status int) {
		t.Helper()
		if got := f.request(t, rooms, header); got != status {
			t.Errorf("%s = %d, want %d", what, got, status)
		}
	}
	want("alice's token, first", bearer(aliceToken), 403)
	want("alice's token, second", bearer(aliceToken), 403)
	want("alice's token over its limit", bearer(aliceToken), 429)
	want("alice's session", cookie(access(aliceAccess)), 403)
	want("the administrator's token", bearer(adminToken), 403)
	for range budget {
		want("an unknown token", bearer(unknownAccess), 401)
	}
	before := f.tokens.lookups
	want("an unknown token over the budget", bearer(unknownAccess), 429)
	if f.tokens.lookups != before {
		t.Error("a refused flood still reached the lookup")
	}
	// Where the token is not accepted it is no credential.
	if got := f.request(t, appOperation(t, "listUsers"), bearer(unknownAccess)); got != 401 {
		t.Errorf("listUsers = %d, want 401 from the cookie-less bucket", got)
	}
}

// Verifies: FR-AUTH-017 (the last use is exact to about an hour: at most one
// write an hour, and a write that fails neither fails the request nor is
// repeated by every one)
func TestDeviceTokenUseIsWrittenHourly(t *testing.T) {
	f := newTokenFixture(t, config.Requests{})
	rooms := appOperation(t, "listRooms")
	use := func(what string, wantWrite bool) {
		t.Helper()
		if got := f.request(t, rooms, bearer(aliceToken)); got != 403 {
			t.Fatalf("%s: status %d, want an admitted request", what, got)
		}
		if wantWrite {
			select {
			case id := <-f.tokens.touched:
				if id != aliceTokenID {
					t.Errorf("%s: wrote the use of %s", what, id)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: no write", what)
			}
			return
		}
		// The write runs in the background: give a wrong one time to show.
		time.Sleep(20 * time.Millisecond)
		if len(f.tokens.touched) != 0 {
			t.Errorf("%s: unexpected write", what)
		}
	}
	use("a fresh token", false)
	f.clock.Advance(time.Hour)
	use("after an hour", true)
	use("right after the write", false)

	f.tokens.mu.Lock()
	f.tokens.touchErr = errors.New("database away")
	f.tokens.mu.Unlock()
	f.clock.Advance(time.Hour)
	use("a failing write", true)
	use("right after the failure", false)
	f.clock.Advance(deviceTokenUseRetry)
	use("after the retry wait", true)
}

// Verifies: FR-AUTH-017 (Inputs: a blank name is refused before any password
// check), NFR-AUTH-005
func TestCreateDeviceTokenBounds(t *testing.T) {
	s := &appServer{throttle: auth.NewThrottle(time.Now), log: discard()}
	pw := "correct horse"
	tests := map[string]struct {
		body appapi.DeviceTokenRequest
		want []FieldProblem
	}{
		"blank name":        {appapi.DeviceTokenRequest{Username: "anna", Password: &pw, Name: " \t "}, []FieldProblem{{"/name", ProblemTooShort}}},
		"long name":         {appapi.DeviceTokenRequest{Username: "anna", Password: &pw, Name: strings.Repeat("ä", 101)}, []FieldProblem{{"/name", ProblemTooLong}}},
		"nothing":           {appapi.DeviceTokenRequest{}, []FieldProblem{{"/username", ProblemRequired}, {"/password", ProblemRequired}, {"/name", ProblemTooShort}}},
		"only invisible":    {appapi.DeviceTokenRequest{Username: "anna", Password: &pw, Name: "\x00\u202e"}, []FieldProblem{{"/name", ProblemTooShort}}},
		"acceptable values": {appapi.DeviceTokenRequest{Username: "anna", Password: &pw, Name: " Home Assistant "}, nil},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := s.CreateDeviceToken(t.Context(), appapi.CreateDeviceTokenRequestObject{Body: &tc.body})
			if err != nil {
				t.Fatal(err)
			}
			e, ok := got.(apiError)
			switch {
			case !ok:
				t.Fatalf("answer %T", got)
			case tc.want == nil:
				if e.code != errcode.DatabaseUnavailable { // past the checks
					t.Errorf("code %s", e.code)
				}
			case e.code != errcode.ValidationFailed || len(e.fields) != len(tc.want):
				t.Errorf("answer %+v, want %v", e, tc.want)
			default:
				for i, p := range tc.want {
					if e.fields[i] != p {
						t.Errorf("field %d = %v, want %v", i, e.fields[i], p)
					}
				}
			}
		})
	}
}
