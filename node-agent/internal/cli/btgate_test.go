package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
)

// gateBus answers the adapter check while present is set.
type gateBus struct {
	mu      sync.Mutex
	present bool
	checks  int
}

func (b *gateBus) Call(context.Context, string, dbus.ObjectPath, string, ...any) ([]any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checks++
	if !b.present {
		return nil, dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}
	}
	return []any{dbus.MakeVariant(false)}, nil
}

func (b *gateBus) Subscribe() (<-chan *dbus.Signal, func(), error) { return nil, func() {}, nil }
func (b *gateBus) Export(any, dbus.ObjectPath, string) error       { return nil }

func (b *gateBus) set(present bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.present = present
}

func (b *gateBus) checked() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.checks
}

// errCalled is resetCtrl's answer to CallPhones.
var errCalled = errors.New("called")

// resetCtrl is a controller whose Reset fails fails times first.
type resetCtrl struct {
	mu     sync.Mutex
	fails  int
	err    error // what a failed Reset returns; nil: a timeout
	resets int
	starts int
}

func (c *resetCtrl) Reset(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resets++
	if c.fails > 0 {
		c.fails--
		if c.err != nil {
			return c.err
		}
		return errors.New("remove a device: timeout")
	}
	return nil
}

func (c *resetCtrl) count() (resets, starts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resets, c.starts
}

func (c *resetCtrl) Start(context.Context, bluetooth.Config) (<-chan bluetooth.Event, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.starts++
	return make(chan bluetooth.Event), nil
}
func (c *resetCtrl) Stop() error                            { return nil }
func (c *resetCtrl) OpenPairing(context.Context) error      { return nil }
func (c *resetCtrl) CallPhones(context.Context) error       { return errCalled }
func (c *resetCtrl) ClosePairing(context.Context) error     { return nil }
func (c *resetCtrl) Answer(bluetooth.AttemptID, bool) error { return nil }
func (c *resetCtrl) Page(context.Context) error             { return nil }
func (c *resetCtrl) Control(context.Context, bluetooth.Action) error {
	return nil
}
func (c *resetCtrl) OpenPCM(context.Context) (io.ReadCloser, bluetooth.Format, error) {
	return nil, bluetooth.Format{}, nil
}

// testGate is a gate on bus whose controller is ctrl; connect fails while
// noBus is set. now is the gate's clock.
type testGate struct {
	*btGate
	tmu    sync.Mutex
	noBus  bool
	noCtrl bool // the kernel has no controller
	clock  time.Time
	closes int
}

func newTestGate(t *testing.T, bus *gateBus, ctrl *resetCtrl) *testGate {
	t.Helper()
	tg := &testGate{clock: time.Unix(1000, 0)}
	tg.btGate = newBTGate(t.Context(), slog.New(slog.DiscardHandler), func() (bluetooth.Bus, func(), error) {
		tg.tmu.Lock()
		defer tg.tmu.Unlock()
		if tg.noBus {
			return nil, nil, errors.New("no system bus")
		}
		return bus, func() {
			tg.tmu.Lock()
			defer tg.tmu.Unlock()
			tg.closes++
		}, nil
	}, func(bluetooth.Bus) btController { return ctrl })
	tg.now = func() time.Time {
		tg.tmu.Lock()
		defer tg.tmu.Unlock()
		return tg.clock
	}
	tg.controller = func() bool {
		tg.tmu.Lock()
		defer tg.tmu.Unlock()
		return !tg.noCtrl
	}
	tg.controllerPoll = time.Millisecond
	tg.resetPause, tg.resetPauseCap, tg.firstWait = time.Millisecond, 4*time.Millisecond, time.Second
	t.Cleanup(tg.close)
	return tg
}

func (tg *testGate) advance(d time.Duration) {
	tg.tmu.Lock()
	defer tg.tmu.Unlock()
	tg.clock = tg.clock.Add(d)
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// Verifies: FR-AUDIO-008, ADR 0077 point 1 (at start-up the controller found
// is brought to rest before the capture role is offered; a failed reset is
// retried with a pause until it succeeds, and the role is refused until
// then).
func TestBTGateResetsBeforeCapture(t *testing.T) {
	bus := &gateBus{present: true}
	ctrl := &resetCtrl{fails: 2}
	g := newTestGate(t, bus, ctrl)
	g.probedAt = g.now()
	if !g.detect(adapterProbe) {
		t.Fatal("adapter not found")
	}
	waitUntil(t, "a reset that succeeded", g.Ready)
	if r, _ := ctrl.count(); r != 3 {
		t.Fatalf("resets %d, want 3", r)
	}
	if _, err := g.Start(t.Context(), bluetooth.Config{DeviceName: "Kitchen"}); err != nil {
		t.Fatalf("Start once ready: %v", err)
	}
	if err := g.CallPhones(t.Context()); !errors.Is(err, errCalled) { // Verifies: FR-AUDIO-024
		t.Fatalf("CallPhones once ready: %v", err)
	}
}

// Verifies: FR-AUDIO-008 (the capture role stays refused while the reset
// keeps failing; the controller is never started then).
func TestBTGateRefusesWhileNotReset(t *testing.T) {
	bus := &gateBus{present: true}
	ctrl := &resetCtrl{fails: 1 << 30}
	g := newTestGate(t, bus, ctrl)
	g.detect(adapterProbe)
	waitUntil(t, "a few resets", func() bool { r, _ := ctrl.count(); return r >= 3 })
	if g.Ready() {
		t.Fatal("ready without a reset that succeeded")
	}
	if _, err := g.Start(t.Context(), bluetooth.Config{DeviceName: "Kitchen"}); !errors.Is(err, errNotReady) {
		t.Fatalf("Start before the reset: %v", err)
	}
	if err := g.CallPhones(t.Context()); !errors.Is(err, bluetooth.ErrNotStarted) {
		t.Fatalf("CallPhones before the reset: %v", err)
	}
	if _, s := ctrl.count(); s != 0 {
		t.Fatal("controller started")
	}
}

// Verifies: FR-AUDIO-002 (ADR 0121: without a /dev/rfkill descriptor the
// controller is brought to rest as far as possible once, the capture role is
// refused, and nothing is retried)
func TestBTGateWithoutRfkill(t *testing.T) {
	ctrl := &resetCtrl{fails: 1 << 30, err: errors.Join(nil, bluetooth.ErrNoRfkill)}
	g := newTestGate(t, &gateBus{present: true}, ctrl)
	g.detect(adapterProbe)
	g.wg.Wait() // the reset loop ends by itself
	if r, _ := ctrl.count(); r != 1 || g.Ready() {
		t.Fatalf("%d resets, ready %v", r, g.Ready())
	}
}

// Verifies: FR-AUDIO-002 (a bluetoothd, or a system bus, that comes up
// after the agent is found on a capture prepare without a restart of the
// agent; the check is bounded and runs at most once per recheckEvery).
func TestBTGateRecheckOnPrepare(t *testing.T) {
	bus := &gateBus{}
	ctrl := &resetCtrl{}
	g := newTestGate(t, bus, ctrl)
	g.noBus = true
	g.probedAt = g.now()
	if g.detect(adapterProbe) {
		t.Fatal("found without a bus")
	}
	if g.Ready() {
		t.Fatal("ready without a bus")
	}
	g.advance(recheckEvery)
	g.tmu.Lock()
	g.noBus = false
	g.tmu.Unlock()
	if g.Ready() || bus.checked() != 1 {
		t.Fatalf("ready without an adapter, %d checks", bus.checked())
	}
	if g.Ready() || bus.checked() != 1 {
		t.Fatalf("checked again within recheckEvery: %d checks", bus.checked())
	}
	bus.set(true)
	g.advance(recheckEvery)
	if !g.Ready() {
		t.Fatal("the adapter that came up later was not taken")
	}
	if r, _ := ctrl.count(); r != 1 {
		t.Fatalf("resets %d", r)
	}
	g.close()
	if g.closes != 1 {
		t.Fatalf("bus closed %d times", g.closes)
	}
}

// Verifies: FR-AUDIO-008, ADR 0077 point 1 (without a controller the start
// asks nobody for the adapter and does not wait; a controller the kernel
// registers a moment later is brought to rest without a capture prepare).
func TestBTGateStartWithoutController(t *testing.T) {
	bus := &gateBus{present: true}
	ctrl := &resetCtrl{}
	g := newTestGate(t, bus, ctrl)
	g.noCtrl = true
	g.start(time.Minute)
	g.advance(recheckEvery)
	if g.Ready() || bus.checked() != 0 {
		t.Fatalf("without a controller: ready, or %d adapter checks", bus.checked())
	}
	g.tmu.Lock()
	g.noCtrl = false
	g.tmu.Unlock()
	waitUntil(t, "the reset of the late controller", func() bool { r, _ := ctrl.count(); return r == 1 })
}

// Verifies: FR-AUDIO-002 (the search for a late controller ends with its
// bound; a capture prepare still finds one that comes after it).
func TestBTGateControllerAfterTheBound(t *testing.T) {
	bus := &gateBus{present: true}
	ctrl := &resetCtrl{}
	g := newTestGate(t, bus, ctrl)
	g.noCtrl = true
	g.start(10 * time.Millisecond)
	g.wg.Wait()
	g.tmu.Lock()
	g.noCtrl = false
	g.tmu.Unlock()
	if bus.checked() != 0 {
		t.Fatalf("%d adapter checks without a controller", bus.checked())
	}
	g.advance(recheckEvery)
	if !g.Ready() {
		t.Fatal("the controller that came later was not taken")
	}
}

// Verifies: FR-AUDIO-002 (only a missing kernel entry means no controller).
func TestControllerExists(t *testing.T) {
	dir := t.TempDir()
	if !controllerExists(dir) || controllerExists(filepath.Join(dir, "hci0")) {
		t.Fatal("want the existing entry found and the missing one not")
	}
}
