package phones

import (
	"bytes"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
)

const addr = "11:22:33:44:55:66"

// Verifies: FR-AUDIO-024 (the record survives a restart, is private to the
// agent, and counts only for the speaker ID it was written for).
func TestRecordBelongsToOneSpeaker(t *testing.T) {
	dir, speaker := t.TempDir(), "speaker-1"
	id := func() string { return speaker }
	want := map[bluetooth.PhoneID]string{{1}: addr, {2}: addr} // two users, one phone
	if err := Open(dir, id, nil).Save(want); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, File))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file %v, %v", fi, err)
	}
	s := Open(dir, id, nil)
	if got := s.Load(); !maps.Equal(got, want) {
		t.Errorf("loaded %d phones", len(got))
	}
	for _, speaker = range []string{"speaker-2", ""} {
		if got := s.Load(); got == nil || len(got) != 0 {
			t.Errorf("speaker %q: %d phones", speaker, len(got))
		}
	}
	if s.Save(want) == nil {
		t.Error("saved without a speaker ID")
	}
	speaker = "speaker-1"
	if err := s.Save(map[bluetooth.PhoneID]string{{1}: "nonsense"}); err == nil || strings.Contains(err.Error(), "nonsense") {
		t.Errorf("save of a wrong address: %v", err)
	}
}

// Verifies: FR-AUDIO-024 (a missing or damaged record remembers nobody and
// its content stays out of the log).
func TestUnusableRecordIsEmpty(t *testing.T) {
	const id = "01000000-0000-4000-8000-000000000000"
	for name, raw := range map[string]string{
		"missing": "", "cut": `{"speakerId":"s","phones":{"` + id + `":"` + addr,
		"wrong ID":      `{"speakerId":"s","phones":{"` + addr + `":"` + addr + `"}}`,
		"wrong address": `{"speakerId":"s","phones":{"` + id + `":"` + addr + `:77"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if raw != "" {
				if err := os.WriteFile(filepath.Join(dir, File), []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var log bytes.Buffer
			got := Open(dir, func() string { return "s" }, slog.New(slog.NewTextHandler(&log, nil))).Load()
			if got == nil || len(got) != 0 {
				t.Errorf("%d phones", len(got))
			}
			if strings.Contains(log.String(), addr) || (log.Len() > 0) != (raw != "") {
				t.Errorf("log %q", log.String())
			}
		})
	}
}
