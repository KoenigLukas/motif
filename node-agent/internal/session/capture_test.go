package session

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// ---- Bluetooth controller ----

type pageCall struct {
	ctx context.Context
}

// fakeBT is the controller: the test pushes its events and sees its calls.
type fakeBT struct {
	mu        sync.Mutex
	events    chan bluetooth.Event
	started   bool
	starts    []bluetooth.Config
	stops     int
	stopErrs  []error // answers of the next Stop calls; nil afterwards
	startErr  error
	closeErrs []error // answers of the next ClosePairing calls; nil afterwards
	pairing   []bool  // OpenPairing (true) and ClosePairing (false) calls in order
	answers   []answerRec
	answerErr error
	pages     chan pageCall
	calls     chan pageCall // CallPhones calls
	pcms      []*fakePCM
	onStop    func()        // called at the start of Stop, without locks
	startGate chan struct{} // set before the prepare: Start waits for it
	// control answers Control; set before the prepare.
	control func(context.Context, bluetooth.Action) error
}

type answerRec struct {
	id     bluetooth.AttemptID
	accept bool
}

func newFakeBT() *fakeBT {
	return &fakeBT{pages: make(chan pageCall, 16), calls: make(chan pageCall, 16)}
}

func (b *fakeBT) Start(_ context.Context, cfg bluetooth.Config) (<-chan bluetooth.Event, error) {
	if b.startGate != nil {
		<-b.startGate
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.starts = append(b.starts, cfg)
	if b.startErr != nil {
		return nil, b.startErr
	}
	if b.started {
		return nil, bluetooth.ErrStarted
	}
	b.started = true
	b.events = make(chan bluetooth.Event, 64)
	return b.events, nil
}

func (b *fakeBT) Stop() error {
	b.mu.Lock()
	hook := b.onStop
	b.mu.Unlock()
	if hook != nil {
		hook()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stops++
	var err error
	if len(b.stopErrs) > 0 {
		err, b.stopErrs = b.stopErrs[0], b.stopErrs[1:]
	}
	if b.started {
		b.started = false
		close(b.events)
	}
	return err
}

func (b *fakeBT) OpenPairing(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pairing = append(b.pairing, true)
	return nil
}

func (b *fakeBT) ClosePairing(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pairing = append(b.pairing, false)
	var err error
	if len(b.closeErrs) > 0 {
		err, b.closeErrs = b.closeErrs[0], b.closeErrs[1:]
	}
	return err
}

func (b *fakeBT) Answer(id bluetooth.AttemptID, accept bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.answers = append(b.answers, answerRec{id, accept})
	return b.answerErr
}

func (b *fakeBT) Control(ctx context.Context, a bluetooth.Action) error {
	if b.control == nil {
		return nil
	}
	return b.control(ctx, a)
}

// CallPhones waits until its context ends.
func (b *fakeBT) CallPhones(ctx context.Context) error {
	b.calls <- pageCall{ctx: ctx}
	<-ctx.Done()
	return ctx.Err()
}

// Page waits until its context ends, as a phone that does not come back.
func (b *fakeBT) Page(ctx context.Context) error {
	b.pages <- pageCall{ctx: ctx}
	<-ctx.Done()
	return ctx.Err()
}

func (b *fakeBT) OpenPCM(ctx context.Context) (io.ReadCloser, bluetooth.Format, error) {
	if err := ctx.Err(); err != nil {
		return nil, bluetooth.Format{}, err
	}
	pr, pw := io.Pipe()
	p := &fakePCM{PipeReader: pr, w: pw}
	b.mu.Lock()
	b.pcms = append(b.pcms, p)
	b.mu.Unlock()
	return p, bluetooth.Format{Rate: 44100, Channels: 2, SampleFormat: "s16le"}, nil
}

func (b *fakeBT) push(e bluetooth.Event) {
	b.mu.Lock()
	ch := b.events
	b.mu.Unlock()
	if e.At.IsZero() {
		e.At = time.Now()
	}
	ch <- e
}

func (b *fakeBT) state() (starts, stops int, pairing []bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.starts), b.stops, slices.Clone(b.pairing)
}

func (b *fakeBT) isStarted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.started
}

func (b *fakeBT) openPCMs() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pcms)
}

func (b *fakeBT) pcm(i int) *fakePCM {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pcms[i]
}

func (b *fakeBT) nextPage(t *testing.T) pageCall {
	t.Helper()
	select {
	case p := <-b.pages:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no paging")
		return pageCall{}
	}
}

func (b *fakeBT) noPage(t *testing.T) {
	t.Helper()
	select {
	case <-b.pages:
		t.Fatal("unexpected paging")
	case <-time.After(30 * time.Millisecond):
	}
}

type fakePCM struct {
	*io.PipeReader
	w      *io.PipeWriter
	mu     sync.Mutex
	closed bool
}

func (p *fakePCM) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	return p.PipeReader.Close()
}

func (p *fakePCM) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

// ---- sink ----

type streamRec struct {
	binding common.SessionBinding
	format  bluetooth.Format
	ctx     context.Context
}

// fakeSink reads the PCM until it is closed; with endNow set it returns at
// once with that error.
type fakeSink struct {
	mu      sync.Mutex
	streams []streamRec
	running int
	endNow  error
}

func (s *fakeSink) Stream(ctx context.Context, b common.SessionBinding, f bluetooth.Format, pcm io.Reader) error {
	s.mu.Lock()
	s.streams = append(s.streams, streamRec{b, f, ctx})
	end := s.endNow
	s.running++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running--
		s.mu.Unlock()
	}()
	if end != nil {
		return end
	}
	buf := make([]byte, 64)
	for {
		if _, err := pcm.Read(buf); err != nil {
			return nil
		}
	}
}

func (s *fakeSink) counts() (started, running int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams), s.running
}

func (s *fakeSink) stream(i int) streamRec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[i]
}

// ---- harness ----

type capHarness struct {
	*harness
	bt   *fakeBT
	sink *fakeSink
}

// Shorter than the defaults (120 s, 60 s), so every step stays within the
// hard bound of a session that is never granted (35 s).
const (
	sourceWait = 20 * time.Second
	grace      = 10 * time.Second
)

func newCapHarness(t *testing.T) *capHarness {
	t.Helper()
	bt, sink := newFakeBT(), &fakeSink{}
	h := newHarnessWith(t, func(c *Config) { c.Bluetooth, c.Capture = bt, sink })
	return &capHarness{harness: h, bt: bt, sink: sink}
}

func (h *capHarness) captureRequest(b common.SessionBinding) Request {
	r := h.request(b)
	r.Role = nodeapi.Capture
	r.Capture = &CaptureParams{SourceWait: sourceWait, ReconnectGrace: grace, DeviceName: "Kitchen"}
	return r
}

// prepareCapture prepares sessA/rtA as the capture node and waits for the
// pairing window.
func (h *capHarness) prepareCapture() common.SessionBinding {
	h.t.Helper()
	b := h.binding(sessA, rtA, 1)
	if _, err := h.m.Prepare(h.captureRequest(b)); err != nil {
		h.t.Fatal(err)
	}
	eventually(h.t, "pairing opened", func() bool { _, _, p := h.bt.state(); return slices.Equal(p, []bool{true}) })
	return b
}

// grant answers the next renewal with 30 s / 10 s.
func (h *capHarness) grant() {
	h.t.Helper()
	c := h.nextRenew()
	h.answer(c, grantFor(c, 30*time.Second, 10*time.Second))
}

func (h *capHarness) captureEvents() []eventRec {
	var out []eventRec
	for _, e := range h.auth.delivered() {
		if e.ev.Type != controlclient.EventLocalSessionCleared && e.ev.Type != controlclient.EventOutputFault &&
			e.ev.Type != controlclient.EventOutputRecovered {
			out = append(out, e)
		}
	}
	return out
}

func (h *capHarness) captureTypes() []controlclient.SessionEventType {
	var out []controlclient.SessionEventType
	for _, e := range h.captureEvents() {
		out = append(out, e.ev.Type)
	}
	return out
}

func (h *capHarness) waitTypes(want ...controlclient.SessionEventType) {
	h.t.Helper()
	eventually(h.t, "events "+typesString(want), func() bool { return slices.Equal(h.captureTypes(), want) })
}

func typesString(ts []controlclient.SessionEventType) string {
	s := ""
	for _, t := range ts {
		s += string(t) + " "
	}
	return s
}

// ---- tests ----

// Verifies: FR-AUDIO-002, IR-PLAY-003, FR-PLAY-004: a capture prepare
// starts the controller with the speaker's name and opens pairing, while
// the media client starts at the first grant as on an output node; without
// a controller the capture role is refused, and the settings must match
// the role.
func TestCapturePrepare(t *testing.T) {
	h := newCapHarness(t)
	h.prepareCapture()
	h.bt.mu.Lock()
	cfg := h.bt.starts[0]
	h.bt.mu.Unlock()
	if cfg.DeviceName != "Kitchen" {
		t.Fatalf("device name %q", cfg.DeviceName)
	}
	if st := h.m.Status(); st.Local == nil || st.Local.Role != nodeapi.Capture || st.Local.State != nodeapi.Prepared {
		t.Fatalf("status %+v", st.Local)
	}
	h.grant()
	eventually(t, "the media client plays on the capture node", func() bool { return h.run.starts() == 1 })

	plain := newHarness(t)
	if _, err := plain.m.Prepare(h.captureRequest(plain.binding(sessA, rtA, 1))); !errors.Is(err, ErrCaptureUnsupported) {
		t.Fatalf("capture without a controller: %v", err)
	}
	if plain.m.CaptureSupported() || !h.m.CaptureSupported() {
		t.Fatal("CaptureSupported")
	}
	bad := h.request(h.binding(sessB, rtA, 1))
	bad.Capture = &CaptureParams{SourceWait: sourceWait, ReconnectGrace: grace, DeviceName: "x"}
	if _, err := plain.m.Prepare(bad); err == nil {
		t.Fatal("output with capture settings accepted")
	}
}

// Verifies: IR-PLAY-003, FR-AUDIO-002 ("pairing is refused and
// discoverability ends" at the source deadline): the pairing window closes
// at the source's connection, at sourceWait after the prepare, or with the
// session, whichever comes first.
func TestCapturePairingWindow(t *testing.T) {
	t.Run("closes when the source connects", func(t *testing.T) {
		h := newCapHarness(t)
		h.prepareCapture()
		h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
		eventually(t, "pairing closed", func() bool { _, _, p := h.bt.state(); return slices.Equal(p, []bool{true, false}) })
		h.clk.set(sourceWait)
		time.Sleep(20 * time.Millisecond)
		if _, _, p := h.bt.state(); len(p) != 2 {
			t.Fatalf("pairing calls %v", p)
		}
	})
	t.Run("closes at the source wait", func(t *testing.T) {
		h := newCapHarness(t)
		h.prepareCapture()
		h.clk.set(sourceWait - time.Millisecond)
		time.Sleep(20 * time.Millisecond)
		if _, _, p := h.bt.state(); len(p) != 1 {
			t.Fatalf("closed before the source wait: %v", p)
		}
		h.clk.set(sourceWait)
		eventually(t, "pairing closed", func() bool { _, _, p := h.bt.state(); return slices.Equal(p, []bool{true, false}) })
		if !h.m.Holds() {
			t.Fatal("the node cleared the session itself; the server ends it")
		}
	})
	t.Run("never opens after the source wait", func(t *testing.T) {
		h := newCapHarness(t)
		gate := make(chan struct{})
		h.bt.startGate = gate
		req := h.captureRequest(h.binding(sessA, rtA, 1))
		req.Capture.SourceWait = time.Second
		if _, err := h.m.Prepare(req); err != nil {
			t.Fatal(err)
		}
		h.clk.set(time.Second) // the source wait passes while the controller comes up
		close(gate)
		eventually(t, "controller started", func() bool { s, _, _ := h.bt.state(); return s == 1 })
		time.Sleep(20 * time.Millisecond)
		if _, _, p := h.bt.state(); slices.Contains(p, true) {
			t.Fatalf("pairing opened after the source wait: %v", p)
		}
	})
	t.Run("closes with the session", func(t *testing.T) {
		h := newCapHarness(t)
		b := h.prepareCapture()
		if err := h.m.Stop(b.SessionId, nil); err != nil {
			t.Fatal(err)
		}
		if _, stops, _ := h.bt.state(); stops != 1 || h.bt.isStarted() {
			t.Fatalf("controller not at rest after stop: %d stops", stops)
		}
	})
}

// Verifies: FR-AUDIO-002: each pairing attempt is reported with its
// attempt ID and comparison code, and its end with the outcome; the
// starter's answer reaches the controller only for an attempt this session
// reported, under the session-binding rules.
func TestCapturePairingAttempts(t *testing.T) {
	h := newCapHarness(t)
	b := h.prepareCapture()
	id := bluetooth.AttemptID(mustID(t, "0193a5f2-7c1e-4b2a-9f00-3c4d5e6f00a1"))
	h.bt.push(bluetooth.Event{Kind: bluetooth.PairingRequested,
		Attempt: bluetooth.Attempt{ID: id, Code: "042917", DetectedAt: time.Now()}})
	h.waitTypes(EventBluetoothPairingRequested)
	e := h.captureEvents()[0]
	if e.pairing == nil || e.pairing.AttemptID != common.Id(id) || e.pairing.ComparisonCode != "042917" || e.binding != b {
		t.Fatalf("pairing event %+v %+v", e, e.pairing)
	}
	if e.ev.DetectedAgo < 0 || e.ev.DetectedAgo > time.Second {
		t.Fatalf("detectedAgo %v", e.ev.DetectedAgo)
	}

	unknown := mustID(t, "0193a5f2-7c1e-4b2a-9f00-3c4d5e6f00ff")
	other := h.binding(sessB, rtA, 1)
	cases := []struct {
		name    string
		path    common.Id
		binding common.SessionBinding
		attempt common.Id
		btErr   error
		want    error
		reached bool
	}{
		{"accepted", b.SessionId, b, common.Id(id), nil, nil, true},
		{"over at the controller", b.SessionId, b, common.Id(id), bluetooth.ErrAttemptOver, ErrAttemptOver, true},
		{"unknown at the controller", b.SessionId, b, common.Id(id), bluetooth.ErrAttemptUnknown, ErrAttemptUnknown, true},
		{"never reported", b.SessionId, b, unknown, nil, ErrAttemptUnknown, false},
		{"another session", other.SessionId, other, common.Id(id), nil, ErrSessionNotActive, false},
		{"path names another session", other.SessionId, b, common.Id(id), nil, ErrSessionNotActive, false},
		{"stale incarnation", b.SessionId, h.binding(sessA, rtA, 0), common.Id(id), nil, ErrStaleIncarnation, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.bt.mu.Lock()
			h.bt.answerErr, h.bt.answers = tc.btErr, nil
			h.bt.mu.Unlock()
			err := h.m.AnswerPairing(tc.path, tc.binding, tc.attempt, true)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
			h.bt.mu.Lock()
			n := len(h.bt.answers)
			h.bt.mu.Unlock()
			if (n == 1) != tc.reached {
				t.Fatalf("controller answers %d, reached %v", n, tc.reached)
			}
		})
	}

	h.bt.push(bluetooth.Event{Kind: bluetooth.PairingEnded, Attempt: bluetooth.Attempt{ID: id}, Outcome: bluetooth.OutcomePaired})
	h.waitTypes(EventBluetoothPairingRequested, EventBluetoothPairingEnded)
	if o := h.captureEvents()[1].outcome; o == nil || o.AttemptID != common.Id(id) || o.Outcome != "paired" {
		t.Fatalf("outcome %+v", o)
	}

	t.Run("output session", func(t *testing.T) {
		o := newCapHarness(t)
		ob := o.prepare()
		if err := o.m.AnswerPairing(ob.SessionId, ob, common.Id(id), true); !errors.Is(err, ErrNotCapture) {
			t.Fatalf("err %v", err)
		}
		if s, _, _ := o.bt.state(); s != 0 {
			t.Fatal("an output session started the controller")
		}
	})
	t.Run("idle", func(t *testing.T) {
		o := newCapHarness(t)
		if err := o.m.AnswerPairing(b.SessionId, b, common.Id(id), true); !errors.Is(err, ErrSessionNotActive) {
			t.Fatalf("err %v", err)
		}
	})
}

// Verifies: FR-AUDIO-016, FR-AUDIO-002 (same bond, no new pairing): a
// disconnect is reported at detection and the phone is paged until the
// grace from detection; a return within it is source_connected again and
// ends the paging; repeated disconnect reports keep the deadline; once the
// grace has passed the node reports source_failed and a later return
// revives nothing.
func TestCaptureGraceAndPaging(t *testing.T) {
	h := newCapHarness(t)
	h.prepareCapture()
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.waitTypes(EventSourceConnected)

	h.clk.set(2 * time.Second)
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected})
	h.waitTypes(EventSourceConnected, EventSourceDisconnected)
	p := h.bt.nextPage(t)
	h.clk.set(5 * time.Second)
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected}) // a repeat: the deadline stays
	h.bt.noPage(t)
	// A second before the grace ends: an event is as old as the real time since
	// its push, so on a slow host the grace starts a little earlier.
	h.clk.set(2*time.Second + grace - time.Second)
	time.Sleep(20 * time.Millisecond)
	if p.ctx.Err() != nil {
		t.Fatal("paging ended before the grace")
	}
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.waitTypes(EventSourceConnected, EventSourceDisconnected, EventSourceConnected)
	eventually(t, "paging ended at the return", func() bool { return p.ctx.Err() != nil })
	h.clk.set(5*time.Second + grace)
	time.Sleep(20 * time.Millisecond)
	if slices.Contains(h.captureTypes(), EventSourceFailed) {
		t.Fatal("source_failed after a return within the grace")
	}

	h.clk.set(18 * time.Second)
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceDisconnected})
	h.waitTypes(EventSourceConnected, EventSourceDisconnected, EventSourceConnected, EventSourceDisconnected)
	p = h.bt.nextPage(t)
	h.clk.set(18*time.Second + grace - time.Second)
	time.Sleep(20 * time.Millisecond)
	if slices.Contains(h.captureTypes(), EventSourceFailed) {
		t.Fatal("source_failed before the grace")
	}
	h.clk.set(18*time.Second + grace)
	h.waitTypes(EventSourceConnected, EventSourceDisconnected, EventSourceConnected, EventSourceDisconnected, EventSourceFailed)
	eventually(t, "paging ended at the grace", func() bool { return p.ctx.Err() != nil })
	ev := h.captureEvents()[4]
	if ev.ev.DetectedAgo != 0 {
		t.Fatalf("source_failed detectedAgo %v", ev.ev.DetectedAgo)
	}
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	time.Sleep(30 * time.Millisecond)
	if n := len(h.captureEvents()); n != 5 {
		t.Fatalf("a return after the grace was reported: %v", h.captureTypes())
	}
	if !h.m.Holds() {
		t.Fatal("the node cleared the session itself; the server ends it")
	}
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-016, FR-AUDIO-008 (a paused phone is
// no disconnect): the sink runs only while the node holds authority and
// the source is connected and active; pause, disconnect and authority loss
// end it (context cancelled, PCM closed), resume and return reopen it, and
// a pause reports nothing and pages nothing.
func TestCaptureStreamRules(t *testing.T) {
	h := newCapHarness(t)
	h.prepareCapture()
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
	h.bt.push(bluetooth.Event{Kind: bluetooth.SourceActive})
	h.waitTypes(EventSourceConnected)
	time.Sleep(20 * time.Millisecond)
	if n, _ := h.sink.counts(); n != 0 {
		t.Fatal("audio streamed without authority")
	}
	h.grant()
	eventually(t, "stream at the grant", func() bool { n, r := h.sink.counts(); return n == 1 && r == 1 })
	s0 := h.sink.stream(0)
	if s0.binding.SessionId != mustID(t, sessA) || s0.format.Rate != 44100 || s0.format.Channels != 2 {
		t.Fatalf("stream %+v", s0)
	}

	type step struct {
		name    string
		ev      bluetooth.EventKind
		streams int // streams started so far
		running bool
	}
	for _, st := range []step{
		{"pause ends it", bluetooth.SourceIdle, 1, false},
		{"resume reopens it", bluetooth.SourceActive, 2, true},
		{"disconnect ends it", bluetooth.SourceDisconnected, 2, false},
		{"return alone does not stream", bluetooth.SourceConnected, 2, false},
		{"active after the return streams", bluetooth.SourceActive, 3, true},
	} {
		h.bt.push(bluetooth.Event{Kind: st.ev})
		eventually(t, st.name, func() bool {
			n, r := h.sink.counts()
			return n == st.streams && (r == 1) == st.running
		})
		if !st.running {
			i := h.bt.openPCMs() - 1
			if !h.bt.pcm(i).isClosed() || h.sink.stream(st.streams-1).ctx.Err() == nil {
				t.Fatalf("%s: PCM or context left open", st.name)
			}
		}
	}
	// One disconnect paged; the pause did not.
	h.bt.nextPage(t)
	h.bt.noPage(t)
	if got := h.captureTypes(); !slices.Equal(got, []controlclient.SessionEventType{
		EventSourceConnected, EventSourceDisconnected, EventSourceConnected}) {
		t.Fatalf("events %v", got)
	}

	// Authority lapses: the stream ends and the controller goes to rest
	// before the session is cleared.
	var heldAtStop bool
	h.bt.mu.Lock()
	h.bt.onStop = func() { heldAtStop = h.m.Holds() }
	h.bt.mu.Unlock()
	for d := time.Second; d < 30*time.Second; d += time.Second {
		h.clk.set(d)
	}
	// The stream needs neither the manager's lock nor its loop for that
	// (ADR 0121).
	h.m.mu.Lock()
	h.clk.set(30 * time.Second)
	func() {
		defer h.m.mu.Unlock()
		eventually(t, "the stream's end while the manager's lock is held", func() bool { _, r := h.sink.counts(); return r == 0 })
	}()
	eventually(t, "cleared at the deadline", func() bool { return !h.m.Holds() })
	if _, r := h.sink.counts(); r != 0 {
		t.Fatal("stream outlived authority")
	}
	if _, stops, _ := h.bt.state(); stops != 1 || !heldAtStop || h.bt.isStarted() {
		t.Fatalf("stops %d, held at stop %v", stops, heldAtStop)
	}
	eventually(t, "local_session_cleared", func() bool {
		return slices.Contains(h.eventTypes(), controlclient.EventLocalSessionCleared)
	})
}

// Verifies: FR-AUDIO-008 ("its source ... and bond are cleared"): stop,
// 409 session_not_active and the agent's shutdown return the controller to
// rest (bond removed) before the session counts as cleared.
func TestCaptureEndRemovesBond(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		h := newCapHarness(t)
		b := h.prepareCapture()
		h.grant()
		h.bt.push(bluetooth.Event{Kind: bluetooth.SourceConnected})
		h.bt.push(bluetooth.Event{Kind: bluetooth.SourceActive})
		eventually(t, "stream", func() bool { _, r := h.sink.counts(); return r == 1 })
		var heldAtStop bool
		h.bt.mu.Lock()
		h.bt.onStop = func() { heldAtStop = h.m.Holds() }
		h.bt.mu.Unlock()
		if err := h.m.Stop(b.SessionId, nil); err != nil {
			t.Fatal(err)
		}
		if _, stops, _ := h.bt.state(); stops != 1 || !heldAtStop || h.m.Holds() {
			t.Fatalf("stops %d, held at stop %v", stops, heldAtStop)
		}
		if _, r := h.sink.counts(); r != 0 {
			t.Fatal("stream outlived the stop")
		}
		if k, _ := h.run.handle(0).wasKilled(); !k {
			t.Fatal("media client not killed")
		}
	})
	t.Run("session_not_active", func(t *testing.T) {
		h := newCapHarness(t)
		h.prepareCapture()
		c := h.nextRenew()
		h.answer(c, renewReply{err: errNotActive})
		eventually(t, "cleared", func() bool { return !h.m.Holds() })
		if _, stops, _ := h.bt.state(); stops != 1 {
			t.Fatalf("stops %d", stops)
		}
		eventually(t, "local_session_cleared", func() bool {
			return slices.Contains(h.eventTypes(), controlclient.EventLocalSessionCleared)
		})
	})
	t.Run("shutdown", func(t *testing.T) {
		h := newCapHarness(t)
		h.prepareCapture()
		h.m.Close()
		if _, stops, _ := h.bt.state(); stops != 1 || h.bt.isStarted() {
			t.Fatalf("stops %d", stops)
		}
	})
}

// Verifies: FR-AUDIO-008 ("prior-session cleanup failed ... does not
// confirm new playback"): a controller that does not reach rest keeps the
// session in cleanup_failed, refuses new sessions, and the node retries
// (start and stop again) until it is at rest, then clears and reports.
func TestCaptureStopFailure(t *testing.T) {
	h := newCapHarness(t)
	b := h.prepareCapture()
	h.bt.mu.Lock()
	h.bt.stopErrs = []error{errors.New("remove device: timeout"), errors.New("still failing")}
	h.bt.mu.Unlock()
	if err := h.m.Stop(b.SessionId, nil); !errors.Is(err, ErrCleanupFailed) {
		t.Fatalf("stop: %v", err)
	}
	if h.state() != nodeapi.CleanupFailed {
		t.Fatalf("state %s", h.state())
	}
	if _, err := h.m.Prepare(h.captureRequest(h.binding(sessB, rtA, 1))); !errors.Is(err, ErrSpeakerBusy) {
		t.Fatalf("new session: %v", err)
	}
	// A retry each cleanup retry (1 s): the first fails too, the second
	// reaches rest.
	time.Sleep(30 * time.Millisecond)
	if _, s, _ := h.bt.state(); s != 1 {
		t.Fatalf("retried before the cleanup retry: %d stops", s)
	}
	h.clk.set(time.Second)
	eventually(t, "first retry", func() bool { _, s, _ := h.bt.state(); return s == 2 })
	time.Sleep(30 * time.Millisecond)
	if _, s, _ := h.bt.state(); s != 2 || !h.m.Holds() {
		t.Fatalf("retried before the cleanup retry: %d stops", s)
	}
	h.clk.set(2 * time.Second)
	eventually(t, "cleared after the retry", func() bool { return !h.m.Holds() })
	starts, stops, _ := h.bt.state()
	if starts != 3 || stops != 3 || h.bt.isStarted() {
		t.Fatalf("starts %d stops %d", starts, stops)
	}
	eventually(t, "local_session_cleared", func() bool {
		return slices.Contains(h.eventTypes(), controlclient.EventLocalSessionCleared)
	})
}

// Verifies: IR-PLAY-003 ("failure is reported"): a controller that does
// not start is source_failed; the session stays for the server to end.
func TestCaptureStartFailure(t *testing.T) {
	h := newCapHarness(t)
	h.bt.startErr = errors.New("rfkill unblock failed")
	if _, err := h.m.Prepare(h.captureRequest(h.binding(sessA, rtA, 1))); err != nil {
		t.Fatal(err)
	}
	h.waitTypes(EventSourceFailed)
	if !h.m.Holds() {
		t.Fatal("cleared by the node")
	}
}
