package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "motif-node.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Verifies: ADR 0028 (one strict YAML file, defaults)
func TestDefaults(t *testing.T) {
	cfg, err := Load(write(t, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Log.Level != "info" || cfg.StateDir != "/var/lib/motif-node" {
		t.Errorf("defaults: %+v", cfg)
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	_, err := Load(write(t, "log:\n  lvl: debug\n"), nil)
	var ce *Error
	if !errors.As(err, &ce) || !strings.Contains(err.Error(), "lvl") {
		t.Errorf("want an error naming lvl, got %v", err)
	}
}

func TestEnvOverride(t *testing.T) {
	cfg, err := Load(write(t, "log:\n  level: debug\n"), []string{"PATH=/bin", "MOTIF_LOG_LEVEL=warn", "MOTIF_STATE_DIR=/x"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Log.Level != "warn" || cfg.StateDir != "/x" {
		t.Errorf("got %+v", cfg)
	}
}

// Verifies: FR-DISC-001 (Node API listener configuration)
func TestNodeAPIDefaultsFileEnv(t *testing.T) {
	cfg, err := Load(write(t, ""), nil)
	if err != nil || cfg.NodeAPI.Port != 18000 || cfg.NodeAPI.Bind != "0.0.0.0" {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	cfg, err = Load(write(t, "node_api:\n  port: 19000\n  bind: 127.0.0.1\n"), nil)
	if err != nil || cfg.NodeAPI.Port != 19000 || cfg.NodeAPI.Bind != "127.0.0.1" {
		t.Fatalf("file: %+v %v", cfg, err)
	}
	cfg, err = Load(write(t, ""), []string{"MOTIF_NODE_API_PORT=20000", "MOTIF_NODE_API_BIND=::1"})
	if err != nil || cfg.NodeAPI.Port != 20000 || cfg.NodeAPI.Bind != "::1" {
		t.Fatalf("env: %+v %v", cfg, err)
	}
}

// Verifies: NFR-SEC-001 (the Node API's request rates per source are
// configurable, 600 and 60 by default, and at least 1)
func TestNodeAPIRateLimits(t *testing.T) {
	cfg, err := Load(write(t, ""), nil)
	if err != nil || cfg.NodeAPI.ControllerPerMinute != 600 || cfg.NodeAPI.OthersPerMinute != 60 {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	cfg, err = Load(write(t, "node_api:\n  controller_per_minute: 1200\n  others_per_minute: 30\n"), nil)
	if err != nil || cfg.NodeAPI.ControllerPerMinute != 1200 || cfg.NodeAPI.OthersPerMinute != 30 {
		t.Fatalf("file: %+v %v", cfg, err)
	}
	cfg, err = Load(write(t, ""), []string{"MOTIF_NODE_API_CONTROLLER_PER_MINUTE=100", "MOTIF_NODE_API_OTHERS_PER_MINUTE=5"})
	if err != nil || cfg.NodeAPI.ControllerPerMinute != 100 || cfg.NodeAPI.OthersPerMinute != 5 {
		t.Fatalf("env: %+v %v", cfg, err)
	}
	for _, tc := range []struct{ env, key string }{
		{"MOTIF_NODE_API_CONTROLLER_PER_MINUTE=0", "node_api.controller_per_minute"},
		{"MOTIF_NODE_API_OTHERS_PER_MINUTE=-1", "node_api.others_per_minute"},
		{"MOTIF_NODE_API_OTHERS_PER_MINUTE=many", "node_api.others_per_minute"},
	} {
		if _, err := Load(write(t, ""), []string{tc.env}); err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Errorf("%s: err %v, want one naming %s", tc.env, err, tc.key)
		}
	}
}

// Verifies: ADR 0076 point 2 (the snapclient program and the sound tree are configurable)
func TestMediaDefaultsFileEnv(t *testing.T) {
	cfg, err := Load(write(t, ""), nil)
	if err != nil || cfg.Media.Snapclient != "snapclient" || cfg.Media.Asound != "/proc/asound" {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	cfg, err = Load(write(t, "media:\n  snapclient: /opt/snap/bin/snapclient\n  asound: /tmp/asound\n"), nil)
	if err != nil || cfg.Media.Snapclient != "/opt/snap/bin/snapclient" || cfg.Media.Asound != "/tmp/asound" {
		t.Fatalf("file: %+v %v", cfg, err)
	}
	cfg, err = Load(write(t, ""), []string{"MOTIF_MEDIA_SNAPCLIENT=snapclient-0.31", "MOTIF_MEDIA_ASOUND=/x/asound"})
	if err != nil || cfg.Media.Snapclient != "snapclient-0.31" || cfg.Media.Asound != "/x/asound" {
		t.Fatalf("env: %+v %v", cfg, err)
	}
	for _, c := range []struct {
		yaml, key string
	}{
		{"media:\n  snapclient: \"\"\n", "media.snapclient"},
		{"media:\n  snapclient: bin/snapclient\n", "media.snapclient"},
		{"media:\n  snapclient: --help\n", "media.snapclient"},
		{"media:\n  asound: proc/asound\n", "media.asound"},
	} {
		if _, err := Load(write(t, c.yaml), nil); err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%q: got %v, want error naming %s", c.yaml, err, c.key)
		}
	}
}
