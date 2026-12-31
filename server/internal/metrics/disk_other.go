//go:build !linux

package metrics

func disk(string) (used, total int64) { return 0, 0 }
