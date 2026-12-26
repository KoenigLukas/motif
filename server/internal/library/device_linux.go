package library

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/moby/sys/mountinfo"
)

// sameDevice reports an error unless the opened root directory lies on the
// device of mount (its major:minor in mountinfo). It ties the mount check
// to what os.OpenRoot opened: if the share was unmounted in between, the
// directory is the local one underneath, on another device.
func sameDevice(root *os.Root, mount *mountinfo.Info) error {
	fi, err := root.Stat(".")
	if err != nil {
		return fmt.Errorf("cannot stat the opened root: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("no device number for the opened root")
	}
	major, minor := devNumbers(st.Dev)
	if major != uint64(mount.Major) || minor != uint64(mount.Minor) { //nolint:gosec // device numbers are never negative
		return fmt.Errorf("opened directory is on device %d:%d, the mount on %d:%d", major, minor, mount.Major, mount.Minor)
	}
	return nil
}

// fileKey is the identity of a file (device and inode), so a walk tells a
// folder it reached before in O(1); false when the platform gives none.
func fileKey(fi os.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{dev: st.Dev, ino: st.Ino}, true
}

// devNumbers splits a Linux device number into major and minor, like
// glibc's gnu_dev_major and gnu_dev_minor.
func devNumbers(dev uint64) (major, minor uint64) {
	major = (dev>>8)&0xfff | (dev>>32)&0xfffff000
	minor = dev&0xff | (dev>>12)&0xffffff00
	return major, minor
}
