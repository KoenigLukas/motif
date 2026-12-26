//go:build !unix

package systemd

import "errors"

// The node is Linux; elsewhere the package builds but takes no descriptors.
func prepareFD(int) error { return errors.New("systemd: needs a Unix system") }
