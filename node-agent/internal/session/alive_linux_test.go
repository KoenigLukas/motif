package session

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/systemd"
	"github.com/KoenigLukas/motif/node-agent/internal/systemd/systemdtest"
)

// Verifies: NFR-AUDIO-006 (ADR 0069 point 8: while the authority expiry hangs
// with the manager's lock held, or does not run at all, the service watchdog
// gets no ping; the pings go on once the client is gone)
func TestWatchdogStopsWithExpiry(t *testing.T) {
	const ping = "WATCHDOG=1"
	h := newHarness(t)
	h.playing()
	client := h.run.handle(0)
	stuck := make(chan struct{})
	release := sync.OnceFunc(func() { close(stuck) })
	t.Cleanup(release) // before the harness closes the manager
	client.setBlock(stuck)

	sock := systemdtest.Listen(t)
	sd := systemd.Take([]string{sock.Env, "WATCHDOG_USEC=15000"})
	go sd.Watch(t.Context(), slog.New(slog.DiscardHandler), h.m.WatchdogWake(), h.m.AuthorityLeft)
	eventually(t, "pings while playing", func() bool { return sock.Count(ping) >= 2 })
	stopped := func(why string) {
		t.Helper()
		time.Sleep(50 * time.Millisecond) // a ping that was under way
		n := sock.Count(ping)
		time.Sleep(200 * time.Millisecond)
		if got := sock.Count(ping); got != n {
			t.Fatalf("%s: %d pings", why, got-n)
		}
	}

	// The deadline passes but the loop is not woken.
	h.clk.mu.Lock()
	h.clk.now = t0.Add(30 * time.Second)
	h.clk.mu.Unlock()
	stopped("the client runs past its authority")

	// The loop wakes and its kill hangs under the lock.
	h.clk.set(30 * time.Second)
	eventually(t, "the hanging kill", func() bool { return client.blockedKills() == 1 })
	stopped("the expiry hangs")

	n := sock.Count(ping)
	release()
	eventually(t, "pings after the client is gone", func() bool { return sock.Count(ping) >= n+2 })
}
