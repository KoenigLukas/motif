package envvar

import "testing"

// Verifies: NFR-SYS-003 (the load run and the stack control read their settings with a default)
func TestOr(t *testing.T) {
	t.Setenv("MOTIF_ENV_TEST", "")
	if got := Or("MOTIF_ENV_TEST", "def"); got != "def" {
		t.Fatalf("Or on an empty variable = %q, want def", got)
	}
	t.Setenv("MOTIF_ENV_TEST", "set")
	if got := Or("MOTIF_ENV_TEST", "def"); got != "set" {
		t.Fatalf("Or on a set variable = %q, want set", got)
	}
}
