package httpapi

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// Verifies: FR-AUDIO-013 (the decisive check on open is confined to the
// root), FR-AUDIO-014 ("Later item fails": the item error codes), ADR 0054
func TestCheckLibraryFile(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	// A 44.1 kHz 16-bit stereo PCM WAV header (as minimalWAV in the
	// integration tests).
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x02\x00\x44\xac\x00\x00\x10\xb1\x02\x00\x04\x00\x10\x00data\x00\x00\x00\x00")
	files := map[string][]byte{
		filepath.Join(dir, "ok.wav"):        wav,
		filepath.Join(dir, "text.txt"):      []byte("not audio"),
		filepath.Join(dir, "broken.wav"):    []byte("RIFF\x10\x00\x00\x00WAVEfmt "),
		filepath.Join(outside, "other.wav"): wav,
	}
	for p, b := range files {
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "other.wav"), filepath.Join(dir, "leak.wav")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := library.New(library.KindServerFolder, dir, "", library.Options{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		rel      string
		wantErr  error
		verdict  library.ProbeVerdict
		code     appapi.PlaybackSessionFileLastItemErrorCode
		itemProb bool
	}{
		{rel: "ok.wav", verdict: library.ProbeSupported},
		{rel: "text.txt", verdict: library.ProbeUnsupported, code: appapi.PlaybackSessionFileLastItemErrorCodeUnsupported, itemProb: true},
		{rel: "broken.wav", verdict: library.ProbeCorrupt, code: appapi.PlaybackSessionFileLastItemErrorCodeCorrupt, itemProb: true},
		{rel: "missing.wav", wantErr: library.ErrNotFound, code: appapi.PlaybackSessionFileLastItemErrorCodeUnreadable, itemProb: true},
		{rel: "leak.wav", wantErr: library.ErrNotFound, code: appapi.PlaybackSessionFileLastItemErrorCodeUnreadable, itemProb: true},
		{rel: "folder", wantErr: library.ErrNotFile, code: appapi.PlaybackSessionFileLastItemErrorCodeUnreadable, itemProb: true},
	} {
		t.Run(tc.rel, func(t *testing.T) {
			res, err := checkLibraryFile(t.Context(), root, tc.rel)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil || res.Verdict != tc.verdict {
				t.Fatalf("checkLibraryFile = %v %v, want %v", res.Verdict, err, tc.verdict)
			}
			code, ok := lastItemErrorCode(res, err)
			if ok != tc.itemProb || code != tc.code {
				t.Errorf("lastItemErrorCode = %q %v, want %q %v", code, ok, tc.code, tc.itemProb)
			}
		})
	}

	// An unavailable library is no item problem.
	if _, ok := lastItemErrorCode(library.ProbeResult{}, library.ErrUnavailable); ok {
		t.Error("ErrUnavailable counted as an item error")
	}
}
