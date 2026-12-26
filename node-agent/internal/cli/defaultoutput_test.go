package cli

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// Verifies: ADR 0075 points 3 and 4: the first start saves its default
// output, so a node without a jack keeps it on the next boot even when the
// outputs listed then differ; a later start never overwrites the file.
func TestOpenSettingsPersistsFirstStartDefault(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	noJack := os.DirFS("../outputs/testdata/handmade-hdmi-screen/asound")

	if got := openSettings(dir, log, noJack).Get(); got.SelectedOutputID != "hdmi0" || got.Volume != 100 {
		t.Fatalf("first start %+v, want hdmi0 at 100", got)
	}
	raw, err := os.ReadFile(filepath.Join(dir, state.SettingsFile))
	if err != nil || !strings.Contains(string(raw), `"selectedOutputId":"hdmi0"`) {
		t.Fatalf("settings.json %q, %v", raw, err)
	}
	// The next boot finds no outputs (the screen is off): the saved one stays.
	if got := openSettings(dir, log, fstest.MapFS{}).Get(); got.SelectedOutputID != "hdmi0" {
		t.Errorf("next boot %+v, want the saved hdmi0", got)
	}
	again, err := os.ReadFile(filepath.Join(dir, state.SettingsFile))
	if err != nil || string(again) != string(raw) {
		t.Errorf("settings.json rewritten: %q", again)
	}
}
