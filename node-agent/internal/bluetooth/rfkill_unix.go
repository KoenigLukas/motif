//go:build unix

package bluetooth

import (
	"errors"
	"os"
	"syscall"
)

// drainEvents reads the events queued on f, a non-blocking descriptor, and never
// waits for one.
func drainEvents(f *os.File) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var rerr error
	err = rc.Read(func(fd uintptr) bool {
		var ev [rfkillEventSize]byte
		for {
			n, err := syscall.Read(int(fd), ev[:]) //nolint:gosec // a descriptor fits an int
			switch {
			case errors.Is(err, syscall.EINTR):
			case errors.Is(err, syscall.EAGAIN):
				return true
			case err != nil:
				rerr = err
				return true
			case n == 0:
				return true
			}
		}
	})
	return errors.Join(err, rerr)
}
