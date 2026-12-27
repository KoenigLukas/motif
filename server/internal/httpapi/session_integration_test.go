//go:build integration

package httpapi

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// sessionDB seeds users and sessions into a migrated database.
type sessionDB struct {
	t     *testing.T
	pool  *pgxpool.Pool
	keyed *auth.KeyedHash
}

// user creates an account with its personal permission set, which the
// schema requires at commit (data-model.md permission_sets).
func (d sessionDB) user(name string, admin bool) pgtype.UUID {
	d.t.Helper()
	var id pgtype.UUID
	if err := d.pool.QueryRow(d.t.Context(), `
		WITH u AS (INSERT INTO users (id, username, password_hash, is_admin) VALUES (uuidv7(), $1, 'x', $2) RETURNING id),
		     p AS (INSERT INTO permission_sets (id, user_id) SELECT uuidv7(), id FROM u)
		SELECT id FROM u`, name, admin).Scan(&id); err != nil {
		d.t.Fatal(err)
	}
	return id
}

// session stores a session with the keyed hashes of its tokens, as login
// will (ADR 0011).
func (d sessionDB) session(user pgtype.UUID, accessToken, refreshToken string, accessExpires time.Time) pgtype.UUID {
	d.t.Helper()
	var id pgtype.UUID
	if err := d.pool.QueryRow(d.t.Context(), `
		INSERT INTO auth_sessions (id, user_id, access_hmac, access_expires_at, refresh_hmac,
		                           refresh_idle_expires_at, created_at, last_refreshed_at)
		VALUES (uuidv7(), $1, $2, $3, $4, now() + interval '30 days', now(), now())
		RETURNING id`, user, d.keyed.Sum(accessToken), accessExpires, d.keyed.Sum(refreshToken)).Scan(&id); err != nil {
		d.t.Fatal(err)
	}
	return id
}

func integrationFixture(t *testing.T, pool *pgxpool.Pool) *fixture {
	t.Helper()
	f := &fixture{clock: newTestClock()}
	opts := BrowserOptions{
		DB: fakePinger{}, Pool: pool, Keyed: testKeyed(t), Origin: testOrigin,
		Now: time.Now, Logger: discard(),
	}
	f.handler = newBrowser(opts, fakeImplemented, func(s *appServer) appapi.StrictServerInterface {
		f.app = &fakeApp{appServer: s, calls: map[string]int{}}
		return f.app
	})
	f.srv, f.c = tlsServer(t, f.handler, "app-api.yaml", nil)
	return f
}

// Session authentication against real PostgreSQL, through the real HTTP
// stack over TLS with contract validation.
//
// Verifies: IR-AUTH-002 (Expired versus revoked), FR-SEC-004 (Wrong
// credential type), NFR-PERM-001 (admin rule with the current grant),
// ADR 0011 (lookup by keyed hash)
func TestSessionAuthenticationWithPostgreSQL(t *testing.T) {
	t.Parallel()
	pool := storetest.MigratedPool(t)
	d := sessionDB{t: t, pool: pool, keyed: testKeyed(t)}
	alice := d.user("alice", false)
	admin := d.user("root", true)
	now := time.Now()
	aliceSession := d.session(alice, "alice-access", "alice-refresh", now.Add(15*time.Minute))
	d.session(alice, "alice-old-access", "alice-old-refresh", now.Add(-time.Minute))
	adminSession := d.session(admin, "admin-access", "admin-refresh", now.Add(15*time.Minute))

	f := integrationFixture(t, pool)
	avatars := f.srv.URL + "/api/v1/avatars"
	users := f.srv.URL + "/api/v1/users"

	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access("alice-access"))), 200, "")
	if c, _ := f.app.last(); c != (Caller{UserID: alice, SessionID: aliceSession, IsAdmin: false}) {
		t.Errorf("caller = %+v", c)
	}
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access("alice-old-access"))), 401, errcode.AccessExpired)
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access("never-issued"))), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access("alice-refresh"))), 401, errcode.Unauthenticated)

	checkAnswer(t, do(t, f.c, "GET", users, "", cookie(access("alice-access"))), 403, errcode.Forbidden)
	checkAnswer(t, do(t, f.c, "GET", users, "", cookie(access("admin-access"))), 200, "")
	if c, _ := f.app.last(); c != (Caller{UserID: admin, SessionID: adminSession, IsAdmin: true}) {
		t.Errorf("admin caller = %+v", c)
	}
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/users/"+admin.String(), "", cookie(access("alice-access"))), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/users/"+alice.String(), "", cookie(access("alice-access"))), 200, "")

	// The grant is read on every request.
	if _, err := pool.Exec(t.Context(), `UPDATE users SET is_admin = false WHERE id = $1`, admin); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, do(t, f.c, "GET", users, "", cookie(access("admin-access"))), 403, errcode.Forbidden)

	// A revoked session (row deleted, as logout does) is unauthenticated,
	// a different code from access_expired.
	if _, err := pool.Exec(t.Context(), `DELETE FROM auth_sessions WHERE id = $1`, aliceSession); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, do(t, f.c, "GET", avatars, "", cookie(access("alice-access"))), 401, errcode.Unauthenticated)
}

func (f *fakeApp) last() (Caller, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.caller, f.refresh
}
