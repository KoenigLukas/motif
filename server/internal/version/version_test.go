package version

import (
	"runtime/debug"
	"testing"
)

// Verifies: FEAT-007
func TestResolve(t *testing.T) {
	vcs := []debug.BuildSetting{{Key: "vcs.revision", Value: "0123456789abcdef0123"}, {Key: "vcs.modified", Value: "true"}}
	tests := []struct {
		name                  string
		branch, commit, dirty string
		settings              []debug.BuildSetting
		want                  string
	}{
		{"ldflags", "main", "0123456789abcdef", "false", vcs, "commit 0123456789ab (branch main)"},
		{"ldflags dirty", "feat", "aaaaaaaaaaaa", "true", nil, "commit aaaaaaaaaaaa (branch feat) +dirty"},
		{"embedded build info", "main", "", "", vcs, "commit 0123456789ab (branch main) +dirty"},
		{"unknown ldflags use embedded", "x", "unknown", "unknown", vcs, "commit 0123456789ab (branch x) +dirty"},
		{"nothing known", "", "", "", nil, "commit unknown (branch unknown)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolve(tt.branch, tt.commit, tt.dirty, tt.settings).String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
