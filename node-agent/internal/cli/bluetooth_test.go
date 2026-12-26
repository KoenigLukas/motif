package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
)

type probeBus struct {
	err   error
	calls []string
}

func (b *probeBus) Call(_ context.Context, dest string, path dbus.ObjectPath, method string, _ ...any) ([]any, error) {
	b.calls = append(b.calls, dest+" "+string(path)+" "+method)
	if b.err != nil {
		return nil, b.err
	}
	return []any{dbus.MakeVariant(false)}, nil
}

func (b *probeBus) Subscribe() (<-chan *dbus.Signal, func(), error) { return nil, func() {}, nil }

func (b *probeBus) Export(any, dbus.ObjectPath, string) error { return nil }

var _ bluetooth.Bus = (*probeBus)(nil)

// Verifies: FR-AUDIO-002 (ADR 0077): the capture role is offered only when
// bluetoothd answers for adapter hci0, which it does while the radio is
// blocked; a missing adapter or bluetoothd keeps role_unsupported.
func TestAdapterPresent(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"adapter present", nil, true},
		{"no adapter", dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}, false},
		{"no bluetoothd", errors.New("name has no owner"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := &probeBus{err: tc.err}
			if got := adapterPresent(context.Background(), bus, adapterProbe); got != tc.want {
				t.Fatalf("present %v, want %v", got, tc.want)
			}
			if len(bus.calls) != 1 || bus.calls[0] != "org.bluez /org/bluez/hci0 org.freedesktop.DBus.Properties.Get" {
				t.Fatalf("calls %v", bus.calls)
			}
		})
	}
}
