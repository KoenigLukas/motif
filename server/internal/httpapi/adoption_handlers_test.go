package httpapi

import "testing"

// Verifies: FR-DISC-002 (the entered code is read case-insensitively, with
// or without the hyphen, with Crockford look-alikes; anything else is not a
// code)
func TestNormalizePairingCode(t *testing.T) {
	for typed, want := range map[string]string{
		"7KQ2-M9XD": "7KQ2-M9XD", "7kq2m9xd": "7KQ2-M9XD", " 7kq2 m9xd ": "7KQ2-M9XD",
		"7kq2-m9xd": "7KQ2-M9XD", "OILO-0110": "0110-0110", "7KQ2M-9XD": "7KQ2-M9XD",
	} {
		if got, ok := normalizePairingCode(typed); !ok || got != want {
			t.Errorf("normalizePairingCode(%q) = %q, %v, want %q", typed, got, ok, want)
		}
	}
	for _, typed := range []string{"", "7KQ2-M9X", "7KQ2-M9XDD", "UUUU-UUUU", "7KQ2-M9X!", "7KQ2‑M9XD"} {
		if got, ok := normalizePairingCode(typed); ok {
			t.Errorf("normalizePairingCode(%q) = %q, want a refusal", typed, got)
		}
	}
	// Every code newPairingCode issues is its own canonical form.
	for range 100 {
		c, err := newPairingCode(nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := normalizePairingCode(c); !ok || got != c {
			t.Errorf("normalizePairingCode(%q) = %q, %v", c, got, ok)
		}
	}
}
