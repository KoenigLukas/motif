package packaging_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/config"
)

// The shipped configuration file changes nothing, and what it shows as the
// defaults are the agent's defaults.
//
// Verifies: CON-OPS-001
func TestShippedConfigurationShowsTheDefaults(t *testing.T) {
	shipped, err := config.Load("motif-node.yaml", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("motif-node.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// A commented key is "# key:" or "#   key:"; prose has no colon there.
	keys := regexp.MustCompile(`(?m)^# ((?:  )?[a-z_]+:)`)
	uncommented := filepath.Join(t.TempDir(), "all.yaml")
	if err := os.WriteFile(uncommented, keys.ReplaceAll(data, []byte("$1")), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := config.Load(uncommented, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(shipped, all) {
		t.Errorf("uncommented %+v differs from the defaults %+v", all, shipped)
	}
}
