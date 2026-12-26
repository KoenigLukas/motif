package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: CON-SYS-002 (the committed tables equal a fresh generation)
func TestRunMatchesCommittedCode(t *testing.T) {
	out := t.TempDir()
	var stderr strings.Builder
	if code := run([]string{"-contracts", filepath.Join("..", "..", "..", "contracts", "openapi"), "-out", out}, &stderr); code != 0 {
		t.Fatalf("run = %d: %s", code, stderr.String())
	}
	for _, name := range []string{"operations.gen.go", "unimplemented.gen.go"} {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("..", "..", "internal", "contract", "operations", name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s differs from a fresh generation; run `go tool task generate`", name)
		}
	}
}
