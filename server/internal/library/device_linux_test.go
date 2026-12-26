package library

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Verifies: FR-AUDIO-015 (a FIFO in a library never blocks a listing or an
// open: it is left out of listings and opening it is ErrNotFile at once)
// Verifies: FR-AUDIO-019 (a FIFO is no item: RemoveFile through its computed
// item path is ErrNotFound and leaves it; a link to it is removed alone)
func TestFIFO(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "a.flac")
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink(t, "pipe.flac", filepath.Join(dir, "pipelink.flac"))
	r := newRoot(t, KindServerFolder, dir, "", Options{Timeout: time.Minute})

	got, err := r.List(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"file:a.flac"}; !equal(names(got), want) {
		t.Errorf("List = %v, want %v", names(got), want)
	}
	for _, rel := range []string{"pipe.flac", "pipelink.flac"} {
		start := time.Now()
		f, err := r.OpenFile(t.Context(), rel)
		if f != nil {
			_ = f.Close()
		}
		if !errors.Is(err, ErrNotFile) {
			t.Errorf("OpenFile(%s) = %v, want ErrNotFile", rel, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("OpenFile(%s) took %s", rel, d)
		}
	}
	if err := r.RemoveFile(t.Context(), "pipe.flac"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveFile(pipe.flac) = %v, want ErrNotFound", err)
	}
	if err := r.RemoveFolder(t.Context(), "pipe.flac"); !errors.Is(err, ErrNotFolder) {
		t.Errorf("RemoveFolder(pipe.flac) = %v, want ErrNotFolder", err)
	}
	if err := r.RemoveFile(t.Context(), "pipelink.flac"); err != nil {
		t.Errorf("RemoveFile(pipelink.flac) = %v, want the link removed", err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "pipe.flac")); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("the FIFO after the removals: %v, %v", fi, err)
	}
}
