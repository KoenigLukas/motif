package main

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// Verifies: CON-OPS-006
func TestPackageVersion(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 5, 7, 0, time.FixedZone("CET", 3600))
	const dev = "+dev.20261222080507.g0123456789ab"
	for _, tc := range []struct {
		name           string
		merged, atHead []string
		dirty          bool
		want           string
	}{
		{"release tag", []string{"v1.2.3"}, []string{"v1.2.3"}, false, "1.2.3"},
		{"candidate tag", []string{"v1.2.3-rc.4"}, []string{"v1.2.3-rc.4"}, false, "1.2.3~rc.4"},
		{"after a tag", []string{"v1.2.3"}, nil, false, "1.2.3" + dev},
		{"after a candidate", []string{"v1.2.3-rc.1"}, nil, false, "1.2.3~rc.1" + dev},
		{"highest number, not highest text", []string{"v1.9.0", "v1.10.0", "v1.2.0"}, nil, false, "1.10.0" + dev},
		{"final beats its candidates", []string{"v1.0.0-rc.10", "v1.0.0", "v1.0.0-rc.2"}, []string{"v1.0.0"}, false, "1.0.0"},
		{"candidate ten beats two", []string{"v1.0.0-rc.2", "v1.0.0-rc.10"}, []string{"v1.0.0-rc.10"}, false, "1.0.0~rc.10"},
		{"no tag", nil, nil, false, "0.0.0" + dev},
		{"other tags are not releases", []string{"v1", "v1.2.3-beta", "vnext"}, []string{"v1"}, false, "0.0.0" + dev},
		{"modified tag", []string{"v1.2.3"}, []string{"v1.2.3"}, true, "1.2.3" + dev + ".dirty"},
		{"modified after a tag", []string{"v1.2.3"}, nil, true, "1.2.3" + dev + ".dirty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := packageVersion(commit{merged: tc.merged, atHead: tc.atHead, time: at, sha: "0123456789ab", dirty: tc.dirty})
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Verifies: CON-OPS-006
func TestOverrideReplacesGit(t *testing.T) {
	broken := func() (commit, error) { return commit{}, errors.New("no repository") }
	for _, tc := range []struct {
		override, want string
		status         int
	}{
		{"2.0.0~rc.1", "2.0.0~rc.1\n", 0},
		{"v2.0.0", "", 1},
		{"2.0.0; rm -rf /", "", 1},
		{"", "", 1},
	} {
		var out strings.Builder
		if status := run(tc.override, broken, &out, io.Discard); status != tc.status || out.String() != tc.want {
			t.Errorf("override %q: status %d, output %q", tc.override, status, out.String())
		}
	}
}
