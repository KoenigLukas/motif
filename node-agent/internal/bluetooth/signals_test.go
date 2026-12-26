package bluetooth

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// inject delivers a signal to the controller without the fake's daemons
// having sent it: a forged one, or a name change of the bus daemon.
func (f *fakeBus) inject(sigs ...*dbus.Signal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range sigs {
		if f.subs > 0 {
			f.sigs <- s
		}
	}
}

// from is s with another sender.
func from(sender string, s *dbus.Signal) *dbus.Signal {
	out := *s
	out.Sender = sender
	return &out
}

var markers atomic.Int64

// marked sends a harmless adapter change from sender and reports whether
// the controller applied it. The signal loop works in order, so every
// signal injected before has been looked at when this returns.
func marked(t *testing.T, f *fakeBus, c *Controller, sender string) bool {
	t.Helper()
	return markedAt(t, f, c, sender, DefaultAdapter)
}

// alsaMarker is a BlueALSA object for the markers BlueALSA sends.
const alsaMarker = alsaRoot + "/marker"

// markedAt is marked with the marker about the object path.
func markedAt(t *testing.T, f *fakeBus, c *Controller, sender string, path dbus.ObjectPath) bool {
	t.Helper()
	name := fmt.Sprintf("Marker%d", markers.Add(1))
	f.inject(from(sender, propsChanged(path, adapterIface, name, true)))
	// The end marker comes from an owner the controller knows, about one
	// of its own objects: BlueALSA's when it has one, so it passes while
	// bluetoothd is gone.
	trusted, endPath := f.ownerOf(alsaName), alsaMarker
	if trusted == "" {
		trusted, endPath = f.ownerOf(bluezName), DefaultAdapter
	}
	end := fmt.Sprintf("End%d", markers.Add(1))
	f.inject(from(trusted, propsChanged(endPath, adapterIface, end, true)))
	waitFor(t, "the end marker", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.objs.boolProp(endPath, adapterIface, end)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.objs.boolProp(path, adapterIface, name)
}

// ownerOf is the name owner the test told the controller last.
func (f *fakeBus) ownerOf(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owners[name]
}

// changeOwner tells the controller, as the bus daemon, that name has a new
// owner.
func (f *fakeBus) changeOwner(name, owner string) {
	f.mu.Lock()
	old := f.owners[name]
	if owner == "" {
		delete(f.owners, name)
	} else {
		f.owners[name] = owner
	}
	f.mu.Unlock()
	f.inject(nameOwnerChanged(name, old, owner))
}

const recordedPCM = dbus.ObjectPath("/org/bluealsa/hci0/dev_11_22_33_44_55_66/a2dpsnk/source")

func pcmAdded() *dbus.Signal {
	return ifacesAdded(recordedPCM, pcmIface, map[string]dbus.Variant{
		"Device":    dbus.MakeVariant(peerPath),
		"Transport": dbus.MakeVariant("A2DP-source"),
		"Mode":      dbus.MakeVariant("source"),
	})
}

// Verifies: FR-AUDIO-002, FR-AUDIO-008 (only bluetoothd and BlueALSA change
// the controller's view: a signal another local process sends to the
// agent's unique name fakes no pairing outcome, no source change, removes
// no device and plants no PCM).
func TestForeignSignalsDropped(t *testing.T) {
	f, c, ev := connectedPeer(t, fastTiming())
	c.mu.Lock()
	tr := c.objs.transportOf(peerPath)
	c.mu.Unlock()
	if tr == "" {
		t.Fatal("no transport")
	}
	const forger = ":1.99"
	removes := f.called(adapterIface + ".RemoveDevice")
	f.inject(
		from(forger, ifacesAdded(otherPath, deviceIface, map[string]dbus.Variant{
			"Paired": dbus.MakeVariant(true), "Bonded": dbus.MakeVariant(true),
		})),
		from(forger, ifacesRemoved(tr, transportIface)),
		from(forger, propsChanged(peerPath, deviceIface, "Connected", false)),
		from(forger, propsChanged(tr, transportIface, "State", "idle")),
		from(forger, ifacesAdded(otherPath+"/a2dpsnk/source", pcmIface, map[string]dbus.Variant{
			"Device": dbus.MakeVariant(otherPath), "Transport": dbus.MakeVariant("A2DP-source"),
		})),
		from("", propsChanged(peerPath, deviceIface, "Connected", false)),
	)
	if marked(t, f, c, forger) {
		t.Error("a signal of another sender was applied")
	}
	expectNoEvent(t, ev, 50*time.Millisecond)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.objs.has(otherPath, deviceIface) || c.objs.has(otherPath+"/a2dpsnk/source", pcmIface) {
		t.Error("a forged object is in the tree")
	}
	if c.objs.transportOf(peerPath) != tr || !c.objs.boolProp(peerPath, deviceIface, "Connected") {
		t.Error("the forged disconnect changed the tree")
	}
	if n := f.called(adapterIface + ".RemoveDevice"); n != removes {
		t.Errorf("%d RemoveDevice calls after the forged bond", n-removes)
	}
}

// Verifies: FR-AUDIO-016, FR-AUDIO-008 (a bluetoothd restart during the
// session drops the old daemon's objects: the connected phone's transport
// loss is the normal source_disconnected, the phantom device is gone, the
// controller reports itself lost, and Stop still reaches rest without
// unregistering an agent the new daemon never had).
func TestBlueZRestartDropsCache(t *testing.T) {
	f, c, ev := connectedPeer(t, fastTiming())
	f.inject(pcmAdded())
	waitFor(t, "the PCM", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.objs.has(recordedPCM, pcmIface)
	})
	f.changeOwner(bluezName, ":1.42")
	expectEvent(t, ev, SourceDisconnected)
	expectEvent(t, ev, ControllerLost)
	c.mu.Lock()
	phantom := c.objs.has(peerPath, deviceIface) || c.objs.transportOf(peerPath) != "" || c.objs.has(DefaultAdapter, adapterIface)
	pcm := c.objs.has(recordedPCM, pcmIface)
	agentOn := c.run.agentOn
	c.mu.Unlock()
	if phantom {
		t.Error("objects of the old bluetoothd are still in the tree")
	}
	if !pcm {
		t.Error("BlueALSA's objects were dropped with bluetoothd's")
	}
	if agentOn {
		t.Error("the agent counts as registered with the new daemon")
	}
	unregisters := f.called(agentMgrIface + ".UnregisterAgent")
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if f.called(agentMgrIface+".UnregisterAgent") != unregisters {
		t.Error("Stop unregistered the agent at the new daemon")
	}
	if !f.rf.isBlocked() || f.objs.has(peerPath, deviceIface) {
		t.Error("not at rest after the stop")
	}
}

// Verifies: FR-AUDIO-008 (Stop closes pairing before it unregisters the
// agent, then reads the bonds afresh, so a bond made after the signal loop
// ended is removed too).
func TestStopClosesPairingFirstAndRereadsBonds(t *testing.T) {
	f := newFakeBus(t)
	c, _ := started(t, f, fastTiming())
	if err := c.OpenPairing(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	n := len(f.calls)
	f.onUnregister = func() {
		// BlueZ finished a bond the controller never saw.
		f.mu.Lock()
		defer f.mu.Unlock()
		f.objs.store(otherPath, deviceIface, map[string]dbus.Variant{"Paired": dbus.MakeVariant(true)})
	}
	f.mu.Unlock()
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls[n:]
	at := func(prefix string) int {
		for i, call := range calls {
			if strings.HasPrefix(call, prefix) {
				return i
			}
		}
		t.Fatalf("no call %s in %v", prefix, calls)
		return -1
	}
	pairable := at(propsIface + ".Set Pairable=false")
	discoverable := at(propsIface + ".Set Discoverable=false")
	unregister := at(agentMgrIface + ".UnregisterAgent")
	reread := at(objMgrIface + ".GetManagedObjects")
	remove := at(adapterIface + ".RemoveDevice " + string(DefaultAdapter))
	if pairable >= unregister || discoverable >= unregister || unregister >= reread || reread >= remove {
		t.Errorf("Stop order %v", calls)
	}
	if f.objs.has(otherPath, deviceIface) {
		t.Error("the bond made during Stop is still there")
	}
}
