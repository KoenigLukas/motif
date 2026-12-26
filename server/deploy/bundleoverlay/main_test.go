package main

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOverlayReplacesAndDeletes(t *testing.T) {
	root := t.TempDir()
	embedDir, bundle := filepath.Join(root, "embed"), filepath.Join(root, "bundle")
	write(t, filepath.Join(embedDir, "index.html"), "placeholder")
	write(t, filepath.Join(embedDir, "old.txt"), "old")
	write(t, filepath.Join(bundle, "index.html"), "real")
	write(t, filepath.Join(bundle, "assets", "app.js"), "js")

	got, err := overlay(embedDir, bundle)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		filepath.Join(embedDir, "index.html"):       filepath.Join(bundle, "index.html"),
		filepath.Join(embedDir, "assets", "app.js"): filepath.Join(bundle, "assets", "app.js"),
		filepath.Join(embedDir, "old.txt"):          "",
	}
	if len(got) != len(want) {
		t.Fatalf("overlay = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("overlay[%s] = %q, want %q", k, got[k], v)
		}
	}
}
