//go:build !linux

package library

import (
	"errors"
	"os"
)

// errNoStatfs: the free-space check needs Linux, like the server container;
// elsewhere an upload is not refused for lack of space up front.
var errNoStatfs = errors.New("free space checks need Linux")

func freeBytes(string) (uint64, error) { return 0, errNoStatfs }

// canWrite approximates access(W_OK) with the owner write bit of the
// directory, for development hosts only.
func canWrite(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0o200 == 0 {
		return os.ErrPermission
	}
	return nil
}
