//go:build dev

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The development seed refuses a configuration outside development mode and
// then writes nothing (ADR 0021).
func TestDevSeedRefusesProductionMode(t *testing.T) {
	_, cfg := setupDir(t, "")
	creds := filepath.Join(t.TempDir(), "seed-credentials.json")
	code, _, errOut := runCLI(t, "dev-seed", "-config", cfg, "-credentials", creds)
	if code != ExitUsage || !strings.Contains(errOut, "not in development mode") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(creds); !os.IsNotExist(err) {
		t.Errorf("credentials file written: %v", err)
	}
}
