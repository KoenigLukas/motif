package library

import "path/filepath"

// systemRoots are the host folders no library root may be or lie under,
// whatever the configuration (audit 2026-12-13 F-11, OD-5c): runtime state
// and the server's secrets (/run, /run/secrets), the kernel's views (/proc,
// /sys), the system configuration (/etc) and the device nodes (/dev).
var systemRoots = []string{"/run", "/run/secrets", "/proc", "/sys", "/etc", "/dev"}

// RefusedRoots is the fixed refusal list of library roots: the system
// folders above and the server's own folders (speaker logs, the audio
// pipeline's run folder). A root equal to or under a system folder is
// refused; for an own folder also a root that contains it, so a parent such
// as /srv/motif cannot expose /srv/motif/speaker-logs. Parents of the system
// folders are not refused here: the only one, /, overlaps the data root
// (DataRoot.Overlaps). The zero value refuses the system folders only.
//
// The library data root is not in it: server-created libraries live there,
// and DataRoot.Overlaps already refuses a typed root in it.
type RefusedRoots struct {
	extra []string
}

// NewRefusedRoots returns the refusal list with the server's own folders
// added. Empty and relative entries are ignored, and so is /, which would
// refuse every root (a decoder socket directly in /, for example).
func NewRefusedRoots(own ...string) RefusedRoots {
	var g RefusedRoots
	for _, p := range own {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		if c := filepath.Clean(p); c != string(filepath.Separator) {
			g.extra = append(g.extra, c)
		}
	}
	return g
}

// Refuses reports whether p, an absolute path, is equal to or lies under a
// refused folder, or contains one of the server's own folders. It compares the cleaned path, and again with the symlinks
// of its longest existing prefix resolved, so a symlink into /etc is refused
// too; the refused folders are compared resolved as well. A relative p is
// refused (a library root is always absolute).
func (g RefusedRoots) Refuses(p string) bool {
	if !filepath.IsAbs(p) {
		return true
	}
	clean := filepath.Clean(p)
	resolved := resolveSymlinks(clean)
	for _, r := range systemRoots {
		for _, base := range []string{r, resolveSymlinks(r)} {
			if within(base, clean) || within(base, resolved) {
				return true
			}
		}
	}
	for _, r := range g.extra {
		for _, base := range []string{r, resolveSymlinks(r)} {
			for _, q := range []string{clean, resolved} {
				if within(base, q) || within(q, base) {
					return true
				}
			}
		}
	}
	return false
}
