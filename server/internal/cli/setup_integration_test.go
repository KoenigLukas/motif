//go:build integration

package cli

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/server"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// installed is an installation whose database the server has migrated.
type installed struct {
	cfgPath  string
	cfg      *config.Config
	material *keys.Material
	// super is a superuser connection to the database; pool connects as the
	// server's own role.
	super *sql.DB
	pool  *pgxpool.Pool
}

// migratedInstall installs, starts the server once so it migrates the
// database (the order setup-admin asks for), and stops it.
func migratedInstall(t *testing.T, extra string) *installed {
	t.Helper()
	cfgPath, _, super, _ := install(t, true, extra)
	if code := start(t, cfgPath).stop(t); code != ExitOK {
		t.Fatalf("server stopped with %d", code)
	}
	return openInstalled(t, cfgPath, super)
}

func openInstalled(t *testing.T, cfgPath string, super *sql.DB) *installed {
	t.Helper()
	cfg, err := config.Load(cfgPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	material, err := keys.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The DSN's 5-second connect timeout can pass on a loaded machine (many
	// test containers at once); retry like the server's own start does
	// (FR-OPS-008) instead of failing on the first slow connect.
	dsn := server.DSN(cfg.Database, material.DatabasePassword)
	deadline := time.Now().Add(30 * time.Second)
	pool, err := store.Open(t.Context(), dsn)
	for err != nil && time.Now().Before(deadline) {
		time.Sleep(time.Second)
		pool, err = store.Open(t.Context(), dsn)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &installed{cfgPath: cfgPath, cfg: cfg, material: material, super: super, pool: pool}
}

const adminPassword = "first-admin-password"

func (in *installed) setupAdmin(t *testing.T, username string) (code int, out, errOut string, term *fakeTerminal) {
	t.Helper()
	term = &fakeTerminal{lines: []string{username}, passwords: []string{adminPassword, adminPassword}}
	code, out, errOut = runCLIWithTerminal(t, term, "setup-admin", "-config", in.cfgPath)
	return code, out, errOut, term
}

func (in *installed) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := in.super.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// accountRow is what the database holds for an account.
type accountRow struct {
	ID              string
	Admin           bool
	PasswordHash    string
	ResetCodeHMAC   []byte
	PermissionSets  int
	DefaultGroupRow int
}

func (in *installed) account(t *testing.T, username string) accountRow {
	t.Helper()
	var a accountRow
	err := in.super.QueryRowContext(t.Context(), `
		SELECT u.id::text, u.is_admin, u.password_hash, u.reset_code_hmac,
		       (SELECT count(*) FROM permission_sets p WHERE p.user_id = u.id),
		       (SELECT count(*) FROM user_group_members m JOIN user_groups g ON g.id = m.group_id
		         WHERE m.user_id = u.id AND g.is_default)
		FROM users u WHERE lower(u.username) = lower($1)`, username).
		Scan(&a.ID, &a.Admin, &a.PasswordHash, &a.ResetCodeHMAC, &a.PermissionSets, &a.DefaultGroupRow)
	if err != nil {
		t.Fatalf("account %q: %v", username, err)
	}
	return a
}

// checkCredentials verifies that password and resetCode are the account's.
func (in *installed) checkCredentials(t *testing.T, a accountRow, password, resetCode string) {
	t.Helper()
	hasher, err := auth.NewHasher(auth.OptionsFromConfig(in.cfg.Auth.PasswordHash))
	if err != nil {
		t.Fatal(err)
	}
	if ok, _, err := hasher.Verify(t.Context(), password, a.PasswordHash); err != nil || !ok || !strings.HasPrefix(a.PasswordHash, "$argon2id$") {
		t.Errorf("password does not verify against %q: %v", a.PasswordHash, err)
	}
	keyed, err := auth.NewKeyedHash(in.material.HMACKey)
	if err != nil {
		t.Fatal(err)
	}
	if !keyed.Equal(resetCode, a.ResetCodeHMAC) {
		t.Error("the stored reset code HMAC is not the HMAC of the printed reset code")
	}
}

var resetCodeLine = regexp.MustCompile(`(?m)^Reset code: ([0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4})$`)

// Verifies: FR-AUTH-001 (the local command creates the first account with
// administrator rights), FR-AUTH-012 (a reset code with 80 random bits is
// shown once, at the end, and stored only as its keyed hash), NFR-AUTH-001
// (Argon2id), data-model.md (personal permission set and default group)
func TestSetupAdminCreatesFirstAdministrator(t *testing.T) {
	t.Parallel()
	in := migratedInstall(t, "")
	code, out, errOut, _ := in.setupAdmin(t, "Alice")
	if code != ExitOK {
		t.Fatalf("setup-admin = %d\nstdout %s\nstderr %s", code, out, errOut)
	}
	m := resetCodeLine.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no reset code in %q", out)
	}
	if strings.Count(out+errOut, m[1]) != 1 || !strings.HasSuffix(strings.TrimSpace(out), "lost.") {
		t.Errorf("reset code not shown exactly once at the end:\n%s", out)
	}
	if strings.Contains(out+errOut, adminPassword) {
		t.Error("the password was written out")
	}
	if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Fatalf("%d users, want 1", n)
	}
	a := in.account(t, "Alice")
	if !a.Admin || a.PermissionSets != 1 || a.DefaultGroupRow != 1 {
		t.Errorf("account %+v: want an administrator with its permission set in the default group", a)
	}
	in.checkCredentials(t, a, adminPassword, m[1])
	// Keys are UUIDv7 (data-model.md Conventions).
	if n := in.count(t, `SELECT count(*) FROM users u JOIN permission_sets p ON p.user_id = u.id
		WHERE uuid_extract_version(u.id) = 7 AND uuid_extract_version(p.id) = 7`); n != 1 {
		t.Error("the user or its permission set has no UUIDv7 key")
	}
}

// Verifies: FR-AUTH-001 (Command refused once an administrator exists): the
// command refuses before asking for a password, and the locked creation
// refuses too.
func TestSetupAdminRefusedOnceAdministratorExists(t *testing.T) {
	t.Parallel()
	in := migratedInstall(t, "")
	if code, out, errOut, _ := in.setupAdmin(t, "alice"); code != ExitOK {
		t.Fatalf("first setup-admin = %d %s %s", code, out, errOut)
	}
	code, out, errOut, term := in.setupAdmin(t, "bob")
	if code != ExitFailure || !strings.Contains(errOut, "administrator account exists already") || term.reads != 0 || out != "" {
		t.Errorf("second setup-admin: exit %d after %d reads, stdout %q, stderr %q", code, term.reads, out, errOut)
	}
	err := createFirstAdministrator(t.Context(), in.pool, preparedAccount{Username: "carol", PasswordHash: "x", Admin: true})
	if !errors.Is(err, errAdministratorExists) {
		t.Errorf("createFirstAdministrator = %v, want errAdministratorExists", err)
	}
	if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
}

// Verifies: FR-AUTH-001 (Concurrent first registrations at the creation
// step): 10 creations released at once under the advisory lock create
// exactly one administrator.
//
// The database's default isolation level is set to each level in turn:
// setup transactions use READ COMMITTED explicitly, so the count after the
// lock always sees the account committed by the previous lock holder.
func TestCreateFirstAdministratorConcurrently(t *testing.T) {
	t.Parallel()
	for _, level := range []string{"repeatable read", "serializable"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			in := migratedInstall(t, "")
			if _, err := in.super.ExecContext(t.Context(), fmt.Sprintf(
				"DO $$ BEGIN EXECUTE format('ALTER DATABASE %%I SET default_transaction_isolation = %%L', current_database(), '%s'); END $$", level)); err != nil {
				t.Fatal(err)
			}
			// A new pool, so its sessions start with the new default.
			in = openInstalled(t, in.cfgPath, in.super)
			var got string
			if err := in.pool.QueryRow(t.Context(), "SHOW default_transaction_isolation").Scan(&got); err != nil || got != level {
				t.Fatalf("default isolation %q (%v), want %q", got, err, level)
			}
			createConcurrently(t, in)
		})
	}
}

func createConcurrently(t *testing.T, in *installed) {
	t.Helper()
	const runs = 10
	errs := make([]error, runs)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() {
			<-start
			errs[i] = createFirstAdministrator(t.Context(), in.pool, preparedAccount{Username: fmt.Sprintf("admin%d", i), PasswordHash: "x", Admin: true})
		})
	}
	close(start)
	wg.Wait()
	created := 0
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, errAdministratorExists):
			t.Errorf("unexpected error %v", err)
		}
	}
	if created != 1 || in.count(t, "SELECT count(*) FROM users") != 1 {
		t.Errorf("%d created, %d users; want exactly one", created, in.count(t, "SELECT count(*) FROM users"))
	}
}

// Verifies: FR-AUTH-001 (a setup that fails part-way leaves the account store
// and the administrator grants unchanged): without the default group the
// membership insert fails after the user and its permission set were
// inserted, and the transaction rolls everything back. A retry works.
func TestSetupAdminRollsBackPartialFailure(t *testing.T) {
	t.Parallel()
	in := migratedInstall(t, "")
	var groupID string
	if err := in.super.QueryRowContext(t.Context(), "DELETE FROM user_groups WHERE is_default RETURNING id::text").Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	code, out, errOut, _ := in.setupAdmin(t, "alice")
	if code != ExitFailure || !strings.Contains(errOut, "default user group is missing") || strings.Contains(out, "Reset code") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, q := range []string{
		"SELECT count(*) FROM users",
		"SELECT count(*) FROM permission_sets WHERE user_id IS NOT NULL",
		"SELECT count(*) FROM user_group_members",
	} {
		if n := in.count(t, q); n != 0 {
			t.Errorf("%s = %d after a failed setup, want 0", q, n)
		}
	}

	// The installer can retry once the cause is gone.
	if _, err := in.super.ExecContext(t.Context(), `
		WITH g AS (INSERT INTO user_groups (id, name, is_default) VALUES ($1, 'Default', true) RETURNING id)
		INSERT INTO permission_sets (id, group_id) SELECT uuidv7(), id FROM g`, groupID); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut, _ := in.setupAdmin(t, "alice"); code != ExitOK {
		t.Errorf("retry = %d %s %s", code, out, errOut)
	}
}

// fakeTerminal is the interactive input of setup-admin in tests. Lines are
// echoed input (the username), passwords the no-echo input.
type fakeTerminal struct {
	notTTY    bool
	lines     []string
	passwords []string
	reads     int
}

func (f *fakeTerminal) IsTerminal() bool { return !f.notTTY }

func (f *fakeTerminal) ReadLine() (string, error) {
	f.reads++
	if len(f.lines) == 0 {
		return "", io.ErrUnexpectedEOF
	}
	l := f.lines[0]
	f.lines = f.lines[1:]
	return l, nil
}

func (f *fakeTerminal) ReadPassword() (string, error) {
	f.reads++
	if len(f.passwords) == 0 {
		return "", io.ErrUnexpectedEOF
	}
	p := f.passwords[0]
	f.passwords = f.passwords[1:]
	return p, nil
}

func runCLIWithTerminal(t *testing.T, term Terminal, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(t.Context(), args, Env{Stdout: &out, Stderr: &errOut, Terminal: term})
	return code, out.String(), errOut.String()
}
