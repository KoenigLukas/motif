package bluetooth

import (
	"context"
	"errors"

	"github.com/godbus/dbus/v5"
)

// Bus is the part of the system bus the controller uses. SystemBus is the
// real one; the tests use a fake that replays the contact recordings.
type Bus interface {
	// Call calls method (interface and member, "org.bluez.Device1.Connect")
	// on path of dest and returns the reply body, bounded by ctx. A D-Bus
	// error is returned as a dbus.Error.
	Call(ctx context.Context, dest string, path dbus.ObjectPath, method string, args ...any) ([]any, error)
	// Subscribe delivers the signals of org.bluez and org.bluealsa, and
	// the bus daemon's NameOwnerChanged of both names, until cancel is
	// called. The channel may carry other signals too (godbus hands every
	// signal of the connection to every channel, and any local process may
	// send a signal to the agent's unique name); the controller drops every
	// signal whose sender is not the current owner of one of the names.
	Subscribe() (signals <-chan *dbus.Signal, cancel func(), err error)
	// Export makes the exported methods of v callable as iface on path;
	// a nil v removes it. Each incoming call runs in its own goroutine
	// (godbus does so), so a call that waits blocks no other.
	Export(v any, path dbus.ObjectPath, iface string) error
}

// SystemBus is the Bus of a system bus connection.
type SystemBus struct {
	conn *dbus.Conn
}

// ConnectSystemBus connects to the system bus. The agent's user needs the
// D-Bus policy of org.bluez and org.bluealsa (privilege.json dbus_access).
func ConnectSystemBus() (*SystemBus, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	if !conn.SupportsUnixFDs() {
		_ = conn.Close()
		// PCM1.Open hands its PCM over as a file descriptor.
		return nil, errors.New("bluetooth: the system bus connection cannot pass file descriptors")
	}
	return &SystemBus{conn: conn}, nil
}

// Close closes the connection.
func (b *SystemBus) Close() error { return b.conn.Close() }

// Call implements Bus.
func (b *SystemBus) Call(ctx context.Context, dest string, path dbus.ObjectPath, method string, args ...any) ([]any, error) {
	c := b.conn.Object(dest, path).CallWithContext(ctx, method, 0, args...)
	if c.Err != nil {
		return nil, c.Err
	}
	return c.Body, nil
}

// Subscribe implements Bus.
func (b *SystemBus) Subscribe() (<-chan *dbus.Signal, func(), error) {
	// Buffered: godbus delivers into a full channel from extra goroutines,
	// which could reorder signals; a burst at connect is about 30 signals.
	ch := make(chan *dbus.Signal, 256)
	b.conn.Signal(ch)
	var rules [][]dbus.MatchOption
	for _, name := range []string{bluezName, alsaName} {
		rules = append(rules, []dbus.MatchOption{dbus.WithMatchSender(name)})
		rules = append(rules, []dbus.MatchOption{
			dbus.WithMatchSender(busName), dbus.WithMatchObjectPath(busPath),
			dbus.WithMatchInterface(busName), dbus.WithMatchMember("NameOwnerChanged"),
			dbus.WithMatchArg(0, name),
		})
	}
	var added [][]dbus.MatchOption
	for _, opts := range rules {
		if err := b.conn.AddMatchSignal(opts...); err != nil {
			for _, o := range added {
				_ = b.conn.RemoveMatchSignal(o...)
			}
			b.conn.RemoveSignal(ch)
			return nil, nil, err
		}
		added = append(added, opts)
	}
	cancel := func() {
		for _, o := range added {
			_ = b.conn.RemoveMatchSignal(o...)
		}
		b.conn.RemoveSignal(ch)
	}
	return ch, cancel, nil
}

// Export implements Bus.
func (b *SystemBus) Export(v any, path dbus.ObjectPath, iface string) error {
	return b.conn.Export(v, path, iface)
}
