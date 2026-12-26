//go:build integration

package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
	"github.com/KoenigLukas/motif/server/migrations"
)

func TestMain(m *testing.M) { storetest.Main(m) }

// embeddedFiles lists the embedded migration file names in order.
func embeddedFiles(t *testing.T) []string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no embedded migrations")
	}
	return names
}

// newestEmbedded is the version of the newest embedded migration.
func newestEmbedded(t *testing.T) int64 {
	t.Helper()
	files := embeddedFiles(t)
	v, err := strconv.ParseInt(strings.SplitN(files[len(files)-1], "_", 2)[0], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// withExtra returns the embedded migrations plus extra files.
func withExtra(t *testing.T, extra map[string]string) fs.FS {
	t.Helper()
	m := fstest.MapFS{}
	for _, name := range embeddedFiles(t) {
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	for name, sqlText := range extra {
		m[name] = &fstest.MapFile{Data: []byte(sqlText)}
	}
	return m
}

func recordedVersion(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRowContext(t.Context(),
		`SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var ok bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, "public."+name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func exec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// hookRecorder counts BeforeApply calls.
type hookRecorder struct {
	mu    sync.Mutex
	plans []migrate.Plan
	err   error
}

func (h *hookRecorder) hook(_ context.Context, p migrate.Plan) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.plans = append(h.plans, p)
	return h.err
}

// Verifies: DR-SYS-001 (fresh database is migrated), CON-SYS-003, DR-OPS-001
func TestFreshDatabaseMigratesToNewest(t *testing.T) {
	t.Parallel()
	db, _ := storetest.EmptyDB(t)
	var hook hookRecorder
	newest := newestEmbedded(t)

	res, err := migrate.Up(t.Context(), db, migrate.Options{BeforeApply: hook.hook})
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if res.From != 0 || res.To != newest {
		t.Errorf("result versions = %d -> %d, want 0 -> %d", res.From, res.To, newest)
	}
	if got, want := strings.Join(res.Applied, ","), strings.Join(embeddedFiles(t), ","); got != want {
		t.Errorf("applied = %s, want %s (all, in order)", got, want)
	}
	if got := recordedVersion(t, db); got != newest {
		t.Errorf("recorded version = %d, want %d", got, newest)
	}
	if len(hook.plans) != 1 || hook.plans[0] != (migrate.Plan{Current: 0, Target: newest}) {
		t.Errorf("BeforeApply calls = %+v, want one with {0 %d}", hook.plans, newest)
	}

	// DR-OPS-001: each applied migration has its identifier, time and success.
	rows, err := db.QueryContext(t.Context(),
		`SELECT version_id, is_applied, tstamp IS NOT NULL FROM goose_db_version WHERE version_id > 0 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var versions []int64
	for rows.Next() {
		var v int64
		var applied, hasTime bool
		if err := rows.Scan(&v, &applied, &hasTime); err != nil {
			t.Fatal(err)
		}
		if !applied || !hasTime {
			t.Errorf("version %d: applied=%v, time recorded=%v", v, applied, hasTime)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if int64(len(versions)) != newest || versions[len(versions)-1] != newest {
		t.Errorf("recorded versions = %v, want 1..%d once each", versions, newest)
	}
}

// Verifies: DR-SYS-001 (up-to-date database starts without changes)
func TestRerunIsNoOp(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	newest := newestEmbedded(t)
	var before int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM goose_db_version`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	var hook hookRecorder

	res, err := migrate.Up(t.Context(), db, migrate.Options{BeforeApply: hook.hook})
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if len(res.Applied) != 0 || res.From != newest || res.To != newest {
		t.Errorf("result = %+v, want nothing applied at version %d", res, newest)
	}
	if len(hook.plans) != 0 {
		t.Errorf("BeforeApply called %d times, want 0", len(hook.plans))
	}
	var after int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM goose_db_version`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("goose_db_version rows = %d, want unchanged %d", after, before)
	}
}

// Verifies: FR-OPS-010 (each migration exactly once; advisory lock), FR-OPS-011 hook runs once
func TestConcurrentRunsApplyOnce(t *testing.T) {
	t.Parallel()
	_, dsn := storetest.EmptyDB(t)
	const runs = 2
	results := make([]migrate.Result, runs)
	errs := make([]error, runs)
	var hook hookRecorder // shared: the backup must run once in total
	var wg sync.WaitGroup
	for i := range runs {
		db, err := sql.Open("pgx", dsn) // separate pools, like two server processes
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		wg.Go(func() {
			results[i], errs[i] = migrate.Up(t.Context(), db, migrate.Options{BeforeApply: hook.hook})
		})
	}
	wg.Wait()
	if len(hook.plans) != 1 {
		t.Errorf("BeforeApply ran %d times across both runs, want 1", len(hook.plans))
	}

	applied := 0
	for i := range runs {
		if errs[i] != nil {
			t.Fatalf("run %d: %v", i, errs[i])
		}
		applied += len(results[i].Applied)
	}
	files := embeddedFiles(t)
	if applied != len(files) {
		t.Errorf("migrations applied across both runs = %d, want %d (each once)", applied, len(files))
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var dupes int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM (
		SELECT version_id FROM goose_db_version GROUP BY version_id HAVING count(*) > 1) d`).Scan(&dupes); err != nil {
		t.Fatal(err)
	}
	if dupes != 0 {
		t.Errorf("%d versions recorded more than once", dupes)
	}
	if got, want := recordedVersion(t, db), newestEmbedded(t); got != want {
		t.Errorf("recorded version = %d, want %d", got, want)
	}
}

// Verifies: DR-SYS-001 (database newer than the server, under concurrent starts)
//
// A newer server (one migration more) and an older one start together on a
// database at the older one's version. The older one starts while the newer
// one is inside its pre-migration hook, so it must wait for the run lock and
// then refuse the database the newer one migrated, instead of passing the
// guard before the upgrade.
func TestNewerVersionRaceCannotPassGuard(t *testing.T) {
	t.Parallel()
	db, dsn := storetest.EmptyDB(t)
	if _, err := migrate.Up(t.Context(), db, migrate.Options{}); err != nil {
		t.Fatal(err)
	}
	n := newestEmbedded(t)
	next := strconv.FormatInt(n+1, 10)
	newerFS := withExtra(t, map[string]string{
		strings.Repeat("0", 4-len(next)) + next + "_newer.sql": "-- +goose Up\nCREATE TABLE newer_only (id integer);\n",
	})
	olderDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = olderDB.Close() })

	var olderErr error
	var olderHook hookRecorder
	var wg sync.WaitGroup
	newerHook := func(ctx context.Context, _ migrate.Plan) error {
		wg.Go(func() {
			_, olderErr = migrate.Up(t.Context(), olderDB, migrate.Options{BeforeApply: olderHook.hook})
		})
		// Wait until the older run is blocked on the run lock.
		for {
			var waiting int
			if err := db.QueryRowContext(ctx,
				`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
				 AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&waiting); err != nil {
				return err
			}
			if waiting > 0 {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	if _, err := migrate.Up(t.Context(), db, migrate.Options{FS: newerFS, BeforeApply: newerHook}); err != nil {
		t.Fatalf("newer server: %v", err)
	}
	wg.Wait()
	var nerr *migrate.NewerDatabaseError
	if !errors.As(olderErr, &nerr) || nerr.DatabaseVersion != n+1 || nerr.NewestKnown != n {
		t.Fatalf("older server error = %v, want NewerDatabaseError{%d, %d}", olderErr, n+1, n)
	}
	if len(olderHook.plans) != 0 {
		t.Error("the older server ran its pre-migration hook")
	}
}

// Verifies: FR-OPS-010 (failed step), DR-SYS-001 (failing migration stops startup)
func TestFailingMigrationLeavesVersionUnchanged(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	newest := newestEmbedded(t)
	broken := strconv.FormatInt(newest+1, 10)
	brokenFile := strings.Repeat("0", 4-len(broken)) + broken + "_broken.sql"
	fsys := withExtra(t, map[string]string{
		brokenFile: "-- +goose Up\nCREATE TABLE half_done (id integer);\nSELECT * FROM no_such_table;\n",
	})

	res, err := migrate.Up(t.Context(), db, migrate.Options{FS: fsys})
	var merr *migrate.MigrationError
	if !errors.As(err, &merr) {
		t.Fatalf("Up error = %v, want *MigrationError", err)
	}
	if merr.File != brokenFile || merr.Version != newest+1 {
		t.Errorf("MigrationError names %s (version %d), want %s (version %d)", merr.File, merr.Version, brokenFile, newest+1)
	}
	if msg := err.Error(); !strings.Contains(msg, brokenFile) || !strings.Contains(msg, "no_such_table") {
		t.Errorf("error %q does not name the file and the database error", msg)
	}
	if res.To != newest || len(res.Applied) != 0 {
		t.Errorf("result = %+v, want nothing applied, version %d", res, newest)
	}
	if got := recordedVersion(t, db); got != newest {
		t.Errorf("recorded version = %d, want unchanged %d", got, newest)
	}
	if tableExists(t, db, "half_done") {
		t.Error("the failed migration's first statement was not rolled back")
	}
	if !tableExists(t, db, "users") || !tableExists(t, db, "speakers") {
		t.Error("earlier schema is not intact")
	}
}

// Verifies: DR-SYS-001 (database newer than the server)
func TestNewerDatabaseIsRefused(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	newest := newestEmbedded(t)
	// The database claims a version two ahead; the server knows one more
	// migration than is applied, which must not be applied.
	exec(t, db, `INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)`, newest+2)
	next := strconv.FormatInt(newest+1, 10)
	fsys := withExtra(t, map[string]string{
		strings.Repeat("0", 4-len(next)) + next + "_pending.sql": "-- +goose Up\nCREATE TABLE should_not_exist (id integer);\n",
	})
	var hook hookRecorder

	_, err := migrate.Up(t.Context(), db, migrate.Options{FS: fsys, BeforeApply: hook.hook})
	var nerr *migrate.NewerDatabaseError
	if !errors.As(err, &nerr) {
		t.Fatalf("Up error = %v, want *NewerDatabaseError", err)
	}
	if nerr.DatabaseVersion != newest+2 || nerr.NewestKnown != newest+1 {
		t.Errorf("versions = %d/%d, want %d/%d", nerr.DatabaseVersion, nerr.NewestKnown, newest+2, newest+1)
	}
	msg := err.Error()
	for _, v := range []int64{newest + 2, newest + 1} {
		if !strings.Contains(msg, strconv.FormatInt(v, 10)) {
			t.Errorf("error %q does not name version %d", msg, v)
		}
	}
	if tableExists(t, db, "should_not_exist") {
		t.Error("a migration was applied to a newer database")
	}
	if len(hook.plans) != 0 {
		t.Error("BeforeApply ran for a newer database")
	}
}

// Verifies: FR-OPS-010 (upgrade N -> N+2), DR-SYS-001 (existing data survives an upgrade)
func TestUpgradeKeepsData(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	n := newestEmbedded(t)
	name := func(v int64, s string) string {
		x := strconv.FormatInt(v, 10)
		return strings.Repeat("0", 4-len(x)) + x + "_" + s + ".sql"
	}
	// Data at version N: a user, a speaker and a speaker group.
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash) VALUES ('00000000-0000-7000-8000-000000000001', 'alice', 'x')`,
		`INSERT INTO permission_sets (id, user_id) VALUES ('00000000-0000-7000-8000-000000000002', '00000000-0000-7000-8000-000000000001')`,
		`INSERT INTO speakers (id, node_identity, address, node_api_port, name, updated_at)
		 VALUES ('00000000-0000-7000-8000-000000000003', 'sha256:` + strings.Repeat("a", 64) + `', '192.0.2.10', 8443, 'Kitchen', now())`,
		`INSERT INTO speaker_groups (id, name, created_at, updated_at) VALUES ('00000000-0000-7000-8000-000000000004', 'Downstairs', now(), now())`,
	} {
		if _, err := tx.ExecContext(t.Context(), q); err != nil {
			_ = tx.Rollback()
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var hook hookRecorder
	fsys := withExtra(t, map[string]string{
		name(n+1, "add_note"):  "-- +goose Up\nALTER TABLE speakers ADD COLUMN upgrade_note text;\n",
		name(n+2, "fill_note"): "-- +goose Up\nUPDATE speakers SET upgrade_note = 'migrated';\n",
	})

	res, err := migrate.Up(t.Context(), db, migrate.Options{FS: fsys, BeforeApply: hook.hook})
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if want := []string{name(n+1, "add_note"), name(n+2, "fill_note")}; strings.Join(res.Applied, ",") != strings.Join(want, ",") {
		t.Errorf("applied = %v, want %v in order", res.Applied, want)
	}
	if got := recordedVersion(t, db); got != n+2 {
		t.Errorf("recorded version = %d, want %d", got, n+2)
	}
	if len(hook.plans) != 1 || hook.plans[0] != (migrate.Plan{Current: n, Target: n + 2}) {
		t.Errorf("BeforeApply calls = %+v, want one with {%d %d}", hook.plans, n, n+2)
	}
	var users, speakers, groups int
	var note string
	if err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM users WHERE username = 'alice'),
		(SELECT count(*) FROM speakers WHERE name = 'Kitchen'),
		(SELECT count(*) FROM speaker_groups WHERE name = 'Downstairs'),
		(SELECT upgrade_note FROM speakers WHERE name = 'Kitchen')`).Scan(&users, &speakers, &groups, &note); err != nil {
		t.Fatal(err)
	}
	if users != 1 || speakers != 1 || groups != 1 || note != "migrated" {
		t.Errorf("after upgrade: users=%d speakers=%d groups=%d note=%q, want 1 1 1 \"migrated\"", users, speakers, groups, note)
	}
}

// Verifies: FR-OPS-011 hook contract (no migration applied when the hook fails)
func TestBeforeApplyErrorStopsRun(t *testing.T) {
	t.Parallel()
	db, _ := storetest.EmptyDB(t)
	hook := hookRecorder{err: errors.New("backup failed")}

	_, err := migrate.Up(t.Context(), db, migrate.Options{BeforeApply: hook.hook})
	if err == nil || !strings.Contains(err.Error(), "backup failed") {
		t.Fatalf("Up error = %v, want the hook's error", err)
	}
	if got := recordedVersion(t, db); got != 0 {
		t.Errorf("recorded version = %d, want 0", got)
	}
	if tableExists(t, db, "users") {
		t.Error("a migration was applied although the hook failed")
	}
}
