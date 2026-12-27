//go:build integration

// Package storetest gives integration tests real PostgreSQL databases
// (ADR 0019): one testcontainers-go container per test binary, all migrations
// applied once into a template database, and a fresh copy of it per test
// (CREATE DATABASE … TEMPLATE), so tests stay isolated and can run in
// parallel. It is built only with the `integration` tag, so neither the unit
// tests nor the shipped binary link testcontainers.
//
// A package with integration tests calls Main from its TestMain:
//
//	func TestMain(m *testing.M) { storetest.Main(m) }
package storetest

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/migrate"
)

// PostgresImage is the PostgreSQL image of every integration test, pinned by
// tag and digest (multi-arch index). ADR 0019 requires the tests to use the
// same image as the Compose file: the Compose files added in A0.6 must use
// this exact pin, and later changes update both together (ADR 0008).
const PostgresImage = "postgres:19.0@sha256:4ea94de574c17f0372722806c949757050fbb1cd7648410fe45d6bba275cc00e"

const templateName = "motif_template"

type environment struct {
	container *postgres.PostgresContainer
	baseURL   *url.URL // points at the maintenance database "postgres"
	admin     *sql.DB
}

var (
	setupOnce sync.Once
	env       *environment
	setupErr  error

	// createMu serializes CREATE DATABASE … TEMPLATE, which fails while
	// another session is connected to the template.
	createMu sync.Mutex
	dbSeq    atomic.Int64
)

// Main runs the tests of a package and then removes the container.
func Main(m *testing.M) { MainAfter(m, nil) }

// MainAfter is Main with a hook: after the tests ran, after receives their
// exit code and returns the code to exit with. A package uses it for a check
// over the whole run (the permission meta-test of package httpapi).
func MainAfter(m *testing.M, after func(code int) int) {
	code := m.Run()
	if after != nil {
		code = after(code)
	}
	if env != nil {
		_ = env.admin.Close()
		if err := testcontainers.TerminateContainer(env.container); err != nil {
			fmt.Fprintf(os.Stderr, "storetest: terminate container: %v\n", err)
		}
	}
	os.Exit(code)
}

func setup() (*environment, error) {
	setupOnce.Do(func() {
		env, setupErr = start(context.Background())
	})
	return env, setupErr
}

func start(ctx context.Context) (*environment, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	ctr, err := postgres.Run(ctx, PostgresImage,
		postgres.WithDatabase("postgres"),
		// Its files in memory: every test makes and drops a database of some hundred files, and on a
		// slow disk that also stalls whatever runs beside the tests. The write-ahead log stays small.
		testcontainers.WithTmpfs(map[string]string{"/var/lib/postgresql": "rw,size=1g"}),
		testcontainers.WithCmdArgs("-c", "max_wal_size=128MB", "-c", "min_wal_size=32MB"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		if ctr != nil {
			_ = testcontainers.TerminateContainer(ctr)
		}
		return nil, fmt.Errorf("start PostgreSQL container: %w", err)
	}
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = testcontainers.TerminateContainer(ctr)
		return nil, err
	}
	base, err := url.Parse(dsn)
	if err != nil {
		_ = testcontainers.TerminateContainer(ctr)
		return nil, err
	}
	e := &environment{container: ctr, baseURL: base}
	e.admin, err = sql.Open("pgx", base.String())
	if err != nil {
		_ = testcontainers.TerminateContainer(ctr)
		return nil, err
	}
	if err := e.createTemplate(ctx); err != nil {
		_ = e.admin.Close()
		_ = testcontainers.TerminateContainer(ctr)
		return nil, err
	}
	return e, nil
}

// createTemplate migrates the template database with the embedded migrations.
func (e *environment) createTemplate(ctx context.Context) error {
	if _, err := e.admin.ExecContext(ctx, "CREATE DATABASE "+templateName); err != nil {
		return fmt.Errorf("create template database: %w", err)
	}
	pool, err := store.Open(ctx, e.dsn(templateName))
	if err != nil {
		return err
	}
	defer pool.Close()
	db := store.SQLDB(pool)
	defer func() { _ = db.Close() }()
	if _, err := migrate.Up(ctx, db, migrate.Options{}); err != nil {
		return fmt.Errorf("migrate template database: %w", err)
	}
	return nil
}

func (e *environment) dsn(database string) string {
	u := *e.baseURL
	u.Path = "/" + database
	return u.String()
}

// MigratedDB returns a new database holding the fully migrated schema, as a
// copy of the template, and drops it when the test ends.
func MigratedDB(t testing.TB) *sql.DB {
	t.Helper()
	db, _ := newDatabase(t, templateName)
	return db
}

// MigratedDSN is MigratedDB that also returns the connection string, for
// tests that put a Proxy in front of the database.
func MigratedDSN(t testing.TB) (*sql.DB, string) {
	t.Helper()
	return newDatabase(t, templateName)
}

// MigratedPool returns a pgx pool on a new fully migrated database, for code
// that uses the sqlc queries (internal/store/db). The pool is closed, and the
// database dropped, when the test ends.
func MigratedPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	_, dsn := newDatabase(t, templateName)
	pool, err := store.Open(t.Context(), dsn)
	if err != nil {
		t.Fatalf("storetest: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// EmptyDB returns a new empty database (no migrations applied) and its
// connection string, and drops it when the test ends.
func EmptyDB(t testing.TB) (*sql.DB, string) {
	t.Helper()
	return newDatabase(t, "template0")
}

func newDatabase(t testing.TB, template string) (*sql.DB, string) {
	t.Helper()
	e, err := setup()
	if err != nil {
		t.Fatalf("storetest: %v", err)
	}
	name := fmt.Sprintf("test_%d_%d", os.Getpid(), dbSeq.Add(1))
	createMu.Lock()
	_, err = e.admin.ExecContext(t.Context(), fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s",
		pgx.Identifier{name}.Sanitize(), pgx.Identifier{template}.Sanitize()))
	createMu.Unlock()
	if err != nil {
		t.Fatalf("storetest: create database: %v", err)
	}
	dsn := e.dsn(name)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := e.admin.ExecContext(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("storetest: drop database %s: %v", name, err)
		}
	})
	return db, dsn
}
