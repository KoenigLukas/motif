package session

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// newCapHarnessWith is newCapHarness with mod applied to the Config too.
func newCapHarnessWith(t *testing.T, mod func(*Config)) *capHarness {
	t.Helper()
	bt, sink := newFakeBT(), &fakeSink{}
	h := newHarnessWith(t, func(c *Config) {
		c.Bluetooth, c.Capture = bt, sink
		mod(c)
	})
	return &capHarness{harness: h, bt: bt, sink: sink}
}

func (h *capHarness) cleared() bool {
	return slices.Contains(h.eventTypes(), controlclient.EventLocalSessionCleared)
}

// Verifies: IR-PLAY-003, FR-AUDIO-002 (the node checks the pairing window
// itself: a ClosePairing that fails is retried until it succeeds; after
// the window an accept is pairing_attempt_expired and a new attempt is
// declined without being reported).
func TestCapturePairingCloseRetried(t *testing.T) {
	h := newCapHarness(t)
	b := h.prepareCapture()
	early := bluetooth.AttemptID(mustID(t, "0193a5f2-7c1e-4b2a-9f00-3c4d5e6f00a1"))
	late := bluetooth.AttemptID(mustID(t, "0193a5f2-7c1e-4b2a-9f00-3c4d5e6f00a2"))
	h.bt.push(bluetooth.Event{Kind: bluetooth.PairingRequested, Attempt: bluetooth.Attempt{ID: early, Code: "042917"}})
	h.waitTypes(EventBluetoothPairingRequested)

	h.bt.mu.Lock()
	h.bt.closeErrs = []error{errors.New("set Pairable: timeout")}
	h.bt.mu.Unlock()
	h.clk.set(sourceWait)
	eventually(t, "close tried", func() bool { _, _, p := h.bt.state(); return slices.Equal(p, []bool{true, false}) })

	if err := h.m.AnswerPairing(b.SessionId, b, common.Id(early), true); !errors.Is(err, ErrAttemptOver) {
		t.Fatalf("accept after the window: %v", err)
	}
	if err := h.m.AnswerPairing(b.SessionId, b, common.Id(early), false); err != nil {
		t.Fatalf("decline after the window: %v", err)
	}
	h.bt.mu.Lock()
	answers := slices.Clone(h.bt.answers)
	h.bt.mu.Unlock()
	if !slices.Equal(answers, []answerRec{{early, false}}) {
		t.Fatalf("controller answers %v", answers)
	}

	h.bt.push(bluetooth.Event{Kind: bluetooth.PairingRequested, Attempt: bluetooth.Attempt{ID: late, Code: "111111"}})
	eventually(t, "the late attempt declined", func() bool {
		h.bt.mu.Lock()
		defer h.bt.mu.Unlock()
		return slices.Contains(h.bt.answers, answerRec{late, false})
	})
	h.bt.push(bluetooth.Event{Kind: bluetooth.PairingEnded, Attempt: bluetooth.Attempt{ID: late}, Outcome: bluetooth.OutcomeFailed})
	h.bt.push(bluetooth.Event{Kind: bluetooth.PairingEnded, Attempt: bluetooth.Attempt{ID: early}, Outcome: bluetooth.OutcomeFailed})
	h.waitTypes(EventBluetoothPairingRequested, EventBluetoothPairingEnded)
	if o := h.captureEvents()[1].outcome; o == nil || o.AttemptID != common.Id(early) {
		t.Fatalf("outcome %+v", o)
	}
	if err := h.m.AnswerPairing(b.SessionId, b, common.Id(late), true); !errors.Is(err, ErrAttemptUnknown) {
		t.Fatalf("answer to the unreported attempt: %v", err)
	}

	time.Sleep(20 * time.Millisecond)
	if _, _, p := h.bt.state(); len(p) != 2 {
		t.Fatalf("retried before RetryAfter: %v", p)
	}
	h.clk.set(sourceWait + time.Second)
	eventually(t, "close retried", func() bool { _, _, p := h.bt.state(); return slices.Equal(p, []bool{true, false, false}) })
	h.clk.set(sourceWait + 5*time.Second)
	time.Sleep(20 * time.Millisecond)
	if _, _, p := h.bt.state(); len(p) != 3 {
		t.Fatalf("closed again after it succeeded: %v", p)
	}
}

// Verifies: FR-AUDIO-008 (a media client that cannot be killed does not
// keep the controller up: it is brought to rest while the session waits in
// cleanup_failed for the client).
func TestCaptureStopWhenKillFails(t *testing.T) {
	h := newCapHarness(t)
	b := h.prepareCapture()
	h.grant()
	eventually(t, "the media client runs", func() bool { return h.run.starts() == 1 })
	h.run.handle(0).setKillErr(errors.New("kill: operation not permitted"))
	if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
		t.Fatalf("stop: %v", err)
	}
	eventually(t, "the controller at rest", func() bool { _, s, _ := h.bt.state(); return s == 1 && !h.bt.isStarted() })
	if h.state() != nodeapi.CleanupFailed {
		t.Fatalf("state %s", h.state())
	}
}

// Verifies: FR-AUDIO-008, NFR-PLAY-002 (a Stop answers within
// StopCaptureWait while the controller is still being brought to rest:
// cleanup_failed, then the session clears and is reported once the stop
// finished; Close is bounded the same way).
func TestCaptureStopBounded(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		h := newCapHarnessWith(t, func(c *Config) { c.Timing.StopCaptureWait = 50 * time.Millisecond })
		b := h.prepareCapture()
		release := make(chan struct{})
		h.bt.mu.Lock()
		h.bt.onStop = func() { <-release }
		h.bt.mu.Unlock()
		begin := time.Now()
		if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
			t.Fatalf("stop: %v", err)
		}
		if d := time.Since(begin); d > 2*time.Second {
			t.Fatalf("stop took %v", d)
		}
		if h.state() != nodeapi.CleanupFailed {
			t.Fatalf("state %s", h.state())
		}
		close(release)
		eventually(t, "cleared once at rest", func() bool { return !h.m.Holds() })
		if _, s, _ := h.bt.state(); s != 1 {
			t.Fatalf("stops %d", s)
		}
		eventually(t, "local_session_cleared", h.cleared)
	})
	t.Run("close", func(t *testing.T) {
		h := newCapHarnessWith(t, func(c *Config) { c.Timing.CloseWait = 50 * time.Millisecond })
		h.prepareCapture()
		release := make(chan struct{})
		defer close(release)
		h.bt.mu.Lock()
		h.bt.onStop = func() { <-release }
		h.bt.mu.Unlock()
		begin := time.Now()
		h.m.Close()
		if d := time.Since(begin); d > 2*time.Second {
			t.Fatalf("close took %v", d)
		}
	})
}
