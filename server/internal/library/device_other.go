//go:build !linux

package library

import (
	"errors"
	"os"

	"github.com/moby/sys/mountinfo"
)

// sameDevice: the mount identity check of nas_mount roots needs Linux, like
// the server container (ADR 0054); elsewhere such a root is unavailable.
func sameDevice(*os.Root, *mountinfo.Info) error {
	return errors.New("mount identity checks need Linux")
}

// fileKey: no device and inode outside Linux; the walk then compares with
// os.SameFile.
func fileKey(os.FileInfo) (fileID, bool) { return fileID{}, false }
