//go:build unix

package systemd

import "syscall"

// prepareFD makes fd non-blocking and close-on-exec; it fails when fd is not
// open.
func prepareFD(fd int) error {
	if err := syscall.SetNonblock(fd, true); err != nil {
		return err
	}
	syscall.CloseOnExec(fd)
	return nil
}
