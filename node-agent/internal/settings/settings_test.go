package settings

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

func logger() (*slog.Logger, *bytes.Buffer) {
	var b bytes.Buffer
	return slog.New(slog.NewTextHandler(&b, nil)), &b
}

func file(dir string) string { return filepath.Join(dir, state.SettingsFile) }

func TestSaveAndReload(t *testing.T) { // Verifies: FR-PLAY-008, FR-AUDIO-005
	dir := t.TempDir()
	s := Open(dir, nil)
	if err := s.SetOutput("usb:1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVolume(35); err != nil {
		t.Fatal(err)
	}
	if got := Open(dir, nil).Get(); got != (Settings{"usb:1", 35}) {
		t.Fatalf("reloaded = %+v", got)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(file(dir))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, err %v", fi, err)
		}
	}
}

func TestCorruptOrInvalidFallsBack(t *testing.T) { // Verifies: DR-AUDIO-001
	for name, content := range map[string]string{
		"corrupt":     "{not json",
		"volume high": `{"selectedOutputId":"analog","volume":101}`,
		"volume low":  `{"selectedOutputId":"analog","volume":-1}`,
		"bad id":      `{"selectedOutputId":"a b","volume":5}`,
		"empty id":    `{"selectedOutputId":"","volume":5}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(file(dir), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			l, b := logger()
			if got := Open(dir, l).Get(); got != (Settings{"analog", 100}) {
				t.Fatalf("Get() = %+v", got)
			}
			if n := strings.Count(b.String(), "level=WARN"); n != 1 {
				t.Fatalf("%d warnings, want 1: %q", n, b.String())
			}
		})
	}
}

func TestWriteFailureLeavesValue(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	s := Open(dir, nil) // the directory does not exist, so every write fails
	if err := s.SetVolume(20); err == nil {
		t.Fatal("SetVolume succeeded")
	}
	if err := s.SetOutput("usb"); err == nil {
		t.Fatal("SetOutput succeeded")
	}
	if got := s.Get(); got != (Settings{"analog", 100}) {
		t.Fatalf("Get() = %+v, want unchanged", got)
	}
}
