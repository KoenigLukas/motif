package music

import "testing"

// Verifies: FR-AUDIO-013 (a search with a typing mistake finds what was meant)
func TestNearest(t *testing.T) {
	t.Parallel()
	known := map[string]int{"orbit": 3, "orchard": 9, "telephone": 4, "bjork": 2, "luna": 5, "tuna": 1, "compass": 7}
	for in, want := range map[string]string{
		"orbti":            "orbit",          // swapped
		"Björg":            "bjork",          // wrong
		"telefone":         "telephone",      // two
		"compas orchrad":   "compas orchard", // the first word is a part of a known one
		"compx":            "compass",        // still being typed
		"huna":             "luna",           // the more frequent of two
		"xyz":              "",               // too short to guess
		"orbit zzzzzzzzzz": "",
	} {
		if got := nearest(in, known); got != want {
			t.Errorf("nearest(%q) = %q, want %q", in, got, want)
		}
	}
}
