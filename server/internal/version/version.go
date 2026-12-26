// Package version holds the motif product version of the running binary.
//
// The release build sets Version from the git tag (ADR 0020) and the build
// tasks set Branch, Commit and Dirty from the working tree (FEAT-007, ADR 0025)
// with
//
//	-ldflags "-X github.com/KoenigLukas/motif/server/internal/version.Version=vX.Y.Z
//	          -X .../version.Branch=main -X .../version.Commit=0123456789ab -X .../version.Dirty=false"
//
// Development builds report "dev". Where the ldflags did not set Commit, it
// and Dirty fall back to the build information Go embeds (vcs.revision,
// vcs.modified); anything still unknown prints "unknown".
package version

import (
	"runtime/debug"
	"strings"
)

// Version is the motif product version, for example "v0.1.0".
var Version = "dev"

// Branch, Commit and Dirty describe the working tree the binary was built
// from. Empty or "unknown" means not known at build time. Dirty is "true" or
// "false".
var (
	Branch = ""
	Commit = ""
	Dirty  = ""
)

const unknown = "unknown"

// Build is the source tree a binary was built from.
type Build struct {
	Branch string
	Commit string // at most 12 characters, or "unknown"
	Dirty  bool
}

// Current returns the build information of this binary.
func Current() Build {
	var settings []debug.BuildSetting
	if info, ok := debug.ReadBuildInfo(); ok {
		settings = info.Settings
	}
	return resolve(Branch, Commit, Dirty, settings)
}

func resolve(branch, commit, dirty string, settings []debug.BuildSetting) Build {
	vcs := func(key string) string {
		for _, s := range settings {
			if s.Key == key {
				return s.Value
			}
		}
		return ""
	}
	known := func(s string) bool { return s != "" && s != unknown }
	if !known(commit) {
		commit = vcs("vcs.revision")
		dirty = vcs("vcs.modified")
	}
	if !known(commit) {
		commit = unknown
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	if !known(branch) || branch == "HEAD" { // a detached HEAD has no branch
		branch = unknown
	}
	return Build{Branch: branch, Commit: commit, Dirty: strings.EqualFold(dirty, "true")}
}

// String is the second line of the version output, for example
// "commit 0123456789ab (branch main) +dirty".
func (b Build) String() string {
	s := "commit " + b.Commit + " (branch " + b.Branch + ")"
	if b.Dirty {
		s += " +dirty"
	}
	return s
}
