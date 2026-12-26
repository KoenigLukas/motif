package bluetooth

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
)

const (
	otherAddr = "AA:BB:CC:DD:EE:FF"
	thirdAddr = "0A:0B:0C:0D:0E:0F"
	thirdPath = dbus.ObjectPath("/org/bluez/hci0/dev_0A_0B_0C_0D_0E_0F")
	audioUUID = "0000110d-0000-1000-8000-00805f9b34fb"
)

var idA, idB, idC = PhoneID{1}, PhoneID{2}, PhoneID{3}

// memStore is a PhoneStore in memory.
type memStore struct {
	mu    sync.Mutex
	file  map[PhoneID]string
	saves int
	err   error
}

func (s *memStore) Load() map[PhoneID]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.file)
}

func (s *memStore) Save(m map[PhoneID]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.saves++
	s.file = maps.Clone(m)
	return nil
}

func (s *memStore) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// holdBond puts a bond of an earlier session into BlueZ, not connected.
func (f *fakeBus) holdBond(path dbus.ObjectPath, addr string, trusted bool) {
	f.objs.store(path, deviceIface, map[string]dbus.Variant{
		"Adapter": dbus.MakeVariant(DefaultAdapter), "Address": dbus.MakeVariant(addr),
		"Alias": dbus.MakeVariant("alias"), "Name": dbus.MakeVariant("Phone " + addr[:2]),
		"Connected": dbus.MakeVariant(false), "Paired": dbus.MakeVariant(true),
		"Bonded": dbus.MakeVariant(true), "Trusted": dbus.MakeVariant(trusted),
	})
}

// newPhone announces a phone without a bond, connected.
func (f *fakeBus) newPhone(path dbus.ObjectPath, addr string) {
	f.addDevice(path, false)
	f.emit(propsChanged(path, deviceIface, "Address", addr, "Name", "New phone"))
}

// bond gives a phone a key as BlueZ does: Bonded and Paired are signalled
// only when they change, so not for a phone that pairs again.
func (f *fakeBus) bond(path dbus.ObjectPath) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range []string{"Bonded", "Paired"} {
		if !f.objs.boolProp(path, deviceIface, p) {
			f.emitLocked(propsChanged(path, deviceIface, p, true))
		}
	}
}

func (f *fakeBus) linkUp(path dbus.ObjectPath) {
	f.emit(propsChanged(path, deviceIface, "Connected", true))
}

func phoneTransport(path dbus.ObjectPath) *dbus.Signal {
	return ifacesAdded(path+"/fd9", transportIface, map[string]dbus.Variant{
		"Device": dbus.MakeVariant(path), "UUID": dbus.MakeVariant(a2dpSink), "State": dbus.MakeVariant("idle"),
	})
}

func (f *fakeBus) deviceBool(path dbus.ObjectPath, name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objs.boolProp(path, deviceIface, name)
}

func (f *fakeBus) authorize(path dbus.ObjectPath) *dbus.Error {
	return f.agent().AuthorizeService(bluezUniq, path, audioUUID)
}

// startedPhones starts a session with remembered phones and opens pairing.
func startedPhones(t *testing.T, f *fakeBus, s *memStore, tm Timing, p Phones) (*Controller, <-chan Event) {
	t.Helper()
	c := New(f, f.rf, Options{Timing: tm, Phones: s})
	all, err := c.Start(context.Background(), Config{DeviceName: "Living room", Phones: &p})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ev := make(chan Event, 64)
	go func() {
		defer close(ev)
		for e := range all {
			if e.Kind != PlaybackChanged && e.Kind != TrackChanged {
				ev <- e
			}
		}
	}()
	t.Cleanup(func() { _ = c.Stop() })
	if err := c.OpenPairing(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, ev
}

// seen waits until the controller has applied what the fake emitted.
func seen(t *testing.T, c *Controller, what string, cond func(o objects) bool) {
	t.Helper()
	waitFor(t, what, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return cond(c.objs)
	})
}

func seenLink(t *testing.T, c *Controller, path dbus.ObjectPath, up bool) {
	t.Helper()
	seen(t, c, "the link state", func(o objects) bool { return o.boolProp(path, deviceIface, "Connected") == up })
}

// Verifies: FR-AUDIO-024, FR-AUDIO-008 (a bond the server does not name goes
// after power-on and before the agent is registered; a removal that fails
// fails the start).
func TestStartDropsForgottenPhones(t *testing.T) {
	bus := func(t *testing.T) (*fakeBus, *memStore) {
		f := newFakeBus(t)
		f.holdBond(peerPath, peerAddr, false)
		f.holdBond(otherPath, otherAddr, false) // in the file, not in Known
		f.holdBond(thirdPath, thirdAddr, true)  // named, but Trusted
		return f, &memStore{file: map[PhoneID]string{idA: peerAddr, idB: otherAddr, idC: thirdAddr}}
	}
	t.Run("removed", func(t *testing.T) {
		f, s := bus(t)
		startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA, idC}})
		if !f.deviceBool(peerPath, "Paired") || f.deviceBool(otherPath, "Paired") || f.deviceBool(thirdPath, "Paired") {
			t.Error("not exactly the known bond is left")
		}
		if got := s.Load(); len(got) != 2 || got[idA] != peerAddr || got[idC] != thirdAddr {
			t.Errorf("record holds %d phones", len(got))
		}
		var last, agent int
		f.mu.Lock()
		defer f.mu.Unlock()
		for i, call := range f.calls {
			switch {
			case strings.HasPrefix(call, adapterIface+".RemoveDevice"):
				last = i
			case strings.HasPrefix(call, agentMgrIface+".RegisterAgent"):
				agent = i
			}
		}
		if last > agent {
			t.Error("a bond was removed after the agent was registered")
		}
	})
	t.Run("a removal fails", func(t *testing.T) {
		f, s := bus(t)
		f.fail[adapterIface+".RemoveDevice"] = "org.bluez.Error.Failed"
		c := New(f, f.rf, Options{Timing: fastTiming(), Phones: s})
		_, err := c.Start(context.Background(), Config{DeviceName: "x", Phones: &Phones{Known: []PhoneID{idA}}})
		if err == nil || f.called(agentMgrIface+".RegisterAgent") != 0 || !f.rf.isBlocked() {
			t.Errorf("Start %v, blocked %v", err, f.rf.isBlocked())
		}
	})
	t.Run("no store", func(t *testing.T) {
		f, _ := bus(t)
		c := New(f, f.rf, Options{Timing: fastTiming()})
		if _, err := c.Start(context.Background(), Config{DeviceName: "x", Phones: &Phones{}}); err == nil {
			t.Error("started without a store")
		}
	})
}

// Verifies: FR-AUDIO-024, FR-AUDIO-016 (the starter's phone connects without
// a comparison during the source wait only; it is then the one phone, comes
// back in the grace, and its bond outlasts the session).
func TestRememberedPhoneConnects(t *testing.T) {
	f := newFakeBus(t)
	f.holdBond(peerPath, peerAddr, false)
	f.holdBond(otherPath, otherAddr, false)
	s := &memStore{file: map[PhoneID]string{idA: peerAddr, idB: otherAddr}}
	c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA, idB}, Starter: []PhoneID{idB, idA}})

	if err := c.ClosePairing(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.linkUp(peerPath)
	if f.authorize(peerPath) == nil {
		t.Fatal("admitted outside the source wait")
	}
	waitFor(t, "the phone disconnected", func() bool { return !f.deviceBool(peerPath, "Connected") })
	seenLink(t, c, peerPath, false)

	if err := c.OpenPairing(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, d := range []dbus.ObjectPath{peerPath, otherPath} { // both may try
		f.linkUp(d)
		if e := f.authorize(d); e != nil {
			t.Fatalf("the starter's phone refused: %v", e)
		}
	}
	expectNoEvent(t, ev, 20*time.Millisecond)
	f.emit(phoneTransport(peerPath))
	e := expectEvent(t, ev, SourceConnected)
	if e.Phone == nil || e.Phone.ID != idA || e.Phone.Name != "Phone 11" || strings.Contains(e.Phone.String(), "Phone 11") {
		t.Errorf("phone %v", e.Phone)
	}
	waitFor(t, "the other phone disconnected", func() bool { return !f.deviceBool(otherPath, "Connected") })
	if f.authorize(otherPath) == nil || f.agent().RequestConfirmation(bluezUniq, thirdPath, 1) == nil {
		t.Error("a second phone was let in")
	}

	f.emit(ifacesRemoved(peerPath+"/fd9", transportIface), propsChanged(peerPath, deviceIface, "Connected", false))
	expectEvent(t, ev, SourceDisconnected)
	if err := c.ClosePairing(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.linkUp(peerPath)
	if e := f.authorize(peerPath); e != nil {
		t.Errorf("the session's phone refused in the grace: %v", e)
	}
	f.emit(phoneTransport(peerPath))
	if e := expectEvent(t, ev, SourceConnected); e.Phone == nil || e.Phone.ID != idA {
		t.Errorf("phone after the grace %v", e.Phone)
	}
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if !f.deviceBool(peerPath, "Paired") || !f.deviceBool(otherPath, "Paired") || s.saves != 0 {
		t.Error("a remembered phone was lost or its ID changed")
	}
	if !f.rf.isBlocked() || f.adapterBool("Powered") {
		t.Error("not at rest")
	}
}

// Verifies: FR-AUDIO-024 (a phone known only for another user is refused and
// keeps its bond; a bond nobody named goes at once).
func TestAnotherUsersPhoneRefused(t *testing.T) {
	f := newFakeBus(t)
	f.holdBond(peerPath, peerAddr, false)
	s := &memStore{file: map[PhoneID]string{idA: peerAddr}}
	// idB is a starter ID the server does not list as known.
	_, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA}, Starter: []PhoneID{idB}})
	f.linkUp(peerPath)
	if f.authorize(peerPath) == nil {
		t.Fatal("another user's phone admitted")
	}
	waitFor(t, "disconnect after the refusal", func() bool { return !f.deviceBool(peerPath, "Connected") })
	// A transport BlueZ made without asking the agent.
	f.linkUp(peerPath)
	f.emit(phoneTransport(peerPath))
	waitFor(t, "disconnect of the transport", func() bool { return !f.deviceBool(peerPath, "Connected") })
	f.addDevice(thirdPath, true)
	waitFor(t, "the unknown bond removed", func() bool { return !f.deviceBool(thirdPath, "Paired") })
	if !f.deviceBool(peerPath, "Paired") {
		t.Error("the refused phone lost its bond")
	}
	expectNoEvent(t, ev, 20*time.Millisecond)
}

// Verifies: FR-AUDIO-024, FR-AUDIO-002 (a remembered phone that connects
// during a comparison is the session's phone; the attempt ends and its
// device cannot follow).
func TestRememberedPhoneBeatsComparison(t *testing.T) {
	for name, accepted := range map[string]bool{"open": false, "accepted": true} {
		t.Run(name, func(t *testing.T) {
			f := newFakeBus(t)
			f.holdBond(peerPath, peerAddr, false)
			s := &memStore{file: map[PhoneID]string{idA: peerAddr}}
			c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA}, Starter: []PhoneID{idA}})
			f.newPhone(otherPath, otherAddr)
			res := confirm(f, otherPath, 5)
			req := expectEvent(t, ev, PairingRequested)
			want := OutcomeExpired
			if accepted {
				want = OutcomeFailed
				if err := c.Answer(req.Attempt.ID, true); err != nil {
					t.Fatal(err)
				}
				if e := result(t, res); e != nil {
					t.Fatal(e)
				}
			}
			f.linkUp(peerPath)
			if e := f.authorize(peerPath); e != nil {
				t.Fatal(e)
			}
			f.emit(phoneTransport(peerPath))
			if e := expectEvent(t, ev, PairingEnded); e.Outcome != want || e.Attempt.ID != req.Attempt.ID {
				t.Errorf("outcome %v, want %v", e.Outcome, want)
			}
			if e := expectEvent(t, ev, SourceConnected); e.Phone == nil || e.Phone.ID != idA {
				t.Errorf("phone %v", e.Phone)
			}
			if !accepted && result(t, res) == nil {
				t.Error("the comparison was confirmed after it ended")
			}
			f.bond(otherPath)
			waitFor(t, "the late bond removed", func() bool { return !f.deviceBool(otherPath, "Paired") })
			if len(s.Load()) != 1 {
				t.Error("the loser was remembered")
			}
		})
	}
}

// Verifies: FR-AUDIO-024 (a newly paired phone is recorded before it is
// reported; another user's ID of the same phone stays beside the new one; a
// phone that could not be recorded is not named and loses its bond).
func TestNewPhoneIsRecorded(t *testing.T) {
	cases := []struct {
		name  string
		file  map[PhoneID]string
		start []PhoneID
		err   error
		reuse bool
		ids   int
	}{
		{name: "first pairing", file: map[PhoneID]string{}, ids: 1},
		{name: "known to another user", file: map[PhoneID]string{idA: otherAddr}, ids: 2},
		{name: "starter's ID whose bond was lost", file: map[PhoneID]string{idA: otherAddr}, start: []PhoneID{idA}, reuse: true, ids: 1},
		{name: "not writable", file: map[PhoneID]string{}, err: errors.New("disk full")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBus(t)
			s := &memStore{file: tc.file, err: tc.err}
			c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA}, Starter: tc.start})
			f.newPhone(otherPath, otherAddr)
			res := confirm(f, otherPath, 5)
			if err := c.Answer(expectEvent(t, ev, PairingRequested).Attempt.ID, true); err != nil {
				t.Fatal(err)
			}
			if e := result(t, res); e != nil {
				t.Fatal(e)
			}
			f.bond(otherPath)
			if e := expectEvent(t, ev, PairingEnded); e.Outcome != OutcomePaired {
				t.Fatalf("outcome %v", e.Outcome)
			}
			f.emit(phoneTransport(otherPath))
			e := expectEvent(t, ev, SourceConnected)
			got := s.Load()
			if len(got) != tc.ids {
				t.Fatalf("%d IDs recorded, want %d", len(got), tc.ids)
			}
			if tc.err != nil {
				if e.Phone != nil {
					t.Error("an unrecorded phone was named")
				}
			} else if e.Phone == nil || got[e.Phone.ID] != otherAddr || (e.Phone.ID == idA) != tc.reuse {
				t.Errorf("phone %v", e.Phone)
			}
			if err := c.Stop(); err != nil {
				t.Fatal(err)
			}
			if f.deviceBool(otherPath, "Paired") != (tc.err == nil) {
				t.Error("the bond and the record do not agree after Stop")
			}
		})
	}
}

// Verifies: FR-AUDIO-024, FR-AUDIO-002 (a phone that forgot the speaker pairs
// again while BlueZ still holds its old bond: the old bond reports nothing as
// paired and lets nobody in; the phone's next service request or transport
// completes the attempt).
func TestForgottenSpeakerPairsAgain(t *testing.T) {
	cases := []struct {
		name   string
		accept bool
		bound  time.Duration
		after  func(t *testing.T, f *fakeBus)
		want   Outcome
		kept   bool // the bond, once the attempt is over
	}{
		{"service request", true, time.Minute, func(t *testing.T, f *fakeBus) {
			if e := f.authorize(peerPath); e != nil {
				t.Errorf("refused: %v", e)
			}
		}, OutcomePaired, true},
		{"transport", true, time.Minute, func(_ *testing.T, f *fakeBus) { f.emit(phoneTransport(peerPath)) }, OutcomePaired, true},
		{"link drops after the accept", true, time.Minute, func(_ *testing.T, f *fakeBus) {
			f.emit(propsChanged(peerPath, deviceIface, "Connected", false))
		}, OutcomeFailed, false},
		{"nothing follows", true, 50 * time.Millisecond, func(*testing.T, *fakeBus) {}, OutcomeFailed, false},
		{"link drops before the answer", false, time.Minute, func(_ *testing.T, f *fakeBus) {
			f.emit(propsChanged(peerPath, deviceIface, "Connected", false))
		}, OutcomeExpired, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBus(t)
			f.holdBond(peerPath, peerAddr, false)
			s := &memStore{file: map[PhoneID]string{idA: peerAddr}}
			tm := fastTiming()
			tm.PairBound = tc.bound
			c, ev := startedPhones(t, f, s, tm, Phones{Known: []PhoneID{idA}, Starter: []PhoneID{idA}})
			f.linkUp(peerPath)
			seenLink(t, c, peerPath, true)
			res := confirm(f, peerPath, 5)
			req := expectEvent(t, ev, PairingRequested)
			if f.authorize(peerPath) == nil {
				t.Error("the old bond let the phone in during the comparison")
			}
			if tc.accept {
				if err := c.Answer(req.Attempt.ID, true); err != nil {
					t.Fatal(err)
				}
				if e := result(t, res); e != nil {
					t.Fatal(e)
				}
				f.bond(peerPath) // signals nothing
				expectNoEvent(t, ev, 20*time.Millisecond)
			}
			tc.after(t, f)
			if e := expectEvent(t, ev, PairingEnded); e.Outcome != tc.want {
				t.Fatalf("outcome %v, want %v", e.Outcome, tc.want)
			}
			if tc.want == OutcomePaired {
				if tc.name != "transport" {
					f.emit(phoneTransport(peerPath))
				}
				if e := expectEvent(t, ev, SourceConnected); e.Phone == nil || e.Phone.ID != idA {
					t.Errorf("phone %v", e.Phone)
				}
			} else {
				if tc.kept {
					f.linkUp(peerPath)
				}
				if f.authorize(peerPath) == nil {
					t.Error("the old bond let the phone in after the attempt")
				}
				waitFor(t, "the phone put off", func() bool { return !f.deviceBool(peerPath, "Connected") })
				expectNoEvent(t, ev, 20*time.Millisecond)
			}
			if err := c.Stop(); err != nil {
				t.Fatal(err)
			}
			if f.deviceBool(peerPath, "Paired") != tc.kept {
				t.Errorf("bond kept %v, want %v", !tc.kept, tc.kept)
			}
		})
	}
}

// Verifies: FR-AUDIO-024 (a phone that retries its pairing at once keeps its
// link; the bond of an accepted pairing that is still open goes at Stop).
func TestStopDuringPairingAgain(t *testing.T) {
	f := newFakeBus(t)
	f.holdBond(peerPath, peerAddr, false)
	s := &memStore{file: map[PhoneID]string{idA: peerAddr}}
	c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA}, Starter: []PhoneID{idA}})
	f.linkUp(peerPath)
	seenLink(t, c, peerPath, true)
	for range 2 {
		res := confirm(f, peerPath, 5)
		e := nextEvent(t, ev)
		if e.Kind == PairingEnded { // the first one, replaced
			e = nextEvent(t, ev)
		}
		if err := c.Answer(e.Attempt.ID, true); err != nil {
			t.Fatal(err)
		}
		if e := result(t, res); e != nil {
			t.Fatal(e)
		}
	}
	if f.called(adapterIface+".RemoveDevice") != 0 || !f.deviceBool(peerPath, "Connected") {
		t.Error("the retry lost its link")
	}
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if f.deviceBool(peerPath, "Paired") {
		t.Error("a bond in doubt outlasted the session")
	}
}

// acceptAgain runs a comparison of a phone whose old bond BlueZ holds, up to
// the accept.
func acceptAgain(t *testing.T, f *fakeBus, c *Controller, ev <-chan Event) {
	t.Helper()
	f.linkUp(peerPath)
	seenLink(t, c, peerPath, true)
	res := confirm(f, peerPath, 5)
	if err := c.Answer(expectEvent(t, ev, PairingRequested).Attempt.ID, true); err != nil {
		t.Fatal(err)
	}
	if e := result(t, res); e != nil {
		t.Fatal(e)
	}
}

// Verifies: FR-AUDIO-024, FR-AUDIO-008 (a bond in doubt never counts as a
// remembered one: not after a crash between the accept and the completion,
// and not when Stop could neither remove it nor write the file).
func TestBondInDoubtIsNotKept(t *testing.T) {
	for name, crash := range map[string]bool{"crash": true, "failed stop": false} {
		t.Run(name, func(t *testing.T) {
			f := newFakeBus(t)
			f.holdBond(peerPath, peerAddr, false)
			f.holdBond(otherPath, otherAddr, false)
			s := &memStore{file: map[PhoneID]string{idA: peerAddr, idB: otherAddr, idC: peerAddr}}
			c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA, idB, idC}, Starter: []PhoneID{idA}})
			acceptAgain(t, f, c, ev)
			if !crash {
				s.setErr(errors.New("disk full"))
				f.mu.Lock()
				f.fail[adapterIface+".RemoveDevice"] = "org.bluez.Error.Failed"
				f.mu.Unlock()
				if err := c.Stop(); err == nil {
					t.Fatal("Stop hides the bond it could not remove")
				}
				f.mu.Lock()
				delete(f.fail, adapterIface+".RemoveDevice")
				f.mu.Unlock()
			}
			if err := New(f, f.rf, Options{Timing: fastTiming(), Phones: s}).Reset(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.deviceBool(peerPath, "Paired") || !f.deviceBool(otherPath, "Paired") {
				t.Error("want the bond in doubt gone and the other one kept")
			}
			if got := s.Load(); len(got) != 1 || got[idB] != otherAddr {
				t.Errorf("record holds %d phones, want the other one", len(got))
			}
		})
	}
}

// Verifies: FR-AUDIO-024 (a phone whose new comparison did not complete keeps
// its IDs once its bond is gone, so its next pairing is no second entry)
func TestUnfinishedPairingKeepsIDs(t *testing.T) {
	f := newFakeBus(t)
	f.holdBond(peerPath, peerAddr, false)
	s := &memStore{file: map[PhoneID]string{idA: peerAddr, idC: peerAddr}}
	c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA, idC}, Starter: []PhoneID{idA}})
	acceptAgain(t, f, c, ev)
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if got := s.Load(); len(got) != 2 || f.deviceBool(peerPath, "Paired") {
		t.Errorf("%d IDs in the file, bond %v; want both IDs and no bond", len(got), f.deviceBool(peerPath, "Paired"))
	}
}

// Verifies: FR-AUDIO-024 (a phone that pairs again is out of the file until
// that completes, also on a second try, and then has every ID it had; it does
// not pair when the file cannot be written).
func TestPairingAgainRestoresEveryID(t *testing.T) {
	setup := func(t *testing.T) (*fakeBus, *memStore, *Controller, <-chan Event) {
		f := newFakeBus(t)
		f.holdBond(peerPath, peerAddr, false)
		s := &memStore{file: map[PhoneID]string{idA: peerAddr, idB: otherAddr, idC: peerAddr}}
		c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA, idB, idC}, Starter: []PhoneID{idC}})
		return f, s, c, ev
	}
	for name, tries := range map[string]int{"first try": 1, "second try": 2} {
		t.Run(name, func(t *testing.T) {
			f, s, c, ev := setup(t)
			acceptAgain(t, f, c, ev)
			if tries == 2 {
				res := confirm(f, peerPath, 6)
				expectEvent(t, ev, PairingEnded)
				if err := c.Answer(expectEvent(t, ev, PairingRequested).Attempt.ID, true); err != nil {
					t.Fatal(err)
				}
				if e := result(t, res); e != nil {
					t.Fatal(e)
				}
			}
			if got := s.Load(); len(got) != 1 || got[idB] != otherAddr {
				t.Fatalf("%d phones in the file before the completion, want the other one", len(got))
			}
			f.emit(phoneTransport(peerPath))
			if e := expectEvent(t, ev, PairingEnded); e.Outcome != OutcomePaired {
				t.Fatalf("outcome %v", e.Outcome)
			}
			if e := expectEvent(t, ev, SourceConnected); e.Phone == nil || e.Phone.ID != idC {
				t.Errorf("phone %v", e.Phone)
			}
			if err := c.Stop(); err != nil {
				t.Fatal(err)
			}
			got := s.Load()
			if len(got) != 3 || got[idA] != peerAddr || got[idC] != peerAddr || !f.deviceBool(peerPath, "Paired") {
				t.Errorf("%d phones in the file, bond %v", len(got), f.deviceBool(peerPath, "Paired"))
			}
		})
	}
	t.Run("file not writable", func(t *testing.T) {
		f, s, c, ev := setup(t)
		s.setErr(errors.New("disk full"))
		res := confirm(f, peerPath, 5)
		if err := c.Answer(expectEvent(t, ev, PairingRequested).Attempt.ID, true); err != nil {
			t.Fatal(err)
		}
		if result(t, res) == nil {
			t.Error("the comparison was confirmed")
		}
		if e := expectEvent(t, ev, PairingEnded); e.Outcome != OutcomeFailed {
			t.Errorf("outcome %v", e.Outcome)
		}
	})
}

// Verifies: FR-AUDIO-024, FR-AUDIO-008 (when bluetoothd restarts during a
// session the remembered bonds it reads from the disk stay; an unknown one
// goes at Stop).
func TestBlueZRestartKeepsRememberedBonds(t *testing.T) {
	const unknown = dbus.ObjectPath("/org/bluez/hci0/dev_01_02_03_04_05_06")
	f := newFakeBus(t)
	f.holdBond(peerPath, peerAddr, false)
	f.holdBond(otherPath, otherAddr, false)
	f.holdBond(thirdPath, thirdAddr, false) // another user's
	s := &memStore{file: map[PhoneID]string{idA: peerAddr, idB: otherAddr, idC: thirdAddr}}
	c, ev := startedPhones(t, f, s, fastTiming(), Phones{Known: []PhoneID{idA, idB, idC}, Starter: []PhoneID{idA, idB}})
	f.linkUp(peerPath)
	f.emit(phoneTransport(peerPath))
	expectEvent(t, ev, SourceConnected)

	const restarted = ":1.42"
	f.changeOwner(bluezName, restarted)
	expectEvent(t, ev, SourceDisconnected)
	expectEvent(t, ev, ControllerLost)
	f.mu.Lock()
	f.objs.store(unknown, deviceIface, map[string]dbus.Variant{
		"Address": dbus.MakeVariant("01:02:03:04:05:06"), "Paired": dbus.MakeVariant(true),
	})
	var added []*dbus.Signal
	for _, d := range []dbus.ObjectPath{peerPath, otherPath, thirdPath, unknown} {
		added = append(added, from(restarted, ifacesAdded(d, deviceIface, maps.Clone(f.objs[d][deviceIface]))))
	}
	f.mu.Unlock()
	f.inject(added...)
	seen(t, c, "the bonds of the new bluetoothd", func(o objects) bool { return o.bonded(unknown) })
	if err := c.Stop(); err != nil { // waits for the removals under way
		t.Fatal(err)
	}
	for d, want := range map[dbus.ObjectPath]bool{peerPath: true, otherPath: true, thirdPath: true, unknown: false} {
		if f.deviceBool(d, "Paired") != want {
			t.Errorf("bond of %s kept %v, want %v", d, !want, want)
		}
	}
}

// Verifies: FR-AUDIO-024 (the starter's phones are called one after another,
// the last used first; not during a comparison; the calls end with the
// source, the caller and Stop).
func TestCallPhones(t *testing.T) {
	setup := func(t *testing.T, connects ...connectResult) (*fakeBus, *Controller, <-chan Event) {
		f := newFakeBus(t)
		f.holdBond(peerPath, peerAddr, false)
		f.holdBond(otherPath, otherAddr, false)
		f.holdBond(thirdPath, thirdAddr, false) // another user's
		f.connects = connects
		s := &memStore{file: map[PhoneID]string{idA: peerAddr, idB: otherAddr, idC: thirdAddr}}
		tm := fastTiming()
		tm.CallPause = 10 * time.Millisecond
		c, ev := startedPhones(t, f, s, tm, Phones{Known: []PhoneID{idA, idB, idC}, Starter: []PhoneID{idB, idA}})
		return f, c, ev
	}
	called := func(f *fakeBus) []string {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []string
		for _, call := range f.calls {
			if dev, ok := strings.CutPrefix(call, connectAudio+" "); ok {
				out = append(out, dev)
			}
		}
		return out
	}
	call := func(ctx context.Context, c *Controller) <-chan error {
		done := make(chan error, 1)
		go func() { done <- c.CallPhones(ctx) }()
		return done
	}
	ends := func(t *testing.T, done <-chan error, want error) {
		t.Helper()
		select {
		case err := <-done:
			if !errors.Is(err, want) {
				t.Errorf("CallPhones: %v, want %v", err, want)
			}
		case <-time.After(eventWait):
			t.Fatal("CallPhones did not end")
		}
	}
	t.Run("in turn until one is there", func(t *testing.T) {
		up := []*dbus.Signal{propsChanged(peerPath, deviceIface, "Connected", true), phoneTransport(peerPath)}
		f, c, ev := setup(t, connectResult{Err: "org.bluez.Error.Failed"}, connectResult{Err: "org.bluez.Error.Failed"},
			connectResult{Err: "org.bluez.Error.Failed"}, connectResult{Then: up})
		ends(t, call(t.Context(), c), nil)
		if e := expectEvent(t, ev, SourceConnected); e.Phone == nil || e.Phone.ID != idA {
			t.Errorf("phone %v", e.Phone)
		}
		want := []string{string(otherPath), string(peerPath), string(otherPath), string(peerPath)}
		if got := called(f); !slices.Equal(got, want) {
			t.Errorf("called %v", got)
		}
	})
	t.Run("a connect left pending is cleared", func(t *testing.T) {
		up := []*dbus.Signal{propsChanged(peerPath, deviceIface, "Connected", true), phoneTransport(peerPath)}
		f, c, ev := setup(t, connectResult{Err: "org.bluez.Error.Failed"}, connectResult{Err: errInProgress}, connectResult{Then: up})
		ends(t, call(t.Context(), c), nil)
		expectEvent(t, ev, SourceConnected)
		f.mu.Lock()
		calls := slices.Clone(f.calls)
		f.mu.Unlock()
		connect, disconnect := connectAudio+" "+string(peerPath), deviceIface+".Disconnect "+string(peerPath)
		i := slices.Index(calls, connect)
		if i < 0 || !slices.Equal(calls[i:min(i+3, len(calls))], []string{connect, disconnect, connect}) {
			t.Errorf("calls %v", calls)
		}
	})
	t.Run("a comparison interrupts", func(t *testing.T) {
		f, c, ev := setup(t, connectResult{Delay: time.Minute}, connectResult{Delay: time.Minute})
		done := call(t.Context(), c)
		waitFor(t, "the first call", func() bool { return len(called(f)) == 1 })
		const newPath = dbus.ObjectPath("/org/bluez/hci0/dev_01_02_03_04_05_06")
		f.newPhone(newPath, "01:02:03:04:05:06")
		_ = confirm(f, newPath, 5)
		req := expectEvent(t, ev, PairingRequested)
		waitFor(t, "the call given up", func() bool { return f.called(deviceIface+".Disconnect "+string(otherPath)) == 1 })
		time.Sleep(50 * time.Millisecond)
		if n := len(called(f)); n != 1 {
			t.Errorf("%d calls during the comparison", n)
		}
		if err := c.Answer(req.Attempt.ID, false); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the next call", func() bool { return len(called(f)) == 2 })
		go func() { _ = c.Stop() }()
		ends(t, done, ErrStopped)
	})
	t.Run("the caller ends", func(t *testing.T) {
		_, c, _ := setup(t, connectResult{Delay: time.Minute})
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		ends(t, call(ctx, c), context.DeadlineExceeded)
	})
	t.Run("nobody to call", func(t *testing.T) {
		f := newFakeBus(t)
		c, _ := startedPhones(t, f, &memStore{}, fastTiming(), Phones{Starter: []PhoneID{idA}})
		ends(t, call(t.Context(), c), nil)
	})
}

// Verifies: FR-AUDIO-008, FR-AUDIO-024 (outside a session the adapter ends
// off and blocked and holds the recorded bonds only; it is powered up only
// for a removal; a session without Phones keeps none).
func TestRestKeepsRecordedBonds(t *testing.T) {
	setup := func(t *testing.T, s *memStore) (*fakeBus, *Controller) {
		f := newFakeBus(t)
		f.holdBond(peerPath, peerAddr, false)
		return f, New(f, f.rf, Options{Timing: fastTiming(), Phones: s})
	}
	atRest := func(t *testing.T, f *fakeBus, peer bool) {
		t.Helper()
		if !f.rf.isBlocked() || f.adapterBool("Powered") {
			t.Error("not off and blocked")
		}
		if f.deviceBool(peerPath, "Paired") != peer || f.deviceBool(otherPath, "Paired") {
			t.Error("the bonds left are not the recorded ones")
		}
	}
	recorded := &memStore{file: map[PhoneID]string{idA: peerAddr}}
	t.Run("reset with nothing to remove", func(t *testing.T) {
		f, c := setup(t, recorded)
		if err := c.Reset(t.Context()); err != nil {
			t.Fatal(err)
		}
		atRest(t, f, true)
		if f.called(propsIface+".Set Powered=true") != 0 || f.rf.unblocks != 0 {
			t.Error("the radio was switched on")
		}
	})
	t.Run("reset with an unknown bond", func(t *testing.T) {
		f, c := setup(t, recorded)
		f.holdBond(otherPath, otherAddr, false)
		if err := c.Reset(t.Context()); err != nil {
			t.Fatal(err)
		}
		atRest(t, f, true)
	})
	t.Run("reset without a usable record", func(t *testing.T) {
		f, c := setup(t, &memStore{})
		if err := c.Reset(t.Context()); err != nil {
			t.Fatal(err)
		}
		atRest(t, f, false)
	})
	t.Run("reset cut short", func(t *testing.T) {
		f, c := setup(t, &memStore{})
		f.busyAfterUnblock = 1 << 20 // the adapter never comes up
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		if err := c.Reset(ctx); err == nil {
			t.Error("no error for a bond that is still there")
		}
		if !f.rf.isBlocked() || f.called(propsIface+".Set Powered=false") != 1 {
			t.Error("not off and blocked")
		}
	})
	t.Run("session without phones", func(t *testing.T) {
		f, c := setup(t, recorded)
		if _, err := c.Start(t.Context(), Config{DeviceName: "x"}); err != nil {
			t.Fatal(err)
		}
		if err := c.Stop(); err != nil {
			t.Fatal(err)
		}
		atRest(t, f, false)
	})
}

// Verifies: FR-AUDIO-024 (the reported name holds the contract's limits).
func TestPhoneName(t *testing.T) {
	if maxPhoneName != clientapi.RuleSessionEventPhoneNameMaxLength {
		t.Fatalf("limit %d, contract %d", maxPhoneName, clientapi.RuleSessionEventPhoneNameMaxLength)
	}
	for in, want := range map[string]string{
		"": "", " \n\t": "", "Lea's\x00 iPhone\n": "Lea's iPhone", "a\xffb": "a\uFFFDb",
		strings.Repeat("é", 101): strings.Repeat("é", 100),
	} {
		if got := phoneName(in); got != want {
			t.Errorf("phoneName(%q) = %q, want %q", in, got, want)
		}
	}
}
