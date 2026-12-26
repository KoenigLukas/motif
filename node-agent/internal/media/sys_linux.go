//go:build linux

package media

import (
	"syscall"
)

// sysProcAttr makes the kernel kill snapclient with SIGKILL when the agent
// dies, so no orphan keeps the sound card open (ADR 0076 point 2).
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
