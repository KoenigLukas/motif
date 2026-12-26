//go:build !dev

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

// Verifies: ADR 0021 (a release build refuses development secrets and development mode)
func TestReleaseBuildRefusesDevelopmentSecretsAndMode(t *testing.T) {
	dir := t.TempDir()
	if code, _, errOut := runCLI(t, "init", "--dir", filepath.Join(dir, "keys")); code != ExitOK {
		t.Fatalf("init = %d %q", code, errOut)
	}
	if err := os.WriteFile(filepath.Join(dir, "db-password"), []byte("a-database-password-of-length"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "keys", keys.DevelopmentMarkerFile)
	if err := os.WriteFile(marker, []byte("development only\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("development secrets in production mode", func(t *testing.T) {
		cfg := writeConfig(t, dir, "")
		code, out, _ := runCLI(t, "-config", cfg)
		if code != ExitUsage || !strings.Contains(out, "development secret") {
			t.Errorf("exit %d, log %s", code, out)
		}
	})
	t.Run("development mode", func(t *testing.T) {
		cfg := writeConfig(t, dir, "")
		content, err := os.ReadFile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg, append([]byte("mode: development\n"), content...), 0o600); err != nil {
			t.Fatal(err)
		}
		code, out, _ := runCLI(t, "-config", cfg)
		if code != ExitUsage || !strings.Contains(out, "dev tag") {
			t.Errorf("exit %d, log %s", code, out)
		}
	})
}

// Verifies: FR-AUTH-001 (a release build has no development seed: the only
// way to create the first account is setup-admin), ADR 0021
func TestReleaseBuildHasNoDevSeed(t *testing.T) {
	if len(devCommands) != 0 {
		t.Fatalf("release build has development commands: %v", devCommands)
	}
	_, cfg := setupDir(t, "")
	creds := filepath.Join(t.TempDir(), "seed-credentials.json")
	code, out, errOut := runCLI(t, "dev-seed", "-config", cfg, "-credentials", creds)
	if code != ExitUsage || strings.Contains(out+errOut, "created") {
		t.Errorf("dev-seed in a release build: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(creds); !os.IsNotExist(err) {
		t.Errorf("credentials file written: %v", err)
	}
}
