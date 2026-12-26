package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
)

// Bounds of the Bluetooth detection and the start-up reset.
const (
	// adapterProbe bounds the start-up check of the Bluetooth adapter.
	adapterProbe = 5 * time.Second
	// controllerPoll is how often a start without a controller looks for
	// one that the kernel registers late, for adapterProbe in the background.
	controllerPoll = 250 * time.Millisecond
	// adapterRecheck bounds the check on a capture prepare when the
	// adapter was not found before; recheckEvery limits it to one check in
	// that time.
	adapterRecheck = time.Second
	recheckEvery   = 5 * time.Second
	// resetBound bounds one reset of the controller; resetPause and
	// resetPauseCap are the doubling pause between failed resets.
	resetBound    = 30 * time.Second
	resetPause    = time.Second
	resetPauseCap = time.Minute
	// firstResetWait is how long a capture prepare that found the adapter
	// just now waits for its first reset, so the whole check stays below
	// the server's 5 s node-call limit.
	firstResetWait = 2 * time.Second
)

// controllerPath is the kernel's entry of adapter hci0
// (bluetooth.DefaultAdapter); it exists while the radio is blocked too.
const controllerPath = "/sys/class/bluetooth/hci0"

// controllerExists reports whether the kernel has the Bluetooth controller
// at path. Only a missing entry says no: after any other error bluetoothd is
// asked.
func controllerExists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// adapterPresent reports whether bluetoothd offers the adapter on bus: the
// adapter object answers a property read of org.bluez.Adapter1, which it
// does while the radio is blocked and powered off too. bound limits the
// call.
func adapterPresent(ctx context.Context, bus bluetooth.Bus, bound time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	_, err := bus.Call(ctx, "org.bluez", bluetooth.DefaultAdapter, "org.freedesktop.DBus.Properties.Get", "org.bluez.Adapter1", "Powered")
	return err == nil
}

// btController is the part of *bluetooth.Controller the gate drives.
type btController interface {
	session.Bluetooth
	Reset(ctx context.Context) error
}

var _ btController = (*bluetooth.Controller)(nil)

// errNotReady refuses a Start before the controller was reset; the session
// manager does not start it then (CaptureReady).
var errNotReady = errors.New("bluetooth: the controller has not been reset yet")

// btGate is the node's Bluetooth controller as the session manager sees it
// (ADR 0077). It finds the system bus and adapter hci0 at start-up and, when
// they are not there, again on a capture prepare (bounded, at most once per
// recheckEvery), so a bluetoothd that starts after the agent needs no
// restart of it. Once found, the controller is brought to rest (Reset)
// before the capture role is offered, retried with a doubling pause until
// it succeeds: whatever a crash, a power loss or a failed stop left
// unblocked, powered, pairable or bonded is cleared first, except the bonds of
// remembered phones (ADR 0077 point 1, ADR 0143 point 4, FR-AUDIO-008). Until then Ready reports false and the role is refused
// with role_unsupported.
type btGate struct {
	log     *slog.Logger
	connect func() (bluetooth.Bus, func(), error)
	newCtrl func(bluetooth.Bus) btController
	now     func() time.Time
	// controller reports whether the kernel has the controller. Without one
	// systemd does not start bluetoothd, and a call to org.bluez would wait
	// for its whole bound.
	controller func() bool

	resetPause, resetPauseCap, firstWait, controllerPoll time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	bus       bluetooth.Bus
	closeBus  func()
	ctrl      btController  // set once the adapter was found
	ready     bool          // a reset of ctrl succeeded
	resetDone chan struct{} // closed when ready
	probedAt  time.Time     // the last check of the adapter
}

func newBTGate(ctx context.Context, log *slog.Logger, connect func() (bluetooth.Bus, func(), error), newCtrl func(bluetooth.Bus) btController) *btGate {
	ctx, cancel := context.WithCancel(ctx)
	return &btGate{
		log: log, connect: connect, newCtrl: newCtrl, now: time.Now,
		controller:     func() bool { return controllerExists(controllerPath) },
		controllerPoll: controllerPoll,
		resetPause:     resetPause, resetPauseCap: resetPauseCap, firstWait: firstResetWait,
		ctx: ctx, cancel: cancel, resetDone: make(chan struct{}),
	}
}

// openBluetooth detects the Bluetooth controller at start-up (ADR 0077) and
// returns the gate the session manager uses as its controller, and a func
// that ends the reset and closes the bus. rf switches the radio; covers is
// told of the phone's player; phones holds the remembered phones.
func openBluetooth(ctx context.Context, log *slog.Logger, rf bluetooth.Rfkill, covers bluetooth.CoverLink, phones bluetooth.PhoneStore) (*btGate, func()) {
	g := newBTGate(ctx, log, func() (bluetooth.Bus, func(), error) {
		bus, err := bluetooth.ConnectSystemBus()
		if err != nil {
			return nil, nil, err
		}
		return bus, func() { _ = bus.Close() }, nil
	}, func(bus bluetooth.Bus) btController {
		return bluetooth.New(bus, rf, bluetooth.Options{Log: log, Covers: covers, Phones: phones})
	})
	g.start(adapterProbe)
	return g, g.close
}

// start is the check at start-up, bounded by bound. Without a controller it
// returns at once and leaves the bound to the background, so a controller
// the kernel registers late is still brought to rest without a capture
// prepare.
func (g *btGate) start(bound time.Duration) {
	g.probedAt = g.now()
	if g.controller() {
		g.detect(bound)
		return
	}
	g.log.Info("no Bluetooth: the kernel has no controller hci0; the capture role is not offered")
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		g.awaitController(bound)
	}()
}

// awaitController looks for a controller every controllerPoll until it finds
// one, bound has passed or the agent stops.
func (g *btGate) awaitController(bound time.Duration) {
	ctx, cancel := context.WithTimeout(g.ctx, bound)
	defer cancel()
	tick := time.NewTicker(g.controllerPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if g.controller() {
				g.detect(bound)
				return
			}
		}
	}
}

// detect looks for the system bus and adapter hci0, bounded by bound, and
// starts the reset when it finds them. It reports whether the adapter is
// known now. Without a controller it asks nobody and answers at once.
func (g *btGate) detect(bound time.Duration) bool {
	if !g.controller() {
		g.log.Debug("no Bluetooth: the kernel has no controller hci0")
		return false
	}
	g.mu.Lock()
	bus := g.bus
	g.mu.Unlock()
	if bus == nil {
		b, closeBus, err := g.connect()
		if err != nil {
			g.log.Info("no Bluetooth: the system bus is not reachable; the capture role is not offered", "err", err)
			return false
		}
		g.mu.Lock()
		if g.bus == nil {
			g.bus, g.closeBus = b, closeBus
		} else {
			closeBus() // another check connected meanwhile
		}
		bus = g.bus
		g.mu.Unlock()
	}
	if !adapterPresent(g.ctx, bus, bound) {
		g.log.Info("no Bluetooth: bluetoothd offers no adapter hci0; the capture role is not offered")
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctrl != nil || g.ctx.Err() != nil {
		return g.ctrl != nil
	}
	g.log.Info("Bluetooth adapter hci0 found; bringing the controller to rest before the capture role is offered")
	g.ctrl = g.newCtrl(bus)
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		g.resetLoop(g.ctrl)
	}()
	return true
}

// resetLoop resets ctrl until it succeeds or the agent stops. Without a
// /dev/rfkill descriptor no reset can succeed in this process: one still
// clears the bonds no phone is remembered for and powers the adapter off, then the capture role stays
// refused and the node only plays (ADR 0121).
func (g *btGate) resetLoop(ctrl btController) {
	pause := g.resetPause
	for {
		ctx, cancel := context.WithTimeout(g.ctx, resetBound)
		err := ctrl.Reset(ctx)
		cancel()
		if err == nil {
			g.mu.Lock()
			g.ready = true
			close(g.resetDone)
			g.mu.Unlock()
			g.log.Info("Bluetooth controller at rest; the capture role is offered")
			return
		}
		if g.ctx.Err() != nil {
			return
		}
		if errors.Is(err, bluetooth.ErrNoRfkill) {
			g.log.Warn("the Bluetooth radio cannot be switched; the capture role is not offered", "err", err)
			return
		}
		g.log.Error("Bluetooth controller not at rest; the capture role is refused until a reset succeeds", "err", err, "retry_in", pause)
		t := time.NewTimer(pause)
		select {
		case <-t.C:
		case <-g.ctx.Done():
			t.Stop()
			return
		}
		pause = min(pause*2, g.resetPauseCap)
	}
}

// Ready reports whether the capture role is offered (session.Config
// CaptureReady). When the adapter was not found it checks again, bounded
// by adapterRecheck and at most once per recheckEvery, and waits up to
// firstWait for the first reset of an adapter it finds.
func (g *btGate) Ready() bool {
	g.mu.Lock()
	ready, found := g.ready, g.ctrl != nil
	due := !g.now().Before(g.probedAt.Add(recheckEvery))
	if !ready && !found && due {
		g.probedAt = g.now()
	}
	g.mu.Unlock()
	if ready || found || !due {
		return ready
	}
	if !g.detect(adapterRecheck) {
		return false
	}
	t := time.NewTimer(g.firstWait)
	defer t.Stop()
	select {
	case <-g.resetDone:
		return true
	case <-t.C:
		return false
	case <-g.ctx.Done():
		return false
	}
}

// close ends the reset and closes the bus; the session manager is closed
// before it.
func (g *btGate) close() {
	g.cancel()
	g.wg.Wait()
	g.mu.Lock()
	closeBus := g.closeBus
	g.closeBus = nil
	g.mu.Unlock()
	if closeBus != nil {
		closeBus()
	}
}

// current is the controller once it was reset, else nil.
func (g *btGate) current() btController {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.ready {
		return nil
	}
	return g.ctrl
}

var _ session.Bluetooth = (*btGate)(nil)

// Start implements session.Bluetooth.
func (g *btGate) Start(ctx context.Context, cfg bluetooth.Config) (<-chan bluetooth.Event, error) {
	c := g.current()
	if c == nil {
		return nil, errNotReady
	}
	return c.Start(ctx, cfg)
}

// Stop implements session.Bluetooth.
func (g *btGate) Stop() error {
	if c := g.current(); c != nil {
		return c.Stop()
	}
	return nil
}

// OpenPairing implements session.Bluetooth.
func (g *btGate) OpenPairing(ctx context.Context) error {
	if c := g.current(); c != nil {
		return c.OpenPairing(ctx)
	}
	return bluetooth.ErrNotStarted
}

// ClosePairing implements session.Bluetooth.
func (g *btGate) ClosePairing(ctx context.Context) error {
	if c := g.current(); c != nil {
		return c.ClosePairing(ctx)
	}
	return bluetooth.ErrNotStarted
}

// CallPhones implements session.Bluetooth.
func (g *btGate) CallPhones(ctx context.Context) error {
	if c := g.current(); c != nil {
		return c.CallPhones(ctx)
	}
	return bluetooth.ErrNotStarted
}

// Answer implements session.Bluetooth.
func (g *btGate) Answer(id bluetooth.AttemptID, accept bool) error {
	if c := g.current(); c != nil {
		return c.Answer(id, accept)
	}
	return bluetooth.ErrAttemptUnknown
}

// Control implements session.Bluetooth.
func (g *btGate) Control(ctx context.Context, a bluetooth.Action) error {
	if c := g.current(); c != nil {
		return c.Control(ctx, a)
	}
	return bluetooth.ErrNoPlayer
}

// Page implements session.Bluetooth.
func (g *btGate) Page(ctx context.Context) error {
	if c := g.current(); c != nil {
		return c.Page(ctx)
	}
	return bluetooth.ErrNotStarted
}

// OpenPCM implements session.Bluetooth.
func (g *btGate) OpenPCM(ctx context.Context) (io.ReadCloser, bluetooth.Format, error) {
	if c := g.current(); c != nil {
		return c.OpenPCM(ctx)
	}
	return nil, bluetooth.Format{}, bluetooth.ErrNotStarted
}
