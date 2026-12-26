package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// readTree returns the content of every file below dir by slash path.
func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p) //nolint:gosec // a test walking a fixed folder.
		out[filepath.ToSlash(rel)] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Verifies: A6.9 (the committed fixture library equals what the generator writes: same files, same bytes)
func TestCommittedFixtureMatchesGenerator(t *testing.T) {
	tmp := t.TempDir()
	if err := generate(tmp); err != nil {
		t.Fatal(err)
	}
	want, got := readTree(t, tmp), readTree(t, filepath.Join("..", "..", "deploy", "library-fixture", "music"))
	for rel, w := range want {
		g, ok := got[rel]
		switch {
		case !ok:
			t.Errorf("committed fixture lacks %s (run `go run ./tools/libraryfixture`)", rel)
		case !bytes.Equal(g, w):
			t.Errorf("committed fixture file %s differs from the generator output", rel)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("committed fixture has the extra file %s", rel)
		}
	}
}
