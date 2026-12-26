//go:build unix

package decoder

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// pairClient returns a client whose helper is serve on the other end of a
// socket pair; serve gets the connection after the request was read.
func pairClient(t *testing.T, idle time.Duration, serve func(helper *net.UnixConn)) (*Client, *os.File) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "pair")
		defer func() { _ = f.Close() }()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		return c.(*net.UnixConn)
	}
	client, helper := conn(fds[0]), conn(fds[1])
	t.Cleanup(func() { _ = helper.Close() })
	go func() {
		buf := make([]byte, 256)
		oob := make([]byte, 64)
		_, oobn, _, _, err := helper.ReadMsgUnix(buf, oob)
		if err != nil {
			return
		}
		if fds, err := parseRights(oob[:oobn]); err == nil {
			for _, fd := range fds {
				_ = syscall.Close(fd)
			}
		}
		serve(helper)
	}()
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return &Client{
		FirstPCMTimeout: 5 * time.Second,
		IdleTimeout:     idle,
		Dial:            func(context.Context) (net.Conn, error) { return client, nil },
	}, f
}

func analysisJSON(durationMs string) []byte {
	return []byte(`{"format":"flac","codec":"flac","sampleRate":48000,"channels":2,"bitsPerSample":16` +
		durationMs + `}`)
}

// Verifies: FR-AUDIO-022 (review D-5: the client drops a duration it cannot
// trust, so nothing is shown or clamped at a nonsensical one).
func TestClientDropsImplausibleDuration(t *testing.T) {
	for _, tt := range []struct {
		name string
		json string
		want int64 // -1: nil
	}{
		{"absent", ``, -1},
		{"negative", `,"durationMs":-5`, -1},
		{"zero", `,"durationMs":0`, -1},
		{"over a day", `,"durationMs":86400001`, -1},
		{"a day", `,"durationMs":86400000`, 86400000},
		{"plain", `,"durationMs":2500`, 2500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, f := pairClient(t, 0, func(h *net.UnixConn) {
				_ = writeFrame(h, frameAnalysis, analysisJSON(tt.json))
				_ = writeFrame(h, framePCM, make([]byte, 8))
				payload, _ := json.Marshal(trailer{ExitOK: true})
				_ = writeFrame(h, frameTrailer, payload)
			})
			s, err := c.Open(t.Context(), f, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			got := s.Analysis().DurationMs
			switch {
			case tt.want < 0 && got != nil:
				t.Errorf("DurationMs = %d, want nil", *got)
			case tt.want >= 0 && (got == nil || *got != tt.want):
				t.Errorf("DurationMs = %v, want %d", got, tt.want)
			}
		})
	}
}
