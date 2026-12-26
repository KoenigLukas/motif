//go:build unix

package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func systemOwners() owners {
	return owners{
		current: os.Geteuid,
		of: func(st fs.FileInfo) (int, bool) {
			s, ok := st.Sys().(*syscall.Stat_t)
			if !ok {
				return 0, false
			}
			return int(s.Uid), true
		},
	}
}

// tryLock takes an exclusive flock without waiting. flock locks belong to
// the open file, so a second Lock in the same process is refused too.
func tryLock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits in int
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	if err != nil {
		return fmt.Errorf("state lock: %w", err)
	}
	return nil
}

func unlockFile(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) //nolint:gosec // a file descriptor fits in int
}
