//go:build integration

package httpapi

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// Sign-in, rotation, sign-out and the caller's own sessions against real
// PostgreSQL, through the real HTTP stack over TLS with every request and
// response validated against app-api.yaml. The server's clock is a test
// clock, so lifetimes are tested without waiting.

const (
	accessLifetime  = 15 * time.Minute
	refreshLifetime = 30 * 24 * time.Hour
)

type authFixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	srv    *httptest.Server
	c      *http.Client
	loose  *http.Client // validates responses only
	clock  *testClock
	keyed  *auth.KeyedHash
	hasher *auth.Hasher
	app    *appServer
}

func testAuthConfig() config.Auth {
	return config.Auth{AccessLifetime: config.Duration(accessLifetime), RefreshIdleLifetime: config.Duration(refreshLifetime)}
}

// defaultHasher is the hasher of every fixture without options of its own.
// Making one costs an Argon2id computation; it holds no state of a test. The
// tests share it while they run in parallel, so it has the two hashing slots of
// a server for each of them: none waits for another test's passwords.
var defaultHasher = sync.OnceValues(func() (*auth.Hasher, error) {
	return auth.NewHasher(auth.HasherOptions{MaxConcurrent: 2 * runtime.GOMAXPROCS(0)})
})

func newAuthFixture(t *testing.T, hasherOpts auth.HasherOptions) *authFixture {
	t.Helper()
	pool := storetest.MigratedPool(t)
	newHasher := defaultHasher
	if hasherOpts != (auth.HasherOptions{}) {
		newHasher = func() (*auth.Hasher, error) { return auth.NewHasher(hasherOpts) }
	}
	hasher, err := newHasher()
	if err != nil {
		t.Fatal(err)
	}
	f := &authFixture{t: t, pool: pool, clock: newTestClock(), keyed: testKeyed(t), hasher: hasher}
	opts := BrowserOptions{
		DB: fakePinger{}, Pool: pool, Keyed: f.keyed, Hasher: hasher, Origin: testOrigin,
		Auth:     testAuthConfig(),
		Requests: config.Requests{UnauthenticatedPerMinute: 1_000_000, AuthenticatedPerMinute: 1_000_000},
		Now:      f.clock.Now, Logger: discard(),
		ControlFingerprint: testControlFingerprint,
	}
	h := newBrowser(opts, appImplemented, func(s *appServer) appapi.StrictServerInterface {
		f.app = s
		return s
	})
	f.srv, f.c = tlsServer(t, h, "app-api.yaml", nil)
	f.loose = newClient(t, f.srv, "")
	f.loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, f.loose.Transport, contracttest.Answers)
	return f
}

// account creates a user with its permission set and default-group
// membership, as setup and signup do, with password hashed by hasher (the
// fixture's when nil).
func (f *authFixture) account(name, password string, admin bool, hasher *auth.Hasher) pgtype.UUID {
	f.t.Helper()
	if hasher == nil {
		hasher = f.hasher
	}
	hash, err := hasher.Hash(f.t.Context(), password)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.storeAccount(name, hash, admin)
}

// knownHashes holds the stored hash per password of knownAccount.
var knownHashes sync.Map

// knownAccount is account for the users that a fixture makes again for every
// test: the hash of the password is computed once per run. Signing in
// verifies it as always.
func (f *authFixture) knownAccount(name, password string, admin bool) pgtype.UUID {
	f.t.Helper()
	hash, ok := knownHashes.Load(password)
	if !ok {
		h, err := f.hasher.Hash(f.t.Context(), password)
		if err != nil {
			f.t.Fatal(err)
		}
		hash, _ = knownHashes.LoadOrStore(password, h)
	}
	return f.storeAccount(name, hash.(string), admin)
}

func (f *authFixture) storeAccount(name, hash string, admin bool) pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `
		WITH u AS (INSERT INTO users (id, username, password_hash, is_admin) VALUES (uuidv7(), $1, $2, $3) RETURNING id),
		     p AS (INSERT INTO permission_sets (id, user_id) SELECT uuidv7(), id FROM u),
		     m AS (INSERT INTO user_group_members (group_id, user_id) SELECT g.id, u.id FROM user_groups g, u WHERE g.is_default)
		SELECT id FROM u`, name, hash, admin).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// device is a browser's cookie jar for the two session cookies.
type device struct {
	access, refresh string
}

func (d device) cookies() string { return access(d.access) + "; " + refresh(d.refresh) }

// sessionCookies reads both session cookies of a response, checking their
// attributes (ADR 0011, app-api.yaml SetSessionCookies).
func sessionCookies(t *testing.T, resp *http.Response, wantMaxAge int) device {
	t.Helper()
	var d device
	for _, c := range resp.Cookies() {
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.MaxAge != wantMaxAge {
			t.Errorf("cookie %s attributes: %+v, want HttpOnly, Secure, SameSite=Strict, Path=/, Max-Age %d", c.Name, c, wantMaxAge)
		}
		switch c.Name {
		case auth.AccessCookieName:
			d.access = c.Value
		case auth.RefreshCookieName:
			d.refresh = c.Value
		default:
			t.Errorf("unexpected cookie %s", c.Name)
		}
	}
	if wantMaxAge > 0 && (len(d.access) != auth.TokenLength || len(d.refresh) != auth.TokenLength || d.access == d.refresh) {
		t.Fatalf("session cookies = %+v, want two different %d-character tokens", d, auth.TokenLength)
	}
	if wantMaxAge < 0 && (len(resp.Cookies()) != 2 || d.access != "" || d.refresh != "") {
		t.Errorf("cleared cookies = %+v, want both with empty values", resp.Cookies())
	}
	return d
}

func (f *authFixture) login(username, password, userAgent string) *http.Response {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	h := stateChanging("")
	h["User-Agent"] = userAgent // empty: net/http sends no User-Agent
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/auth/login", string(body), h)
}

// signIn logs in successfully and returns the device's cookies and profile.
func (f *authFixture) signIn(username, password, userAgent string) (device, appapi.Me) {
	f.t.Helper()
	resp := f.login(username, password, userAgent)
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		f.t.Fatalf("login %s: status %d %s", username, resp.StatusCode, b)
	}
	d := sessionCookies(f.t, resp, int(refreshLifetime/time.Second))
	var me appapi.Me
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		f.t.Fatal(err)
	}
	return d, me
}

func (f *authFixture) get(path string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "GET", f.srv.URL+"/api/v1"+path, "", cookie(access(d.access)))
}

func (f *authFixture) post(path string, cookies string) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1"+path, "", stateChanging(cookies))
}

// refreshDevice refreshes and, on success, stores the rotated cookies.
func (f *authFixture) refreshDevice(d *device) *http.Response {
	f.t.Helper()
	resp := f.post("/auth/refresh", refresh(d.refresh))
	if resp.StatusCode == 204 {
		*d = sessionCookies(f.t, resp, int(refreshLifetime/time.Second))
	}
	return resp
}

func (f *authFixture) sessionCount(user pgtype.UUID) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM auth_sessions WHERE user_id = $1`, user).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// Verifies: FR-AUTH-003 (Successful login ignores username case: both
// credentials are issued and the access credential works on a protected
// endpoint), ADR 0011 (opaque tokens in __Host- cookies, stored only as
// keyed hashes), FR-AUTH-016 and data-model.md auth_sessions (device label
// from the User-Agent, at most 100 characters; UUIDv7 key; lifetimes from
// the configuration, NFR-AUTH-007)
func TestLoginWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	anna := f.account("Anna", "correct horse", false, nil)
	ua := strings.Repeat("Mozilla/5.0 ", 20) // 240 characters

	resp := f.login("ANNA", "correct horse", ua)
	if resp.StatusCode != 200 {
		t.Fatalf("login status %d", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	d := sessionCookies(t, resp, int(refreshLifetime/time.Second))
	raw, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(raw), d.access) || strings.Contains(string(raw), d.refresh) {
		t.Error("the login body contains a token")
	}
	var me appapi.Me
	if err := json.Unmarshal(raw, &me); err != nil {
		t.Fatal(err)
	}
	if me.Username != "Anna" || me.IsAdmin || me.SessionCount != 1 || me.UserGroups != nil || [16]byte(me.Id) != anna.Bytes {
		t.Errorf("login body = %+v", me)
	}

	checkAnswer(t, f.get("/me", d), 200, "")
	checkAnswer(t, f.get("/me", device{access: d.refresh}), 401, errcode.Unauthenticated) // FR-SEC-004

	var (
		id                    pgtype.UUID
		accessHMAC, refHMAC   []byte
		prevHMAC              []byte
		accessExp, idleExp    time.Time
		label                 *string
		created, lastRefreshd time.Time
	)
	if err := f.pool.QueryRow(t.Context(), `
		SELECT id, access_hmac, refresh_hmac, previous_refresh_hmac, access_expires_at, refresh_idle_expires_at,
		       device_label, created_at, last_refreshed_at
		FROM auth_sessions WHERE user_id = $1`, anna).Scan(&id, &accessHMAC, &refHMAC, &prevHMAC, &accessExp, &idleExp, &label, &created, &lastRefreshd); err != nil {
		t.Fatal(err)
	}
	now := f.clock.Now()
	if id.Bytes[6]>>4 != 7 {
		t.Errorf("session id %s is not a UUIDv7", id)
	}
	if !f.keyed.Equal(d.access, accessHMAC) || !f.keyed.Equal(d.refresh, refHMAC) || prevHMAC != nil {
		t.Error("the stored hashes are not the keyed hashes of the issued tokens")
	}
	if !accessExp.Equal(now.Add(accessLifetime)) || !idleExp.Equal(now.Add(refreshLifetime)) || !created.Equal(now) || !lastRefreshd.Equal(now) {
		t.Errorf("times: access %s idle %s created %s refreshed %s, now %s", accessExp, idleExp, created, lastRefreshd, now)
	}
	if label == nil || *label != strings.TrimSpace(ua[:100]) {
		t.Errorf("device label = %v, want the first 100 characters of the User-Agent", label)
	}

	// No User-Agent: no label.
	f.signIn("anna", "correct horse", "")
	var unlabeled int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM auth_sessions WHERE user_id = $1 AND device_label IS NULL`, anna).Scan(&unlabeled); err != nil || unlabeled != 1 {
		t.Errorf("sessions without label = %d (%v), want 1", unlabeled, err)
	}
}

// Verifies: FR-AUTH-003 (Failed logins are indistinguishable: an unknown
// username and a wrong password answer the same status, code and body),
// NFR-SEC-003 (Enumeration, for sign-in), ADR 0010 (a malformed stored hash
// fails closed)
func TestLoginFailuresAreIndistinguishable(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("Anna", "correct horse", false, nil)
	broken := f.account("broken", "whatever1", false, nil)
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET password_hash = 'not-a-phc-string' WHERE id = $1`, broken); err != nil {
		t.Fatal(err)
	}

	read := func(resp *http.Response) (int, string) {
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	wrongStatus, wrongBody := read(f.login("Anna", "wrong password", ""))
	unknownStatus, unknownBody := read(f.login("Bert", "wrong password", ""))
	brokenStatus, brokenBody := read(f.login("broken", "whatever1", ""))
	if wrongStatus != 401 || !strings.Contains(wrongBody, `"invalid_credentials"`) {
		t.Fatalf("wrong password: %d %s", wrongStatus, wrongBody)
	}
	if unknownStatus != wrongStatus || unknownBody != wrongBody || brokenStatus != wrongStatus || brokenBody != wrongBody {
		t.Errorf("answers differ:\n wrong password %d %s\n unknown user   %d %s\n malformed hash %d %s",
			wrongStatus, wrongBody, unknownStatus, unknownBody, brokenStatus, brokenBody)
	}
	var n int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM auth_sessions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sessions after failed logins = %d (%v), want 0", n, err)
	}
}

// Verifies: NFR-AUTH-005 (Throttling after repeated failures, for sign-in:
// five failures pause the username for 30 seconds, a correct password is
// refused with 429 and Retry-After during the pause, another account is not
// affected, the correct password after 30 seconds succeeds; an unknown
// username is throttled identically, NFR-SEC-003)
func TestLoginThrottleWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("Anna", "correct horse", false, nil)
	f.account("carl", "carl password", false, nil)

	answers := map[string]string{}
	for _, name := range []string{"Anna", "ghost"} {
		for i := range auth.ThrottleFailures {
			checkAnswer(t, f.login(strings.ToUpper(name[:1])+name[1:], "wrong password "+strconv.Itoa(i), ""), 401, errcode.InvalidCredentials)
		}
		password := "correct horse"
		resp := f.login(strings.ToLower(name), password, "")
		if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "30" {
			t.Fatalf("%s during the pause: %d, Retry-After %q; want 429 and 30", name, resp.StatusCode, resp.Header.Get("Retry-After"))
		}
		b, _ := io.ReadAll(resp.Body)
		answers[name] = string(b)
		if !strings.Contains(answers[name], `"throttled"`) {
			t.Errorf("%s: body %s, want code throttled", name, b)
		}
	}
	if answers["Anna"] != answers["ghost"] {
		t.Errorf("throttled answers differ for a known and an unknown username:\n%s\n%s", answers["Anna"], answers["ghost"])
	}

	f.signIn("carl", "carl password", "") // another account in the same period
	f.clock.Advance(29 * time.Second)
	if resp := f.login("Anna", "correct horse", ""); resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("after 29 s: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	f.clock.Advance(time.Second)
	f.signIn("Anna", "correct horse", "")
	// The success cleared the streak.
	checkAnswer(t, f.login("anna", "wrong", ""), 401, errcode.InvalidCredentials)
	f.signIn("anna", "correct horse", "")
}

// Verifies: NFR-AUTH-004 (Five devices stay logged in; the sixth login
// replaces the least recently used session: its access and refresh
// credentials are rejected, the other five work)
func TestSessionLimitWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	anna := f.account("anna", "correct horse", false, nil)
	devices := make([]device, 7)
	for i := 1; i <= 5; i++ {
		var me appapi.Me
		devices[i], me = f.signIn("anna", "correct horse", "device "+strconv.Itoa(i))
		if me.SessionCount != i {
			t.Errorf("sessionCount after login %d = %d", i, me.SessionCount)
		}
		f.clock.Advance(time.Minute)
	}
	for i := 1; i <= 5; i++ {
		checkAnswer(t, f.get("/me", devices[i]), 200, "")
	}
	// Device 2 is now the least recently used: every other one refreshes.
	for _, i := range []int{1, 3, 4, 5} {
		checkAnswer(t, f.refreshDevice(&devices[i]), 204, "")
		f.clock.Advance(time.Minute)
	}
	var me appapi.Me
	devices[6], me = f.signIn("anna", "correct horse", "device 6")
	if me.SessionCount != MaxSessionsPerUser {
		t.Errorf("sessionCount = %d, want %d", me.SessionCount, MaxSessionsPerUser)
	}
	checkAnswer(t, f.get("/me", devices[2]), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/auth/refresh", refresh(devices[2].refresh)), 401, errcode.Unauthenticated)
	for _, i := range []int{1, 3, 4, 5, 6} {
		checkAnswer(t, f.get("/me", devices[i]), 200, "")
	}
	if n := f.sessionCount(anna); n != MaxSessionsPerUser {
		t.Errorf("sessions = %d, want %d", n, MaxSessionsPerUser)
	}

	// Sessions past their idle lifetime do not count and are removed.
	f.clock.Advance(refreshLifetime)
	f.signIn("anna", "correct horse", "")
	if n := f.sessionCount(anna); n != 1 {
		t.Errorf("sessions after the others went idle = %d, want 1", n)
	}
}

// Verifies: FR-AUTH-004 (Refresh rotates the credential: R1 gives a new
// access credential and R2; R1 again is rejected and ends the session; R2 is
// then rejected too), ADR 0011 (cookies set again on every refresh, the old
// access token stops working)
func TestRefreshRotationWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	anna := f.account("anna", "correct horse", false, nil)
	first, _ := f.signIn("anna", "correct horse", "")
	f.clock.Advance(time.Minute)

	second := first
	checkAnswer(t, f.refreshDevice(&second), 204, "")
	if second.refresh == first.refresh || second.access == first.access {
		t.Fatal("refresh did not rotate both tokens")
	}
	checkAnswer(t, f.get("/me", second), 200, "")
	checkAnswer(t, f.get("/me", first), 401, errcode.Unauthenticated)
	var prev []byte
	var lastRefreshed, idle time.Time
	if err := f.pool.QueryRow(t.Context(), `SELECT previous_refresh_hmac, last_refreshed_at, refresh_idle_expires_at FROM auth_sessions WHERE user_id = $1`, anna).
		Scan(&prev, &lastRefreshed, &idle); err != nil {
		t.Fatal(err)
	}
	if !f.keyed.Equal(first.refresh, prev) || !lastRefreshed.Equal(f.clock.Now()) || !idle.Equal(f.clock.Now().Add(refreshLifetime)) {
		t.Errorf("after rotation: previous hash kept %v, last_refreshed_at %s, idle expiry %s", f.keyed.Equal(first.refresh, prev), lastRefreshed, idle)
	}

	// Reuse of R1 ends the session.
	checkAnswer(t, f.post("/auth/refresh", refresh(first.refresh)), 401, errcode.Unauthenticated)
	if n := f.sessionCount(anna); n != 0 {
		t.Errorf("sessions after reuse = %d, want 0", n)
	}
	checkAnswer(t, f.post("/auth/refresh", refresh(second.refresh)), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", second), 401, errcode.Unauthenticated)

	// An unknown token is refused and ends nothing.
	other, _ := f.signIn("anna", "correct horse", "")
	checkAnswer(t, f.post("/auth/refresh", refresh(strings.Repeat("A", auth.TokenLength))), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", other), 200, "")
}

// Verifies: NFR-AUTH-007 (Access credential expires after 15 minutes with
// access_expired and a refresh then succeeds; Idle refresh credential
// expires after 30 days; A successful refresh restarts the idle period),
// IR-AUTH-002 (access_expired stays reachable: the access cookie lives as
// long as the refresh cookie)
func TestLifetimesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("anna", "correct horse", false, nil)

	d, _ := f.signIn("anna", "correct horse", "")
	f.clock.Advance(accessLifetime)
	checkAnswer(t, f.get("/me", d), 401, errcode.AccessExpired)
	checkAnswer(t, f.refreshDevice(&d), 204, "")
	checkAnswer(t, f.get("/me", d), 200, "")

	idle, _ := f.signIn("anna", "correct horse", "")
	f.clock.Advance(refreshLifetime)
	checkAnswer(t, f.post("/auth/refresh", refresh(idle.refresh)), 401, errcode.Unauthenticated)

	kept, _ := f.signIn("anna", "correct horse", "")
	f.clock.Advance(29 * 24 * time.Hour)
	checkAnswer(t, f.refreshDevice(&kept), 204, "")
	f.clock.Advance(2 * 24 * time.Hour)
	checkAnswer(t, f.refreshDevice(&kept), 204, "")
}

// Verifies: FR-AUTH-005 (Self logout invalidates both credentials),
// FR-APP-013 (sign-out ends the session on the server and clears the
// cookies), NFR-PERM-001 (logout needs a session)
func TestLogoutWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	anna := f.account("anna", "correct horse", false, nil)
	d, _ := f.signIn("anna", "correct horse", "")
	other, _ := f.signIn("anna", "correct horse", "")

	resp := f.post("/auth/logout", d.cookies())
	checkAnswer(t, resp, 204, "")
	sessionCookies(t, resp, -1)
	checkAnswer(t, f.get("/me", d), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/auth/refresh", refresh(d.refresh)), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/auth/logout", d.cookies()), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", other), 200, "") // only the current session ended
	if n := f.sessionCount(anna); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}
}

// Verifies: FR-AUTH-016 (List own sessions; End a lost device's session;
// Another user's session is not found; End all other sessions; ending the
// current session behaves like logout), FR-APP-005 (no credential or
// credential hash in the list), NFR-PERM-001 (custom rule: the session must
// belong to the caller)
func TestOwnSessionsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	anna := f.account("anna", "correct horse", false, nil)
	f.account("bert", "bert password", false, nil)

	phone, _ := f.signIn("anna", "correct horse", "Phone")
	f.clock.Advance(time.Minute)
	laptop, _ := f.signIn("anna", "correct horse", "Laptop")

	resp := f.get("/me/sessions", laptop)
	checkAnswer(t, resp, 200, "")
	raw, _ := io.ReadAll(resp.Body)
	var list struct {
		Items []appapi.AuthSession `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 2 || list.Items[0].DeviceLabel == nil || *list.Items[0].DeviceLabel != "Laptop" || !list.Items[0].Current ||
		list.Items[1].DeviceLabel == nil || *list.Items[1].DeviceLabel != "Phone" || list.Items[1].Current {
		t.Fatalf("sessions = %s, want laptop (current) then phone", raw)
	}
	if !list.Items[1].CreatedAt.Equal(list.Items[1].LastRefreshedAt) || !list.Items[0].LastRefreshedAt.After(list.Items[1].LastRefreshedAt) {
		t.Errorf("times = %s", raw)
	}
	assertNoSecrets(t, f, raw, phone, laptop)

	// End the phone's session from the laptop.
	phoneID := list.Items[1].Id.String()
	checkAnswer(t, f.post("/me/sessions/"+phoneID+"/end", access(laptop.access)), 204, "")
	checkAnswer(t, f.get("/me", phone), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post("/auth/refresh", refresh(phone.refresh)), 401, errcode.Unauthenticated)
	checkAnswer(t, f.get("/me", laptop), 200, "")
	// Ended already, unknown, malformed.
	checkAnswer(t, f.post("/me/sessions/"+phoneID+"/end", access(laptop.access)), 404, errcode.NotFound)
	checkAnswer(t, f.post("/me/sessions/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b/end", access(laptop.access)), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.loose, "POST", f.srv.URL+"/api/v1/me/sessions/not-a-uuid/end", "", stateChanging(access(laptop.access))), 400, errcode.InvalidRequest)

	// Another user's session is not found, and stays signed in.
	bert, _ := f.signIn("bert", "bert password", "Bert")
	var bertSession string
	if err := f.pool.QueryRow(t.Context(), `SELECT s.id::text FROM auth_sessions s JOIN users u ON u.id = s.user_id WHERE u.username = 'bert'`).Scan(&bertSession); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.post("/me/sessions/"+bertSession+"/end", access(laptop.access)), 404, errcode.NotFound)
	checkAnswer(t, f.get("/me", bert), 200, "")

	// End all other sessions: only the current one remains; again: no change.
	f.signIn("anna", "correct horse", "Tablet")
	f.signIn("anna", "correct horse", "Desktop")
	if n := f.sessionCount(anna); n != 3 {
		t.Fatalf("sessions = %d, want 3", n)
	}
	checkAnswer(t, f.post("/me/sessions/end-others", access(laptop.access)), 204, "")
	if n := f.sessionCount(anna); n != 1 {
		t.Errorf("sessions after end-others = %d, want 1", n)
	}
	checkAnswer(t, f.get("/me", laptop), 200, "")
	checkAnswer(t, f.post("/me/sessions/end-others", access(laptop.access)), 204, "")
	checkAnswer(t, f.get("/me", bert), 200, "")

	// Ending the current session through this operation is a logout.
	resp = f.post("/me/sessions/"+list.Items[0].Id.String()+"/end", access(laptop.access))
	checkAnswer(t, resp, 204, "")
	sessionCookies(t, resp, -1)
	checkAnswer(t, f.get("/me", laptop), 401, errcode.Unauthenticated)
}

// assertNoSecrets checks that a response body holds no token and no token
// hash, in any common encoding (FR-APP-005, NFR-AUTH-002).
func assertNoSecrets(t *testing.T, f *authFixture, body []byte, devices ...device) {
	t.Helper()
	s := string(body)
	for _, d := range devices {
		for _, tok := range []string{d.access, d.refresh} {
			sum := f.keyed.Sum(tok)
			for _, enc := range []string{tok, hex.EncodeToString(sum), base64.StdEncoding.EncodeToString(sum), base64.RawURLEncoding.EncodeToString(sum)} {
				if strings.Contains(s, enc) {
					t.Errorf("response contains a token or token hash: %s", s)
				}
			}
		}
	}
	if strings.Contains(strings.ToLower(s), "hmac") || strings.Contains(strings.ToLower(s), "token") {
		t.Errorf("response names a credential field: %s", s)
	}
}

// Verifies: FR-AUTH-008 (A standard user reads their own profile without
// user-group membership or credential fields; administrators also receive
// their user groups), NFR-AUTH-004 (sessionCount)
func TestGetMeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	f.account("anna", "correct horse", false, nil)
	f.account("root", "root password", true, nil)

	anna, _ := f.signIn("anna", "correct horse", "")
	f.signIn("anna", "correct horse", "")
	resp := f.get("/me", anna)
	checkAnswer(t, resp, 200, "")
	raw, _ := io.ReadAll(resp.Body)
	var me map[string]any
	if err := json.Unmarshal(raw, &me); err != nil {
		t.Fatal(err)
	}
	if me["username"] != "anna" || me["isAdmin"] != false || me["sessionCount"] != float64(2) || me["avatar"] != nil {
		t.Errorf("standard user's profile = %s", raw)
	}
	if _, ok := me["userGroups"]; ok {
		t.Errorf("standard user's profile has userGroups: %s", raw)
	}
	for k := range me {
		if l := strings.ToLower(k); strings.Contains(l, "password") || strings.Contains(l, "hash") || strings.Contains(l, "reset") {
			t.Errorf("profile field %q", k)
		}
	}

	root, rootMe := f.signIn("root", "root password", "")
	if !rootMe.IsAdmin || rootMe.UserGroups == nil || len(*rootMe.UserGroups) != 1 || (*rootMe.UserGroups)[0].Name != "Default" {
		t.Errorf("administrator's login profile = %+v", rootMe)
	}
	resp = f.get("/me", root)
	checkAnswer(t, resp, 200, "")
	raw, _ = io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), `"userGroups":[{"id":`) {
		t.Errorf("administrator's profile = %s, want userGroups", raw)
	}
}

// A hash with parameters below the current ones is replaced after a
// successful sign-in.
//
// Verifies: NFR-AUTH-001, ADR 0010 (rehash on login)
func TestLoginRehashesOutdatedHash(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{Params: auth.Params{MemoryKiB: auth.MinMemoryKiB, Iterations: 3, Parallelism: 1}})
	old, err := auth.NewHasher(auth.HasherOptions{})
	if err != nil {
		t.Fatal(err)
	}
	anna := f.account("anna", "correct horse", false, old)
	f.signIn("anna", "correct horse", "")
	var hash string
	if err := f.pool.QueryRow(t.Context(), `SELECT password_hash FROM users WHERE id = $1`, anna).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hash, "$m=19456,t=3,p=1$") {
		t.Errorf("stored hash %q was not rehashed with t=3", hash)
	}
	f.signIn("anna", "correct horse", "")
}

// Parallel refreshes with the same refresh token R1 (a double submit, or an
// attacker racing the owner). GetSessionByRefreshHMAC locks the session row,
// so the transactions run one after the other: the first rotates (204); the
// next one, under READ COMMITTED, re-reads the locked row and finds R1 as
// previous_refresh_hmac, so it detects the reuse, deletes the session and
// answers 401; any later one finds no session (401). So exactly one 204, the
// rest 401, and with at least two requests the session is gone, the
// rotated tokens of the winner included.
//
// Verifies: FR-AUTH-004 (an already-used refresh credential is rejected and
// ends the session), ADR 0011 (rotation in one transaction)
func TestParallelRefreshWithTheSameToken(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, auth.HasherOptions{})
	anna := f.account("anna", "correct horse", false, nil)
	d, _ := f.signIn("anna", "correct horse", "")
	const n = 8
	statuses := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			resp := f.post("/auth/refresh", refresh(d.refresh))
			statuses <- resp.StatusCode
		})
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for s := range statuses {
		counts[s]++
	}
	if counts[204] != 1 || counts[401] != n-1 {
		t.Errorf("answers = %v, want one 204 and %d 401", counts, n-1)
	}
	if c := f.sessionCount(anna); c != 0 {
		t.Errorf("sessions after the reuse = %d, want 0", c)
	}
	checkAnswer(t, f.get("/me", d), 401, errcode.Unauthenticated)
}
