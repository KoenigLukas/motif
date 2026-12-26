//go:build unix

package bluetooth

import (
	"errors"
	"os"
	"syscall"

	"github.com/godbus/dbus/v5"
)

// pcm reads the PCM descriptor of PCM1.Open. The control descriptor stays
// open as long as the PCM: BlueALSA ends the stream when it closes.
type pcm struct {
	data *os.File
	ctl  *os.File
}

// newPCM takes ownership of the two received descriptors. They are made
// non-blocking so the Go runtime polls them: a Read waiting through a pause
// then ends when Close is called, instead of holding its thread forever.
func newPCM(data, ctl dbus.UnixFD) (*pcm, error) {
	for _, fd := range []dbus.UnixFD{data, ctl} {
		if err := syscall.SetNonblock(int(fd), true); err != nil {
			closeFDs([]dbus.UnixFD{data, ctl})
			return nil, err
		}
	}
	return &pcm{
		data: os.NewFile(uintptr(data), "bluealsa-pcm"), //nolint:gosec // a received descriptor is not negative
		ctl:  os.NewFile(uintptr(ctl), "bluealsa-ctl"),  //nolint:gosec // a received descriptor is not negative
	}, nil
}

// Read returns io.EOF when the phone disconnected (reconnect.json
// pcm_read_after_disconnect "eof").
func (p *pcm) Read(b []byte) (int, error) { return p.data.Read(b) }

// Close closes both descriptors.
func (p *pcm) Close() error {
	return errors.Join(p.data.Close(), p.ctl.Close())
}

func closeFDs(fds []dbus.UnixFD) {
	for _, fd := range fds {
		_ = syscall.Close(int(fd))
	}
}
