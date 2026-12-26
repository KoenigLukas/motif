package cli

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

// Verifies: FR-OPS-002 (the installation's secrets are generated, and a second run keeps them)
func TestInitDatabasePassword(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	path := filepath.Join(dir, keys.DatabasePasswordFile)
	run := func(args ...string) string {
		t.Helper()
		code, out, errOut := runCLI(t, append([]string{"init", "--dir", dir}, args...)...)
		if code != ExitOK {
			t.Fatalf("init %v: exit %d, %s", args, code, errOut)
		}
		return out
	}

	if out := run(); strings.Contains(out, keys.DatabasePasswordFile) {
		t.Errorf("init without the flag reports a password: %s", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("init without the flag: %v, want no password file", err)
	}

	out := run("--db-password")
	password, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := hex.DecodeString(string(password)); err != nil || len(raw) != 32 {
		t.Errorf("the password is not 32 bytes in hex (%d characters): %v", len(password), err)
	}
	if out != "created "+path+"\n" {
		t.Errorf("output = %q, want only the created file, never the password", out)
	}
	if st, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Errorf("password file: %v, %v; want mode 0600", st, err)
	}

	if out := run("--db-password"); !strings.Contains(out, "nothing to do") {
		t.Errorf("second run: %q", out)
	}
	if again, err := os.ReadFile(path); err != nil || string(again) != string(password) {
		t.Errorf("the second run changed the password (%v)", err)
	}
}
