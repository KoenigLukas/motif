//go:build linux

package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Verifies: FR-AUDIO-019 (server-created root under the data root, ADR 0063 point 2)
func TestDataRootCreateFolder(t *testing.T) {
	base := t.TempDir()
	d, err := NewDataRoot(filepath.Join(base, "data")) // not there yet
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateFolder("0190a1b2-0000-7000-8000-000000000001")
	if err != nil || p != filepath.Join(base, "data", "0190a1b2-0000-7000-8000-000000000001") {
		t.Fatalf("CreateFolder = %q, %v", p, err)
	}
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() || fi.Mode().Perm() != dirMode {
		t.Errorf("folder: %v, %v", fi, err)
	}
	if _, err := d.CreateFolder("0190a1b2-0000-7000-8000-000000000001"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("CreateFolder again = %v, want ErrNameTaken", err)
	}
	for _, id := range []string{"", "..", "a/b", ".x", "a\x00"} {
		if _, err := d.CreateFolder(id); !errors.Is(err, ErrInvalidName) {
			t.Errorf("CreateFolder(%q) = %v, want ErrInvalidName", id, err)
		}
	}
	for _, bad := range []string{"", "data", "/"} {
		if _, err := NewDataRoot(bad); !errors.Is(err, ErrInvalidRoot) {
			t.Errorf("NewDataRoot(%q) = %v, want ErrInvalidRoot", bad, err)
		}
	}
}

// Verifies: FR-AUDIO-019 (deleteLibrary removes a server-created root, confined to the data root)
func TestDataRootRemoveFolder(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	d, err := NewDataRoot(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateFolder("lib1")
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside")
	writeTree(t, outside, "keep.flac")
	writeTree(t, p, "A/t.flac", "B/", ".motif-upload-1.part")
	symlink(t, outside, filepath.Join(p, "A", "link"))

	if err := d.RemoveFolder(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("folder still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.flac")); err != nil {
		t.Errorf("a symlink led the removal out of the folder: %v", err)
	}
	if err := d.RemoveFolder(p); err != nil {
		t.Errorf("RemoveFolder of a missing folder: %v", err)
	}
	// Only a direct child of the data root.
	for _, bad := range []string{data, outside, filepath.Join(data, "a", "b"), filepath.Join(data, ".."), base, "/"} {
		if err := d.RemoveFolder(bad); !errors.Is(err, ErrInvalidRoot) {
			t.Errorf("RemoveFolder(%q) = %v, want ErrInvalidRoot", bad, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.flac")); err != nil {
		t.Error(err)
	}
	// A symlink at the id is removed, not followed.
	symlink(t, outside, filepath.Join(data, "lnk"))
	if err := d.RemoveFolder(filepath.Join(data, "lnk")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.flac")); err != nil {
		t.Errorf("symlink target removed: %v", err)
	}
}
