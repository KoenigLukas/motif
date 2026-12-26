package library

import "syscall"

// freeBytes returns the bytes available to an unprivileged writer on the file
// system of dir (statfs).
func freeBytes(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil //nolint:gosec // block counts and sizes are never negative
}

// canWrite reports whether the calling process may create entries in dir,
// asked with access(W_OK): it creates nothing (ADR 0063 point 3). A read-only
// file system answers EROFS.
func canWrite(dir string) error {
	return syscall.Access(dir, 2) // W_OK
}
