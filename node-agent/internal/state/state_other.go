//go:build !unix

package state

import (
	"errors"
	"io/fs"
	"os"
)

// The agent runs on Linux only; elsewhere the package compiles, without the
// owner check and without the lock.

func systemOwners() owners {
	return owners{current: func() int { return -1 }, of: func(fs.FileInfo) (int, bool) { return 0, false }}
}

func tryLock(*os.File) error { return errors.New("state lock: needs a unix system") }

func unlockFile(*os.File) {}
