//go:build unix

package bluetooth

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"

	"github.com/godbus/dbus/v5"
)

// pipes stands in for BlueALSA's descriptors: PCM1.Open hands over the read
// ends (transport.json open_out_sig "hh"); the test writes the samples.
type pipes struct {
	mu      sync.Mutex
	writers []*os.File
	single  bool // answer with one descriptor only
}

func (p *pipes) open(dbus.ObjectPath) ([]any, error) {
	var out []any
	n := 2
	if p.single {
		n = 1
	}
	for range n {
		var fds [2]int
		if err := syscall.Pipe(fds[:]); err != nil {
			return nil, err
		}
		p.mu.Lock()
		p.writers = append(p.writers, os.NewFile(uintptr(fds[1]), "w"))
		p.mu.Unlock()
		out = append(out, dbus.UnixFD(fds[0])) //nolint:gosec // a pipe descriptor fits an int32
	}
	return out, nil
}

func (p *pipes) pcm(t *testing.T) *os.File {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.writers) == 0 {
		t.Fatal("PCM not opened")
	}
	return p.writers[0]
}

func (p *pipes) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.writers {
		_ = w.Close()
	}
}

func withPipes(t *testing.T, f *fakeBus) *pipes {
	t.Helper()
	p := &pipes{}
	f.mu.Lock()
	f.open = p.open
	f.mu.Unlock()
	t.Cleanup(p.closeAll)
	return p
}

// Verifies: FR-AUDIO-001, ADR 0077 point 5 (the PCM of the recorded
// transport opens as S16_LE stereo at 44.1 kHz, delivers the samples and
// ends with EOF at the disconnect; reconnect.json pcm_read_after_disconnect).
func TestOpenPCM(t *testing.T) {
	f, c, _ := connectedPeer(t, fastTiming())
	p := withPipes(t, f)
	rc, format, err := c.OpenPCM(context.Background())
	if err != nil {
		t.Fatalf("OpenPCM: %v", err)
	}
	defer rc.Close()
	if format != (Format{Rate: 44100, Channels: 2, SampleFormat: "s16le"}) {
		t.Errorf("format %+v", format)
	}
	w := p.pcm(t)
	if _, err := w.Write([]byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	n, err := rc.Read(buf)
	if err != nil || n != 4 {
		t.Fatalf("read %d, %v", n, err)
	}
	_ = w.Close()
	if _, err := rc.Read(buf); !errors.Is(err, io.EOF) {
		t.Errorf("read after the disconnect: %v, want EOF", err)
	}
}

// Verifies: ADR 0077 point 5 (only a capture PCM of S16_LE stereo at 44.1
// or 48 kHz is accepted; transport.json pcm_values).
func TestOpenPCMFormat(t *testing.T) {
	pcmPath := dbus.ObjectPath("/org/bluealsa/hci0/dev_11_22_33_44_55_66/a2dpsnk/source")
	cases := []struct {
		name   string
		change []any
		ok     bool
		rate   int
	}{
		{"recorded", nil, true, 44100},
		{"48 kHz", []any{"Sampling", uint32(48000)}, true, 48000},
		{"mono", []any{"Channels", uint8(1)}, false, 0},
		{"16 kHz", []any{"Sampling", uint32(16000)}, false, 0},
		{"other sample format", []any{"Format", uint16(0x0108)}, false, 0},
		{"playback PCM", []any{"Mode", "sink"}, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c, _ := connectedPeer(t, fastTiming())
			withPipes(t, f)
			if tc.change != nil {
				f.emit(propsChanged(pcmPath, pcmIface, tc.change...))
				// The change goes through the signal loop first.
				waitFor(t, "the change applied", func() bool {
					c.mu.Lock()
					defer c.mu.Unlock()
					v, _ := c.objs.prop(pcmPath, pcmIface, tc.change[0].(string))
					return v == tc.change[1]
				})
			}
			rc, format, err := c.OpenPCM(context.Background())
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
				_ = rc.Close()
				if format.Rate != tc.rate {
					t.Errorf("rate %d", format.Rate)
				}
				return
			}
			var fe *FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("OpenPCM: %v, want a FormatError", err)
			}
			if f.called(pcmIface+".Open") != 0 {
				t.Error("an unsupported PCM was opened")
			}
		})
	}
}
