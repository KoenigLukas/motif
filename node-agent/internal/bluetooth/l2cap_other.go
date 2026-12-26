//go:build !linux

package bluetooth

import (
	"context"
	"errors"
	"net"
)

// The node is Linux; elsewhere the package builds but reaches no phone.
func dialL2CAP(context.Context, net.HardwareAddr, uint16, bool) (channel, error) {
	return nil, errors.New("bluetooth: L2CAP needs Linux")
}
