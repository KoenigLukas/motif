package bluetooth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Verifies: FR-AUDIO-001, ADR 0077 point 1 (blocked and off at rest; the
// unblock, the power retry over Failed and Busy, the alias, the agent).
func TestStartBringsUpAndStopRestores(t *testing.T) {
	f := newFakeBus(t)
	c := New(f, f.rf, Options{Timing: fastTiming()})
	ev, err := c.Start(context.Background(), Config{DeviceName: "Living room"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if f.rf.isBlocked() || f.rf.unblocks != 1 {
		t.Errorf("rfkill after Start: blocked %v, unblocks %d", f.rf.isBlocked(), f.rf.unblocks)
	}
	if !f.adapterBool("Powered") || f.adapterBool("Pairable") || f.adapterBool("Discoverable") {
		t.Errorf("after Start: Powered %v Pairable %v Discoverable %v", f.adapterBool("Powered"),
			f.adapterBool("Pairable"), f.adapterBool("Discoverable"))
	}
	if got := f.called(propsIface + ".Set Powered=true"); got != 3 {
		t.Errorf("Powered=true calls %d, want 3 (two Busy, one success)", got)
	}
	if a := f.objs.strProp(DefaultAdapter, adapterIface, "Alias"); a != "Living room" {
		t.Errorf("Alias %q", a)
	}
	for _, m := range []string{"PairableTimeout=0", "DiscoverableTimeout=0"} {
		if f.called(propsIface+".Set "+m) != 1 {
			t.Errorf("%s not set", m)
		}
	}
	if f.called(agentMgrIface+".RegisterAgent") != 1 || f.called(agentMgrIface+".RequestDefaultAgent") != 1 {
		t.Error("agent not registered as default")
	}
	_ = f.agent()

	if err := c.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !f.rf.isBlocked() || f.adapterBool("Powered") || f.adapterBool("Pairable") || f.adapterBool("Discoverable") {
		t.Error("Stop did not reach the rest state")
	}
	if f.called(agentMgrIface+".UnregisterAgent") != 1 {
		t.Error("agent not unregistered")
	}
	if len(f.exported) != 0 {
		t.Error("agent still exported")
	}
	if _, ok := <-ev; ok {
		t.Error("events not closed by Stop")
	}
	n := len(f.calls)
	if err := c.Stop(); err != nil || len(f.calls) != n {
		t.Errorf("second Stop: %v, %d new calls", err, len(f.calls)-n)
	}
	// Started again for the next session.
	if _, err := c.Start(context.Background(), Config{DeviceName: "Living room"}); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if _, err := c.Start(context.Background(), Config{DeviceName: "x"}); !errors.Is(err, ErrStarted) {
		t.Errorf("Start while started: %v", err)
	}
	_ = c.Stop()
}

// Verifies: FR-AUDIO-008 (Stop goes through every step and reports every
// failure).
func TestStopContinuesAfterErrors(t *testing.T) {
	f := newFakeBus(t)
	c, _ := started(t, f, fastTiming())
	f.addDevice(otherPath, false)
	f.mu.Lock()
	f.fail[agentMgrIface+".UnregisterAgent"] = "org.freedesktop.DBus.Error.NoReply"
	f.fail[adapterIface+".RemoveDevice"] = "org.bluez.Error.Failed"
	f.mu.Unlock()
	// A bond the stop must remove, which BlueZ refuses to remove.
	f.emit(propsChanged(otherPath, deviceIface, "Paired", true))
	waitFor(t, "the bond seen", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.objs.bonded(otherPath)
	})
	err := c.Stop()
	if err == nil || !strings.Contains(err.Error(), "unregister") || !strings.Contains(err.Error(), "remove a device") {
		t.Fatalf("Stop error %v", err)
	}
	if !f.rf.isBlocked() || f.adapterBool("Powered") || f.adapterBool("Pairable") || f.adapterBool("Discoverable") {
		t.Error("Stop did not reach the rest state after errors")
	}
	if c.Stop() != nil {
		t.Error("second Stop not idempotent")
	}
}

// Verifies: IR-PLAY-003 (the pairing window opens and closes on request,
// without BlueZ timeouts), FR-AUDIO-002.
func TestPairingWindow(t *testing.T) {
	f := newFakeBus(t)
	c := New(f, f.rf, Options{Timing: fastTiming()})
	if err := c.OpenPairing(context.Background()); !errors.Is(err, ErrNotStarted) {
		t.Errorf("OpenPairing before Start: %v", err)
	}
	c, _ = started(t, f, fastTiming())
	if err := c.OpenPairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	// pairing.json open_readback
	if !f.adapterBool("Pairable") || !f.adapterBool("Discoverable") {
		t.Error("pairing not open")
	}
	if err := c.ClosePairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	// pairing.json closed_readback
	if f.adapterBool("Pairable") || f.adapterBool("Discoverable") {
		t.Error("pairing not closed")
	}
	if err := c.OpenPairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = c.Stop()
	if f.adapterBool("Pairable") || f.adapterBool("Discoverable") {
		t.Error("Stop left pairing open")
	}
}

// Verifies: FR-AUDIO-002, FR-AUDIO-001, ADR 0077 points 2 and 3: the
// recorded pairing (step d), the transport (e), pause and resume (f, f2) and
// the disconnect (g), replayed in order.
func TestRecordedSessionReplay(t *testing.T) {
	f := newFakeBus(t)
	c, ev := started(t, f, fastTiming())
	if err := c.OpenPairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	d := stepEvents(t, "d")
	before, rest := until(d, func(r recorded) bool { return r.Kind == "agent" })
	replay(t, f, before, nil)
	if rest[0].Name != "RequestConfirmation" {
		t.Fatalf("first agent call %s", rest[0].Name)
	}
	res := confirm(f, peerPath, 42)
	req := expectEvent(t, ev, PairingRequested)
	if req.Attempt.Code != "000042" || req.Attempt.Device != peerPath || req.At.IsZero() {
		t.Errorf("attempt %+v", req.Attempt)
	}
	if err := c.Answer(req.Attempt.ID, true); err != nil {
		t.Fatal(err)
	}
	if e := result(t, res); e != nil {
		t.Fatalf("RequestConfirmation after accept: %v", e)
	}
	// The rest of step d: Bonded, Paired and AuthorizeService (110e).
	replay(t, f, rest[1:], func(r recorded) {
		if r.Name != "AuthorizeService" {
			t.Fatalf("agent call %s", r.Name)
		}
		if e := f.agent().AuthorizeService(bluezUniq, peerPath, "0000110e-0000-1000-8000-00805f9b34fb"); e != nil {
			t.Errorf("AuthorizeService of the confirmed device: %v", e)
		}
	})
	end := expectEvent(t, ev, PairingEnded)
	if end.Outcome != OutcomePaired || end.Attempt.ID != req.Attempt.ID {
		t.Errorf("outcome %v of %v", end.Outcome, end.Attempt.ID)
	}
	if f.called(adapterIface+".RemoveDevice") != 0 {
		t.Error("the confirmed bond was removed")
	}
	// Step e: the transport appears idle, then goes active.
	replay(t, f, stepEvents(t, "e"), func(recorded) {
		if e := f.agent().AuthorizeService(bluezUniq, peerPath, "0000110d-0000-1000-8000-00805f9b34fb"); e != nil {
			t.Errorf("AuthorizeService 110d: %v", e)
		}
	})
	expectEvent(t, ev, SourceConnected)
	expectEvent(t, ev, SourceActive)
	// Step f: paused (idle), the device stays connected; f2: resumed.
	replay(t, f, stepEvents(t, "f"), nil)
	expectEvent(t, ev, SourceIdle)
	replay(t, f, stepEvents(t, "f2"), nil)
	expectEvent(t, ev, SourceActive)
	// Step g, up to the disconnect: the transport and PCM go, then
	// Connected=false; one SourceDisconnected.
	g := stepEvents(t, "g")
	down, _ := until(g, func(r recorded) bool {
		return r.Name == sigPropsChanged && strings.Contains(string(r.Args[1]), `"Connected":{"sig":"b","v":true}`)
	})
	replay(t, f, down, nil)
	expectEvent(t, ev, SourceDisconnected)
	expectNoEvent(t, ev, 50*time.Millisecond)
}

// bondPeer pairs the recorded laptop through an accepted attempt.
func bondPeer(t *testing.T, f *fakeBus, c *Controller, ev <-chan Event) {
	t.Helper()
	d := stepEvents(t, "d")
	before, rest := until(d, func(r recorded) bool { return r.Kind == "agent" })
	replay(t, f, before, nil)
	res := confirm(f, peerPath, 123456)
	req := expectEvent(t, ev, PairingRequested)
	if err := c.Answer(req.Attempt.ID, true); err != nil {
		t.Fatal(err)
	}
	if e := result(t, res); e != nil {
		t.Fatal(e)
	}
	replay(t, f, rest[1:], func(recorded) {})
	if e := expectEvent(t, ev, PairingEnded); e.Outcome != OutcomePaired {
		t.Fatalf("outcome %v", e.Outcome)
	}
}

// Verifies: FR-AUDIO-008 (Stop removes the session's bond and any other).
func TestStopRemovesBonds(t *testing.T) {
	f := newFakeBus(t)
	c, ev := started(t, f, fastTiming())
	bondPeer(t, f, c, ev)
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if f.objs.has(peerPath, deviceIface) {
		t.Error("removal.json device_object_removed: the bond is still there")
	}
}

// Verifies: FR-AUDIO-008, ADR 0077 point 1 (Reset brings a controller left
// unblocked, powered, pairable and bonded by an earlier run of the agent
// to rest; it refuses while a session runs and goes on after a failure).
func TestReset(t *testing.T) {
	leftOver := func(t *testing.T) *fakeBus {
		f := newFakeBus(t)
		f.rf.blocked = false
		f.objs.store(DefaultAdapter, adapterIface, map[string]dbus.Variant{
			"Powered": dbus.MakeVariant(true), "Pairable": dbus.MakeVariant(true), "Discoverable": dbus.MakeVariant(true),
		})
		f.objs.store(otherPath, deviceIface, map[string]dbus.Variant{
			"Adapter": dbus.MakeVariant(DefaultAdapter), "Paired": dbus.MakeVariant(true), "Bonded": dbus.MakeVariant(true),
		})
		return f
	}
	t.Run("at rest", func(t *testing.T) {
		f := leftOver(t)
		c := New(f, f.rf, Options{Timing: fastTiming()})
		if err := c.Reset(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !f.rf.isBlocked() || f.adapterBool("Powered") || f.adapterBool("Pairable") || f.adapterBool("Discoverable") {
			t.Error("not at rest after Reset")
		}
		if f.objs.has(otherPath, deviceIface) {
			t.Error("the bond left over is still there")
		}
		if _, err := c.Start(context.Background(), Config{DeviceName: "Living room"}); err != nil {
			t.Fatalf("Start after Reset: %v", err)
		}
		if err := c.Reset(t.Context()); !errors.Is(err, ErrStarted) {
			t.Fatalf("Reset during a session: %v", err)
		}
		if err := c.Stop(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("closing pairing refused on an adapter that is off", func(t *testing.T) {
		f := leftOver(t)
		f.objs.store(DefaultAdapter, adapterIface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(false)})
		f.fail[propsIface+".Set Discoverable=false"] = "org.bluez.Error.Failed"
		c := New(f, f.rf, Options{Timing: fastTiming()})
		if err := c.Reset(t.Context()); err != nil {
			t.Fatalf("Reset with the adapter off: %v", err)
		}
		if !f.rf.isBlocked() || f.objs.has(otherPath, deviceIface) {
			t.Error("not at rest after Reset")
		}
	})
	t.Run("a step fails", func(t *testing.T) {
		f := leftOver(t)
		f.fail[adapterIface+".RemoveDevice"] = "org.bluez.Error.Failed"
		c := New(f, f.rf, Options{Timing: fastTiming()})
		if err := c.Reset(t.Context()); err == nil || !strings.Contains(err.Error(), "remove a device") {
			t.Fatalf("Reset error %v", err)
		}
		if !f.rf.isBlocked() || f.adapterBool("Powered") {
			t.Error("Reset stopped at the failed step")
		}
	})
}
