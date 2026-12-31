package metrics

import "syscall"

// disk returns the used and the whole space of the file system of dir.
func disk(dir string) (used, total int64) {
	var st syscall.Statfs_t
	if dir == "" || syscall.Statfs(dir, &st) != nil {
		return 0, 0
	}
	size := int64(st.Bsize) //nolint:unconvert // 32 bits on some systems
	// What root keeps for itself counts as used, as nobody else can fill it.
	return (int64(st.Blocks) - int64(st.Bavail)) * size, int64(st.Blocks) * size //nolint:gosec // block counts are far below 2^63
}
