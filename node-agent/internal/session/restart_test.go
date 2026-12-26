package session

import (
	"errors"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// restart closes the manager and starts a new one on the same runner,
// server and saved settings, as an agent restart does.
func (h *harness) restart() {
	h.t.Helper()
	h.m.Close()
	h.m = New(Config{
		Runner: h.run, Authority: h.auth, Volumes: h.vol, Clock: h.clk,
		Credential: func() string { return testCredential },
	})
	h.m.onRenewed = func() { h.renewed.Add(1) }
	h.t.Cleanup(h.m.Close)
}

// clearedEvents returns the local_session_cleared attempts, in order.
func (h *harness) clearedEvents() []eventRec {
	var out []eventRec
	for _, e := range h.auth.attempts() {
		if e.ev.Type == controlclient.EventLocalSessionCleared {
			out = append(out, e)
		}
	}
	return out
}

// Verifies: NFR-PLAY-001, NFR-AUDIO-006 (no session survives a restart: the
// new agent is idle; a prepare for the original session stays muted, with
// no media client, until a grant, which starts the client at the request's
// level; ADR 0078 point 8)
func TestRestartStartsIdleAndRejoinsMuted(t *testing.T) {
	h := newHarness(t)
	b := h.playing()
	h.restart()
	if st := h.m.Status(); st.Local != nil || st.Volume != 40 || h.m.Holds() {
		t.Fatalf("after restart %+v", st)
	}
	if h.run.starts() != 1 {
		t.Fatalf("starts %d", h.run.starts())
	}
	b.Incarnation = 2
	req := h.request(b)
	req.Volume = 70
	if _, err := h.m.Prepare(req); err != nil {
		t.Fatal(err)
	}
	c := h.nextRenew()
	h.answer(c, renewReply{err: errors.New("network unreachable")})
	h.clk.set(time.Second)
	c = h.nextRenew()
	if h.run.starts() != 1 || h.state() != nodeapi.Prepared {
		t.Fatalf("started before a grant: %d, %s", h.run.starts(), h.state())
	}
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	eventually(t, "playing", func() bool { return h.state() == nodeapi.Playing })
	if h.run.starts() != 2 || h.run.started[1] != req.Media {
		t.Fatalf("starts %d, %+v", h.run.starts(), h.run.started)
	}
	if st := h.m.Status(); st.Volume != 70 || h.vol.Get().Volume != 40 {
		t.Fatalf("session level %d, saved %d", st.Volume, h.vol.Get().Volume)
	}
}

// Verifies: NFR-AUDIO-006, FR-PLAY-012 (a prepared session with no grant
// within the 35 s hard bound is cleared on the monotonic clock, its media
// client never started, and local_session_cleared is reported; ADR 0078
// point 8)
func TestGrantWaitClearsUngrantedSession(t *testing.T) {
	h := newHarness(t)
	b := h.prepare()
	// No renewal is answered: each times out at its own bound and is retried.
	for d := time.Second; d < 35*time.Second; d += time.Second {
		h.clk.set(d)
	}
	h.clk.set(34999 * time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if !h.m.Holds() || h.state() != nodeapi.Prepared {
		t.Fatalf("cleared before the bound: %s", h.state())
	}
	h.clk.set(35 * time.Second)
	eventually(t, "cleared", func() bool { return !h.m.Holds() })
	eventually(t, "local_session_cleared", func() bool { return len(h.auth.delivered()) == 1 })
	if e := h.auth.delivered()[0]; e.ev.Type != controlclient.EventLocalSessionCleared || e.binding != b {
		t.Fatalf("event %+v", e)
	}
	h.clk.set(60 * time.Second)
	time.Sleep(10 * time.Millisecond)
	if h.run.starts() != 0 {
		t.Fatalf("media client started: %d", h.run.starts())
	}
}

// Verifies: NFR-AUDIO-006 (a session that expired never starts its media
// client again, not even when a late grant answer arrives)
func TestExpiredSessionNeverRestarts(t *testing.T) {
	h := newHarness(t)
	h.auth.ignoreCtx = true
	h.playing()
	h.clk.set(5 * time.Second)
	c := h.nextRenew() // sent at 5 s, never answered in time
	for d := 10 * time.Second; d <= 30*time.Second; d += 5 * time.Second {
		h.clk.set(d)
	}
	eventually(t, "cleared", func() bool { return !h.m.Holds() })
	if k, _ := h.run.handle(0).wasKilled(); !k {
		t.Fatal("not killed")
	}
	c.reply <- grantFor(c, 30*time.Second, 10*time.Second)
	h.clk.set(60 * time.Second)
	time.Sleep(20 * time.Millisecond)
	if h.run.starts() != 1 || h.m.Holds() {
		t.Fatalf("restarted after expiry: %d starts", h.run.starts())
	}
}

// Verifies: NFR-PLAY-001, FR-PLAY-012 (a prepare of a session drops the
// queued, unsent events bound to that session: a local_session_cleared of
// the earlier hold is not sent once the member rejoined, nor rebound and
// resent after 409 stale_incarnation; ADR 0078 point 4)
func TestPrepareDropsQueuedEventsOfTheSession(t *testing.T) {
	t.Run("queued for retry", func(t *testing.T) {
		h := newHarness(t)
		h.auth.setEventErr(func(int, controlclient.SessionEvent) error { return errors.New("down") })
		h.m.events.enqueue(controlclient.EventLocalSessionCleared, h.binding(sessA, rtA, 2), h.clk.Now())
		h.m.events.enqueue(controlclient.EventOutputFault, h.binding(sessA, rtA, 2), h.clk.Now())
		h.m.events.enqueue(controlclient.EventOutputFault, h.binding(sessB, rtA, 1), h.clk.Now())
		eventually(t, "first attempt", func() bool { return len(h.auth.attempts()) == 1 })
		if _, err := h.m.Prepare(h.request(h.binding(sessA, rtA, 3))); err != nil {
			t.Fatal(err)
		}
		h.auth.setEventErr(nil)
		h.clk.set(time.Second)
		eventually(t, "other session's event delivered", func() bool { return len(h.auth.delivered()) == 1 })
		if e := h.auth.delivered()[0]; e.binding != h.binding(sessB, rtA, 1) {
			t.Fatalf("delivered %+v", e)
		}
		if a := h.auth.attempts(); len(a) != 2 {
			t.Fatalf("attempts %+v", a)
		}
	})
	t.Run("in flight, answered stale_incarnation", func(t *testing.T) {
		h := newHarness(t)
		h.auth.setEventErr(func(n int, _ controlclient.SessionEvent) error {
			if n == 0 {
				// The rejoin's prepare lands while the event is being sent.
				if _, err := h.m.Prepare(h.request(h.binding(sessA, rtA, 3))); err != nil {
					t.Error(err)
				}
				return staleErr(ptr(3))
			}
			return nil
		})
		h.m.events.enqueue(controlclient.EventLocalSessionCleared, h.binding(sessA, rtA, 2), h.clk.Now())
		eventually(t, "first attempt", func() bool { return len(h.auth.attempts()) == 1 })
		h.m.events.enqueue(controlclient.EventOutputRecovered, h.binding(sessB, rtA, 1), h.clk.Now())
		eventually(t, "next delivered", func() bool { return len(h.auth.delivered()) == 1 })
		if a := h.auth.attempts(); len(a) != 2 || a[1].ev.Type != controlclient.EventOutputRecovered {
			t.Fatalf("the dropped event was resent: %+v", a)
		}
		if h.state() != nodeapi.Prepared {
			t.Fatalf("state %s", h.state())
		}
	})
	t.Run("a repeat keeps the held session's events", func(t *testing.T) {
		h := newHarness(t)
		b := h.prepare()
		h.auth.setEventErr(func(int, controlclient.SessionEvent) error { return errors.New("down") })
		h.m.events.enqueue(controlclient.EventOutputFault, b, h.clk.Now())
		eventually(t, "first attempt", func() bool { return len(h.auth.attempts()) == 1 })
		if _, err := h.m.Prepare(h.request(b)); err != nil {
			t.Fatal(err)
		}
		h.auth.setEventErr(nil)
		h.clk.set(time.Second)
		eventually(t, "delivered", func() bool { return len(h.auth.delivered()) == 1 })
	})
}

// Verifies: FR-AUDIO-008, NFR-PLAY-001 (shutdown kills the media client
// first, then reports local_session_cleared once for the held session, so
// a clean restart rejoins at once; ADR 0078 point 8)
func TestCloseReportsCleared(t *testing.T) {
	h := newHarness(t)
	b := h.playing()
	killedFirst := false
	h.auth.setEventErr(func(int, controlclient.SessionEvent) error {
		killedFirst, _ = h.run.handle(0).wasKilled()
		return nil
	})
	h.m.Close()
	h.m.Close()
	ev := h.clearedEvents()
	if len(ev) != 1 || ev[0].binding != b || ev[0].err != nil {
		t.Fatalf("shutdown events %+v", ev)
	}
	if !killedFirst {
		t.Fatal("the event went out before the media client was killed")
	}
	if st := h.m.Status(); st.Local != nil {
		t.Fatalf("still held after Close: %+v", st.Local)
	}

	idle := newHarness(t)
	idle.m.Close()
	if a := idle.auth.attempts(); len(a) != 0 {
		t.Fatalf("an idle shutdown reported %+v", a)
	}
}
