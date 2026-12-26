package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
)

// The phones remembered on this speaker (FR-AUDIO-024, ADR 0143). BlueZ
// holds their keys, PhoneStore says which IDs a key belongs to, and
// Config.Phones which of them this session may use. A bond both do not name
// is removed, and a phone whose key is in doubt has to pair again.

// PhoneID names a remembered phone, the phoneId of the contracts. It is
// random, and unlike the phone's address it may leave the node.
type PhoneID [16]byte

// String is the canonical UUID text.
func (id PhoneID) String() string { return AttemptID(id).String() }

// Phones are the remembered phones a session may use.
type Phones struct {
	// Known are the phones remembered here for any user. The bond of every
	// other phone is removed.
	Known []PhoneID
	// Starter are the phones of the session's starter, the last used first.
	// Only these connect without a comparison. One that is not in Known
	// counts as absent.
	Starter []PhoneID
}

// PhoneStore keeps the Bluetooth address of each remembered phone. Several
// IDs may share an address.
type PhoneStore interface {
	// Load returns a new map, empty when there is no usable record.
	Load() map[PhoneID]string
	// Save replaces the record. It is durable when Save returns.
	Save(map[PhoneID]string) error
}

// Phone is the connected phone as SourceConnected names it.
type Phone struct {
	ID PhoneID
	// Name is what the phone calls itself, without control characters and
	// at most 100 characters; "" when it gives none. It is personal data
	// and never goes to a log.
	Name string
}

// String keeps the name out of logs and error texts.
func (p Phone) String() string { return "<phone " + p.ID.String() + ">" }

// maxPhoneName is the contract's limit of the name, in characters.
const maxPhoneName = 100

const errNotConnected = "org.bluez.Error.NotConnected"

// phoneRun is what a session with Config.Phones knows of its phones.
type phoneRun struct {
	known   map[PhoneID]bool
	starter []PhoneID          // those that are known too, in order
	file    map[PhoneID]string // the store's record
	// out holds what the store had of a phone whose new comparison was
	// accepted, until it completes. BlueZ may hold the old key or a new one
	// meanwhile, so the store does not name the phone: whatever ends the
	// session, a crash too, its bond then goes.
	out map[dbus.ObjectPath]map[PhoneID]string
	// kept are the remembered bonds BlueZ held when the session began and
	// holds since. One that is lost is not kept again.
	kept map[dbus.ObjectPath]*keptBond
	// ready: the unknown bonds of earlier sessions are gone, new ones are
	// removed as they appear.
	ready bool
	// window: pairing is open, the initial source wait runs.
	window        bool
	disconnecting map[dbus.ObjectPath]bool
	id            PhoneID // of the session's phone, zero before it is known
}

// keptBond is the bond of a remembered phone.
type keptBond struct {
	addr    string
	starter bool // of the session's starter
	// refused: the phone asked to pair again, so its old key proves
	// nothing until that pairing completes.
	refused bool
}

func newPhoneRun(p *Phones) *phoneRun {
	if p == nil {
		return nil
	}
	pr := &phoneRun{
		known: map[PhoneID]bool{}, file: map[PhoneID]string{},
		out:  map[dbus.ObjectPath]map[PhoneID]string{},
		kept: map[dbus.ObjectPath]*keptBond{}, disconnecting: map[dbus.ObjectPath]bool{},
	}
	for _, id := range p.Known {
		pr.known[id] = true
	}
	for _, id := range p.Starter {
		if pr.known[id] {
			pr.starter = append(pr.starter, id)
		}
	}
	return pr
}

// keptOf returns the remembered bond of dev, nil without one.
func (r *run) keptOf(dev dbus.ObjectPath) *keptBond {
	if r.phones == nil {
		return nil
	}
	return r.phones.kept[dev]
}

// attemptOn reports whether an open or accepted attempt is dev's.
func (r *run) attemptOn(dev dbus.ObjectPath) bool {
	return (r.open != nil && r.open.Device == dev) || (r.pending != nil && r.pending.Device == dev)
}

// addressesOf is the set of addresses in a record.
func addressesOf(file map[PhoneID]string) map[string]bool {
	out := map[string]bool{}
	for _, addr := range file {
		out[addr] = true
	}
	return out
}

// addressOf is the address of a device as PhoneStore holds it, "" when BlueZ
// gives none.
func (o objects) addressOf(dev dbus.ObjectPath) string {
	addr, err := net.ParseMAC(o.strProp(dev, deviceIface, "Address"))
	if err != nil || len(addr) != 6 {
		return ""
	}
	return strings.ToUpper(addr.String())
}

// heldBond reports whether the bond of dev may stay. The agent never marks a
// device as Trusted: BlueZ would admit it without asking, so such a bond
// goes.
func (o objects) heldBond(dev dbus.ObjectPath, held map[string]bool) bool {
	return held[o.addressOf(dev)] && !o.boolProp(dev, deviceIface, "Trusted")
}

// foreignBonds lists the bonds of the adapter that may not stay.
func (o objects) foreignBonds(adapter dbus.ObjectPath, held map[string]bool) []dbus.ObjectPath {
	var out []dbus.ObjectPath
	for _, d := range o.devicesOf(adapter) {
		if o.bonded(d) && !o.heldBond(d, held) {
			out = append(out, d)
		}
	}
	return out
}

// dropUnknown removes every bond the session's phones do not name. It runs
// with the adapter on, because RemoveDevice answers NotReady while it is
// off (measured with BlueZ 5.82), and before the agent is registered, so no
// such phone gets in. A removal that fails fails the start.
func (c *Controller) dropUnknown(ctx context.Context, r *run) error {
	p := r.phones
	file := c.phones.Load()
	n := len(file)
	maps.DeleteFunc(file, func(id PhoneID, _ string) bool { return !p.known[id] })
	if len(file) != n {
		// Not fatal: the bonds go below, and every start drops the IDs again.
		if err := c.phones.Save(file); err != nil {
			c.log.Warn("bluetooth: forgotten phones could not be dropped from the file", "error", err)
		}
	}
	held := addressesOf(file)
	tree, err := c.bondsNow(ctx)
	if err != nil {
		return err
	}
	gone := tree.foreignBonds(c.adapter, held)
	for _, d := range gone {
		if err := c.removeDevice(ctx, d); err != nil {
			return err
		}
	}
	// Their signals first, or they would be removed once more below.
	err = c.waitProp(ctx, "removal of unknown bonds", func() bool { return !slices.ContainsFunc(gone, c.objs.bonded) })
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p.file = file
	for _, d := range c.objs.devicesOf(c.adapter) {
		if !c.objs.bonded(d) || !c.objs.heldBond(d, held) {
			continue
		}
		k := &keptBond{addr: c.objs.addressOf(d)}
		k.starter = slices.ContainsFunc(p.starter, func(id PhoneID) bool { return file[id] == k.addr })
		p.kept[d] = k
	}
	p.ready = true
	c.reactLocked(r)
	c.bumpLocked()
	return nil
}

// setWindow notes whether the initial source wait runs.
func (c *Controller) setWindow(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.run
	if r == nil || r.phones == nil || r.phones.window == on || r.ctx.Err() != nil {
		return
	}
	r.phones.window = on
	c.reactLocked(r)
	c.bumpLocked()
}

// starterDevicesLocked lists the starter's phones that may connect without a
// comparison, in the order of Starter. The caller holds c.mu.
func (c *Controller) starterDevicesLocked(r *run) []dbus.ObjectPath {
	p := r.phones
	var out []dbus.ObjectPath
	for _, id := range p.starter {
		for d, k := range p.kept {
			if k.starter && !k.refused && k.addr == p.file[id] && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

// chooseLocked makes the first of the starter's phones whose transport is up
// the session's phone. A comparison under way ends with its outcome first,
// so there are never two phones. The caller holds c.mu.
func (c *Controller) chooseLocked(r *run, now time.Time) {
	p := r.phones
	if p == nil {
		return
	}
	maps.DeleteFunc(p.kept, func(d dbus.ObjectPath, _ *keptBond) bool { return !c.objs.bonded(d) })
	if !p.window || r.bonded {
		return
	}
	for _, d := range c.starterDevicesLocked(r) {
		if !c.sourceUpLocked(d) {
			continue
		}
		c.expireOpenLocked(r, now)
		if a := r.pending; a != nil {
			c.pairingFailedLocked(r, a, now)
		}
		r.device, r.bonded = d, true
		return
	}
}

// sourceUpLocked reports whether dev is connected with its A2DP transport.
// The caller holds c.mu.
func (c *Controller) sourceUpLocked(dev dbus.ObjectPath) bool {
	return c.objs.transportOf(dev) != "" && c.objs.boolProp(dev, deviceIface, "Connected")
}

// refuseBondsLocked removes every bond that is neither the session's nor
// remembered (ADR 0077 point 2), and disconnects a remembered phone that may
// not play now; its bond stays. The caller holds c.mu.
func (c *Controller) refuseBondsLocked(r *run) {
	// Before ready, dropUnknown removes them once the adapter is on. After a
	// restart of bluetoothd the remembered bonds are read anew and look
	// unknown; the agent refuses everyone then, and Stop removes the bonds
	// the store does not hold.
	if r.phones != nil && (!r.phones.ready || r.lost) {
		return
	}
	for _, d := range c.objs.devicesOf(c.adapter) {
		if !c.objs.bonded(d) || d == r.device {
			continue
		}
		k, trying := r.keptOf(d), r.attemptOn(d)
		switch {
		case k == nil || (r.phones.out[d] != nil && !trying):
			c.removeLater(r, d)
		case r.bonded && c.objs.boolProp(d, deviceIface, "Connected"), !trying && c.sourceUpLocked(d):
			c.disconnectLater(r, d)
		}
	}
}

// disconnectLater ends the link of a remembered phone, or a call to it, and
// keeps its bond (measured with BlueZ 5.82, TestRememberedPhoneOnPi). The
// caller holds c.mu.
func (c *Controller) disconnectLater(r *run, dev dbus.ObjectPath) {
	c.later(r, r.phones.disconnecting, dev, func(ctx context.Context) {
		if _, err := c.call(ctx, bluezName, dev, deviceIface+".Disconnect"); err != nil && errName(err) != errNotConnected {
			c.log.Warn("bluetooth: disconnecting a remembered phone failed", "error", errName(err))
		}
	})
}

// phoneLocked names the session's phone for SourceConnected and writes the
// store first when the phone is new to the starter. It is nil without
// Config.Phones, and when the phone could not be recorded: its bond then
// goes at the end of the session, so nobody may be told it is remembered.
// The caller holds c.mu; a new phone's write is rare and small enough for
// that.
func (c *Controller) phoneLocked(r *run) *Phone {
	p := r.phones
	if p == nil {
		return nil
	}
	if p.id == (PhoneID{}) {
		id, err := c.rememberLocked(r)
		if err != nil {
			c.log.Error("bluetooth: the phone could not be remembered", "error", err)
			return nil
		}
		p.id = id
	}
	return &Phone{ID: p.id, Name: phoneName(c.objs.strProp(r.device, deviceIface, "Name"))}
}

// rememberLocked returns the ID the starter has for the session's phone, or
// records a new one. Another user's ID of the same phone stays beside it.
// The caller holds c.mu.
func (c *Controller) rememberLocked(r *run) (PhoneID, error) {
	p := r.phones
	addr := c.objs.addressOf(r.device)
	if addr == "" {
		return PhoneID{}, errors.New("BlueZ gives no address")
	}
	if err := c.putBackLocked(r, r.device); err != nil { // failed when it paired
		return PhoneID{}, err
	}
	for _, id := range p.starter {
		if p.file[id] == addr {
			return id, nil
		}
	}
	id := PhoneID(newAttemptID())
	next := maps.Clone(p.file)
	next[id] = addr
	if err := c.phones.Save(next); err != nil {
		return PhoneID{}, err
	}
	p.file = next
	return id, nil
}

// takeOutLocked takes the phone dev out of the store, under every ID, when
// its new comparison is accepted (phoneRun.out). The caller holds c.mu.
func (c *Controller) takeOutLocked(r *run, dev dbus.ObjectPath) error {
	p := r.phones
	if p == nil {
		return nil
	}
	addr := c.objs.addressOf(dev)
	next, gone := maps.Clone(p.file), map[PhoneID]string{}
	for id, a := range p.file {
		if a == addr {
			gone[id] = a
			delete(next, id)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	if err := c.phones.Save(next); err != nil {
		return err
	}
	p.file, p.out[dev] = next, gone
	return nil
}

// putBackLocked undoes takeOutLocked once the comparison completed. The
// caller holds c.mu.
func (c *Controller) putBackLocked(r *run, dev dbus.ObjectPath) error {
	p := r.phones
	if p == nil || p.out[dev] == nil {
		return nil
	}
	next := maps.Clone(p.file)
	maps.Copy(next, p.out[dev])
	if err := c.phones.Save(next); err != nil {
		return err
	}
	p.file = next
	delete(p.out, dev)
	return nil
}

// putBackUnbonded returns the phones that are still out of the store at Stop
// (a comparison that did not complete) once BlueZ holds no bond of them: an
// address without a bond lets nobody in, and the phone keeps its ID for the
// next pairing. A phone whose bond may still be there stays out.
func (c *Controller) putBackUnbonded(ctx context.Context, r *run) {
	tree, err := c.bondsNow(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil || r.phones == nil {
		return
	}
	for dev := range maps.Clone(r.phones.out) {
		if tree.bonded(dev) {
			continue
		}
		if err := c.putBackLocked(r, dev); err != nil {
			c.log.Warn("bluetooth: a phone could not be put back into the record", "error", err)
		}
	}
}

// phoneName is s without control characters, trimmed and cut to
// maxPhoneName characters.
func phoneName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, string(unicode.ReplacementChar)))
	rs := []rune(strings.TrimSpace(s))
	return strings.TrimSpace(string(rs[:min(len(rs), maxPhoneName)]))
}

// mayCallLocked reports whether the starter's phones may be called: pairing
// is open and no comparison is under way. The caller holds c.mu.
func (r *run) mayCallLocked() bool {
	return r.phones.window && r.open == nil && r.pending == nil
}

// CallPhones calls the starter's remembered phones one after another, in the
// order of Phones.Starter and again from the first, CallPause apart, while
// the node stays open for a new phone. It waits while pairing is closed or a
// comparison is open or accepted. It returns nil once the session has its
// phone or there is none to call, ErrStopped after Stop, else ctx's error.
func (c *Controller) CallPhones(ctx context.Context) error {
	r, err := c.current()
	if err != nil {
		return err
	}
	if r.phones == nil {
		return nil
	}
	ctx, done := sessionCtx(ctx, r)
	defer done()
	var last dbus.ObjectPath
	for {
		var dev dbus.ObjectPath
		err := c.wait(ctx, func() bool {
			devs := c.starterDevicesLocked(r)
			if dev = ""; r.bonded || len(devs) == 0 {
				return true
			}
			dev = devs[(slices.Index(devs, last)+1)%len(devs)]
			return r.mayCallLocked()
		})
		if err != nil {
			return sessionEnd(ctx, r)
		}
		if dev == "" {
			return nil
		}
		last = dev
		c.callPhone(ctx, r, dev)
		pause, cancel := context.WithTimeout(ctx, c.tm.CallPause)
		_ = c.wait(pause, func() bool { return r.bonded })
		cancel()
		if err := sessionEnd(ctx, r); err != nil {
			return err
		}
	}
}

// callPhone makes one call to dev and gives it up when the session has its
// phone or a comparison opens.
func (c *Controller) callPhone(ctx context.Context, r *run, dev dbus.ObjectPath) {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	end := make(chan struct{})
	go func() {
		if c.wait(wctx, func() bool { return r.bonded || !r.mayCallLocked() }) == nil {
			close(end)
		}
	}()
	ended, err := c.connect(ctx, dev, end)
	if !ended {
		if err != nil && ctx.Err() == nil {
			c.log.Info("bluetooth: calling a remembered phone, not here yet", "error", errName(err))
		}
		return
	}
	// BlueZ goes on calling after the caller gave up. Disconnect asks it to
	// stop; whether 5.82 does so before the link is up is not measured, and
	// a phone that still comes is chosen or refused like any other.
	c.mu.Lock()
	defer c.mu.Unlock()
	if dev != r.device && !r.attemptOn(dev) && !c.objs.boolProp(dev, deviceIface, "Connected") {
		c.disconnectLater(r, dev)
	}
}

// powerBriefly brings an adapter that is off up outside a session, not
// pairable, so that Reset can remove bonds. There is no signal loop then, so
// Powered is read.
func (c *Controller) powerBriefly(ctx context.Context) error {
	if err := c.rf.Unblock(ctx); err != nil {
		return err
	}
	if err := c.setPowered(ctx); err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, c.tm.PropertyWait)
	defer cancel()
	for !c.adapterPowered(wctx) {
		if err := sleepCtx(wctx, c.tm.PowerPause); err != nil {
			return fmt.Errorf("bluetooth: Powered not confirmed: %w", err)
		}
	}
	// Nobody can pair without an agent, and the power goes off again soon.
	if err := c.ClosePairing(ctx); err != nil {
		c.log.Warn("bluetooth: pairing could not be closed for the reset", "error", err)
	}
	return nil
}
