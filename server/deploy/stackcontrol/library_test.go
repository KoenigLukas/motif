package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lib "github.com/KoenigLukas/motif/server/internal/library"
)

func newLibHandler(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "lib")
	l := newLibrary(dir)
	if err := l.generate(); err != nil {
		t.Fatal(err)
	}
	return newHandlerWithLibrary(newFake(), time.Millisecond, time.Second, l), dir
}

func post(t *testing.T, h http.Handler, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", path, bytes.NewReader(b)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: body %q is not JSON", path, rec.Body.String())
	}
	return rec.Code, out
}

// Verifies: FR-AUDIO-003, FR-AUDIO-015
func TestGenerate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "lib")
	l := newLibrary(dir)
	for range 2 { // the second run is a no-op
		if err := l.generate(); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, allTracksDir))
	if err != nil {
		t.Fatal(err)
	}
	var files, folders []string
	for _, e := range entries {
		if e.IsDir() {
			folders = append(folders, e.Name())
			sub, _ := os.ReadDir(filepath.Join(dir, allTracksDir, e.Name()))
			if len(sub) != 1 || sub[0].Name() != "Inside.wav" {
				t.Errorf("folder %s holds %v", e.Name(), sub)
			}
		} else {
			files = append(files, e.Name())
		}
		info, _ := e.Info()
		if want := os.FileMode(0o644); !e.IsDir() && info.Mode().Perm() != want {
			t.Errorf("%s mode %v", e.Name(), info.Mode())
		}
	}
	if len(entries) != 500 || len(files) != 495 || len(folders) != 5 {
		t.Fatalf("entries %d files %d folders %d, want 500/495/5", len(entries), len(files), len(folders))
	}
	if folders[0] != "Track 100 Folder" || folders[4] != "Track 495 Folder" {
		t.Errorf("folders %v", folders)
	}
	if files[0] != "Track 001.wav" || files[494] != "Track 500.wav" {
		t.Errorf("first/last file %s %s", files[0], files[494])
	}
	// Verifies: FR-AUDIO-011 (items are real audio of 600 s, sparse on disk)
	checkItem(t, filepath.Join(dir, allTracksDir, "Track 001.wav"), itemSeconds*time.Second)
	checkItem(t, filepath.Join(dir, allTracksDir, "Track 100 Folder", "Inside.wav"), itemSeconds*time.Second)
	un, _ := os.ReadDir(filepath.Join(dir, unsupportedDir))
	if len(un) != 3 {
		t.Errorf("unsupported folder has %d files", len(un))
	}
	for _, e := range un {
		if strings.HasSuffix(e.Name(), ".wav") {
			t.Errorf("supported-looking file %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, allTracksDir+".tmp")); err == nil {
		t.Error("temp folder left behind")
	}
}

// checkItem checks that the file at p is supported by the server's probe and
// has the duration d by the server's duration reader.
func checkItem(t *testing.T, p string, d time.Duration) {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if r := lib.Probe(f); r.Verdict != lib.ProbeSupported {
		t.Errorf("%s: probe %+v", p, r)
	}
	if got, ok := lib.Duration(f, fi.Size()); !ok || got != d {
		t.Errorf("%s: duration %s %v, want %s", p, got, ok, d)
	}
}

func TestSymlinkEscape(t *testing.T) {
	h, dir := newLibHandler(t)
	post(t, h, "/library/folders", map[string]string{"name": "s"})
	victim := filepath.Join(dir, "victim.wav")
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil { //nolint:gosec // test file.
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "scratch", "s", "link")); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	code, _ := post(t, h, "/library/files/remove", map[string]string{"name": "s", "path": "link/victim.wav"})
	if code == 200 {
		t.Error("followed a symlink out of the scratch folder")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("victim removed")
	}
}
