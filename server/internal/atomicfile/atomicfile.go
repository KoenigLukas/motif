// Package atomicfile writes files so that a crash leaves the old content or
// the new one, never a part.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// WriteFile writes path, mode 0600, through a temporary file beside it.
// pattern names that file (os.CreateTemp). A failed write removes it and
// leaves an existing file at path untouched.
func WriteFile(path, pattern string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Sync(), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return SyncDir(filepath.Dir(path))
}

// SyncDir makes the names in a folder survive a loss of power, where the file
// system can do that: Windows and some network shares cannot sync a folder.
func SyncDir(path string) error {
	d, err := os.Open(path) // #nosec G304 -- a folder the caller owns.
	if err != nil {
		return err
	}
	err = d.Sync()
	if runtime.GOOS == "windows" || errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		err = nil
	}
	return errors.Join(err, d.Close())
}
