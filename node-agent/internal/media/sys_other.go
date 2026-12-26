//go:build !linux

package media

import "syscall"

// sysProcAttr has no parent-death signal off Linux; the node runs on Linux
// only and this stub lets the package compile elsewhere.
func sysProcAttr() *syscall.SysProcAttr { return nil }
