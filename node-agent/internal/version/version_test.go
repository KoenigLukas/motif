package version

import "testing"

// Verifies: CON-OPS-006 (the binary reports its version, branch and commit)
func TestFormat(t *testing.T) {
	cases := []struct {
		name, version, branch, commit, dirty, want string
	}{
		{"unset", "dev", "unknown", "unknown", "", "motif-node dev (branch unknown, commit unknown)"},
		{"clean", "v0.1.0", "main", "0123456789abcdef", "false", "motif-node v0.1.0 (branch main, commit 0123456789ab)"},
		{"dirty", "dev", "claude/x", "0123456789ab", "true", "motif-node dev (branch claude/x, commit 0123456789ab, dirty)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := format(c.version, c.branch, c.commit, c.dirty); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
