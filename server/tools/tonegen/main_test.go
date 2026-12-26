package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Verifies: FR-AUDIO-011 (the committed WAV and FLAC tones are exactly what the generator writes)
func TestCommittedTonesMatchGenerator(t *testing.T) {
	tmp := t.TempDir()
	if err := generate(tmp); err != nil {
		t.Fatal(err)
	}
	for _, tf := range toneFiles {
		want, err := os.ReadFile(filepath.Join(tmp, tf.name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("..", "..", "deploy", "library-fixture", "tones", tf.name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the generator output (run `go run ./tools/tonegen`)", tf.name)
		}
	}
}
