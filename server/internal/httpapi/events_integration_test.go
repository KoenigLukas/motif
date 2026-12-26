//go:build integration

package httpapi

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// The streamEvents handler against real PostgreSQL: the session re-check at
// every keep-alive and the refresh of the administrator grant (ADR 0012,
// CON-APP-002), through the real HTTP stack over TLS with a fake keep-alive
// ticker.

type streamDBFixture struct {
	*streamFixture
	db sessionDB
}

func newStreamDBFixture(t *testing.T) *streamDBFixture {
	t.Helper()
	pool := storetest.MigratedPool(t)
	hub := events.New(events.Options{})
	opts := BrowserOptions{
		DB: fakePinger{}, Pool: pool, Keyed: testKeyed(t), Origin: testOrigin,
		Events: hub, Now: time.Now, Logger: discard(),
	}
	h := newBrowser(opts, appImplemented, func(s *appServer) appapi.StrictServerInterface { return s })
	return &streamDBFixture{streamFixture: startStreamServer(t, h, hub, false), db: sessionDB{t: t, pool: pool, keyed: opts.Keyed}}
}

// signedIn stores a user with one session and returns their IDs.
func (f *streamDBFixture) signedIn(name string, admin bool, token string) (user, session pgtype.UUID) {
	f.t.Helper()
	user = f.db.user(name, admin)
	return user, f.db.session(user, token, token+"-refresh", time.Now().Add(time.Hour))
}

// on returns the fixture reporting to t, the subtest's.
func (f *streamDBFixture) on(t *testing.T) *streamDBFixture {
	sf := *f.streamFixture
	sf.t = t
	db := f.db
	db.t = t
	return &streamDBFixture{streamFixture: &sf, db: db}
}

func (f *streamDBFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.db.pool.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

// keepAlive sends one tick and expects the keep-alive comment.
func keepAlive(t *testing.T, ticks chan<- time.Time, s *sseStream) {
	t.Helper()
	tick(t, ticks)
	if fr := s.next(); fr.comment != "keep-alive" {
		t.Fatalf("frame %+v, want the keep-alive comment", fr)
	}
}

// sessionTimes reads the columns an open stream must never change.
func sessionTimes(t *testing.T, pool *pgxpool.Pool, session pgtype.UUID) [2]time.Time {
	t.Helper()
	var v [2]time.Time
	if err := pool.QueryRow(t.Context(),
		`SELECT refresh_idle_expires_at, last_refreshed_at FROM auth_sessions WHERE id = $1`, session).Scan(&v[0], &v[1]); err != nil {
		t.Fatal(err)
	}
	return v
}

// Verifies: CON-APP-002 (Scenario: Stream ends with the session - the
// keep-alive re-check closes the stream of a deleted or idle-expired
// session with signed_out; an open stream does not extend the session)
func TestStreamEventsSessionRecheckWithPostgreSQL(t *testing.T) {
	ticks, _ := fakeKeepAlive(t)
	f := newStreamDBFixture(t)

	t.Run("deleted", func(t *testing.T) {
		f := f.on(t)
		_, session := f.signedIn("alice", false, "alice-access")
		s := f.open("alice-access", "")
		before := sessionTimes(t, f.db.pool, session)
		keepAlive(t, ticks, s)
		keepAlive(t, ticks, s)
		if after := sessionTimes(t, f.db.pool, session); after != before {
			t.Errorf("the stream changed the session's lifetime: %v -> %v", before, after)
		}
		f.exec(`DELETE FROM auth_sessions WHERE id = $1`, session)
		tick(t, ticks)
		s.event(events.TypeSignedOut)
		s.ends()
		f.waitStreams(uuid.UUID(session.Bytes), 0)
	})
	t.Run("idle expired", func(t *testing.T) {
		f := f.on(t)
		_, session := f.signedIn("bob", false, "bob-access")
		s := f.open("bob-access", "")
		keepAlive(t, ticks, s)
		f.exec(`UPDATE auth_sessions SET refresh_idle_expires_at = now() - interval '1 second' WHERE id = $1`, session)
		tick(t, ticks)
		s.event(events.TypeSignedOut)
		s.ends()
	})
}

// fakeKeepAlive replaces the keep-alive ticker: a value sent on the
// returned channel is one tick of one stream. interval reports the interval
// the handler asked for.
func fakeKeepAlive(t *testing.T) (ticks chan time.Time, interval func() time.Duration) {
	t.Helper()
	ticks = make(chan time.Time)
	var mu sync.Mutex
	var got time.Duration
	fake := tickerFunc(func(d time.Duration) (<-chan time.Time, func()) {
		mu.Lock()
		defer mu.Unlock()
		got = d
		return ticks, func() {}
	})
	old := keepAliveTicker.Swap(&fake)
	t.Cleanup(func() { keepAliveTicker.Store(old) })
	return ticks, func() time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func tick(t *testing.T, ticks chan<- time.Time) {
	t.Helper()
	select {
	case ticks <- time.Now():
	case <-time.After(streamWait):
		t.Fatal("no stream took the keep-alive tick")
	}
}
