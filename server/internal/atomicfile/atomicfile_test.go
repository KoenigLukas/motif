package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

// Verifies: FR-OPS-002
func TestWriteFileReplacesWholeOrNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	for _, want := range []string{"old", "new"} {
		if err := WriteFile(path, ".state-*", []byte(want)); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("read %q, %v; want %q", got, err, want)
		}
	}
	// A folder in the way makes the rename fail.
	blocked := filepath.Join(dir, "blocked")
	if err := os.MkdirAll(filepath.Join(blocked, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(blocked, ".blocked-*", []byte("x")); err == nil {
		t.Fatal("a write over a folder succeeded")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	if err := SyncDir(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing folder was synced")
	}
}
