//go:build integration

package install

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
	"github.com/KoenigLukas/motif/server/migrations"
)

// databaseIs gives the installation a real database container; everything else
// of Docker stays the stub, which the test has moved to docker-stub.
func (m *machine) databaseIs(id string) {
	m.t.Helper()
	m.write(m.bin+"/docker", `#!/bin/sh
case "$*" in
"exec --interactive motif-db-1 "*) shift 3; exec /usr/local/bin/docker exec --interactive `+id+` "$@" ;;
esac
exec docker-stub "$@"
`)
}

// earlierPostgres is the major version before the pinned one.
const earlierPostgres = "postgres:18@sha256:6ffe8a1f493d046f17c6ba72238347d9b9c63bf90d1dd385ecee394942eaf8bc"

// backup.sh between two real major versions, as install.sh calls it for a move.
//
// Verifies: FR-OPS-015, FR-OPS-002 (a dump of the earlier PostgreSQL fills the empty database of the pinned
// one: rows, schema version and the plain owner are there; a database with data is never overwritten)
func TestMoveToAnotherPostgres(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	const password = "a test value" // #nosec G101
	open := func(endpoint string) *pgxpool.Pool {
		t.Helper()
		u := url.URL{Scheme: "postgres", Host: endpoint, Path: "/motif", RawQuery: "sslmode=disable", User: url.UserPassword("motif", password)}
		pool, err := pgxpool.New(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	oldCtr, oldEndpoint := installedDatabase(ctx, t, earlierPostgres, password)
	newCtr, newEndpoint := installedDatabase(ctx, t, storetest.PostgresImage, password)
	before := open(oldEndpoint)
	db := store.SQLDB(before)
	defer db.Close()
	if _, err := migrate.Up(ctx, db, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := before.Exec(ctx, "INSERT INTO rooms (id, name, created_at, updated_at) VALUES (gen_random_uuid(), 'Küche', now(), now())"); err != nil {
		t.Fatal(err)
	}

	m := newMachine(t)
	m.write(m.bin+"/docker-stub", read(t, m.bin+"/docker"))
	m.databaseIs(oldCtr.GetContainerID())
	m.installed()
	out, code := m.backup("create")
	if code != 0 {
		t.Fatalf("create: exit %d\n%s", code, out)
	}
	saved := strings.TrimSpace(out)
	m.databaseIs(newCtr.GetContainerID())
	if out, code := m.backup("restore", "--into-new-database", saved); code != 0 {
		t.Fatalf("the move: exit %d\n%s", code, out)
	}
	after := open(newEndpoint)
	if err := migrate.Check(ctx, after, migrations.FS); err != nil {
		t.Errorf("schema after the move: %v", err)
	}
	var got string
	if err := after.QueryRow(ctx, `SELECT (SELECT string_agg(name, ',') FROM rooms) || ' ' ||
		(SELECT string_agg(datname || ' ' || pg_get_userbyid(datdba), ',') FROM pg_database WHERE datname LIKE 'motif%') || ' ' ||
		(SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner <> 'motif')`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "Küche motif motif 0" {
		t.Errorf("rooms, databases and tables of another owner: %q", got)
	}
	if out, code := m.backup("restore", "--into-new-database", saved); code != 2 || !strings.Contains(out, "holds data already") {
		t.Errorf("a second move: exit %d\n%s", code, out)
	}
}

// backup.sh against the pinned PostgreSQL with its real pg_dump and pg_restore;
// everything else of Docker is the stub of install_test.go.
//
// Verifies: FR-OPS-011, FR-OPS-002 (a restore brings rows and schema version back although a client is
// connected, the server's role stays the plain owner, and a dump that cannot be restored changes nothing)
func TestBackupAndRestoreOnPostgres(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	const password = "a test value" // #nosec G101
	ctr, endpoint := installedDatabase(ctx, t, storetest.PostgresImage, password)
	u := url.URL{Scheme: "postgres", Host: endpoint, Path: "/motif", RawQuery: "sslmode=disable", User: url.UserPassword("motif", password)}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := store.SQLDB(pool)
	defer db.Close()
	if _, err := migrate.Up(ctx, db, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// query retries once: the restore ends the pool's open connections.
	query := func(sql string) (got string) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql).Scan(&got); err != nil {
			pool.Reset()
			if err := pool.QueryRow(ctx, sql).Scan(&got); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
		return got
	}
	exec("INSERT INTO rooms (id, name, created_at, updated_at) VALUES (gen_random_uuid(), 'Küche ''1''', now(), now())")

	m := newMachine(t)
	m.write(m.bin+"/docker-stub", read(t, m.bin+"/docker"))
	m.databaseIs(ctr.GetContainerID())
	m.installed()
	out, code := m.backup("create")
	if code != 0 {
		t.Fatalf("create: exit %d\n%s", code, out)
	}
	saved := strings.TrimSpace(out)

	// What a failed update leaves: another schema version and changed data.
	exec("DELETE FROM rooms")
	exec("CREATE TABLE of_the_new_version (id int)")
	exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)")
	if err := migrate.Check(ctx, pool, migrations.FS); err == nil {
		t.Fatal("the changed database passes for this version's")
	}
	if out, code := m.backup("restore", "--yes", saved); code != 0 {
		t.Fatalf("restore: exit %d\n%s", code, out)
	}
	if got := query("SELECT string_agg(name, ',') FROM rooms"); got != "Küche '1'" {
		t.Errorf("rooms %q after the restore", got)
	}
	if err := migrate.Check(ctx, pool, migrations.FS); err != nil {
		t.Errorf("schema after the restore: %v", err)
	}
	if got := query("SELECT coalesce(string_agg(tablename, ','), '') FROM pg_tables WHERE schemaname = 'public' AND (tableowner <> 'motif' OR tablename = 'of_the_new_version')"); got != "" {
		t.Errorf("tables of another owner or version: %s", got)
	}
	if got := query("SELECT string_agg(datname || ' ' || pg_get_userbyid(datdba), ',' ORDER BY datname) FROM pg_database WHERE datname LIKE 'motif%'"); got != "motif motif" {
		t.Errorf("databases %q, want only motif of motif", got)
	}
	exec("CREATE TABLE of_the_next_migration (id int)") // the owner may still change the schema

	// The backup made before the restore holds the newer schema, which is refused.
	before := m.backups("before-restore")
	if len(before) != 1 {
		t.Fatalf("backups %v, want one from before the restore", before)
	}
	if out, code := m.backup("restore", "--yes", before[0]); code != 2 || !strings.Contains(out, "newer version of motif") {
		t.Errorf("a newer backup: exit %d\n%s", code, out)
	}

	// A damaged dump.
	broken := strings.Replace(read(t, saved), "PGDMP", "PGDMQ", 1)
	path := t.TempDir() + "/broken.tar"
	m.write(path, broken)
	if out, code := m.backup("restore", "--yes", path); code != 1 || !strings.Contains(out, "The present data was not changed") {
		t.Errorf("a broken dump: exit %d\n%s", code, out)
	}
	if got := query("SELECT count(*)::text FROM rooms"); got != "1" {
		t.Errorf("%s rooms after the failed restore, want 1", got)
	}
}
