package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// The refusals of answerBluetoothPairing beyond the session-binding ones.
var (
	// ErrNotCapture: the bound session is not a capture session (404).
	ErrNotCapture = errors.New("session: not a capture session")
	// ErrAttemptUnknown: the session never reported this pairing attempt
	// (404 not_found).
	ErrAttemptUnknown = errors.New("session: pairing attempt unknown")
	// ErrAttemptOver: the attempt expired, was replaced or was already
	// answered (409 pairing_attempt_expired).
	ErrAttemptOver = errors.New("session: pairing attempt is over")
	// ErrCaptureUnsupported: the node has no Bluetooth controller
	// (400 role_unsupported).
	ErrCaptureUnsupported = errors.New("session: the node has no Bluetooth controller")
)

// Bluetooth is the capture node's Bluetooth controller (ADR 0077);
// *bluetooth.Controller implements it. The manager starts it for a capture
// session only and stops it before the session counts as cleared, so
// outside one it is at rest: blocked, off, no agent, and no bond but those of
// remembered phones (FR-AUDIO-024).
type Bluetooth interface {
	Start(ctx context.Context, cfg bluetooth.Config) (<-chan bluetooth.Event, error)
	Stop() error
	OpenPairing(ctx context.Context) error
	ClosePairing(ctx context.Context) error
	CallPhones(ctx context.Context) error
	Answer(id bluetooth.AttemptID, accept bool) error
	Page(ctx context.Context) error
	OpenPCM(ctx context.Context) (io.ReadCloser, bluetooth.Format, error)
	Control(ctx context.Context, a bluetooth.Action) error
}

var _ Bluetooth = (*bluetooth.Controller)(nil)

// CaptureSink takes the phone's decoded audio (the upload of
// uploadCaptureAudio, FEAT-044.10). The manager calls Stream only while the
// node holds playback authority and the phone's transport is connected and
// active (NFR-AUDIO-006, ADR 0077 point 6), and ends it by cancelling ctx
// and closing pcm on authority loss, pause, disconnect, stop or clear; it
// calls Stream again on resume or reconnect. Stream must return soon after
// ctx ends. Its error is logged; the manager opens the PCM again after
// Timing.RetryAfter while the conditions still hold.
type CaptureSink interface {
	Stream(ctx context.Context, b common.SessionBinding, f bluetooth.Format, pcm io.Reader) error
}

// DiscardSink reads the PCM and drops it; it is the sink of a Config
// without one (the agent configures the upload, FEAT-044.10).
type DiscardSink struct{ Log *slog.Logger }

// Stream implements CaptureSink.
func (d DiscardSink) Stream(ctx context.Context, b common.SessionBinding, f bluetooth.Format, pcm io.Reader) error {
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	log.Info("capture: audio flows, discarded (no upload yet)", "session", b.SessionId.String(), "rate", f.Rate, "channels", f.Channels)
	n, err := io.Copy(io.Discard, pcm)
	log.Info("capture: audio ended", "session", b.SessionId.String(), "bytes", n)
	if ctx.Err() != nil || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// CaptureParams are the capture settings of a prepare (node-api.yaml
// CaptureSettings).
type CaptureParams struct {
	SourceWait     time.Duration // pairing window from the prepare (IR-PLAY-003)
	ReconnectGrace time.Duration // paging after a disconnect (FR-AUDIO-016)
	DeviceName     string        // the name the phone sees
	// Phones are the remembered phones (FR-AUDIO-024); nil: the prepare
	// named none, so no bond is kept and no phone reported.
	Phones *bluetooth.Phones
}

// capRun is the Bluetooth source of one capture session.
type capRun struct {
	cancel context.CancelFunc // ends the capture goroutine
	done   chan struct{}      // closed once it ended, its stream and paging too
	wake   chan struct{}      // authority changed

	mu       sync.Mutex // serialises stopCapture
	stopped  bool       // the controller reached the rest state for this session
	stopFail bool       // a Stop failed: the controller is no longer started

	// startNotAtRest: Start failed and could not return the controller to
	// rest (bluetooth.ErrNotAtRest). Written by runCapture before done is
	// closed, read by stopCapture after it.
	startNotAtRest bool

	// until is the end of authority, nil before the first grant; the stream
	// reads it without Manager.mu (cutOff).
	until atomic.Pointer[time.Time]

	// Guarded by Manager.mu.
	attempts     map[bluetooth.AttemptID]bool // attempts reported in this session
	windowClosed bool                         // the pairing window is over: no accept pairs any more
	atRest       bool                         // copy of stopped, for the paths holding Manager.mu
	retrying     bool                         // an asynchronous stopCapture runs
	nextRetry    time.Time                    // no retry before (after a failed one)
	ackedTrack   common.Id                    // the last song the server acknowledged
	phone        *bluetooth.PhoneID           // the phone reported with source_connected; Known does not name a new one
}

func (c *capRun) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// CaptureSupported reports whether the node can take the capture role: it
// has a controller and, when Config.CaptureReady is set, that reports it
// ready.
func (m *Manager) CaptureSupported() bool {
	return m.cfg.Bluetooth != nil && (m.cfg.CaptureReady == nil || m.cfg.CaptureReady())
}

// AnswerPairing applies answerBluetoothPairing (FR-AUDIO-002): the binding
// is checked as for the other session operations (ErrSessionNotActive also
// for a path session that is not the bound one, ErrStaleIncarnation), the
// session must be a capture session (ErrNotCapture) that reported the
// attempt (ErrAttemptUnknown), an accept must come within the pairing
// window (ErrAttemptOver after it, IR-PLAY-003), and the controller applies
// the answer (ErrAttemptOver when it is over).
func (m *Manager) AnswerPairing(sessionID common.Id, b common.SessionBinding, attempt common.Id, accept bool) error {
	m.mu.Lock()
	s, err := m.boundCaptureLocked(sessionID, b)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	c := s.capture
	id := bluetooth.AttemptID(attempt)
	known, closed := c.attempts[id], c.windowClosed
	m.mu.Unlock()
	if !known {
		return ErrAttemptUnknown
	}
	if accept && closed {
		// The node checks the window itself: a ClosePairing that failed
		// must not let a late accept pair.
		return ErrAttemptOver
	}
	switch err := m.cfg.Bluetooth.Answer(id, accept); {
	case errors.Is(err, bluetooth.ErrAttemptUnknown):
		return ErrAttemptUnknown
	case errors.Is(err, bluetooth.ErrAttemptOver):
		return ErrAttemptOver
	default:
		return err
	}
}

// boundCaptureLocked is the capture session an operation of the path session
// sessionID and the binding b is for; it takes over a higher incarnation.
func (m *Manager) boundCaptureLocked(sessionID common.Id, b common.SessionBinding) (*local, error) {
	s := m.sess
	switch {
	case s == nil || b.SessionId != sessionID || !sameSession(s.binding, b):
		return nil, ErrSessionNotActive
	case b.Incarnation < s.binding.Incarnation:
		return nil, ErrStaleIncarnation
	}
	s.binding.Incarnation = b.Incarnation
	if s.capture == nil {
		return nil, ErrNotCapture
	}
	return s, nil
}

// startCaptureLocked starts the Bluetooth source of the capture session s.
func (m *Manager) startCaptureLocked(s *local) {
	ctx, cancel := context.WithCancel(m.ctx)
	c := &capRun{
		cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1),
		attempts: map[bluetooth.AttemptID]bool{},
	}
	s.capture = c
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.runCapture(ctx, s, c)
	}()
}

// stopCapture ends the capture goroutine, with its stream and paging, and
// returns the controller to the rest state: agent unregistered, pairing
// closed, every bond removed but those of remembered phones, powered off and
// blocked (FR-AUDIO-008, FR-AUDIO-024, ADR 0143 point 4). Once it succeeded it does nothing. After a failed Stop, or
// a failed Start that could not return to rest either, the controller is
// no longer started, so it is started and stopped again to reach the rest
// state. It is safe for concurrent use and is called without Manager.mu.
func (m *Manager) stopCapture(s *local) error {
	c := s.capture
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return nil
	}
	c.cancel()
	<-c.done
	var err error
	if c.stopFail || c.startNotAtRest {
		err = m.restAgain(s)
	} else {
		err = m.cfg.Bluetooth.Stop()
	}
	if err != nil {
		c.stopFail = true
		m.mu.Lock()
		c.nextRetry = m.clock.Now().Add(m.tm.CleanupRetry)
		m.mu.Unlock()
		m.log.Error("session: Bluetooth controller not at rest; output muted, new sessions refused",
			"session", s.binding.SessionId.String(), "error", err)
		return fmt.Errorf("bluetooth: %w", err)
	}
	c.stopped = true
	m.mu.Lock()
	c.atRest = true
	m.mu.Unlock()
	m.log.Info("session: Bluetooth controller at rest", "session", s.binding.SessionId.String())
	return nil
}

// restAgain brings the controller up and down again after a failed Stop,
// which removes the bonds that are left. Bonds of remembered phones stay, the
// one of a phone first reported in this session too; no phone may connect
// meanwhile.
func (m *Manager) restAgain(s *local) error {
	cfg := bluetooth.Config{DeviceName: s.req.Capture.DeviceName}
	if p := s.req.Capture.Phones; p != nil {
		known := slices.Clone(p.Known)
		m.mu.Lock()
		if id := s.capture.phone; id != nil {
			known = append(known, *id)
		}
		m.mu.Unlock()
		cfg.Phones = &bluetooth.Phones{Known: known}
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.tm.CallTimeout)
	defer cancel()
	if _, err := m.cfg.Bluetooth.Start(ctx, cfg); err != nil && !errors.Is(err, bluetooth.ErrStarted) {
		return err
	}
	return m.cfg.Bluetooth.Stop()
}

// retryCaptureLocked starts an asynchronous stopCapture for s in
// cleanup_failed, one at a time and, after a failure, not before
// Timing.CleanupRetry has passed; either outcome wakes the loop.
func (m *Manager) retryCaptureLocked(s *local) {
	c := s.capture
	if c.retrying || m.closed || m.clock.Now().Before(c.nextRetry) {
		return
	}
	m.stopCaptureAsyncLocked(s) // a failure is logged and sets nextRetry
}

// stopCaptureAsyncLocked runs stopCapture for s in the background, marked
// as the one in flight (retrying), and returns its result; either outcome
// wakes the loop.
func (m *Manager) stopCaptureAsyncLocked(s *local) <-chan error {
	c := s.capture
	res := make(chan error, 1)
	c.retrying = true
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		err := m.stopCapture(s)
		m.mu.Lock()
		c.retrying = false
		s.poke()
		m.mu.Unlock()
		res <- err
	}()
	return res
}

// closeWindow marks the pairing window of c as over.
func (m *Manager) closeWindow(c *capRun) {
	m.mu.Lock()
	c.windowClosed = true
	m.mu.Unlock()
}

// captureAtRestLocked reports whether s has no Bluetooth source or its
// controller reached the rest state.
func captureAtRestLocked(s *local) bool { return s.capture == nil || s.capture.atRest }

// holdsAuthority reports whether s is the held session with current
// authority and not ending.
func (m *Manager) holdsAuthority(s *local) (common.SessionBinding, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ok := m.sess == s && !s.cleanup && !s.stopping && s.endWhy == "" &&
		!s.deadline.IsZero() && m.clock.Now().Before(s.deadline)
	return s.binding, ok
}

// captureEvent queues a capture event for s while it is the held session.
func (m *Manager) captureEvent(s *local, t controlclient.SessionEventType, at time.Time, pairing *PairingRequest, outcome *PairingOutcome) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess != s {
		return
	}
	if pairing != nil && s.capture != nil {
		s.capture.attempts[bluetooth.AttemptID(pairing.AttemptID)] = true
	}
	m.events.enqueueCapture(t, s.binding, at, pairing, outcome)
}

// sourceConnected queues source_connected for s with the phone the controller
// named, if any (FR-AUDIO-024).
func (m *Manager) sourceConnected(s *local, at time.Time, phone *bluetooth.Phone) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess != s {
		return
	}
	ev := controlclient.SessionEvent{EventID: newEventID(), Type: EventSourceConnected}
	if phone != nil && s.req.Capture.Phones != nil {
		id := phone.ID
		s.capture.phone = &id
		ev.Phone = &controlclient.Phone{PhoneID: common.Id(id), Name: phone.Name}
	}
	m.events.push(pendingEvent{ev: ev, binding: s.binding, detectedAt: at, capture: true})
}

// onClock turns an instant of the real monotonic clock (the controller's
// event times) into a reading of the manager's clock.
func (m *Manager) onClock(at time.Time) time.Time {
	now := m.clock.Now()
	if at.IsZero() {
		return now
	}
	return now.Add(-max(time.Since(at), 0))
}

// stream is one running CaptureSink.Stream.
type stream struct {
	cancel    context.CancelFunc
	done      chan error
	cancelled bool // ended by the manager, not by itself
}

func (st *stream) stop() {
	st.cancelled = true
	st.cancel()
}

// startStream opens the PCM and runs the sink on it until ctx ends or the
// sink returns; the PCM is closed at the end, or as soon as ctx ends so a
// blocked read returns. ctx also ends with c's authority.
func (m *Manager) startStream(parent context.Context, wg *sync.WaitGroup, b common.SessionBinding, c *capRun) *stream {
	ctx, cancel := context.WithCancel(parent)
	st := &stream{cancel: cancel, done: make(chan error, 1)}
	wg.Add(2)
	go func() {
		defer wg.Done()
		m.cutOff(ctx, cancel, c)
	}()
	go func() {
		defer wg.Done()
		defer cancel()
		pcm, f, err := m.cfg.Bluetooth.OpenPCM(ctx)
		if err != nil {
			st.done <- fmt.Errorf("open the PCM: %w", err)
			return
		}
		var once sync.Once
		closePCM := func() { once.Do(func() { _ = pcm.Close() }) }
		stop := context.AfterFunc(ctx, closePCM)
		err = m.cfg.Capture.Stream(ctx, b, f, pcm)
		stop()
		closePCM()
		st.done <- err
	}()
	return st
}

// cutOff calls cancel at the end of c's authority, which grants move on, and
// returns when ctx ends. It needs neither Manager.mu nor a loop, so no audio
// is uploaded without authority while one of them is stuck (ADR 0121). A
// stream starts only after a grant.
func (m *Manager) cutOff(ctx context.Context, cancel context.CancelFunc, c *capRun) {
	for {
		until := *c.until.Load()
		t := m.clock.TimerAt(until)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		}
		if !c.until.Load().After(until) {
			cancel()
			return
		}
	}
}
