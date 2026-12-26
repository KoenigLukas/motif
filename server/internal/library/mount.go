package library

import (
	"fmt"
	"path/filepath"

	"github.com/moby/sys/mountinfo"
)

// MountLister returns the mount table entries whose mount point is exactly
// mountpoint, in mount table order (the last one is the visible, topmost
// mount). Tests inject a fake; SystemMounts reads /proc/self/mountinfo.
type MountLister func(mountpoint string) ([]*mountinfo.Info, error)

// SystemMounts reads the entries for mountpoint from /proc/self/mountinfo
// (Linux only, like the server container; ADR 0054).
func SystemMounts(mountpoint string) ([]*mountinfo.Info, error) {
	return mountinfo.GetMounts(func(i *mountinfo.Info) (skip, stop bool) {
		return i.Mountpoint != mountpoint, false
	})
}

// checkMount verifies the mount identity of a nas_mount root
// (FR-AUDIO-015): the root must be a mount point whose topmost mount has
// the expected source. Otherwise the root is unavailable and nothing below
// the mount point is read, so a vanished share never exposes the local
// directory underneath. It returns the checked mount, whose device open
// then compares with the opened directory. It runs inside bounded.
func (r *Root) checkMount() (*mountinfo.Info, error) {
	infos, err := r.mounts(r.path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the mount table: %w", ErrUnavailable, err)
	}
	if len(infos) == 0 {
		// The configured path may lead to the mount point through a symlink;
		// the mount table names the resolved path.
		if resolved, rerr := filepath.EvalSymlinks(r.path); rerr == nil && resolved != r.path {
			if infos, err = r.mounts(resolved); err != nil {
				return nil, fmt.Errorf("%w: cannot read the mount table: %w", ErrUnavailable, err)
			}
		}
	}
	if len(infos) == 0 {
		return nil, fmt.Errorf("%w: %s is not a mount point", ErrUnavailable, r.path)
	}
	top := infos[len(infos)-1]
	if top.Source != r.source {
		return nil, fmt.Errorf("%w: %s is mounted from %q, expected %q", ErrUnavailable, r.path, top.Source, r.source)
	}
	return top, nil
}
