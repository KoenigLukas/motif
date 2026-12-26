//go:build !unix

package bluetooth

import (
	"errors"
	"io"

	"github.com/godbus/dbus/v5"
)

// The node is Linux; elsewhere the package builds but cannot read a PCM.
func newPCM(_, _ dbus.UnixFD) (io.ReadCloser, error) {
	return nil, errors.New("bluetooth: PCM descriptors need a Unix system")
}

func closeFDs([]dbus.UnixFD) {}
