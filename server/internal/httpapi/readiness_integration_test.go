//go:build integration

package httpapi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.MainAfter(m, permCheckAfterRun) }

type poolPinger struct{ *pgxpool.Pool }

func (p poolPinger) Ping(ctx context.Context) error { return p.Pool.Ping(ctx) }

// getReadiness against real PostgreSQL, through the real HTTP stack over TLS,
// with every request and response validated against app-api.yaml.
//
// Verifies: FR-OPS-008 (Readiness endpoint: success while the database is
// reachable, failure when it is stopped, success again when it is back)
func TestGetReadinessWithPostgreSQL(t *testing.T) {
	t.Parallel()
	_, dsn := storetest.EmptyDB(t)
	proxy := storetest.NewProxy(t, dsn, true)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pool, err := store.Open(ctx, proxy.DSN(dsn))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	srv, c := tlsServer(t, NewBrowser(BrowserOptions{DB: poolPinger{pool}, Logger: discard()}), "app-api.yaml", nil)
	check := func(wantStatus int, wantBody string) {
		t.Helper()
		resp := do(t, c, http.MethodGet, srv.URL+"/api/v1/health/ready", "", nil)
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != wantStatus || strings.TrimSpace(string(body)) != wantBody {
			t.Errorf("readiness = %d %s, want %d %s", resp.StatusCode, body, wantStatus, wantBody)
		}
	}
	check(200, `{"database":"reachable","ready":true}`)

	proxy.SetUp(false) // the database stops
	start := time.Now()
	check(503, `{"database":"unreachable","ready":false}`)
	if d := time.Since(start); d > ReadinessTimeout+time.Second {
		t.Errorf("readiness took %s with the database down, want at most about %s", d, ReadinessTimeout)
	}

	proxy.SetUp(true) // and comes back
	check(200, `{"database":"reachable","ready":true}`)
}
