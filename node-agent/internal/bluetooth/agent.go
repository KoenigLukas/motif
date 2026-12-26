package bluetooth

import (
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

type attemptState int

const (
	stateWaiting   attemptState = iota // the starter has not answered
	stateAccepted                      // accepted, the bond has not followed yet
	stateDeclined                      // the starter declined
	stateExpired                       // AttemptLimit passed, replaced, or BlueZ cancelled
	stateCancelled                     // Stop ended it
	statePaired                        // accepted and bonded
	stateFailed                        // accepted, the bond did not follow
)

// attempt is one RequestConfirmation. Its state changes only under c.mu.
type attempt struct {
	Attempt
	state        attemptState
	decided      chan struct{} // closed when the state leaves stateWaiting
	sawDevice    bool          // the device object was seen after the accept
	sawConnected bool          // the device's link was seen up after the accept; of a rebond, since the request
	bound        *time.Timer   // PairBound of an accepted attempt
	// rebond: BlueZ still holds an older bond of the device (ADR 0143 point
	// 7). It signals no new Paired or Bonded then, and the old bond proves
	// nothing, so the attempt completes with the device's next
	// AuthorizeService or transport on the same link (measured with BlueZ
	// 5.82, TestRememberedPhoneOnPi); without either the attempt fails.
	rebond       bool
	oldTransport dbus.ObjectPath // of a rebond, at the accept: no proof either
}

// end moves the attempt to a final or accepted state; the caller holds c.mu.
func (a *attempt) end(s attemptState) {
	if a.state == stateWaiting {
		close(a.decided)
	}
	if a.bound != nil && s != stateAccepted {
		a.bound.Stop()
	}
	if a.state == stateWaiting || a.state == stateAccepted {
		a.state = s
	}
}

// Answer applies the starter's decision to an attempt the controller
// reported. Accepting only confirms the comparison: the bond follows when
// the phone's user confirms too, reported as a PairingEnded event (paired or
// failed; failed at once when the phone file cannot be written). Declining ends the attempt at once with OutcomeFailed. It returns
// ErrAttemptUnknown for an attempt this session never reported and
// ErrAttemptOver for one that expired, was replaced or was answered.
func (c *Controller) Answer(id AttemptID, accept bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.attempts[id]
	if !ok {
		return ErrAttemptUnknown
	}
	r := c.run
	if r == nil || a.state != stateWaiting {
		return ErrAttemptOver
	}
	now := time.Now()
	if r.open == a {
		r.open = nil
	}
	if accept {
		if err := c.takeOutLocked(r, a.Device); err != nil {
			// A crash could leave a bond in doubt that counts as remembered.
			c.log.Error("bluetooth: pairing refused, the phone file cannot be written", "error", err)
			accept = false
		}
	}
	if !accept {
		a.end(stateDeclined)
		r.events.push(Event{Kind: PairingEnded, Attempt: a.Attempt, Outcome: OutcomeFailed, At: now})
		c.reactLocked(r)
		c.bumpLocked()
		return nil
	}
	// Set before the D-Bus call returns, so the bond BlueZ makes next is
	// recognised as this session's and not removed as foreign.
	a.end(stateAccepted)
	r.pending, r.device, r.bonded = a, a.Device, false
	r.touched[a.Device] = true
	a.rebond = r.phones != nil && c.objs.bonded(a.Device)
	if a.rebond {
		a.oldTransport = c.objs.transportOf(a.Device)
	}
	a.bound = time.AfterFunc(c.tm.PairBound, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.run == r && r.pending == a {
			c.pairingFailedLocked(r, a, time.Now())
			c.bumpLocked()
		}
	})
	c.reactLocked(r)
	c.bumpLocked()
	return nil
}

// pairedLocked completes the accepted attempt: its device is the session's
// phone. The caller holds c.mu.
func (c *Controller) pairedLocked(r *run, a *attempt, now time.Time) {
	r.pending = nil
	r.bonded = true
	a.end(statePaired)
	if k := r.keptOf(a.Device); k != nil {
		k.refused = false
	}
	if err := c.putBackLocked(r, a.Device); err != nil {
		// Tried again before SourceConnected names the phone.
		c.log.Error("bluetooth: the paired phone could not be put back into the file", "error", err)
	}
	r.events.push(Event{Kind: PairingEnded, Attempt: a.Attempt, Outcome: OutcomePaired, At: now})
}

// expireOpenLocked ends the open attempt, if there is one, as expired. The
// caller holds c.mu.
func (c *Controller) expireOpenLocked(r *run, now time.Time) {
	a := r.open
	if a == nil {
		return
	}
	r.open = nil
	a.end(stateExpired)
	r.events.push(Event{Kind: PairingEnded, Attempt: a.Attempt, Outcome: OutcomeExpired, At: now})
}

// reopenedLocked ends an open attempt of a phone with an older bond when its
// link drops: on the next link the old key could answer for the new
// comparison. The caller holds c.mu.
func (c *Controller) reopenedLocked(r *run, now time.Time) {
	a := r.open
	if a == nil || !a.rebond {
		return
	}
	if c.objs.boolProp(a.Device, deviceIface, "Connected") {
		a.sawConnected = true
	} else if a.sawConnected {
		c.expireOpenLocked(r, now)
	}
}

// pairingFailedLocked ends an accepted attempt without a bond. The device
// is no longer the session's, so a bond it makes later is removed as
// foreign, and so is the one BlueZ holds of a remembered phone. The caller
// holds c.mu.
func (c *Controller) pairingFailedLocked(r *run, a *attempt, now time.Time) {
	if r.pending == a {
		r.pending = nil
	}
	if r.device == a.Device && !r.bonded {
		r.device = ""
	}
	a.end(stateFailed)
	r.events.push(Event{Kind: PairingEnded, Attempt: a.Attempt, Outcome: OutcomeFailed, At: now})
}

// agent is the org.bluez.Agent1 object of one session (ADR 0077 point 2).
// godbus calls each method in its own goroutine, so RequestConfirmation may
// wait for the starter while the others are answered.
type agent struct {
	c *Controller
	r *run
}

// fromBlueZ reports whether a call comes from bluetoothd of this session.
// The system bus policy lets only root send to an agent interface, but the
// agent does not rely on the policy alone. Once bluetoothd restarted during
// the session (ControllerLost), no call is from the session's bluetoothd.
func (g *agent) fromBlueZ(sender dbus.Sender) bool {
	g.c.mu.Lock()
	defer g.c.mu.Unlock()
	return g.c.run == g.r && g.r.ctx.Err() == nil && !g.r.lost && g.r.bluez != "" && string(sender) == g.r.bluez
}

// ownDevice reports whether dev is a device of the controller's adapter.
func (g *agent) ownDevice(dev dbus.ObjectPath) bool {
	return strings.HasPrefix(string(dev), string(g.c.adapter)+"/")
}

// Release is called when BlueZ unregisters the agent.
func (g *agent) Release(dbus.Sender) *dbus.Error { return nil }

// RequestPinCode (legacy PIN pairing) is refused.
func (g *agent) RequestPinCode(dbus.Sender, dbus.ObjectPath) (string, *dbus.Error) {
	return "", rejected()
}

// DisplayPinCode is not used by a DisplayYesNo agent; refused.
func (g *agent) DisplayPinCode(dbus.Sender, dbus.ObjectPath, string) *dbus.Error {
	return rejected()
}

// RequestPasskey (passkey entry) is refused.
func (g *agent) RequestPasskey(dbus.Sender, dbus.ObjectPath) (uint32, *dbus.Error) {
	return 0, rejected()
}

// DisplayPasskey is not used by a DisplayYesNo agent; refused.
func (g *agent) DisplayPasskey(dbus.Sender, dbus.ObjectPath, uint32, uint16) *dbus.Error {
	return rejected()
}

// RequestAuthorization (Just Works) is refused: pairing needs the
// comparison (FR-AUDIO-002).
func (g *agent) RequestAuthorization(dbus.Sender, dbus.ObjectPath) *dbus.Error {
	return rejected()
}

// RequestConfirmation is the only way to pair. Each call is a new attempt
// that replaces an open one; it waits for the starter's answer for at most
// AttemptLimit.
func (g *agent) RequestConfirmation(sender dbus.Sender, dev dbus.ObjectPath, passkey uint32) *dbus.Error {
	if !g.fromBlueZ(sender) || !g.ownDevice(dev) || passkey > 999999 {
		return rejected()
	}
	c, r := g.c, g.r
	now := time.Now()
	c.mu.Lock()
	if c.run != r || r.bonded {
		// One phone per session: once bonded, nobody else pairs.
		c.mu.Unlock()
		return rejected()
	}
	c.expireOpenLocked(r, now)
	if p := r.pending; p != nil {
		// A new request while the bond of an accepted one is outstanding:
		// that pairing did not complete.
		c.pairingFailedLocked(r, p, now)
	}
	a := &attempt{
		Attempt: Attempt{ID: newAttemptID(), Code: fmt.Sprintf("%06d", passkey), Device: dev, DetectedAt: now},
		decided: make(chan struct{}),
	}
	if k := r.keptOf(dev); k != nil {
		k.refused = true
	}
	a.rebond = r.phones != nil && c.objs.bonded(dev)
	a.sawConnected = a.rebond && c.objs.boolProp(dev, deviceIface, "Connected")
	c.attempts[a.ID] = a
	r.open = a
	r.events.push(Event{Kind: PairingRequested, Attempt: a.Attempt, At: now})
	c.bumpLocked()
	c.mu.Unlock()

	timer := time.NewTimer(c.tm.AttemptLimit)
	defer timer.Stop()
	select {
	case <-a.decided:
	case <-timer.C:
	case <-r.ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.state == stateWaiting {
		if r.ctx.Err() != nil {
			a.end(stateCancelled)
		} else {
			// No answer in time: a later answer cannot pair.
			a.end(stateExpired)
			r.events.push(Event{Kind: PairingEnded, Attempt: a.Attempt, Outcome: OutcomeExpired, At: time.Now()})
		}
		if r.open == a {
			r.open = nil
		}
		if c.run == r && r.ctx.Err() == nil {
			c.reactLocked(r)
		}
		c.bumpLocked()
	}
	if a.state == stateAccepted && c.run == r && r.ctx.Err() == nil {
		return nil
	}
	return rejected()
}

// AuthorizeService grants a profile connection only to the device of this
// session's accepted attempt and, during the initial source wait while no
// phone is chosen, to a remembered phone of the starter. Another remembered
// phone is refused and disconnected; any other device asking is refused and
// removed (ADR 0077 point 2, ADR 0143). BlueZ 5.82 asks for a bonded device
// that is not Trusted before it gets a service (TestRememberedPhoneOnPi); a
// phone that connects unasked is refused when its transport appears. A connect the node
// pages itself is not authorised again (reconnect.json
// authorize_service_calls_on_page 0); a phone's own reconnect is.
func (g *agent) AuthorizeService(sender dbus.Sender, dev dbus.ObjectPath, _ string) *dbus.Error {
	if !g.fromBlueZ(sender) {
		return rejected()
	}
	c, r := g.c, g.r
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run == r && r.device != "" && dev == r.device {
		if a := r.pending; a != nil && a.rebond {
			c.pairedLocked(r, a, time.Now())
			c.reactLocked(r)
			c.bumpLocked()
		}
		return nil
	}
	if c.run != r || !g.ownDevice(dev) {
		return rejected()
	}
	k := r.keptOf(dev)
	switch {
	case k == nil:
		c.removeLater(r, dev)
	case r.phones.window && !r.bonded && k.starter && !k.refused:
		return nil
	case !r.attemptOn(dev):
		c.disconnectLater(r, dev)
	}
	return rejected()
}

// Cancel: BlueZ withdrew the open request; the attempt ends as expired.
func (g *agent) Cancel(sender dbus.Sender) *dbus.Error {
	if !g.fromBlueZ(sender) {
		return nil
	}
	c, r := g.c, g.r
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.open != nil && c.run == r {
		c.expireOpenLocked(r, time.Now())
		c.reactLocked(r)
		c.bumpLocked()
	}
	return nil
}
