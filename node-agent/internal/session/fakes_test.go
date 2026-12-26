package session

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

// ---- clock ----

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*fakeTimer]struct{}
	asked  int // TimerAt calls: how often a loop went round
}

type fakeTimer struct {
	clk *fakeClock
	at  time.Time
	c   chan time.Time
}

var t0 = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func newFakeClock() *fakeClock { return &fakeClock{now: t0, timers: map[*fakeTimer]struct{}{}} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) TimerAt(at time.Time) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	t := &fakeTimer{clk: c, at: at, c: make(chan time.Time, 1)}
	if !at.After(c.now) {
		t.c <- c.now
		return t
	}
	c.timers[t] = struct{}{}
	return t
}

func (t *fakeTimer) C() <-chan time.Time { return t.c }

func (t *fakeTimer) Stop() bool {
	t.clk.mu.Lock()
	defer t.clk.mu.Unlock()
	_, ok := t.clk.timers[t]
	delete(t.clk.timers, t)
	return ok
}

// set moves the clock to t0+d and fires the timers due.
func (c *fakeClock) set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t0.Add(d)
	for t := range c.timers {
		if !t.at.After(c.now) {
			t.c <- c.now
			delete(c.timers, t)
		}
	}
}

// ---- runner ----

type fakeRunner struct {
	clk      *fakeClock
	mu       sync.Mutex
	started  []MediaParams
	handles  []*fakeHandle
	startErr []error // consumed one per Start
}

func (r *fakeRunner) Start(_ context.Context, p MediaParams, _ time.Duration) (Handle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = append(r.started, p)
	if len(r.startErr) > 0 {
		err := r.startErr[0]
		r.startErr = r.startErr[1:]
		if err != nil {
			return nil, err
		}
	}
	h := &fakeHandle{clk: r.clk, faults: make(chan error, 1), exited: make(chan struct{})}
	r.handles = append(r.handles, h)
	return h, nil
}

func (r *fakeRunner) starts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.started)
}

func (r *fakeRunner) handle(i int) *fakeHandle {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.handles) {
		return nil
	}
	return r.handles[i]
}

type fakeHandle struct {
	clk     *fakeClock
	mu      sync.Mutex
	faults  chan error
	exited  chan struct{}
	gone    bool
	killed  bool
	killAt  time.Time
	killErr error
	block   chan struct{} // non-nil: Kill waits for it, like a kill wait
	waiting int           // Kill calls waiting for block
}

func (h *fakeHandle) Kill() error {
	h.mu.Lock()
	block := h.block
	if block != nil {
		h.waiting++
	}
	h.mu.Unlock()
	if block != nil {
		<-block
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if block != nil {
		h.waiting--
	}
	if h.killErr != nil {
		return h.killErr
	}
	if !h.killed {
		h.killed, h.killAt = true, h.clk.Now()
	}
	if !h.gone {
		h.gone = true
		close(h.exited)
	}
	return nil
}

func (h *fakeHandle) Extend(time.Duration)    {}
func (h *fakeHandle) Faults() <-chan error    { return h.faults }
func (h *fakeHandle) Exited() <-chan struct{} { return h.exited }

// exit makes the client exit by itself.
func (h *fakeHandle) exit() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.gone {
		h.gone = true
		close(h.exited)
	}
}

func (h *fakeHandle) setKillErr(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.killErr = err
}

// setBlock makes later Kill calls wait for ch.
func (h *fakeHandle) setBlock(ch chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.block = ch
}

func (h *fakeHandle) blockedKills() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.waiting
}

func (h *fakeHandle) wasKilled() (bool, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.killed, h.killAt
}

// ---- Client API ----

type renewReply struct {
	g   controlclient.AuthorityGrant
	err error
}

type renewCall struct {
	binding common.SessionBinding
	sentAt  time.Time
	ctx     context.Context
	reply   chan renewReply
}

type eventRec struct {
	binding common.SessionBinding
	ev      controlclient.SessionEvent
	err     error
	pairing *PairingRequest // capture events only
	outcome *PairingOutcome
}

type fakeAuth struct {
	clk       *fakeClock
	renews    chan *renewCall
	ignoreCtx bool // a received call waits for its reply even after its context ended (a late answer)

	mu       sync.Mutex
	events   []eventRec
	eventErr func(n int, ev controlclient.SessionEvent) error // n: the call's index
}

func (a *fakeAuth) RenewAuthority(ctx context.Context, credential string, b common.SessionBinding) (controlclient.AuthorityGrant, error) {
	if credential != testCredential {
		return controlclient.AuthorityGrant{}, errors.New("wrong credential")
	}
	c := &renewCall{binding: b, sentAt: a.clk.Now(), ctx: ctx, reply: make(chan renewReply, 1)}
	select {
	case a.renews <- c:
	case <-ctx.Done():
		return controlclient.AuthorityGrant{}, ctx.Err()
	}
	if a.ignoreCtx {
		r := <-c.reply
		return r.g, r.err
	}
	select {
	case r := <-c.reply:
		return r.g, r.err
	case <-ctx.Done():
		return controlclient.AuthorityGrant{}, ctx.Err()
	}
}

func (a *fakeAuth) ReportSessionEvent(ctx context.Context, credential string, b common.SessionBinding, ev controlclient.SessionEvent) error {
	return a.report(ctx, credential, b, ev, nil, nil)
}

// report records an event with its capture payload under one lock, so a
// waiter never sees a capture event without its payload.
func (a *fakeAuth) report(_ context.Context, credential string, b common.SessionBinding, ev controlclient.SessionEvent,
	pairing *PairingRequest, outcome *PairingOutcome) error {
	a.mu.Lock()
	var err error
	if credential != testCredential {
		err = errors.New("wrong credential")
	} else if a.eventErr != nil {
		err = a.eventErr(len(a.events), ev)
	}
	a.events = append(a.events, eventRec{binding: b, ev: ev, err: err, pairing: pairing, outcome: outcome})
	a.mu.Unlock()
	return err
}

// ReportCaptureEvent records a capture event like ReportSessionEvent, with
// its payload.
func (a *fakeAuth) ReportCaptureEvent(ctx context.Context, credential string, b common.SessionBinding, ev CaptureEvent) error {
	return a.report(ctx, credential, b, ev.SessionEvent, ev.Pairing, ev.Outcome)
}

func (a *fakeAuth) setEventErr(f func(n int, ev controlclient.SessionEvent) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.eventErr = f
}

// delivered returns the events the server accepted, in order.
func (a *fakeAuth) delivered() []eventRec {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []eventRec
	for _, e := range a.events {
		if e.err == nil {
			out = append(out, e)
		}
	}
	return out
}

func (a *fakeAuth) attempts() []eventRec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]eventRec(nil), a.events...)
}

// ---- volumes ----

type fakeVolumes struct {
	mu  sync.Mutex
	cur settings.Settings
	err error

	slow    chan struct{} // set before use: every write waits for a value or the close
	writing atomic.Int64  // writes that wait
}

func (v *fakeVolumes) Get() settings.Settings {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cur
}

func (v *fakeVolumes) SetVolume(n int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.slow != nil {
		v.writing.Add(1)
		<-v.slow
	}
	if v.err != nil {
		return v.err
	}
	v.cur.Volume = n
	return nil
}

// ---- harness ----

const testCredential = "node-credential" //nolint:gosec // a test value

type harness struct {
	t    *testing.T
	m    *Manager
	clk  *fakeClock
	run  *fakeRunner
	auth *fakeAuth
	vol  *fakeVolumes

	renewed atomic.Int64 // renewal answers the loop applied
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith is newHarness with mod applied to the manager's Config.
func newHarnessWith(t *testing.T, mod func(*Config)) *harness {
	t.Helper()
	clk := newFakeClock()
	h := &harness{
		t: t, clk: clk,
		run:  &fakeRunner{clk: clk},
		auth: &fakeAuth{clk: clk, renews: make(chan *renewCall)},
		vol:  &fakeVolumes{cur: settings.Settings{SelectedOutputID: "analog", Volume: 40}},
	}
	cfg := Config{
		Runner: h.run, Authority: h.auth, Volumes: h.vol, Clock: clk,
		Credential: func() string { return testCredential },
	}
	if mod != nil {
		mod(&cfg)
	}
	h.m = New(cfg)
	h.m.onRenewed = func() { h.renewed.Add(1) }
	t.Cleanup(h.m.Close)
	return h
}

// answer replies to c and waits until the loop has applied the answer.
func (h *harness) answer(c *renewCall, r renewReply) {
	h.t.Helper()
	before := h.renewed.Load()
	c.reply <- r
	eventually(h.t, "renewal answer applied", func() bool { return h.renewed.Load() > before })
}

func mustID(t *testing.T, s string) common.Id {
	t.Helper()
	var id common.Id
	if err := id.UnmarshalText([]byte(s)); err != nil {
		t.Fatal(err)
	}
	return id
}

const (
	sessA = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0001"
	sessB = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0002"
	rtA   = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0010"
	rtB   = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0011"
)

func (h *harness) binding(sess, rt string, inc int) common.SessionBinding {
	return common.SessionBinding{SessionId: mustID(h.t, sess), RuntimeId: mustID(h.t, rt), Incarnation: inc}
}

func (h *harness) request(b common.SessionBinding) Request {
	return Request{
		Session: b, Role: nodeapi.Output, Volume: 60,
		Media: MediaParams{Host: "10.0.0.2", Port: 1704, MediaClientID: "0123456789abcdef0123456789abcdef", OutputID: "analog"},
	}
}

// prepare prepares sessA/rtA at incarnation 1.
func (h *harness) prepare() common.SessionBinding {
	h.t.Helper()
	b := h.binding(sessA, rtA, 1)
	ls, err := h.m.Prepare(h.request(b))
	if err != nil {
		h.t.Fatal(err)
	}
	if ls.State != nodeapi.Prepared || ls.AuthorityRemainingMs != nil {
		h.t.Fatalf("prepared %+v", ls)
	}
	return b
}

// nextRenew waits for the next renewal call.
func (h *harness) nextRenew() *renewCall {
	h.t.Helper()
	select {
	case c := <-h.auth.renews:
		return c
	case <-time.After(5 * time.Second):
		h.t.Fatal("no renewal call")
		return nil
	}
}

// noRenew checks that no renewal call is waiting.
func (h *harness) noRenew() {
	h.t.Helper()
	select {
	case c := <-h.auth.renews:
		h.t.Fatalf("unexpected renewal at %v", c.sentAt.Sub(t0))
	case <-time.After(30 * time.Millisecond):
	}
}

func grantFor(c *renewCall, validFor, renewWithin time.Duration) renewReply {
	b := c.binding
	return renewReply{g: controlclient.AuthorityGrant{Binding: b, ValidFor: validFor, RenewWithin: renewWithin}}
}

// eventually waits until cond holds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func (h *harness) state() nodeapi.LocalSessionState {
	st := h.m.Status()
	if st.Local == nil {
		return ""
	}
	return st.Local.State
}

func (h *harness) remaining() int {
	st := h.m.Status()
	if st.Local == nil || st.Local.AuthorityRemainingMs == nil {
		return -1
	}
	return *st.Local.AuthorityRemainingMs
}

// eventTypes lists the types of the events delivered.
func (h *harness) eventTypes() []controlclient.SessionEventType {
	var out []controlclient.SessionEventType
	for _, e := range h.auth.delivered() {
		out = append(out, e.ev.Type)
	}
	return out
}
