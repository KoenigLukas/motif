//go:build integration && dev

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// serverURL is the address of the running server's browser listener. The
// test configuration's public origin (https://motif.local) is only sent as
// the Origin header.
func serverURL(r *running) string { return "https://" + r.addrs.HTTPS.String() }

// The development seed (`task dev:seed`) creates a development administrator
// in the database and a standard user through the App API of the running
// server (createInvitation and signup), keeps their credentials in the
// credentials file, and changes nothing on a second run (ADR 0021). Without
// a running server it creates the administrator, fails on the user, and
// creates the user on the next run.
func TestDevSeedCreatesAccountsIdempotently(t *testing.T) {
	t.Parallel()
	in := migratedInstall(t, "mode: development\n")
	creds := filepath.Join(t.TempDir(), "seed-credentials.json")

	code, out, errOut := runCLI(t, "dev-seed", "-config", in.cfgPath, "-credentials", creds, "-server", "https://127.0.0.1:1")
	if code != ExitFailure || !strings.Contains(out, `created administrator "dev-admin"`) || !strings.Contains(errOut, "is it running?") {
		t.Fatalf("dev-seed without a server = %d\nstdout %s\nstderr %s", code, out, errOut)
	}
	if n := in.count(t, "SELECT count(*) FROM users WHERE lower(username) = 'dev-user'"); n != 0 {
		t.Fatal("dev-user created without the App API")
	}

	srv := start(t, in.cfgPath)
	code, out, errOut = runCLI(t, "dev-seed", "-config", in.cfgPath, "-credentials", creds, "-server", serverURL(srv))
	if code != ExitOK || !strings.Contains(out, `administrator "dev-admin" exists, unchanged`) || !strings.Contains(out, `created standard user "dev-user"`) {
		t.Fatalf("dev-seed with the server = %d\nstdout %s\nstderr %s", code, out, errOut)
	}
	written, err := os.ReadFile(creds)
	if err != nil {
		t.Fatal(err)
	}
	var c seedCredentials
	if err := json.Unmarshal(written, &c); err != nil {
		t.Fatal(err)
	}
	admin := in.account(t, c.Administrator.Username)
	user := in.account(t, c.User.Username)
	if !admin.Admin || user.Admin {
		t.Errorf("administrator %+v, user %+v", admin, user)
	}
	for _, a := range []accountRow{admin, user} {
		if a.PermissionSets != 1 || a.DefaultGroupRow != 1 {
			t.Errorf("account %+v: want its permission set and the default group", a)
		}
	}
	in.checkCredentials(t, admin, c.Administrator.Password, c.Administrator.ResetCode)
	in.checkCredentials(t, user, c.User.Password, c.User.ResetCode)
	if info, err := os.Stat(creds); err != nil || (info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Errorf("credentials file mode %v (%v), want owner-only", info.Mode(), err)
	}

	if n := in.count(t, "SELECT count(*) FROM invitations WHERE redeemed_at IS NOT NULL"); n != 1 {
		t.Errorf("%d redeemed invitations, want 1 (dev-user signed up through the App API)", n)
	}
	if n := in.count(t, "SELECT count(*) FROM auth_sessions"); n != 0 {
		t.Errorf("%d sessions left, want 0 (dev-admin signs out)", n)
	}

	code, out, errOut = runCLI(t, "dev-seed", "-config", in.cfgPath, "-credentials", creds, "-server", serverURL(srv))
	if code != ExitOK || !strings.Contains(out, "nothing to do") || strings.Contains(out, "created ") {
		t.Errorf("second dev-seed = %d\nstdout %s\nstderr %s", code, out, errOut)
	}
	again, err := os.ReadFile(creds)
	if err != nil || string(again) != string(written) {
		t.Errorf("second run changed the credentials file (%v)", err)
	}
	if n := in.count(t, "SELECT count(*) FROM users"); n != 2 {
		t.Errorf("%d users, want 2", n)
	}
}
