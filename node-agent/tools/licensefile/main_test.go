package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestRepositoryLicense(t *testing.T) {
	var stderr bytes.Buffer
	if code := run("../../../LICENSE", io.Discard, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

func TestCRLFAndModifiedText(t *testing.T) {
	orig, err := os.ReadFile("../../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	orig = bytes.ReplaceAll(orig, []byte("\r\n"), []byte("\n")) // the checkout may already use CRLF
	dir := t.TempDir()
	crlf := filepath.Join(dir, "crlf")
	changed := filepath.Join(dir, "changed")
	if err := os.WriteFile(crlf, bytes.ReplaceAll(orig, []byte("\n"), []byte("\r\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, append(orig, []byte("extra terms\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run(crlf, io.Discard, io.Discard); code != 0 {
		t.Errorf("CRLF copy: exit %d, want 0", code)
	}
	if code := run(changed, io.Discard, io.Discard); code != 1 {
		t.Errorf("modified copy: exit %d, want 1", code)
	}
	if code := run(filepath.Join(dir, "missing"), io.Discard, io.Discard); code != 2 {
		t.Errorf("missing file: exit %d, want 2", code)
	}
}
