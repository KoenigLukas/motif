package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// setupDir writes key material, a database password and a configuration
// into a temporary directory. The database is unreachable.
func setupDir(t *testing.T, extra string) (dir, cfg string) {
	t.Helper()
	dir = t.TempDir()
	if code, _, errOut := runCLI(t, "init", "--dir", filepath.Join(dir, "keys")); code != ExitOK {
		t.Fatalf("init = %d %s", code, errOut)
	}
	if err := os.WriteFile(filepath.Join(dir, "db-password"), []byte("a-database-password-of-length"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, writeConfig(t, dir, "  port: 1\n"+extra)
}
