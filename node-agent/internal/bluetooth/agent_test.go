package bluetooth

import (
	"errors"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Verifies: FR-AUDIO-002 (each RequestConfirmation is an attempt with a
// six-digit code; decline, expiry, replacement and cancel end it without a
// bond, and a later answer is refused).
func TestAttemptEnds(t *testing.T) {
	cases := []struct {
		name    string
		limit   time.Duration
		act     func(t *testing.T, f *fakeBus, c *Controller, ev <-chan Event, a Attempt)
		outcome Outcome
	}{
		{"declined", 10 * time.Second, func(t *testing.T, _ *fakeBus, c *Controller, _ <-chan Event, a Attempt) {
			if err := c.Answer(a.ID, false); err != nil {
				t.Fatal(err)
			}
		}, OutcomeFailed},
		{"no answer within the limit", 50 * time.Millisecond, func(*testing.T, *fakeBus, *Controller, <-chan Event, Attempt) {}, OutcomeExpired},
		{"cancelled by BlueZ", 10 * time.Second, func(t *testing.T, f *fakeBus, _ *Controller, _ <-chan Event, _ Attempt) {
			if e := f.agent().Cancel(bluezUniq); e != nil {
				t.Fatal(e)
			}
		}, OutcomeExpired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBus(t)
			tm := fastTiming()
			tm.AttemptLimit = tc.limit
			c, ev := started(t, f, tm)
			f.addDevice(peerPath, false)
			res := confirm(f, peerPath, 7)
			req := expectEvent(t, ev, PairingRequested)
			tc.act(t, f, c, ev, req.Attempt)
			end := expectEvent(t, ev, PairingEnded)
			if end.Outcome != tc.outcome || end.Attempt.ID != req.Attempt.ID {
				t.Errorf("outcome %v of %v, want %v", end.Outcome, end.Attempt.ID, tc.outcome)
			}
			if e := result(t, res); e == nil || e.Name != errRejected {
				t.Errorf("RequestConfirmation: %v, want Rejected", e)
			}
			for _, accept := range []bool{true, false} {
				if err := c.Answer(req.Attempt.ID, accept); !errors.Is(err, ErrAttemptOver) {
					t.Errorf("late Answer(%v): %v, want ErrAttemptOver", accept, err)
				}
			}
			if err := c.Answer(newAttemptID(), true); !errors.Is(err, ErrAttemptUnknown) {
				t.Errorf("unknown attempt: %v", err)
			}
		})
	}
}

// Verifies: FR-AUDIO-002 (after an accept the outcome follows the phone:
// failed when the device goes, its link drops or the bound passes). The
// bound (PairBound) is the rule relied on; "link dropped before the bond"
// is inferred, not recorded: the contact test holds no declined or
// abandoned pairing.
func TestAcceptedAttemptFails(t *testing.T) {
	cases := []struct {
		name  string
		bound time.Duration
		after func(f *fakeBus)
	}{
		{"device removed", 10 * time.Second, func(f *fakeBus) {
			f.emit(ifacesRemoved(peerPath, deviceIface))
		}},
		{"link dropped before the bond (inferred)", 10 * time.Second, func(f *fakeBus) {
			f.emit(propsChanged(peerPath, deviceIface, "Connected", false))
		}},
		{"bound passed", 50 * time.Millisecond, func(*fakeBus) {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBus(t)
			tm := fastTiming()
			tm.PairBound = tc.bound
			c, ev := started(t, f, tm)
			f.addDevice(peerPath, false)
			res := confirm(f, peerPath, 5)
			req := expectEvent(t, ev, PairingRequested)
			if err := c.Answer(req.Attempt.ID, true); err != nil {
				t.Fatal(err)
			}
			if e := result(t, res); e != nil {
				t.Fatal(e)
			}
			tc.after(f)
			end := expectEvent(t, ev, PairingEnded)
			if end.Outcome != OutcomeFailed {
				t.Errorf("outcome %v", end.Outcome)
			}
			// The device is no longer the session's: its services are
			// refused, and a late bond is removed.
			if e := f.agent().AuthorizeService(bluezUniq, peerPath, "0000110d-0000-1000-8000-00805f9b34fb"); e == nil {
				t.Error("AuthorizeService granted after the failure")
			}
			if _, _, err := c.sourceDevice(); !errors.Is(err, ErrNoSource) {
				t.Errorf("source after failure: %v", err)
			}
		})
	}
}

// Verifies: FR-AUDIO-002 (PIN, passkey and Just Works are refused; calls not
// from bluetoothd are refused without an attempt).
func TestAgentRefusals(t *testing.T) {
	f := newFakeBus(t)
	_, ev := started(t, f, fastTiming())
	g := f.agent()
	if _, e := g.RequestPinCode(bluezUniq, peerPath); e == nil || e.Name != errRejected {
		t.Errorf("RequestPinCode: %v", e)
	}
	if _, e := g.RequestPasskey(bluezUniq, peerPath); e == nil || e.Name != errRejected {
		t.Errorf("RequestPasskey: %v", e)
	}
	if e := g.RequestAuthorization(bluezUniq, peerPath); e == nil || e.Name != errRejected {
		t.Errorf("RequestAuthorization: %v", e)
	}
	if e := g.DisplayPinCode(bluezUniq, peerPath, "0000"); e == nil {
		t.Error("DisplayPinCode accepted")
	}
	if e := g.DisplayPasskey(bluezUniq, peerPath, 1, 0); e == nil {
		t.Error("DisplayPasskey accepted")
	}
	for name, call := range map[string]func() *dbus.Error{
		"foreign sender": func() *dbus.Error { return g.RequestConfirmation(":1.99", peerPath, 1) },
		"other adapter":  func() *dbus.Error { return g.RequestConfirmation(bluezUniq, "/org/bluez/hci1/dev_X", 1) },
		"seven digits":   func() *dbus.Error { return g.RequestConfirmation(bluezUniq, peerPath, 1000000) },
	} {
		if e := call(); e == nil || e.Name != errRejected {
			t.Errorf("%s: %v", name, e)
		}
	}
	expectNoEvent(t, ev, 50*time.Millisecond)
}

// Verifies: ADR 0077 point 2 (AuthorizeService only for the confirmed
// device; any other device is refused and removed).
func TestAuthorizeService(t *testing.T) {
	f := newFakeBus(t)
	c, ev := started(t, f, fastTiming())
	f.addDevice(otherPath, false)
	if e := f.agent().AuthorizeService(bluezUniq, otherPath, "0000110d-0000-1000-8000-00805f9b34fb"); e == nil {
		t.Fatal("granted without a confirmed attempt")
	}
	waitFor(t, "unconfirmed device removed", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return !f.objs.has(otherPath, deviceIface)
	})
	bondPeer(t, f, c, ev)
	if e := f.agent().AuthorizeService(bluezUniq, peerPath, "0000110d-0000-1000-8000-00805f9b34fb"); e != nil {
		t.Errorf("confirmed device refused: %v", e)
	}
	if e := f.agent().AuthorizeService(":1.99", peerPath, "0000110d-0000-1000-8000-00805f9b34fb"); e == nil {
		t.Error("granted to a call not from bluetoothd")
	}
	// Once bonded, no other phone pairs in this session.
	if e := f.agent().RequestConfirmation(bluezUniq, otherPath, 9); e == nil {
		t.Error("second phone could pair")
	}
}

// Verifies: ADR 0077 point 2 (a bond the agent did not confirm is removed at
// once, while the confirmed one stays).
func TestForeignBondRemoved(t *testing.T) {
	f := newFakeBus(t)
	c, ev := started(t, f, fastTiming())
	f.addDevice(otherPath, false)
	f.emit(propsChanged(otherPath, deviceIface, "Bonded", true))
	waitFor(t, "foreign bond removed", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return !f.objs.has(otherPath, deviceIface)
	})
	bondPeer(t, f, c, ev)
	f.addDevice(otherPath, true)
	waitFor(t, "second foreign bond removed", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return !f.objs.has(otherPath, deviceIface)
	})
	f.mu.Lock()
	kept := f.objs.has(peerPath, deviceIface)
	f.mu.Unlock()
	if !kept {
		t.Error("the confirmed bond was removed")
	}
}
