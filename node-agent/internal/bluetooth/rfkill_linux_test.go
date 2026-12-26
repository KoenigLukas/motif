package bluetooth

import (
	"context"
	"errors"
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/systemd"
)

// Verifies: FR-AUDIO-008, FR-AUDIO-002 (ADR 0077 point 1, ADR 0121: the radio
// is switched with one CHANGE_ALL event for Bluetooth on the passed
// descriptor, after the queued events were read; without a descriptor it
// fails with ErrNoRfkill)
func TestFDRfkill(t *testing.T) {
	// A socket pair that keeps records apart, as /dev/rfkill does.
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	kernel := fds[1]
	defer func() { _ = syscall.Close(kernel) }()
	f := os.NewFile(uintptr(fds[0]), "rfkill")
	defer func() { _ = f.Close() }()
	rf := &FDRfkill{f: f}
	for _, tc := range []struct {
		name string
		call func(context.Context) error
		want []byte
	}{
		{"block", rf.Block, []byte{0, 0, 0, 0, 2, 3, 1, 0}},
		{"unblock", rf.Unblock, []byte{0, 0, 0, 0, 2, 3, 0, 0}},
	} {
		for range 3 {
			if _, err := syscall.Write(kernel, make([]byte, rfkillEventSize)); err != nil {
				t.Fatal(err)
			}
		}
		if err := tc.call(t.Context()); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got := make([]byte, 64)
		n, err := syscall.Read(kernel, got)
		if err != nil || !slices.Equal(got[:n], tc.want) {
			t.Fatalf("%s: wrote %v (%v), want %v", tc.name, got[:max(n, 0)], err, tc.want)
		}
		if _, err := syscall.Read(fds[0], got); !errors.Is(err, syscall.EAGAIN) {
			t.Fatalf("%s: queued events left: %v", tc.name, err)
		}
	}
	none := NewFDRfkill(systemd.Take(nil))
	if err := none.Block(t.Context()); !errors.Is(err, ErrNoRfkill) {
		t.Fatalf("Block without a descriptor: %v", err)
	}
	if err := none.Unblock(t.Context()); !errors.Is(err, ErrNoRfkill) {
		t.Fatalf("Unblock without a descriptor: %v", err)
	}
}

// Verifies: FR-AUDIO-008 (the Pi's side of hardware/rfkill_contact_test.go,
// which builds this test binary for the Pi and runs it under systemd-run:
// one switch of the real radio with the agent's own code)
func TestRfkillProbe(t *testing.T) {
	rf := NewFDRfkill(systemd.Take(os.Environ()))
	var err error
	switch verb := os.Getenv("MOTIF_RFKILL_PROBE"); verb {
	case "":
		t.Skip("runs on the lab Pi only")
	case "block":
		err = rf.Block(t.Context())
	case "unblock":
		err = rf.Unblock(t.Context())
	default:
		t.Fatalf("MOTIF_RFKILL_PROBE=%q", verb)
	}
	if err != nil {
		t.Fatal(err)
	}
}
