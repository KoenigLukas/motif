package cli

import (
	"bytes"
	"context"
	"net"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/systemd/systemdtest"
)

// Verifies: NFR-OPS-001, NFR-AUDIO-006 (run tells systemd READY=1 once the
// Node API listens, and never when it cannot listen; it pings the watchdog
// and says STOPPING=1 on shutdown)
func TestRunNotifiesSystemd(t *testing.T) {
	for _, portTaken := range []bool{false, true} {
		t.Run("port taken "+strconv.FormatBool(portTaken), func(t *testing.T) {
			n := newNode(t)
			id, err := identity.Generate()
			if err == nil {
				err = id.Save(n.state)
			}
			if err != nil {
				t.Fatal(err)
			}
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(n.port))
			if portTaken {
				ln, err := net.Listen("tcp", addr)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = ln.Close() }()
			}
			sock := systemdtest.Listen(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out syncBuffer
			var errb bytes.Buffer
			done := make(chan int, 1)
			go func() {
				done <- Run(ctx, []string{"run", "-config", n.cfg}, []string{sock.Env, "WATCHDOG_USEC=30000"}, &out, &errb)
			}()
			want := ExitFailure
			if !portTaken {
				want = ExitOK
				waitUntil(t, "READY=1", func() bool { return sock.Count("READY=1") == 1 })
				c, err := net.Dial("tcp", addr)
				if err != nil {
					t.Fatalf("ready without a listener: %v", err)
				}
				_ = c.Close()
				waitUntil(t, "watchdog pings", func() bool { return sock.Count("WATCHDOG=1") >= 2 })
				cancel()
			}
			select {
			case code := <-done:
				if code != want {
					t.Fatalf("exit %d, want %d: %s", code, want, errb.String())
				}
			case <-time.After(10 * time.Second):
				t.Fatal("run did not stop")
			}
			if portTaken {
				if m := sock.Messages(); len(m) != 0 {
					t.Fatalf("messages %v", m)
				}
				return
			}
			waitUntil(t, "STOPPING=1", func() bool { return slices.Contains(sock.Messages(), "STOPPING=1") })
			if m := sock.Messages(); m[0] != "READY=1" {
				t.Fatalf("messages %v", m)
			}
		})
	}
}
