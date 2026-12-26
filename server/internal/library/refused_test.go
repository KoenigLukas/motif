//go:build linux

package library

import (
	"errors"
	"path/filepath"
	"testing"
)

// Verifies: FR-AUDIO-012 (a root in the system's own storage is refused: the
// system folders and the server's own folders, also through a symlink)
func TestRefusedRoots(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "speaker-logs")
	writeTree(t, dir, "music/", "speaker-logs/")
	symlink(t, "/etc", filepath.Join(dir, "etc-link"))
	symlink(t, own, filepath.Join(dir, "logs-link"))
	symlink(t, filepath.Join(dir, "music"), filepath.Join(dir, "music-link"))
	g := NewRefusedRoots(own, "", "relative/ignored", "/", "//")

	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/etc", true},
		{"/etc/", true},
		{"/etc/ssl/certs", true},
		{"/etcetera", false},
		{"/proc/self", true},
		{"/sys", true},
		{"/dev/shm", true},
		{"/run", true},
		{"/run/motif-audio", true},
		{"/run/secrets", true},
		{"/running", false},
		{"/srv/../etc", true},
		{"/etc/../srv/music", false},
		{"/srv/music", false},
		{own, true},
		{filepath.Join(own, "x"), true},
		{own + "x", false},
		{dir, true},
		{filepath.Dir(dir), true},
		{filepath.Join(dir, "music"), false},
		{filepath.Join(dir, "etc-link"), true},
		{filepath.Join(dir, "etc-link", "missing", "deeper"), true},
		{filepath.Join(dir, "logs-link"), true},
		{filepath.Join(dir, "music-link"), false},
		{"relative/etc", true},
	} {
		if got := g.Refuses(tc.path); got != tc.want {
			t.Errorf("Refuses(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
	if (RefusedRoots{}).Refuses(own) {
		t.Error("the zero value refuses a folder only NewRefusedRoots adds")
	}
	if !(RefusedRoots{}).Refuses("/proc") {
		t.Error("the zero value does not refuse /proc")
	}
	// Parents of the system folders are left to DataRoot.Overlaps, and an own
	// folder / (ignored) refuses nothing.
	if (RefusedRoots{}).Refuses("/") || NewRefusedRoots("/").Refuses("/srv/music") {
		t.Error("/ as a system parent or as an own folder refuses a root")
	}
}

// Verifies: FR-AUDIO-012 (a stored root on the refusal list is not served:
// its check is unavailable and no operation opens it)
func TestRefusedRootNotServed(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "own/a.flac")
	r := newRoot(t, KindServerFolder, filepath.Join(dir, "own"), "", Options{Refused: NewRefusedRoots(filepath.Join(dir, "own"))})
	a, err := r.Check(t.Context())
	if err != nil || a.Available || a.Reason == "" {
		t.Errorf("Check = %+v, %v; want unavailable with a reason", a, err)
	}
	if _, err := r.List(t.Context(), ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("List = %v, want ErrUnavailable", err)
	}
	if f, err := r.OpenFile(t.Context(), "a.flac"); !errors.Is(err, ErrUnavailable) {
		if f != nil {
			_ = f.Close()
		}
		t.Errorf("OpenFile = %v, want ErrUnavailable", err)
	}
	if err := r.RemoveFile(t.Context(), "a.flac"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("RemoveFile = %v, want ErrUnavailable", err)
	}
}
