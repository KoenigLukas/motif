package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/creack/pty"
)

// fakeSetup is a shell script that prompts like `motif-server setup-admin`,
// and stores what it was typed in $OUT.
const fakeSetup = `printf 'Administrator username: '; read u
printf 'Password (not shown): '; read p; echo
printf 'Repeat the password: '; read q; echo
[ "$p" = "$q" ] || exit 3
printf '%s %s' "$u" "$p" > "$OUT"
echo 'Reset code: SECRET-CODE'`

func skipWithoutPTY(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a Unix pseudo-terminal")
	}
	p, tty, err := pty.Open()
	if err != nil {
		t.Skipf("needs a Unix pseudo-terminal: %v", err)
	}
	_ = p.Close()
	_ = tty.Close()
}

// Verifies: FR-AUTH-001 (setup-admin driven on a terminal; the credentials are stored, the reset code is not printed).
func TestCreatesAdministratorAndStoresCredentials(t *testing.T) {
	skipWithoutPTY(t)
	root := t.TempDir()
	typed := filepath.Join(root, "typed")
	t.Setenv("OUT", typed)
	dir, envFile := filepath.Join(root, "creds"), filepath.Join(root, "playwright.env")

	var out bytes.Buffer
	err := run([]string{"-dir", dir, "-username", "test-admin", "-env-file", envFile,
		"-origin", "https://o:8443", "-control-url", "http://c:8080", "-sim-url", "http://s:9090", "--", "sh", "-c", fakeSetup}, &out)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := os.ReadFile(filepath.Join(dir, usernameFile))
	pass, _ := os.ReadFile(filepath.Join(dir, passwordFile))
	if strings.TrimSpace(string(user)) != "test-admin" || len(strings.TrimSpace(string(pass))) != 24 {
		t.Fatalf("stored credentials: %q and a password of %d bytes", user, len(pass))
	}
	got, _ := os.ReadFile(typed)
	if string(got) != "test-admin "+strings.TrimSpace(string(pass)) {
		t.Errorf("the command was typed %q", got)
	}
	if strings.Contains(out.String(), "SECRET-CODE") || strings.Contains(out.String(), strings.TrimSpace(string(pass))) {
		t.Errorf("output leaks the reset code or the password: %q", out.String())
	}
	env, _ := os.ReadFile(envFile)
	wantEnv := "MOTIF_INTEGRATION_ORIGIN=https://o:8443\nMOTIF_INTEGRATION_ADMIN_USERNAME=test-admin\nMOTIF_INTEGRATION_ADMIN_PASSWORD=" +
		strings.TrimSpace(string(pass)) + "\nMOTIF_INTEGRATION_CONTROL_URL=http://c:8080\nMOTIF_INTEGRATION_SIM_URL=http://s:9090\n"
	if string(env) != wantEnv {
		t.Errorf("env file = %q, want %q", env, wantEnv)
	}

	// A second run does not call the command again.
	t.Setenv("OUT", filepath.Join(root, "second"))
	if err := run([]string{"-dir", dir, "-username", "test-admin", "--", "sh", "-c", fakeSetup}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "second")); err == nil {
		t.Error("a second run created a second administrator")
	}
}

// Verifies: FR-AUTH-001 (a failed run never prints the typed password, although the terminal echoes it).
func TestFailureDoesNotPrintPassword(t *testing.T) {
	skipWithoutPTY(t)
	root := t.TempDir()
	typed := filepath.Join(root, "typed")
	t.Setenv("OUT", typed)
	// The terminal echoes each typed answer; the last output line repeats the password.
	const fake = `printf 'Administrator username: '; read u
printf 'Password (not shown): '; read p
printf '%s' "$p" > "$OUT"
echo "failed for $u with $p"; exit 1`
	err := run([]string{"-dir", filepath.Join(root, "creds"), "-username", "x-admin", "--", "sh", "-c", fake}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("want an error")
	}
	pass, _ := os.ReadFile(typed)
	if len(pass) < 20 {
		t.Fatalf("the fake command did not receive a password: %q", pass)
	}
	if strings.Contains(err.Error(), string(pass)) {
		t.Errorf("the error prints the password: %v", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("err = %v, want the redaction mark", err)
	}
}
