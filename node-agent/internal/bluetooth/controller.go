package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Options configure a Controller. Zero fields take their defaults.
type Options struct {
	Adapter   dbus.ObjectPath // default DefaultAdapter (hci0)
	AgentPath dbus.ObjectPath // default DefaultAgentPath
	Timing    Timing
	Log       *slog.Logger // nil: discard
	Covers    CoverLink    // nil: nobody fetches covers
	Phones    PhoneStore   // nil: no phone is remembered
}

// Controller is the node's Bluetooth controller during one Bluetooth
// session at a time: Start brings it up for a session, Stop brings it back
// to the rest state (blocked, off, no agent, no bond but those of remembered
// phones). It is safe for concurrent use; it may be started again after Stop.
type Controller struct {
	bus       Bus
	rf        Rfkill
	adapter   dbus.ObjectPath
	agentPath dbus.ObjectPath
	tm        Timing
	log       *slog.Logger
	covers    CoverLink
	phones    PhoneStore

	life sync.Mutex // serialises Start and Stop

	mu       sync.Mutex
	objs     objects
	changed  chan struct{} // closed and replaced at every change of objs or run
	run      *run          // nil outside Start..Stop
	attempts map[AttemptID]*attempt
}

// run is the state of one session, from Start to Stop.
type run struct {
	ctx    context.Context // cancelled by Stop: ends every wait of the session
	cancel context.CancelFunc
	events *eventQueue
	unsub  func()
	loop   chan struct{} // closed when the signal loop ended
	// bluez and alsa are the unique bus names of bluetoothd and BlueALSA,
	// "" while a name has no owner. Only their signals are applied, and
	// only bluez may call the agent. They follow NameOwnerChanged.
	bluez string
	alsa  string

	agentOn bool
	lost    bool     // bluetoothd restarted or left: ControllerLost reported, the agent refuses
	open    *attempt // the attempt waiting for the starter's answer
	pending *attempt // the accepted attempt waiting for the bond
	device  dbus.ObjectPath
	bonded  bool // device holds this session's bond
	// touched holds every device an attempt of this session was accepted
	// for; Stop removes them even when their bond is not visible yet.
	touched  map[dbus.ObjectPath]bool
	removing map[dbus.ObjectPath]bool
	// background are the goroutines Stop waits for: those of later and a cover
	// refresh.
	background sync.WaitGroup
	phones     *phoneRun // nil without Config.Phones (remembered.go)

	srcUp        bool
	srcTransport dbus.ObjectPath
	srcState     string
	track        Track // the song last reported since SourceConnected

	// Since SourceConnected (playback.go).
	playback Playback // last reported
	lastSong Track    // the last one that was not empty
	// link is the connected and paired phone CoverLink was told of, nil
	// without one; refresh the reconnect of its controls under way
	// (coverlink.go).
	link     *phoneLink
	refresh  *coverRefresh
	commands int // Control calls that wait to send or for the phone
	// Counters a waiting command compares with: srcGen the disconnects,
	// songs the other songs, paused and played the states taken.
	srcGen, songs, paused, played uint64
	lastSend                      chan struct{} // closed when the latest command was sent
	// pausing and resuming are the latest pause and resume, nil before one.
	pausing, resuming *stateCommand
}

// New returns a stopped Controller. rf nil means no access to the
// radio: every switch fails with ErrNoRfkill.
func New(bus Bus, rf Rfkill, opts Options) *Controller {
	if rf == nil {
		rf = &FDRfkill{}
	}
	if opts.Adapter == "" {
		opts.Adapter = DefaultAdapter
	}
	if opts.AgentPath == "" {
		opts.AgentPath = DefaultAgentPath
	}
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	return &Controller{
		bus: bus, rf: rf, adapter: opts.Adapter, agentPath: opts.AgentPath,
		tm: opts.Timing.withDefaults(), log: opts.Log, covers: opts.Covers, phones: opts.Phones,
		objs: objects{}, changed: make(chan struct{}),
	}
}

// Start brings the controller up for a session: it unblocks the radio,
// powers the adapter on, names it cfg.DeviceName, makes sure pairing is
// closed and registers the pairing agent. Bonds left from earlier sessions
// are removed, except those cfg.Phones names. On failure it returns the
// controller to the rest state.
//
// The returned channel delivers the session's events in order until Stop,
// which closes it; events not yet received by then are dropped.
func (c *Controller) Start(ctx context.Context, cfg Config) (<-chan Event, error) {
	c.life.Lock()
	defer c.life.Unlock()
	if cfg.DeviceName == "" {
		return nil, errors.New("bluetooth: empty device name")
	}
	if cfg.Phones != nil && c.phones == nil {
		return nil, errors.New("bluetooth: remembered phones without a store")
	}
	c.mu.Lock()
	started := c.run != nil
	c.mu.Unlock()
	if started {
		return nil, ErrStarted
	}
	sigs, unsub, err := c.bus.Subscribe()
	if err != nil {
		return nil, fmt.Errorf("bluetooth: subscribe to signals: %w", err)
	}
	rctx, cancel := context.WithCancel(context.Background())
	r := &run{
		ctx: rctx, cancel: cancel, events: newQueue(), unsub: unsub, loop: make(chan struct{}),
		touched: map[dbus.ObjectPath]bool{}, removing: map[dbus.ObjectPath]bool{},
		phones: newPhoneRun(cfg.Phones),
	}
	c.mu.Lock()
	c.objs = objects{}
	c.run = r
	c.attempts = map[AttemptID]*attempt{}
	c.bumpLocked()
	c.mu.Unlock()
	// The owners are known before the first signal is looked at: signals
	// wait in the subscription's buffer meanwhile, and a restart in between
	// arrives there as NameOwnerChanged.
	err = c.resolveOwners(ctx, r)
	go c.signalLoop(r, sigs)
	if err == nil {
		err = c.bringUp(ctx, r, cfg)
	}
	if err != nil {
		if serr := c.stopLocked(); serr != nil {
			// The session is gone, so a later Stop does nothing: the caller
			// must learn that the rest state was not reached.
			return nil, errors.Join(err, fmt.Errorf("%w: %w", ErrNotAtRest, serr))
		}
		return nil, err
	}
	return r.events.out, nil
}

// resolveOwners finds the unique bus names of bluetoothd and BlueALSA.
// BlueALSA may not be running yet; its NameOwnerChanged then names it.
func (c *Controller) resolveOwners(ctx context.Context, r *run) error {
	owner, err := c.call(ctx, busName, busPath, busName+".GetNameOwner", bluezName)
	if err != nil || len(owner) != 1 {
		return fmt.Errorf("bluetooth: find bluetoothd on the bus: %w", err)
	}
	bluez, _ := owner[0].(string)
	alsa := ""
	if owner, err := c.call(ctx, busName, busPath, busName+".GetNameOwner", alsaName); err == nil && len(owner) == 1 {
		alsa, _ = owner[0].(string)
	} else {
		c.log.Info("bluetooth: BlueALSA not on the bus yet", "error", err)
	}
	c.mu.Lock()
	r.bluez, r.alsa = bluez, alsa
	c.mu.Unlock()
	return nil
}

func (c *Controller) bringUp(ctx context.Context, r *run, cfg Config) error {
	// Subscribed first, loaded second: a change between the two is not
	// lost, it is applied again by its signal.
	body, err := c.call(ctx, bluezName, bluezRoot, objMgrIface+".GetManagedObjects")
	if err != nil {
		return fmt.Errorf("bluetooth: read the BlueZ objects: %w", err)
	}
	c.mu.Lock()
	ok := c.objs.load(body)
	c.mu.Unlock()
	if !ok {
		return errors.New("bluetooth: unexpected GetManagedObjects reply of BlueZ")
	}
	// BlueALSA may still be starting; OpenPCM waits for its PCM anyway.
	if body, err := c.call(ctx, alsaName, alsaRoot, objMgrIface+".GetManagedObjects"); err == nil {
		c.mu.Lock()
		c.objs.load(body)
		c.mu.Unlock()
	} else {
		c.log.Warn("bluetooth: BlueALSA objects not readable", "error", err)
	}
	c.mu.Lock()
	if !c.objs.has(c.adapter, adapterIface) {
		c.mu.Unlock()
		return errors.New("bluetooth: no Bluetooth adapter")
	}
	c.reactLocked(r) // removes bonds left from an earlier session
	c.bumpLocked()
	c.mu.Unlock()

	if err := c.rf.Unblock(ctx); err != nil {
		return err
	}
	if err := c.powerOn(ctx); err != nil {
		return err
	}
	if r.phones != nil {
		if err := c.dropUnknown(ctx, r); err != nil {
			return err
		}
	}
	// Not pairable and not discoverable until the session opens pairing
	// (ADR 0077 point 2); the timeouts are 0 because the session manager
	// owns the deadline (IR-PLAY-003).
	if err := c.ClosePairing(ctx); err != nil {
		return err
	}
	for _, p := range []string{"PairableTimeout", "DiscoverableTimeout"} {
		if err := c.setProp(ctx, c.adapter, adapterIface, p, uint32(0)); err != nil {
			return fmt.Errorf("bluetooth: set %s: %w", p, err)
		}
	}
	if err := c.setAlias(ctx, cfg.DeviceName); err != nil {
		return err
	}
	return c.registerAgent(ctx, r)
}

// powerOn sets Powered and waits for the change signal.
func (c *Controller) powerOn(ctx context.Context) error {
	if err := c.setPowered(ctx); err != nil {
		return err
	}
	return c.waitProp(ctx, "Powered", func() bool { return c.objs.boolProp(c.adapter, adapterIface, "Powered") })
}

// setPowered sets Powered and retries for PowerRetry: right after the unblock
// BlueZ answered Failed, then Busy while the controller came up (adapter.json
// powered_while_blocked_error, transcript step a).
func (c *Controller) setPowered(ctx context.Context) error {
	end := time.Now().Add(c.tm.PowerRetry)
	for {
		err := c.setProp(ctx, c.adapter, adapterIface, "Powered", true)
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("bluetooth: power on: %w", err)
		}
		if err := sleepCtx(ctx, c.tm.PowerPause); err != nil {
			return err
		}
	}
}

// setAlias names the adapter and waits for the change signal: a Get right
// after the Set could still return the old alias (transcript step a/b).
func (c *Controller) setAlias(ctx context.Context, name string) error {
	c.mu.Lock()
	same := c.objs.strProp(c.adapter, adapterIface, "Alias") == name
	c.mu.Unlock()
	if same {
		return nil
	}
	if err := c.setProp(ctx, c.adapter, adapterIface, "Alias", name); err != nil {
		return fmt.Errorf("bluetooth: set the alias: %w", err)
	}
	return c.waitProp(ctx, "Alias", func() bool { return c.objs.strProp(c.adapter, adapterIface, "Alias") == name })
}

func (c *Controller) waitProp(ctx context.Context, name string, cond func() bool) error {
	wctx, cancel := context.WithTimeout(ctx, c.tm.PropertyWait)
	defer cancel()
	if err := c.wait(wctx, cond); err != nil {
		return fmt.Errorf("bluetooth: %s not confirmed: %w", name, err)
	}
	return nil
}

func (c *Controller) registerAgent(ctx context.Context, r *run) error {
	if err := c.bus.Export(&agent{c: c, r: r}, c.agentPath, agentIface); err != nil {
		return fmt.Errorf("bluetooth: export the agent: %w", err)
	}
	if _, err := c.call(ctx, bluezName, managerPath, agentMgrIface+".RegisterAgent", c.agentPath, capability); err != nil {
		return fmt.Errorf("bluetooth: register the agent: %w", err)
	}
	c.mu.Lock()
	r.agentOn = true
	c.mu.Unlock()
	if _, err := c.call(ctx, bluezName, managerPath, agentMgrIface+".RequestDefaultAgent", c.agentPath); err != nil {
		return fmt.Errorf("bluetooth: make the agent the default: %w", err)
	}
	return nil
}

// OpenPairing makes the node pairable and discoverable, for the session's
// initial source wait only (IR-PLAY-003). It stays open until ClosePairing
// or Stop; the caller owns the deadline.
func (c *Controller) OpenPairing(ctx context.Context) error {
	if _, err := c.current(); err != nil {
		return err
	}
	c.setWindow(true)
	if err := c.setPairing(ctx, true); err != nil {
		c.setWindow(false)
		return err
	}
	return nil
}

// ClosePairing makes the node neither pairable nor discoverable; a phone
// then gets an immediate refusal without the agent being asked (agent.json
// calls_while_not_pairable). It also ends the time in which a remembered
// phone may become the session's.
func (c *Controller) ClosePairing(ctx context.Context) error {
	c.setWindow(false)
	return c.setPairing(ctx, false)
}

func (c *Controller) setPairing(ctx context.Context, on bool) error {
	var errs []error
	for _, p := range []string{"Pairable", "Discoverable"} {
		if err := c.setProp(ctx, c.adapter, adapterIface, p, on); err != nil {
			errs = append(errs, fmt.Errorf("bluetooth: set %s=%v: %w", p, on, err))
		}
	}
	return errors.Join(errs...)
}

// Stop returns the controller to the rest state: the agent unregistered,
// pairing closed, every bond removed (the session's and any other one, except
// with Config.Phones those the store holds), powered off and blocked. It goes
// through every step even when one fails and returns the joined errors. Stop without a session does nothing.
func (c *Controller) Stop() error {
	c.life.Lock()
	defer c.life.Unlock()
	return c.stopLocked()
}

func (c *Controller) stopLocked() error {
	c.mu.Lock()
	r := c.run
	if r == nil {
		c.mu.Unlock()
		return nil
	}
	r.cancel()
	c.linkDownLocked(r)
	for _, a := range c.attempts {
		a.end(stateCancelled)
	}
	r.open, r.pending = nil, nil
	devices := map[dbus.ObjectPath]bool{}
	for d := range r.touched {
		devices[d] = true
	}
	agentOn := r.agentOn
	r.agentOn = false
	c.mu.Unlock()

	// A fresh context: Stop must reach the rest state whatever ended the
	// session. Each call has its own bound. Pairing closes first, so no
	// phone can start a pairing once the agent is gone.
	ctx := context.Background()
	errs := []error{c.ClosePairing(ctx)}
	if agentOn {
		if _, err := c.call(ctx, bluezName, managerPath, agentMgrIface+".UnregisterAgent", c.agentPath); err != nil {
			errs = append(errs, fmt.Errorf("bluetooth: unregister the agent: %w", err))
		}
	}
	if err := c.bus.Export(nil, c.agentPath, agentIface); err != nil {
		errs = append(errs, fmt.Errorf("bluetooth: unexport the agent: %w", err))
	}
	// The session is cancelled, so the loop applies no more signals; the
	// bonds are read afresh once no pairing can add one and the removals
	// in flight are done: a bond made while Stop began is removed too.
	r.background.Wait()
	var held map[string]bool
	if r.phones != nil {
		held = addressesOf(c.phones.Load())
	}
	errs = append(errs, c.restLocked(ctx, devices, held))
	c.putBackUnbonded(ctx, r)

	r.unsub()
	<-r.loop
	r.events.close()
	c.mu.Lock()
	c.run = nil
	c.bumpLocked()
	c.mu.Unlock()
	return errors.Join(errs...)
}

// restLocked removes devices and every bond BlueZ holds now, except those of
// an address in held, powers the adapter off and blocks the radio; it goes
// through every step and returns the joined errors. The last two steps run
// even when ctx has ended. The caller holds c.life.
func (c *Controller) restLocked(ctx context.Context, devices map[dbus.ObjectPath]bool, held map[string]bool) error {
	var errs []error
	tree, err := c.bondsNow(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	for _, d := range tree.devicesOf(c.adapter) {
		if !tree.bonded(d) {
			continue
		}
		if tree.heldBond(d, held) {
			delete(devices, d)
		} else {
			devices[d] = true
		}
	}
	for d := range devices {
		errs = append(errs, c.removeDevice(ctx, d))
	}
	ctx = context.WithoutCancel(ctx) // each call has its own bound
	if err := c.setProp(ctx, c.adapter, adapterIface, "Powered", false); err != nil {
		errs = append(errs, fmt.Errorf("bluetooth: power off: %w", err))
	}
	bctx, cancel := context.WithTimeout(ctx, c.tm.CallTimeout)
	if err := c.rf.Block(bctx); err != nil {
		errs = append(errs, err)
	}
	cancel()
	return errors.Join(errs...)
}

// Reset brings a controller outside a session to the rest state, whatever
// an earlier run of the agent left behind (a crash, a power loss or a
// failed Stop): pairing closed, every bond of the adapter removed that the
// phone store does not hold, powered off and blocked (ADR 0077 point 1, ADR
// 0143 point 4, FR-AUDIO-008). An adapter that is off is powered up for a
// removal: RemoveDevice then answers NotReady (measured with BlueZ 5.82; a
// refused removal fails the reset). The agent calls it at
// start-up before it offers the capture role. It goes through every step
// even when one fails and returns the joined errors; ErrStarted while a
// session runs. ctx bounds the reset up to the power-off.
func (c *Controller) Reset(ctx context.Context) error {
	c.life.Lock()
	defer c.life.Unlock()
	c.mu.Lock()
	started := c.run != nil
	c.mu.Unlock()
	if started {
		return ErrStarted
	}
	// BlueZ may refuse Discoverable=false on an adapter that is off while
	// its DiscoverableTimeout is not 0 (a node whose main.conf keeps the
	// default), so a refused close counts only while the adapter is on: an
	// adapter that is off can be neither discovered nor paired.
	closeErr := c.ClosePairing(ctx)
	powered := c.adapterPowered(ctx)
	if !powered {
		closeErr = nil
	}
	errs := []error{closeErr}
	var held map[string]bool
	if c.phones != nil {
		held = addressesOf(c.phones.Load())
	}
	if !powered {
		// An unreadable tree is restLocked's error.
		if tree, err := c.bondsNow(ctx); err == nil && len(tree.foreignBonds(c.adapter, held)) > 0 {
			errs = append(errs, c.powerBriefly(ctx))
		}
	}
	errs = append(errs, c.restLocked(ctx, map[dbus.ObjectPath]bool{}, held))
	return errors.Join(errs...)
}

// adapterPowered reads Powered from a fresh GetManagedObjects. A read that
// fails counts as powered, so the caller keeps the error it has.
func (c *Controller) adapterPowered(ctx context.Context) bool {
	body, err := c.call(ctx, bluezName, bluezRoot, objMgrIface+".GetManagedObjects")
	tree := objects{}
	if err != nil || !tree.load(body) {
		return true
	}
	v, ok := tree.prop(c.adapter, adapterIface, "Powered")
	on, isBool := v.(bool)
	return !ok || !isBool || on
}

// bondsNow reads the objects with the bonds from a fresh
// GetManagedObjects. When BlueZ cannot be read it falls back to the
// controller's copy of the tree and returns the error too.
func (c *Controller) bondsNow(ctx context.Context) (objects, error) {
	tree := objects{}
	body, err := c.call(ctx, bluezName, bluezRoot, objMgrIface+".GetManagedObjects")
	if err == nil && !tree.load(body) {
		err = errors.New("unexpected reply")
	}
	if err != nil {
		err = fmt.Errorf("bluetooth: read the bonds: %w", err)
		tree = objects{}
		c.mu.Lock()
		for path, ifs := range c.objs {
			for iface, props := range ifs {
				tree.store(path, iface, props)
			}
		}
		c.mu.Unlock()
	}
	return tree, err
}

// removeDevice removes a device and its bond; one that is already gone is
// no error.
func (c *Controller) removeDevice(ctx context.Context, dev dbus.ObjectPath) error {
	_, err := c.call(ctx, bluezName, c.adapter, adapterIface+".RemoveDevice", dev)
	if err != nil && errName(err) != errDoesNotExist {
		return fmt.Errorf("bluetooth: remove a device: %w", err)
	}
	return nil
}

// removeLater removes a device the agent did not confirm, without holding
// up the signal loop or an agent call.
func (c *Controller) removeLater(r *run, dev dbus.ObjectPath) {
	c.later(r, r.removing, dev, func(ctx context.Context) {
		if err := c.removeDevice(ctx, dev); err != nil {
			c.log.Warn("bluetooth: removing an unconfirmed bond failed", "error", err)
		}
	})
}

// later runs do for dev in the background, once at a time per device; busy
// names those under way, true when do was asked for again meanwhile: the
// state is then looked at once more. Stop waits for it. The caller holds
// c.mu.
func (c *Controller) later(r *run, busy map[dbus.ObjectPath]bool, dev dbus.ObjectPath, do func(context.Context)) {
	if r.ctx.Err() != nil { // Stop removes the bonds and powers off itself
		return
	}
	if _, running := busy[dev]; running {
		busy[dev] = true
		return
	}
	busy[dev] = false
	r.background.Add(1)
	go func() {
		defer r.background.Done()
		do(context.Background())
		c.mu.Lock()
		defer c.mu.Unlock()
		again := busy[dev]
		delete(busy, dev)
		if again && c.run == r && r.ctx.Err() == nil {
			c.reactLocked(r)
			c.bumpLocked()
		}
	}()
}

// signalLoop applies the signals of bluetoothd and BlueALSA to the object
// tree and reacts to them, one at a time and in order, until Stop. Every
// other signal is dropped (admitLocked).
func (c *Controller) signalLoop(r *run, sigs <-chan *dbus.Signal) {
	defer close(r.loop)
	for {
		select {
		case s, ok := <-sigs:
			if !ok {
				return
			}
			c.mu.Lock()
			if c.run == r && r.ctx.Err() == nil && c.admitLocked(r, s) {
				c.objs.apply(s)
				c.reactLocked(r)
				c.bumpLocked()
			}
			c.mu.Unlock()
		case <-r.ctx.Done():
			return
		}
	}
}

// admitLocked reports whether a signal comes from bluetoothd or BlueALSA,
// each about its own objects: BlueALSA's under /org/bluealsa, bluetoothd's
// everywhere else. The sender of a message is set by the bus daemon and
// cannot be forged, but any local process may send a signal to the
// controller's unique name (match rules only add signals, they keep none
// out), so the sender alone decides. The bus daemon's NameOwnerChanged of
// either name updates its owner and is not applied itself; one from any
// other sender is dropped. While a name has no owner, no signal is
// admitted for it. The caller holds c.mu.
func (c *Controller) admitLocked(r *run, s *dbus.Signal) bool {
	if s.Name == sigNameOwner {
		if s.Sender != busName || s.Path != busPath || len(s.Body) != 3 {
			return false
		}
		name, _ := s.Body[0].(string)
		owner, _ := s.Body[2].(string)
		c.ownerChangedLocked(r, name, owner)
		return false
	}
	path, ok := objectPathOf(s)
	if !ok || s.Sender == "" {
		return false
	}
	if isAlsaPath(path) {
		return s.Sender == r.alsa
	}
	return s.Sender == r.bluez
}

// objectPathOf is the object a signal is about: the path of a
// PropertiesChanged, the first argument of InterfacesAdded and
// InterfacesRemoved.
func objectPathOf(s *dbus.Signal) (dbus.ObjectPath, bool) {
	switch s.Name {
	case sigPropsChanged:
		return s.Path, true
	case sigIfacesAdded, sigIfacesRemove:
		if len(s.Body) < 1 {
			return "", false
		}
		p, ok := s.Body[0].(dbus.ObjectPath)
		return p, ok
	}
	return "", false
}

// isAlsaPath reports whether path is one of BlueALSA's objects.
func isAlsaPath(path dbus.ObjectPath) bool {
	return path == alsaRoot || strings.HasPrefix(string(path), string(alsaRoot)+"/")
}

// ownerChangedLocked follows a new owner of bluetoothd's or BlueALSA's
// name. When a daemon that owned its name restarts or leaves, its objects
// are gone with it: they are dropped from the copy of the tree, so the
// source's transport loss is the normal SourceDisconnected. A new
// bluetoothd has neither the session's agent nor its settings and is not
// brought up again: any open attempt ends as failed and ControllerLost is
// reported, once; the session then fails its source and Stop brings the
// controller to rest. The caller holds c.mu.
func (c *Controller) ownerChangedLocked(r *run, name, owner string) {
	var old string
	switch name {
	case bluezName:
		old, r.bluez = r.bluez, owner
		c.log.Info("bluetooth: bluetoothd owner changed", "owner", owner)
	case alsaName:
		old, r.alsa = r.alsa, owner
		c.log.Info("bluetooth: BlueALSA owner changed", "owner", owner)
	default:
		return
	}
	if old == "" || old == owner {
		return
	}
	for path := range c.objs {
		if isAlsaPath(path) == (name == alsaName) {
			delete(c.objs, path)
		}
	}
	lost := name == bluezName && !r.lost // reported once
	if name == bluezName {
		r.lost = true
		r.agentOn = false // the new daemon has no agent to unregister
		now := time.Now()
		if a := r.open; a != nil {
			r.open = nil
			a.end(stateFailed)
			r.events.push(Event{Kind: PairingEnded, Attempt: a.Attempt, Outcome: OutcomeFailed, At: now})
		}
		if a := r.pending; a != nil {
			c.pairingFailedLocked(r, a, now)
		}
	}
	c.reactLocked(r)
	if lost {
		c.log.Warn("bluetooth: bluetoothd restarted during the session; the source is lost")
		r.events.push(Event{Kind: ControllerLost, At: time.Now()})
	}
	c.bumpLocked()
}

// reactLocked derives the session's state from the object tree after a
// change: bonds nobody confirmed, the outcome of an accepted attempt and the
// source's transport. The caller holds c.mu.
func (c *Controller) reactLocked(r *run) {
	now := time.Now()
	c.reopenedLocked(r, now)
	// A pending attempt first: a bond that completes it is not foreign.
	if a := r.pending; a != nil {
		// The agent call can overtake the signal that announced the
		// device, so only a device seen since the accept can go away.
		exists := c.objs.has(a.Device, deviceIface)
		a.sawDevice = a.sawDevice || exists
		// A bond that went makes the next one new.
		a.rebond = a.rebond && c.objs.bonded(a.Device)
		switch {
		case !exists:
			if a.sawDevice {
				c.pairingFailedLocked(r, a, now)
			}
		case !a.rebond && c.objs.bonded(a.Device),
			a.rebond && c.sourceUpLocked(a.Device) && c.objs.transportOf(a.Device) != a.oldTransport:
			c.pairedLocked(r, a, now)
		case c.objs.boolProp(a.Device, deviceIface, "Connected"):
			a.sawConnected = true
		case a.sawConnected:
			// The link dropped before the bond: taken as the phone
			// declining or giving up. Inferred, not recorded: the contact
			// test recorded no declined or abandoned pairing, so nothing
			// relies on this rule; PairBound is the rule that ends every
			// accepted attempt without a bond.
			c.pairingFailedLocked(r, a, now)
		}
	}
	c.chooseLocked(r, now)
	c.refuseBondsLocked(r)
	c.linkLocked(r)
	c.sourceLocked(r, now)
	if l := r.link; l != nil && l.controls != nil && c.objs.playerOf(r.device) == "" {
		l.controls.dropped = true
	}
	c.trackLocked(r, now)
	c.playbackLocked(r, now)
	c.steerRefreshLocked(r)
}

// sourceLocked turns the transport of the session's phone into source
// events. The caller holds c.mu.
func (c *Controller) sourceLocked(r *run, now time.Time) {
	dev := r.device
	tr := dbus.ObjectPath("")
	connected := false
	if dev != "" && r.bonded {
		tr = c.objs.transportOf(dev)
		connected = c.objs.boolProp(dev, deviceIface, "Connected")
	}
	if !r.srcUp {
		// Connected too: after a disconnect the transport may still be
		// listed for a moment.
		if tr == "" || !connected {
			return
		}
		r.srcUp, r.srcTransport = true, tr
		r.srcState = c.objs.strProp(tr, transportIface, "State")
		r.events.push(Event{Kind: SourceConnected, Phone: c.phoneLocked(r), At: now})
		if r.srcState == "active" {
			r.events.push(Event{Kind: SourceActive, At: now})
		}
		return
	}
	// The transport went first, Connected=false followed (transcript step
	// g); either one is the disconnect, reported once.
	if tr == "" || !connected || tr != r.srcTransport {
		r.srcUp, r.srcTransport, r.srcState = false, "", ""
		r.srcGen++
		r.refresh = nil // the normal rules apply again
		r.events.push(Event{Kind: SourceDisconnected, At: now})
		return
	}
	// pending passes between idle and active; it is no event of its own.
	st := c.objs.strProp(tr, transportIface, "State")
	if st == r.srcState || st == "pending" {
		return
	}
	r.srcState = st
	switch st {
	case "active":
		r.events.push(Event{Kind: SourceActive, At: now})
	case "idle":
		r.events.push(Event{Kind: SourceIdle, At: now})
	}
}

// current returns the running session.
func (c *Controller) current() (*run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run == nil {
		return nil, ErrNotStarted
	}
	return c.run, nil
}

// wait blocks until cond (called with c.mu held) is true or ctx ends.
func (c *Controller) wait(ctx context.Context, cond func() bool) error {
	for {
		c.mu.Lock()
		ok := cond()
		ch := c.changed
		c.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Controller) bumpLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// call makes one bounded D-Bus call.
func (c *Controller) call(ctx context.Context, dest string, path dbus.ObjectPath, method string, args ...any) ([]any, error) {
	cctx, cancel := context.WithTimeout(ctx, c.tm.CallTimeout)
	defer cancel()
	return c.bus.Call(cctx, dest, path, method, args...)
}

func (c *Controller) setProp(ctx context.Context, path dbus.ObjectPath, iface, name string, v any) error {
	_, err := c.call(ctx, bluezName, path, propsIface+".Set", iface, name, dbus.MakeVariant(v))
	return err
}

// sessionCtx is ctx, also ended by Stop. stopped reports whether Stop ended
// it.
func sessionCtx(ctx context.Context, r *run) (context.Context, func()) {
	cctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(r.ctx, cancel)
	return cctx, func() {
		stop()
		cancel()
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// eventQueue delivers events in order without ever blocking the producer: the
// signal loop and agent calls must not wait for the session manager.
type eventQueue struct {
	mu    sync.Mutex
	items []Event
	wake  chan struct{}
	out   chan Event
	quit  chan struct{}
	done  chan struct{}
}

func newQueue() *eventQueue {
	q := &eventQueue{wake: make(chan struct{}, 1), out: make(chan Event), quit: make(chan struct{}), done: make(chan struct{})}
	go q.loop()
	return q
}

func (q *eventQueue) push(e Event) {
	q.mu.Lock()
	q.items = append(q.items, e)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *eventQueue) loop() {
	defer func() {
		close(q.out)
		close(q.done)
	}()
	for {
		q.mu.Lock()
		if len(q.items) == 0 {
			q.mu.Unlock()
			select {
			case <-q.wake:
				continue
			case <-q.quit:
				return
			}
		}
		e := q.items[0]
		q.items = q.items[1:]
		q.mu.Unlock()
		select {
		case q.out <- e:
		case <-q.quit:
			return
		}
	}
}

func (q *eventQueue) close() {
	close(q.quit)
	<-q.done
}
