package session

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

var errNotActive = fmt.Errorf("renew authority: %w", controlclient.ErrSessionNotActive)

// playing prepares sessA and grants 30 s / renew within 10 s at t0.
func (h *harness) playing() common.SessionBinding {
	h.t.Helper()
	b := h.prepare()
	c := h.nextRenew()
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	eventually(h.t, "playing", func() bool { return h.state() == nodeapi.Playing })
	return b
}

// Verifies: NFR-AUDIO-006, FR-PLAY-008 (prepare grants no authority; the
// first renewal goes out at once, the media client starts only at the first
// grant with the prepared transport and output, and the next renewal comes
// at half of renewWithin)
func TestFirstGrantStartsRunner(t *testing.T) {
	h := newHarness(t)
	b := h.prepare()
	c := h.nextRenew()
	if c.binding != b || !c.sentAt.Equal(t0) {
		t.Fatalf("renewal %+v at %v", c.binding, c.sentAt)
	}
	if h.run.starts() != 0 || h.state() != nodeapi.Prepared {
		t.Fatalf("started before a grant: %d, %s", h.run.starts(), h.state())
	}
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	eventually(t, "runner started", func() bool { return h.run.starts() == 1 })
	eventually(t, "playing", func() bool { return h.state() == nodeapi.Playing })
	if got := h.run.started[0]; got != h.request(b).Media {
		t.Fatalf("media params %+v", got)
	}
	if r := h.remaining(); r != 30000 {
		t.Fatalf("authorityRemainingMs = %d", r)
	}
	if st := h.m.Status(); st.Volume != 60 || h.vol.Get().Volume != 40 {
		t.Fatalf("session level %d, saved %d", st.Volume, h.vol.Get().Volume)
	}
	h.clk.set(4999 * time.Millisecond)
	h.noRenew()
	h.clk.set(5 * time.Second)
	if c := h.nextRenew(); !c.sentAt.Equal(t0.Add(5 * time.Second)) {
		t.Fatalf("second renewal at %v", c.sentAt.Sub(t0))
	}
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-008 ("Revocation does not prevent local
// expiry": with every backend contact failing, the client is killed no later
// than the deadline, the session is cleared, and local_session_cleared is
// sent with the last binding once the network returns)
func TestExpiryKillsWithinDeadline(t *testing.T) {
	h := newHarness(t)
	h.auth.setEventErr(func(int, controlclient.SessionEvent) error { return errors.New("network unreachable") })
	b := h.playing()
	h0 := h.run.handle(0)
	// No renewal is answered: each times out at its own bound.
	for d := time.Second; d < 30*time.Second; d += time.Second {
		h.clk.set(d)
	}
	h.clk.set(29999 * time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if k, _ := h0.wasKilled(); k || !h.m.Holds() {
		t.Fatal("killed before the deadline")
	}
	h.clk.set(30 * time.Second)
	eventually(t, "cleared at the deadline", func() bool { return !h.m.Holds() })
	if k, at := h0.wasKilled(); !k || at.After(t0.Add(30*time.Second)) {
		t.Fatalf("killed %v at %v", k, at.Sub(t0))
	}
	if h.run.starts() != 1 {
		t.Fatalf("starts = %d", h.run.starts())
	}
	eventually(t, "a failed cleared event", func() bool { return len(h.auth.attempts()) > 0 })
	h.auth.setEventErr(nil)
	h.clk.set(40 * time.Second) // past the event retry
	eventually(t, "cleared event delivered", func() bool { return len(h.auth.delivered()) == 1 })
	got := h.auth.delivered()[0]
	if got.ev.Type != controlclient.EventLocalSessionCleared || got.binding != b {
		t.Fatalf("event %+v", got)
	}
	if got.ev.DetectedAgo != 10*time.Second {
		t.Fatalf("detectedAgo = %v", got.ev.DetectedAgo)
	}
	for _, a := range h.auth.attempts() {
		if a.ev.EventID != got.ev.EventID {
			t.Fatal("a retry has a new eventId")
		}
	}
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-008, FR-PLAY-002 (409
// session_not_active is authoritative: the client is killed at once and the
// session cleared; the node is idle and sends local_session_cleared)
func TestSessionNotActiveClearsAtOnce(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("first renewal %v", first), func(t *testing.T) {
			h := newHarness(t)
			var b common.SessionBinding
			if first {
				b = h.prepare()
			} else {
				b = h.playing()
				h.clk.set(5 * time.Second)
			}
			c := h.nextRenew()
			h.answer(c, renewReply{err: errNotActive})
			eventually(t, "cleared", func() bool { return !h.m.Holds() })
			if h0 := h.run.handle(0); h0 != nil {
				if k, at := h0.wasKilled(); !k || !at.Equal(t0.Add(5*time.Second)) {
					t.Fatalf("killed %v at %v", k, at.Sub(t0))
				}
			}
			if st := h.m.Status(); st.Local != nil || st.Volume != 40 {
				t.Fatalf("status %+v", st)
			}
			eventually(t, "cleared event", func() bool { return len(h.auth.delivered()) == 1 })
			if e := h.auth.delivered()[0]; e.ev.Type != controlclient.EventLocalSessionCleared || e.binding != b {
				t.Fatalf("event %+v", e)
			}
			h.clk.set(10 * time.Second)
			h.noRenew()
		})
	}
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-008 (a transport error, 5xx, 401 or
// timeout keeps the session and the running client while the deadline
// holds; renewal retries; a later grant extends from its own send time)
func TestTransientErrorsKeepSession(t *testing.T) {
	h := newHarness(t)
	h.playing()
	for i, err := range []error{
		errors.New("connection refused"),
		&controlclient.APIError{Status: 503, Code: "unavailable"},
		&controlclient.APIError{Status: 401, Code: "unauthenticated"},
		&controlclient.APIError{Status: 409, Code: "other"},
	} {
		h.clk.set(5*time.Second + time.Duration(i)*time.Second)
		c := h.nextRenew()
		h.answer(c, renewReply{err: err})
		if h.state() != nodeapi.Playing || h.run.starts() != 1 {
			t.Fatalf("after %v: %s, starts %d", err, h.state(), h.run.starts())
		}
		if k, _ := h.run.handle(0).wasKilled(); k {
			t.Fatalf("killed after %v", err)
		}
	}
	h.clk.set(9 * time.Second)
	c := h.nextRenew()
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	eventually(t, "extended", func() bool { return h.remaining() == 30000 })
	if h.run.starts() != 1 {
		t.Fatalf("restarted: %d", h.run.starts())
	}
}

// Verifies: NFR-AUDIO-006 ("A late grant does not gain extra time" and no
// late, replayed or over-long answer extends authority beyond the pre-send
// reading plus validFor, at most maxEnforced; each renewal ends by the deadline)
func TestDeadlineAnchoredBeforeSending(t *testing.T) {
	t.Run("late first grant", func(t *testing.T) {
		h := newHarness(t)
		h.auth.ignoreCtx = true
		h.prepare()
		c := h.nextRenew()
		h.clk.set(20 * time.Second)
		h.answer(c, grantFor(c, 60*time.Second, 10*time.Second)) // clamped to 31 s
		eventually(t, "playing", func() bool { return h.state() == nodeapi.Playing })
		if r := h.remaining(); r != 11000 {
			t.Fatalf("remaining %d, want 11000", r)
		}
	})
	t.Run("grant answered after its validity", func(t *testing.T) {
		h := newHarness(t)
		h.auth.ignoreCtx = true
		h.prepare()
		c := h.nextRenew()
		h.clk.set(34 * time.Second) // after the grant's validity, within the 35 s grant wait
		h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
		c2 := h.nextRenew() // ignored, and renewed at once
		if !c2.sentAt.Equal(t0.Add(34 * time.Second)) {
			t.Fatalf("renewal at %v", c2.sentAt.Sub(t0))
		}
		if h.run.starts() != 0 || h.state() != nodeapi.Prepared {
			t.Fatalf("a stale grant started playback: %d %s", h.run.starts(), h.state())
		}
	})
	t.Run("renewal answered later than sent", func(t *testing.T) {
		h := newHarness(t)
		h.playing()
		h.clk.set(5 * time.Second)
		c := h.nextRenew()
		h.clk.set(9 * time.Second)
		h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
		eventually(t, "deadline from the send", func() bool { return h.remaining() == 26000 })
	})
	t.Run("call bounded by the deadline", func(t *testing.T) {
		h := newHarness(t)
		h.prepare()
		c := h.nextRenew()
		if dl := c.ctx; dl.Err() != nil {
			t.Fatal("first call cancelled early")
		}
		h.answer(c, grantFor(c, 8*time.Second, 10*time.Second))
		eventually(t, "playing", func() bool { return h.state() == nodeapi.Playing })
		h.clk.set(4 * time.Second) // half of min(renewWithin, validFor)
		c2 := h.nextRenew()
		h.clk.set(7999 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
		if c2.ctx.Err() != nil {
			t.Fatal("renewal cancelled before the deadline")
		}
		h.clk.set(8 * time.Second)
		eventually(t, "renewal cancelled at the deadline", func() bool { return c2.ctx.Err() != nil })
		eventually(t, "cleared", func() bool { return !h.m.Holds() })
	})
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-008 (an answer that arrives after the
// deadline, once the session is cleared, does not restart playback)
func TestLateAnswerAfterDeadline(t *testing.T) {
	h := newHarness(t)
	h.auth.ignoreCtx = true
	h.playing()
	h.clk.set(5 * time.Second)
	c := h.nextRenew()
	h.clk.set(30 * time.Second)
	eventually(t, "cleared", func() bool { return !h.m.Holds() })
	c.reply <- grantFor(c, 30*time.Second, 10*time.Second) // the loop has ended: nobody applies it
	time.Sleep(20 * time.Millisecond)
	if h.m.Holds() || h.run.starts() != 1 {
		t.Fatalf("holds %v, starts %d", h.m.Holds(), h.run.starts())
	}
	h.clk.set(60 * time.Second)
	h.noRenew()
}

// Verifies: NFR-AUDIO-006, NFR-AUDIO-003 (review D-1: a grant naming another
// session or backend runtime grants nothing: no start, no extension)
func TestMismatchedGrantIgnored(t *testing.T) {
	h := newHarness(t)
	h.prepare()
	c := h.nextRenew()
	r := grantFor(c, 30*time.Second, 10*time.Second)
	r.g.Binding = h.binding(sessB, rtA, 1)
	h.answer(c, r)
	h.clk.set(time.Second) // retried after RetryAfter
	c = h.nextRenew()
	if h.run.starts() != 0 || h.state() != nodeapi.Prepared {
		t.Fatalf("started on a foreign grant: %d %s", h.run.starts(), h.state())
	}
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second)) // deadline t0+31 s
	eventually(t, "playing", func() bool { return h.state() == nodeapi.Playing })
	h.clk.set(6 * time.Second)
	c = h.nextRenew()
	r = grantFor(c, 30*time.Second, 10*time.Second)
	r.g.Binding = h.binding(sessA, rtB, 1)
	h.answer(c, r)
	h.clk.set(7 * time.Second)
	h.nextRenew() // never answered
	if rem := h.remaining(); rem != 24000 {
		t.Fatalf("remaining %d: a foreign grant extended authority", rem)
	}
	for d := 8 * time.Second; d <= 31*time.Second; d += time.Second {
		h.clk.set(d)
	}
	eventually(t, "cleared at the first grant's deadline", func() bool { return !h.m.Holds() })
}

// Verifies: NFR-PLAY-001, FR-AUDIO-008, NFR-AUDIO-003 (prepareNodeSession
// binding rules: a repeat is idempotent and keeps the higher incarnation, a
// lower one is stale_incarnation, another session or runtime is
// speaker_busy and changes nothing)
func TestPrepareBindingRules(t *testing.T) {
	h := newHarness(t)
	b := h.prepare()
	c := h.nextRenew()
	tests := []struct {
		name    string
		b       common.SessionBinding
		want    error
		wantInc int
	}{
		{"repeat", b, nil, 1},
		{"higher incarnation", h.binding(sessA, rtA, 3), nil, 3},
		{"lower incarnation", h.binding(sessA, rtA, 2), ErrStaleIncarnation, 3},
		{"another session", h.binding(sessB, rtA, 9), ErrSpeakerBusy, 3},
		{"another runtime", h.binding(sessA, rtB, 9), ErrSpeakerBusy, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := h.request(tt.b)
			req.Media.Port = 9999 // a repeat keeps the first parameters
			ls, err := h.m.Prepare(req)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if st := h.m.Status(); st.Local == nil || st.Local.Session.SessionId != b.SessionId ||
				st.Local.Session.RuntimeId != b.RuntimeId || st.Local.Session.Incarnation != tt.wantInc {
				t.Fatalf("session changed: %+v", st.Local)
			}
			if err == nil && (ls.State != nodeapi.Prepared || ls.Session.Incarnation != tt.wantInc) {
				t.Fatalf("answer %+v", ls)
			}
		})
	}
	h.noRenew() // one loop only
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	eventually(t, "started", func() bool { return h.run.starts() == 1 })
	if p := h.run.started[0]; p.Port != 1704 {
		t.Fatalf("a repeat changed the transport: %+v", p)
	}
	ls, err := h.m.Prepare(h.request(h.binding(sessA, rtA, 3)))
	if err != nil || ls.State != nodeapi.Playing {
		t.Fatalf("repeat while playing: %+v, %v", ls, err)
	}
}

// Verifies: FR-PLAY-002, FR-AUDIO-008, FR-AUDIO-009, NFR-AUDIO-006
// (stopNodeSession is idempotent, matches on the session ID with any
// incarnation, kills the client, restores idleVolume as the saved volume,
// sends no event of its own, and never touches a different session)
func TestStop(t *testing.T) {
	t.Run("held session", func(t *testing.T) {
		h := newHarness(t)
		b := h.playing()
		if _, err := h.m.SetVolume(&b, 70); err != nil {
			t.Fatal(err)
		}
		idle := 50
		if err := h.m.Stop(b.SessionId, &idle); err != nil {
			t.Fatal(err)
		}
		if k, _ := h.run.handle(0).wasKilled(); !k || h.m.Holds() {
			t.Fatal("not stopped")
		}
		if st := h.m.Status(); st.Volume != 50 || h.vol.Get().Volume != 50 {
			t.Fatalf("volume %d, saved %d", st.Volume, h.vol.Get().Volume)
		}
		if err := h.m.Stop(b.SessionId, nil); err != nil { // repeat
			t.Fatal(err)
		}
		h.clk.set(60 * time.Second)
		h.noRenew()
		time.Sleep(10 * time.Millisecond)
		if n := len(h.auth.attempts()); n != 0 {
			t.Fatalf("%d events after an explicit stop", n)
		}
		// A new session starts from the restored saved volume's world.
		if _, err := h.m.Prepare(h.request(h.binding(sessB, rtA, 1))); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("prepared, never granted", func(t *testing.T) {
		h := newHarness(t)
		b := h.prepare()
		c := h.nextRenew()
		if err := h.m.Stop(b.SessionId, nil); err != nil {
			t.Fatal(err)
		}
		c.reply <- grantFor(c, 30*time.Second, 10*time.Second)
		time.Sleep(20 * time.Millisecond)
		if h.run.starts() != 0 || h.m.Holds() {
			t.Fatal("a grant after the stop started playback")
		}
	})
	t.Run("never prepared", func(t *testing.T) {
		h := newHarness(t)
		idle := 30
		if err := h.m.Stop(mustID(t, sessB), &idle); err != nil || h.vol.Get().Volume != 30 {
			t.Fatalf("err %v, saved %d", err, h.vol.Get().Volume)
		}
	})
	t.Run("a different session is unaffected", func(t *testing.T) {
		h := newHarness(t)
		h.playing()
		idle := 10
		if err := h.m.Stop(mustID(t, sessB), &idle); err != nil {
			t.Fatal(err)
		}
		if h.state() != nodeapi.Playing || h.vol.Get().Volume != 40 {
			t.Fatalf("state %s, saved %d", h.state(), h.vol.Get().Volume)
		}
		if k, _ := h.run.handle(0).wasKilled(); k {
			t.Fatal("killed")
		}
	})
}

// Verifies: FR-AUDIO-008, FR-PLAY-002, NFR-PLAY-001 ("Cleanup precedes a
// replacement": a failed cleanup answers cleanup_failed, keeps the output
// muted, stops renewing and refuses new sessions until a retry succeeds)
func TestCleanupFailure(t *testing.T) {
	t.Run("stop retried by the server", func(t *testing.T) {
		h := newHarness(t)
		b := h.playing()
		h0 := h.run.handle(0)
		h0.setKillErr(errors.New("kill: operation not permitted"))
		idle := 20
		if err := h.m.Stop(b.SessionId, &idle); !errors.Is(err, ErrCleanupFailed) {
			t.Fatalf("err = %v", err)
		}
		if h.state() != nodeapi.CleanupFailed || h.remaining() != -1 {
			t.Fatalf("state %s, remaining %d", h.state(), h.remaining())
		}
		for _, other := range []common.SessionBinding{h.binding(sessB, rtA, 1), b} {
			if _, err := h.m.Prepare(h.request(other)); !errors.Is(err, ErrSpeakerBusy) {
				t.Fatalf("prepare %v: err = %v", other.SessionId, err)
			}
		}
		h.clk.set(5 * time.Second)
		h.noRenew()
		h0.setKillErr(nil)
		if err := h.m.Stop(b.SessionId, nil); err != nil {
			t.Fatal(err)
		}
		if h.m.Holds() || h.vol.Get().Volume != 20 {
			t.Fatalf("holds %v, saved %d", h.m.Holds(), h.vol.Get().Volume)
		}
		if _, err := h.m.Prepare(h.request(h.binding(sessB, rtA, 1))); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("expiry, retried by the node", func(t *testing.T) {
		h := newHarness(t)
		b := h.playing()
		h0 := h.run.handle(0)
		h0.setKillErr(errors.New("kill failed"))
		for d := time.Second; d <= 30*time.Second; d += time.Second {
			h.clk.set(d)
		}
		eventually(t, "cleanup_failed", func() bool { return h.state() == nodeapi.CleanupFailed })
		if _, err := h.m.Prepare(h.request(h.binding(sessB, rtA, 1))); !errors.Is(err, ErrSpeakerBusy) {
			t.Fatalf("err = %v", err)
		}
		h0.setKillErr(nil)
		h.clk.set(32 * time.Second)
		eventually(t, "cleared on retry", func() bool { return !h.m.Holds() })
		eventually(t, "cleared event", func() bool { return len(h.auth.delivered()) == 1 })
		if e := h.auth.delivered()[0]; e.ev.Type != controlclient.EventLocalSessionCleared || e.binding != b {
			t.Fatalf("event %+v", e)
		}
	})
}

// Verifies: FR-AUDIO-008, FR-PLAY-002, NFR-PLAY-002 (a client stuck past
// SIGKILL does not hold the Manager's lock while the node retries the
// cleanup: Stop answers cleanup_failed and Status answers well within the
// server's node-call limit; the session clears once the client is gone)
func TestCleanupRetryKeepsLockFree(t *testing.T) {
	h := newHarness(t)
	b := h.playing()
	h0 := h.run.handle(0)
	h0.setKillErr(errors.New("kill: still running"))
	if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
		t.Fatalf("err = %v", err)
	}
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock) // before the harness's Close
	h0.setBlock(release)
	h.clk.set(time.Second)
	eventually(t, "a retry kill in flight", func() bool { return h0.blockedKills() == 1 })

	for i := 2; i <= 5; i++ {
		h.clk.set(time.Duration(i) * time.Second) // more retries while the kill hangs
		start := time.Now()
		if st := h.state(); st != nodeapi.CleanupFailed {
			t.Fatalf("state %s", st)
		}
		if d := time.Since(start); d > 100*time.Millisecond {
			t.Fatalf("Status took %v", d)
		}
	}
	if n := h0.blockedKills(); n != 1 {
		t.Errorf("%d retry kills in flight, want 1", n)
	}
	start := time.Now()
	if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
		t.Fatalf("second Stop = %v", err)
	}
	if d := time.Since(start); d > 600*time.Millisecond {
		t.Fatalf("second Stop took %v", d)
	}

	h0.setKillErr(nil)
	unblock()
	eventually(t, "cleared once the client is gone", func() bool { return !h.m.Holds() })
}

// Verifies: FR-AUDIO-008, NFR-AUDIO-006 (ADR 0076 point 5: a fault of the
// running client while authority holds sends output_fault and restarts the
// client with a doubling, capped backoff; a stable run sends
// output_recovered; event IDs are unique)
func TestFaultRestartRecovered(t *testing.T) {
	h := newHarness(t)
	b := h.playing()
	h.run.handle(0).faults <- errors.New("card left /proc/asound")
	eventually(t, "muted", func() bool { return h.state() == nodeapi.Muted })
	if k, _ := h.run.handle(0).wasKilled(); !k {
		t.Fatal("faulty client not killed")
	}
	h.run.mu.Lock()
	h.run.startErr = []error{errors.New("no device"), errors.New("no device")}
	h.run.mu.Unlock()
	// Restarts at +0.5 s (fails), +1.5 s (fails), +3.5 s (runs).
	for _, at := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 3500 * time.Millisecond} {
		h.clk.set(at - time.Millisecond)
		time.Sleep(10 * time.Millisecond)
		n := h.run.starts()
		h.clk.set(at)
		eventually(t, fmt.Sprintf("restart at %v", at), func() bool { return h.run.starts() == n+1 })
	}
	eventually(t, "playing again", func() bool { return h.state() == nodeapi.Playing })
	h.clk.set(5 * time.Second)
	c := h.nextRenew()
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	h.clk.set(13499 * time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	if got := h.eventTypes(); !slices.Equal(got, []controlclient.SessionEventType{controlclient.EventOutputFault}) {
		t.Fatalf("events %v", got)
	}
	h.clk.set(13500 * time.Millisecond) // StableAfter after the run started
	eventually(t, "recovered", func() bool { return len(h.auth.delivered()) == 2 })
	// A client that exits by itself is a new fault; the backoff starts over.
	h3 := h.run.handle(1)
	h3.exit()
	eventually(t, "muted", func() bool { return h.state() == nodeapi.Muted })
	n := h.run.starts()
	h.clk.set(14 * time.Second)
	eventually(t, "restart", func() bool { return h.run.starts() == n+1 })
	eventually(t, "second fault", func() bool { return len(h.auth.delivered()) == 3 })
	got := h.auth.delivered()
	want := []controlclient.SessionEventType{controlclient.EventOutputFault, controlclient.EventOutputRecovered, controlclient.EventOutputFault}
	if types := h.eventTypes(); !slices.Equal(types, want) {
		t.Fatalf("events %v", types)
	}
	ids := map[common.Id]bool{}
	for _, e := range got {
		if ids[e.ev.EventID] || e.binding != b {
			t.Fatalf("event %+v: duplicate ID or wrong binding", e)
		}
		ids[e.ev.EventID] = true
	}
}

// Verifies: NFR-AUDIO-004 (a session without a fault sleeps until its next
// deadline; the loop once span on the passed StableAfter of the first start)
func TestHealthySessionSleeps(t *testing.T) {
	h := newHarness(t)
	h.playing()
	h.clk.set(5 * time.Second)
	c := h.nextRenew()
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
	turns := func() int {
		h.clk.mu.Lock()
		defer h.clk.mu.Unlock()
		return h.clk.asked
	}
	before := turns()
	h.clk.set(h.m.tm.StableAfter + time.Millisecond) // before the next renewal
	time.Sleep(50 * time.Millisecond)
	if n := turns() - before; n > 5 {
		t.Fatalf("the loop went round %d times in 50 ms with nothing to do", n)
	}
}

// Verifies: NFR-AUDIO-006 (no restart once authority has ended: a fault at
// the deadline clears instead)
func TestNoRestartWithoutAuthority(t *testing.T) {
	h := newHarness(t)
	h.playing()
	for d := time.Second; d < 30*time.Second; d += time.Second {
		h.clk.set(d)
	}
	h.run.handle(0).faults <- errors.New("fault")
	eventually(t, "muted", func() bool { return h.state() == nodeapi.Muted })
	h.clk.set(30 * time.Second)
	eventually(t, "cleared", func() bool { return !h.m.Holds() })
	h.clk.set(40 * time.Second)
	time.Sleep(10 * time.Millisecond)
	if h.run.starts() != 1 {
		t.Fatalf("restarted without authority: %d", h.run.starts())
	}
}

// Verifies: FR-AUDIO-005, FR-AUDIO-009, NFR-AUDIO-003 (setNodeVolume
// binding rules: idle stores the saved volume, a binding while idle is
// session_not_active; in a session the binding is required and checked, the
// level is the session level and the saved volume is unchanged)
func TestSetVolumeBindingRules(t *testing.T) {
	h := newHarness(t)
	idle := h.binding(sessA, rtA, 1)
	if v, err := h.m.SetVolume(nil, 55); err != nil || v != 55 || h.vol.Get().Volume != 55 {
		t.Fatalf("idle: %d %v", v, err)
	}
	if _, err := h.m.SetVolume(&idle, 60); !errors.Is(err, ErrSessionNotActive) || h.vol.Get().Volume != 55 {
		t.Fatalf("idle with binding: %v", err)
	}
	h.vol.err = errors.New("disk full")
	if _, err := h.m.SetVolume(nil, 10); err == nil || h.vol.Get().Volume != 55 {
		t.Fatal("a failed store was reported as applied")
	}
	h.vol.err = nil
	b := h.prepare()
	if _, err := h.m.Prepare(h.request(h.binding(sessA, rtA, 4))); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		b    *common.SessionBinding
		want error
	}{
		{"no binding", nil, ErrSpeakerNotIdle},
		{"other session", ptr(h.binding(sessB, rtA, 4)), ErrSessionNotActive},
		{"other runtime", ptr(h.binding(sessA, rtB, 4)), ErrSessionNotActive},
		{"lower incarnation", ptr(h.binding(sessA, rtA, 3)), ErrStaleIncarnation},
		{"current", ptr(h.binding(sessA, rtA, 4)), nil},
		{"higher", ptr(h.binding(sessA, rtA, 6)), nil},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			level := 20 + i
			before := h.m.Status().Volume
			v, err := h.m.SetVolume(tt.b, level)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			want := before
			if err == nil {
				want = level
				if v != level {
					t.Fatalf("applied %d", v)
				}
			}
			if st := h.m.Status(); st.Volume != want || h.vol.Get().Volume != 55 {
				t.Fatalf("volume %d (want %d), saved %d", st.Volume, want, h.vol.Get().Volume)
			}
		})
	}
	if st := h.m.Status(); st.Local.Session.Incarnation != 6 || st.Local.Session.SessionId != b.SessionId {
		t.Fatalf("incarnation %d", st.Local.Session.Incarnation)
	}
	if _, err := h.m.SetVolume(nil, 101); err == nil {
		t.Fatal("101 accepted")
	}
}

// Verifies: IR-PLAY-003 (event delivery: a final refusal is dropped, a
// transient failure is retried with the same eventId, an event older than
// the contract's 600 s is dropped)
func TestEventDelivery(t *testing.T) {
	// stale_incarnation is final only once rebind found no newer
	// incarnation (TestEventStaleRebind).
	if !final(fmt.Errorf("x: %w", controlclient.ErrSessionNotActive)) ||
		!final(&controlclient.APIError{Status: 409, Code: "stale_incarnation"}) ||
		!final(&controlclient.APIError{Status: 400, Code: "validation_failed"}) {
		t.Fatal("final refusal retried")
	}
	for _, err := range []error{errors.New("eof"), &controlclient.APIError{Status: 401}, &controlclient.APIError{Status: 429}, &controlclient.APIError{Status: 503}} {
		if final(err) {
			t.Fatalf("%v is final", err)
		}
	}
	h := newHarness(t)
	h.auth.setEventErr(func(int, controlclient.SessionEvent) error { return errors.New("down") })
	b := h.binding(sessA, rtA, 1)
	h.m.events.enqueue(controlclient.EventOutputFault, b, h.clk.Now())
	eventually(t, "first attempt", func() bool { return len(h.auth.attempts()) == 1 })
	h.auth.setEventErr(nil) // before the next event: refused, it would wait for the clock
	h.clk.set(601 * time.Second)
	h.m.events.enqueue(controlclient.EventOutputRecovered, b, h.clk.Now())
	eventually(t, "next delivered", func() bool { return len(h.auth.delivered()) == 1 })
	if e := h.auth.delivered()[0]; e.ev.Type != controlclient.EventOutputRecovered {
		t.Fatalf("an expired event was sent: %+v", e)
	}
	if id1, id2 := newEventID(), newEventID(); id1 == id2 || id1.Version() != 4 {
		t.Fatal("event IDs")
	}
}

func staleErr(current *int) error {
	return fmt.Errorf("report session event: %w",
		&controlclient.APIError{Status: 409, Code: "stale_incarnation", CurrentIncarnation: current})
}

// Verifies: IR-PLAY-003, FR-PLAY-011 (an event answered 409
// stale_incarnation is rebound to the highest known incarnation of its
// session and delivered with the same eventId; it is dropped only when no
// higher incarnation is known)
func TestEventStaleRebind(t *testing.T) {
	staleFirst := func(current *int) func(int, controlclient.SessionEvent) error {
		return func(n int, _ controlclient.SessionEvent) error {
			if n == 0 {
				return staleErr(current)
			}
			return nil
		}
	}
	t.Run("held session, renewed meanwhile", func(t *testing.T) {
		h := newHarness(t)
		h.prepare()
		if _, err := h.m.Prepare(h.request(h.binding(sessA, rtA, 4))); err != nil {
			t.Fatal(err)
		}
		h.auth.setEventErr(staleFirst(nil))
		h.m.events.enqueue(controlclient.EventOutputFault, h.binding(sessA, rtA, 3), h.clk.Now())
		eventually(t, "delivered", func() bool { return len(h.auth.delivered()) == 1 })
		a := h.auth.attempts()
		if len(a) != 2 || a[0].binding.Incarnation != 3 || a[1].binding.Incarnation != 4 ||
			a[1].binding.SessionId != a[0].binding.SessionId || a[1].binding.RuntimeId != a[0].binding.RuntimeId {
			t.Fatalf("attempts %+v", a)
		}
		if a[0].ev.EventID != a[1].ev.EventID || a[1].ev.Type != controlclient.EventOutputFault {
			t.Fatalf("not the same event: %+v", a)
		}
	})
	t.Run("held session, answer names a higher one", func(t *testing.T) {
		h := newHarness(t)
		h.prepare()
		h.auth.setEventErr(staleFirst(ptr(6)))
		h.m.events.enqueue(controlclient.EventOutputFault, h.binding(sessA, rtA, 1), h.clk.Now())
		eventually(t, "delivered", func() bool { return len(h.auth.delivered()) == 1 })
		if a := h.auth.attempts(); len(a) != 2 || a[1].binding.Incarnation != 6 || a[0].ev.EventID != a[1].ev.EventID {
			t.Fatalf("attempts %+v", a)
		}
	})
	t.Run("session gone, answer names the current one", func(t *testing.T) {
		h := newHarness(t)
		h.auth.setEventErr(staleFirst(ptr(5)))
		h.m.events.enqueue(controlclient.EventLocalSessionCleared, h.binding(sessA, rtA, 2), h.clk.Now())
		eventually(t, "delivered", func() bool { return len(h.auth.delivered()) == 1 })
		a := h.auth.attempts()
		if len(a) != 2 || a[1].binding.Incarnation != 5 || a[0].ev.EventID != a[1].ev.EventID ||
			a[1].ev.Type != controlclient.EventLocalSessionCleared {
			t.Fatalf("attempts %+v", a)
		}
	})
	t.Run("another session held, answer names none", func(t *testing.T) {
		h := newHarness(t)
		if _, err := h.m.Prepare(h.request(h.binding(sessB, rtA, 9))); err != nil {
			t.Fatal(err)
		}
		h.auth.setEventErr(staleFirst(nil))
		b := h.binding(sessA, rtA, 2)
		h.m.events.enqueue(controlclient.EventLocalSessionCleared, b, h.clk.Now())
		eventually(t, "first attempt", func() bool { return len(h.auth.attempts()) == 1 })
		h.m.events.enqueue(controlclient.EventOutputRecovered, b, h.clk.Now())
		eventually(t, "next delivered", func() bool { return len(h.auth.delivered()) == 1 })
		if a := h.auth.attempts(); len(a) != 2 || a[1].ev.Type != controlclient.EventOutputRecovered {
			t.Fatalf("the stale event was not dropped: %+v", a)
		}
	})
	t.Run("session gone, answer names none or a lower one", func(t *testing.T) {
		for _, cur := range []*int{nil, ptr(2), ptr(1)} {
			h := newHarness(t)
			h.auth.setEventErr(staleFirst(cur))
			b := h.binding(sessA, rtA, 2)
			h.m.events.enqueue(controlclient.EventLocalSessionCleared, b, h.clk.Now())
			eventually(t, "first attempt", func() bool { return len(h.auth.attempts()) == 1 })
			h.m.events.enqueue(controlclient.EventOutputRecovered, b, h.clk.Now())
			eventually(t, "next delivered", func() bool { return len(h.auth.delivered()) == 1 })
			if a := h.auth.attempts(); len(a) != 2 || a[1].ev.Type != controlclient.EventOutputRecovered {
				t.Fatalf("the stale event was not dropped: %+v", a)
			}
		}
	})
	t.Run("ever higher answers wait the retry delay", func(t *testing.T) {
		h := newHarness(t)
		h.auth.setEventErr(func(n int, _ controlclient.SessionEvent) error {
			if n < 5 {
				return staleErr(ptr(10 + n))
			}
			return nil
		})
		h.m.events.enqueue(controlclient.EventLocalSessionCleared, h.binding(sessA, rtA, 2), h.clk.Now())
		eventually(t, "immediate rebinds", func() bool { return len(h.auth.attempts()) == immediateRebinds+1 })
		time.Sleep(20 * time.Millisecond)
		if n := len(h.auth.attempts()); n != immediateRebinds+1 {
			t.Fatalf("%d attempts without waiting", n)
		}
		h.clk.set(time.Second)
		eventually(t, "retried after the delay", func() bool { return len(h.auth.attempts()) == immediateRebinds+2 })
		h.clk.set(3 * time.Second)
		eventually(t, "delivered", func() bool { return len(h.auth.delivered()) == 1 })
		a := h.auth.attempts()
		if last := a[len(a)-1]; last.binding.Incarnation != 14 || last.ev.EventID != a[0].ev.EventID {
			t.Fatalf("delivered %+v", last)
		}
	})
}

func ptr[T any](v T) *T { return &v }

// Verifies: NFR-AUDIO-006, FR-AUDIO-009 (ADR 0121: while the disk is slow the
// watchdog and a prepare get the manager's lock, and the volumes are still
// written in the order they were set)
func TestSlowVolumeWriteHoldsNoLock(t *testing.T) {
	h := newHarness(t)
	h.vol.slow = make(chan struct{})
	release := sync.OnceFunc(func() { close(h.vol.slow) })
	t.Cleanup(release)
	b := h.playing()
	results := make(chan error, 3)
	idle := 20
	go func() { results <- h.m.Stop(b.SessionId, &idle) }()
	eventually(t, "the idle volume being written", func() bool { return h.vol.writing.Load() == 1 })
	for _, v := range []int{30, 40} {
		before := h.savedTail()
		go func() { _, err := h.m.SetVolume(nil, v); results <- err }()
		eventually(t, "the next volume queued", func() bool { return h.savedTail() != before })
	}
	held := make(chan error, 1)
	go func() {
		h.m.AuthorityLeft()
		_, err := h.m.Prepare(h.request(h.binding(sessB, rtA, 1)))
		held <- err
	}()
	select {
	case err := <-held:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the manager's lock is held during the write")
	}
	release()
	for range 3 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if v := h.vol.Get().Volume; v != 40 {
		t.Errorf("saved volume %d, want the last one set, 40", v)
	}
}

func (h *harness) savedTail() chan struct{} {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	return h.m.saved
}
