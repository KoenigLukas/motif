// Package version holds the build information of the running binary.
//
// The build sets the variables with
//
//	-ldflags "-X github.com/KoenigLukas/motif/node-agent/internal/version.Version=v0.1.0 ..."
//
// (see the Taskfile). An unset value reads "dev" or "unknown".
package version

import "strings"

// Set by the linker.
var (
	// Version is the motif product version, for example "v0.1.0".
	Version = "dev"
	// Branch is the git branch the binary was built from.
	Branch = "unknown"
	// Commit is the git commit the binary was built from.
	Commit = "unknown"
	// Dirty is "true" when the working tree had uncommitted changes.
	Dirty = ""
)

// Line is the text of `motif-node version`:
// motif-node <version> (branch <branch>, commit <12 hex>[, dirty]).
func Line() string {
	return format(Version, Branch, Commit, Dirty)
}

func format(version, branch, commit, dirty string) string {
	if len(commit) > 12 {
		commit = commit[:12]
	}
	var b strings.Builder
	b.WriteString("motif-node " + version + " (branch " + branch + ", commit " + commit)
	if dirty == "true" {
		b.WriteString(", dirty")
	}
	b.WriteString(")")
	return b.String()
}
