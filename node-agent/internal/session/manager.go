// Package session holds the node's one local playback session (FEAT-041):
// the session-binding rules of the Node API session operations
// (prepareNodeSession, stopNodeSession, setNodeVolume, getNodeStatus), the
// playback-authority loop on the monotonic clock (renewPlaybackAuthority),
// and the media client, which runs only while authority holds
// (NFR-AUDIO-006, FR-AUDIO-008, ADR 0069 point 8, ADR 0076 points 2 and 5).
// The HTTP layer validates requests against the contract and maps the
// errors of this package to the contract's codes.
package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

// The refusals of the session operations; the HTTP layer answers each with
// the contract code of the same name.
var (
	// ErrSpeakerBusy: another session is held, or the last cleanup failed
	// (409 speaker_busy, NFR-PLAY-001, FR-AUDIO-008).
	ErrSpeakerBusy = errors.New("session: another session is held or its cleanup failed")
	// ErrStaleIncarnation: the binding's incarnation is below the highest
	// seen for the session (409 stale_incarnation).
	ErrStaleIncarnation = errors.New("session: stale incarnation")
	// ErrSessionNotActive: the binding names no session the node holds
	// (409 session_not_active).
	ErrSessionNotActive = errors.New("session: not the node's local session")
	// ErrSpeakerNotIdle: a volume request without a binding while a session
	// is held (409 speaker_not_idle).
	ErrSpeakerNotIdle = errors.New("session: the node holds a local session")
	// ErrCleanupFailed: the media client could not be ended; the output
	// stays muted and new sessions are refused (500 cleanup_failed).
	ErrCleanupFailed = errors.New("session: cleanup failed")
	// ErrClosed: the manager is closed (the agent is shutting down).
	ErrClosed = errors.New("session: manager closed")
)

// errStillStopping: a Stop's wait for the controller ended before it was
// at rest.
var errStillStopping = errors.New("the Bluetooth controller is still being brought to rest")

// maxValidFor is the hard bound of authority (D-067), whatever a grant says.
const maxValidFor = 35 * time.Second

// maxEnforced is how long the node uses a grant at most. It leaves systemd the
// rest of maxValidFor to end a frozen agent: the shortest watchdog period
// (systemd.MinWatchdog, 2 s), a ping systemd accepts late (1 s) and the kill.
const maxEnforced = 31 * time.Second

// Authority is the Client API side the loop needs; *controlclient.Client
// implements it.
type Authority interface {
	RenewAuthority(ctx context.Context, credential string, session common.SessionBinding) (controlclient.AuthorityGrant, error)
	ReportSessionEvent(ctx context.Context, credential string, session common.SessionBinding, ev controlclient.SessionEvent) error
}

// VolumeStore holds the saved volume; *settings.Store implements it.
type VolumeStore interface {
	Get() settings.Settings
	SetVolume(v int) error
}

// Timing holds the loop's intervals. A zero field takes its default.
type Timing struct {
	CallTimeout   time.Duration // bound of one Client API call, and of a renewal by the deadline too (default 5 s, NFR-PLAY-002)
	RetryAfter    time.Duration // next renewal after a failed one (default 1 s)
	RestartMin    time.Duration // first restart delay after an output fault (default 500 ms)
	RestartMax    time.Duration // cap of the doubling restart delay (default 10 s)
	StableAfter   time.Duration // a run this long after a fault is output_recovered (default 10 s)
	CleanupRetry  time.Duration // retry of a failed cleanup (default 1 s)
	StopKillWait  time.Duration // how long a Stop in cleanup_failed waits for the client to end, real time (default 250 ms)
	EventRetryMin time.Duration // first retry of an unsent event (default 1 s)
	EventRetryMax time.Duration // cap of the doubling event retry (default 30 s)
	EventMaxAge   time.Duration // an event not sent by then is dropped (default 600 s, detectedAgoMs maximum)
	CloseReport   time.Duration // bound of the local_session_cleared sent at shutdown (default 1 s, ADR 0078 point 8)
	// StopCaptureWait is how long a Stop waits for the Bluetooth controller
	// to reach rest before it answers cleanup_failed and lets the stop
	// finish in the background, real time (default 3 s, below the server's
	// 5 s node-call limit).
	StopCaptureWait time.Duration
	// CloseWait bounds Close's wait for the controller to reach rest and
	// for the loops to end, real time (default 10 s); the next start of
	// the agent resets the controller anyway.
	CloseWait time.Duration
}

func (t Timing) withDefaults() Timing {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&t.CallTimeout, 5*time.Second)
	def(&t.RetryAfter, time.Second)
	def(&t.RestartMin, 500*time.Millisecond)
	def(&t.RestartMax, 10*time.Second)
	def(&t.StableAfter, 10*time.Second)
	def(&t.CleanupRetry, time.Second)
	def(&t.StopKillWait, 250*time.Millisecond)
	def(&t.EventRetryMin, time.Second)
	def(&t.EventRetryMax, 30*time.Second)
	def(&t.EventMaxAge, 600*time.Second)
	def(&t.CloseReport, time.Second)
	def(&t.StopCaptureWait, 3*time.Second)
	def(&t.CloseWait, 10*time.Second)
	return t
}

// Config wires a Manager.
type Config struct {
	Runner     Runner
	Authority  Authority
	Credential func() string // the node credential for Client API calls; "" fails them
	Volumes    VolumeStore
	Clock      Clock // nil: the real monotonic clock
	Log        *slog.Logger
	Timing     Timing
	// Bluetooth is the capture node's controller; nil: the node has none
	// and refuses the capture role (ADR 0077).
	Bluetooth Bluetooth
	// CaptureReady, when set, reports whether Bluetooth can take the
	// capture role now (the agent's start-up reset of the controller has
	// succeeded, ADR 0077 point 1); while it reports false the capture
	// role is refused as without a controller. It may probe, bounded well
	// below the server's node-call limit; it is called on capture prepares
	// only. nil: always ready.
	CaptureReady func() bool
	// Capture takes the phone's audio of a capture session; nil: DiscardSink.
	Capture CaptureSink
	// Covers fetches the covers of the phone's songs; nil: none. They are
	// uploaded when Authority also is a CoverUploader.
	Covers CoverFetcher
}

// Request is a validated prepareNodeSession request. The HTTP layer has
// checked the schema, transport.session == session (session_mismatch), the
// output (output_unknown, output_unavailable), the role and the media
// client version before it calls Prepare.
type Request struct {
	Session common.SessionBinding
	Role    nodeapi.SessionRole
	Volume  int // initial session level, 0..100
	Media   MediaParams
	// Capture holds the capture settings; set for role capture only.
	Capture *CaptureParams
}

// Status is the session part of getNodeStatus.
type Status struct {
	// Volume is the level the node applies: the session level while a
	// session is held, else the saved volume.
	Volume int
	// Local is the local session, nil when idle.
	Local *nodeapi.LocalSession
}

// Manager owns the node's one local session. Its methods are safe for
// concurrent use.
type Manager struct {
	cfg    Config
	clock  Clock
	tm     Timing
	log    *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	events *sender

	mu     sync.Mutex
	sess   *local // nil when idle
	closed bool
	saved  chan struct{} // closed once the last volume write queued has ended; nil: none

	watchdog chan struct{} // wakes the service watchdog (WatchdogWake)

	onRenewed func() // test hook: a renewal answer was applied; set before the first Prepare
}

// local is the held session. Its fields are guarded by Manager.mu.
type local struct {
	req     Request
	binding common.SessionBinding // the highest incarnation seen
	level   int                   // the session level (temporary volume, FR-AUDIO-009)

	deadline  time.Time     // end of authority; zero before the first grant
	grantBy   time.Time     // a session never granted by then is cleared (prepare + maxValidFor, ADR 0078 point 8)
	handle    Handle        // the running media client, nil when none
	faulted   bool          // output_fault reported, output_recovered not yet
	backoff   time.Duration // the last restart delay
	restartAt time.Time     // pending restart; zero when none
	stableAt  time.Time     // output_recovered when the client still runs then
	cleanup   bool          // the last Kill failed: muted, retrying, new sessions refused
	killing   bool          // the loop's retry kill runs, outside Manager.mu
	idleVol   *int          // idleVolume of a stop that is still cleaning up
	save      func() error  // set when the loop clears the session: stores idleVol (loop only)

	preparedAt time.Time // the prepare, for the pairing window (IR-PLAY-003)
	capture    *capRun   // the Bluetooth source; nil for an output session
	stopping   bool      // a Stop is returning the controller to rest: no media client starts
	endWhy     string    // the loop clears the session once the controller is at rest

	// bound ends what was asked under the current prepare and may still
	// wait (ControlPlayback): a newer prepare, a stop and the clear cancel it.
	bound  context.Context
	unbind context.CancelCauseFunc

	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{} // closed when the loop has ended
}

// New starts a Manager with no session.
func New(cfg Config) *Manager {
	if cfg.Clock == nil {
		cfg.Clock = wallClock{}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Credential == nil {
		cfg.Credential = func() string { return "" }
	}
	if cfg.Capture == nil {
		cfg.Capture = DiscardSink{Log: cfg.Log}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		cfg: cfg, clock: cfg.Clock, tm: cfg.Timing.withDefaults(), log: cfg.Log, ctx: ctx, cancel: cancel,
		watchdog: make(chan struct{}, 1),
	}
	m.events = newSender(m)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.events.run(ctx)
	}()
	return m
}

// Close kills the media client first, then reports the held session, if
// any, with one local_session_cleared bounded by Timing.CloseReport, so the
// server rejoins the node as soon as it is back (ADR 0078 point 8); it ends
// the loops and waits for them. The wait for the Bluetooth controller and
// the loops is bounded by Timing.CloseWait, so a controller that does not
// answer cannot hold up the agent's shutdown. No session survives: a new
// Manager starts idle. Other unsent events are dropped. Close is
// idempotent.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.wg.Wait()
		return
	}
	m.closed = true
	bound := time.NewTimer(m.tm.CloseWait)
	defer bound.Stop()
	var held *common.SessionBinding
	var capture *local
	if s := m.sess; s != nil {
		if s.capture != nil {
			capture = s
		}
		if s.handle != nil {
			if err := s.handle.Kill(); err != nil {
				m.log.Error("session: media client not ended at shutdown", "error", err)
			}
			s.handle = nil
		}
		b := s.binding
		held = &b
		m.sess = nil
		m.log.Info("session cleared", "session", b.SessionId.String(), "reason", "the agent is stopping")
	}
	m.mu.Unlock()
	m.cancel()
	timedOut := false
	if capture != nil {
		// A bond that is not remembered goes with the session
		// (FR-AUDIO-008); the failure is
		// only logged, nothing outlives the agent's session state.
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = m.stopCapture(capture)
		}()
		select {
		case <-done:
		case <-bound.C:
			timedOut = true
			m.log.Error("session: the Bluetooth controller did not reach rest at shutdown; the next start resets it")
		}
	}
	if held != nil {
		m.reportClosed(*held)
	}
	if !timedOut {
		ended := make(chan struct{})
		go func() {
			m.wg.Wait()
			close(ended)
		}()
		select {
		case <-ended:
		case <-bound.C:
			m.log.Error("session: the session loops did not end at shutdown")
		}
	}
	if n := m.events.pending(); n > 0 {
		m.log.Warn("session: unsent events dropped at shutdown", "count", n)
	}
}

// reportClosed sends local_session_cleared for b once, bounded by
// Timing.CloseReport on the manager's clock; a failure is only logged.
func (m *Manager) reportClosed(b common.SessionBinding) {
	ctx, cancel := withClockDeadline(context.Background(), m.clock, m.clock.Now().Add(m.tm.CloseReport))
	defer cancel()
	ev := controlclient.SessionEvent{EventID: newEventID(), Type: controlclient.EventLocalSessionCleared}
	if err := m.cfg.Authority.ReportSessionEvent(ctx, m.cfg.Credential(), b, ev); err != nil {
		m.log.Warn("session: local_session_cleared not delivered at shutdown", "session", b.SessionId.String(), "error", err)
	}
}

// Prepare holds req's session, muted, and starts its authority loop; the
// media client starts at the first grant (prepareNodeSession, NFR-AUDIO-006).
// A session with no grant within maxValidFor is cleared and reported with
// local_session_cleared; queued events of an earlier hold of the same
// sessionId are dropped (ADR 0078 points 4 and 8). A repeat for the held session returns its current state, keeping the
// higher incarnation and the first request's parameters. Another session,
// or a held session whose cleanup failed, is ErrSpeakerBusy (NFR-PLAY-001,
// FR-AUDIO-008); a lower incarnation of the held session ErrStaleIncarnation.
func (m *Manager) Prepare(req Request) (nodeapi.LocalSession, error) {
	if req.Volume < common.RulePercentMinimum || req.Volume > common.RulePercentMaximum {
		return nodeapi.LocalSession{}, fmt.Errorf("session: volume %d out of range", req.Volume)
	}
	switch {
	case req.Role == nodeapi.Capture && !m.CaptureSupported():
		return nodeapi.LocalSession{}, ErrCaptureUnsupported
	case req.Role == nodeapi.Capture && req.Capture == nil:
		return nodeapi.LocalSession{}, errors.New("session: a capture session needs its capture settings")
	case req.Role != nodeapi.Capture && req.Capture != nil:
		return nodeapi.LocalSession{}, errors.New("session: capture settings for a session that is not capture")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nodeapi.LocalSession{}, ErrClosed
	}
	if s := m.sess; s != nil {
		if !sameSession(s.binding, req.Session) {
			return nodeapi.LocalSession{}, ErrSpeakerBusy
		}
		return m.repeatLocked(s, req)
	}
	// Events of an earlier hold of this session that are still queued are
	// obsolete: a late local_session_cleared must not make the server count
	// the rejoined member as lost again (ADR 0078 point 4).
	if n := m.events.dropSession(req.Session.SessionId); n > 0 {
		m.log.Info("session: queued events of the earlier hold dropped", "session", req.Session.SessionId.String(), "events", n)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	s := &local{
		req: req, binding: req.Session, level: req.Volume,
		grantBy: m.clock.Now().Add(maxValidFor), preparedAt: m.clock.Now(),
		cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	s.bound, s.unbind = context.WithCancelCause(m.ctx)
	m.sess = s
	m.log.Info("session prepared, muted until authority is granted", "session", s.binding.SessionId.String(), "role", string(req.Role))
	if req.Role == nodeapi.Capture {
		// The Bluetooth source starts beside the media client: a capture
		// node outputs too (FR-PLAY-004).
		m.startCaptureLocked(s)
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.run(ctx, s)
	}()
	return m.localLocked(s), nil
}

// Repeat answers a prepare for the held session, as Prepare does, and
// reports held; when the node holds no session with req's sessionId and
// runtimeId it does nothing and reports !held. The HTTP layer calls it
// before the output and media client checks, so a repeated request with
// the same binding gets the same answer even when the output or the
// client has changed since (node-api.yaml prepareNodeSession).
func (m *Manager) Repeat(req Request) (ls nodeapi.LocalSession, held bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sess
	if m.closed || s == nil || !sameSession(s.binding, req.Session) {
		return nodeapi.LocalSession{}, false, nil
	}
	ls, err = m.repeatLocked(s, req)
	return ls, true, err
}

// repeatLocked is Prepare's answer for s, the held session of req's
// binding.
func (m *Manager) repeatLocked(s *local, req Request) (nodeapi.LocalSession, error) {
	if s.cleanup {
		return nodeapi.LocalSession{}, ErrSpeakerBusy
	}
	if req.Session.Incarnation < s.binding.Incarnation {
		return nodeapi.LocalSession{}, ErrStaleIncarnation
	}
	if req.Session.Incarnation > s.binding.Incarnation {
		s.unbind(ErrStaleIncarnation)
		s.bound, s.unbind = context.WithCancelCause(m.ctx)
	}
	s.binding.Incarnation = req.Session.Incarnation
	return m.localLocked(s), nil
}

// Stop ends the session sessionID (stopNodeSession, FR-PLAY-002,
// FR-AUDIO-008): it kills the media client and clears the session, any
// incarnation. A node that holds no session with this ID is already
// cleared; a different session is never touched. idleVolume, when given,
// becomes the saved volume once the node is idle (FR-AUDIO-009). If the
// client cannot be ended, Stop returns ErrCleanupFailed, the session stays
// held in cleanup_failed and the node retries; a later Stop retries too,
// but waits only Timing.StopKillWait for the client to end and never with
// the lock held, so a stuck client cannot stall the Node API (ADR 0076).
func (m *Manager) Stop(sessionID common.Id, idleVolume *int) error {
	if idleVolume != nil && (*idleVolume < common.RulePercentMinimum || *idleVolume > common.RulePercentMaximum) {
		return fmt.Errorf("session: idle volume %d out of range", *idleVolume)
	}
	m.mu.Lock()
	s := m.sess
	if s == nil || s.binding.SessionId != sessionID {
		save := noSave
		if s == nil && idleVolume != nil {
			save = m.queueVolumeLocked(*idleVolume)
		}
		m.mu.Unlock()
		return save()
	}
	s.unbind(ErrSessionNotActive)
	if idleVolume != nil {
		v := *idleVolume
		s.idleVol = &v
	}
	if s.cleanup {
		return m.stopCleanupUnlock(s)
	}
	if s.handle != nil {
		if err := s.handle.Kill(); err != nil {
			m.enterCleanupLocked(s, err)
			m.mu.Unlock()
			return fmt.Errorf("%w: %w", ErrCleanupFailed, err)
		}
		s.handle = nil
	}
	if !captureAtRestLocked(s) {
		// The controller is at rest before the session counts as cleared
		// (FR-AUDIO-008); the controller is stopped without the lock and
		// waited for at most StopCaptureWait, so its D-Bus calls cannot
		// outlast the server's node-call limit (ADR 0076).
		s.stopping = true
		s.capture.poke()
		res := m.stopCaptureAsyncLocked(s)
		m.mu.Unlock()
		t := time.NewTimer(m.tm.StopCaptureWait)
		var cerr error
		select {
		case cerr = <-res:
		case <-t.C:
			cerr = errStillStopping
		}
		t.Stop()
		m.mu.Lock()
		if m.sess != s {
			// The loop cleared it meanwhile.
			m.mu.Unlock()
			<-s.done
			return nil
		}
		if cerr != nil {
			// A stop still running finishes in the background; the loop
			// clears the session once the controller is at rest.
			m.enterCleanupLocked(s, cerr)
			m.mu.Unlock()
			return fmt.Errorf("%w: %w", ErrCleanupFailed, cerr)
		}
	}
	save := m.clearLocked(s, false, "stopped")
	m.mu.Unlock()
	err := save()
	<-s.done
	return err
}

// stopCleanupUnlock is Stop for s in cleanup_failed; it is called with
// m.mu held and releases it. It sends another kill, waits at most
// StopKillWait for the client to end with the lock released, and clears s
// once the client is gone; otherwise it returns ErrCleanupFailed.
func (m *Manager) stopCleanupUnlock(s *local) error {
	if h := s.handle; h != nil && !hasExited(h) {
		m.killAsyncLocked(s, h, nil)
		m.mu.Unlock()
		t := time.NewTimer(m.tm.StopKillWait)
		select {
		case <-h.Exited():
		case <-s.done:
		case <-t.C:
		}
		t.Stop()
		m.mu.Lock()
		if m.sess != s {
			// The loop cleared it meanwhile, with the idle volume.
			m.mu.Unlock()
			<-s.done
			return nil
		}
		if s.handle == h && !hasExited(h) {
			m.mu.Unlock()
			return fmt.Errorf("%w: the media client is still running", ErrCleanupFailed)
		}
	}
	s.handle = nil
	if !captureAtRestLocked(s) {
		// The controller is retried in the background; a later stop or
		// the loop clears the session once it is at rest.
		m.retryCaptureLocked(s)
		m.mu.Unlock()
		return fmt.Errorf("%w: the Bluetooth controller is not at rest", ErrCleanupFailed)
	}
	s.cleanup = false
	save := m.clearLocked(s, false, "stopped after a failed cleanup")
	m.mu.Unlock()
	err := save()
	<-s.done
	return err
}

// killAsyncLocked kills h outside m.mu, so a client that survives SIGKILL
// holds no lock for the kill wait. after, when not nil, runs under m.mu
// once Kill has returned. A kill that succeeds drops the handle and wakes
// the loop, which clears the session. It reports whether it started.
func (m *Manager) killAsyncLocked(s *local, h Handle, after func()) bool {
	if m.closed {
		return false
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		err := h.Kill()
		m.mu.Lock()
		defer m.mu.Unlock()
		if after != nil {
			after()
		}
		if err == nil && m.sess == s && s.handle == h {
			s.handle = nil
			s.poke()
		}
	}()
	return true
}

// hasExited reports, without waiting, whether h's client has exited.
func hasExited(h Handle) bool {
	select {
	case <-h.Exited():
		return true
	default:
		return false
	}
}

// poke wakes s's loop.
func (s *local) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// SetVolume applies setNodeVolume's binding rules and records the level
// (IR-AUDIO-001). Idle: no binding stores the saved volume (FR-AUDIO-005),
// a binding is ErrSessionNotActive. Holding a session: no binding is
// ErrSpeakerNotIdle; a binding is checked (ErrSessionNotActive,
// ErrStaleIncarnation) and the level becomes the session level, leaving the
// saved volume unchanged (FR-AUDIO-009). It returns the level applied.
func (m *Manager) SetVolume(binding *common.SessionBinding, level int) (int, error) {
	if level < common.RulePercentMinimum || level > common.RulePercentMaximum {
		return 0, fmt.Errorf("session: volume %d out of range", level)
	}
	m.mu.Lock()
	if m.sess == nil && binding == nil {
		save := m.queueVolumeLocked(level)
		m.mu.Unlock()
		if err := save(); err != nil {
			return 0, err
		}
		return level, nil
	}
	defer m.mu.Unlock()
	s := m.sess
	switch {
	case s == nil:
		return 0, ErrSessionNotActive
	case binding == nil:
		return 0, ErrSpeakerNotIdle
	case !sameSession(s.binding, *binding):
		return 0, ErrSessionNotActive
	case binding.Incarnation < s.binding.Incarnation:
		return 0, ErrStaleIncarnation
	}
	s.binding.Incarnation = binding.Incarnation
	s.level = level
	return level, nil
}

// Holds reports whether the node holds a local session (selectNodeOutput
// and setNodeVolume refuse what needs an idle node).
func (m *Manager) Holds() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sess != nil
}

// noAuthority is AuthorityLeft without a session that has authority.
const noAuthority = time.Duration(math.MaxInt64)

// AuthorityLeft is how long audio may still go on without another sign of
// life of the agent, for the service watchdog (systemd.Service.Watch, ADR
// 0121): the rest of the held session's authority, or no limit when there is
// none. It is not positive while the media client runs past the end of
// authority, and it blocks while the lock is stuck that the authority loop
// needs to end a session; either way systemd gets no ping and kills the agent
// together with the client. The saved volume is written without that lock.
func (m *Manager) AuthorityLeft() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sess
	if s == nil || s.deadline.IsZero() {
		return noAuthority
	}
	left := s.deadline.Sub(m.clock.Now())
	if left <= 0 && s.handle == nil {
		return noAuthority // silent; the session is being cleared
	}
	return left
}

// WatchdogWake delivers when AuthorityLeft has changed by more than time
// passing, so the service watchdog is set at once.
func (m *Manager) WatchdogWake() <-chan struct{} { return m.watchdog }

func (m *Manager) pokeWatchdog() {
	select {
	case m.watchdog <- struct{}{}:
	default:
	}
}

// Status returns the applied volume and the local session for getNodeStatus.
func (m *Manager) Status() Status {
	m.mu.Lock()
	if s := m.sess; s != nil {
		defer m.mu.Unlock()
		ls := m.localLocked(s)
		return Status{Volume: s.level, Local: &ls}
	}
	saved := m.saved
	m.mu.Unlock()
	if saved != nil {
		<-saved // the volume of the session that has just ended
	}
	return Status{Volume: m.cfg.Volumes.Get().Volume}
}

// queueVolumeLocked takes the next place in the order of the saved volume's
// writes. The caller then runs save, once and without m.mu: a slow disk must
// hold up neither the authority loop nor the watchdog.
func (m *Manager) queueVolumeLocked(v int) (save func() error) {
	before, done := m.saved, make(chan struct{})
	m.saved = done
	return func() error {
		defer close(done)
		if before != nil {
			<-before
		}
		return m.cfg.Volumes.SetVolume(v)
	}
}

// noSave is the save of nothing.
func noSave() error { return nil }

func sameSession(a, b common.SessionBinding) bool {
	return a.SessionId == b.SessionId && a.RuntimeId == b.RuntimeId
}

// localLocked is the contract's LocalSession of s.
func (m *Manager) localLocked(s *local) nodeapi.LocalSession {
	ls := nodeapi.LocalSession{Session: s.binding, Role: s.req.Role}
	switch {
	case s.cleanup:
		ls.State = nodeapi.CleanupFailed
	case s.deadline.IsZero():
		ls.State = nodeapi.Prepared
	case s.handle != nil:
		ls.State = nodeapi.Playing
	default:
		ls.State = nodeapi.Muted
	}
	if !s.cleanup && !s.deadline.IsZero() {
		rem := int(min(max(s.deadline.Sub(m.clock.Now()), 0), maxValidFor) / time.Millisecond)
		ls.AuthorityRemainingMs = &rem
	}
	return ls
}

// enterCleanupLocked marks s as cleanup_failed: authority is given up, the
// loop stops renewing and retries the cleanup.
func (m *Manager) enterCleanupLocked(s *local, err error) {
	if !s.cleanup {
		m.log.Error("session: cleanup failed; output muted, new sessions refused",
			"session", s.binding.SessionId.String(), "error", err)
	}
	s.cleanup = true
	s.unbind(ErrSessionNotActive)
	s.deadline = time.Time{}
	s.restartAt, s.stableAt = time.Time{}, time.Time{}
	s.poke()
	s.pokeCapture()
}

// pokeCapture wakes s's capture goroutine, if any, to re-check authority.
func (s *local) pokeCapture() {
	if s.capture != nil {
		s.capture.poke()
	}
}

// clearLocked drops s, whose media client is gone, ends its loop and, when
// the node cleared on its own (notify), queues local_session_cleared
// (FR-AUDIO-008, FR-PLAY-011). The caller runs save, which stores a pending
// idle volume, as queueVolumeLocked says.
func (m *Manager) clearLocked(s *local, notify bool, why string) (save func() error) {
	m.sess = nil
	s.unbind(ErrSessionNotActive)
	s.cancel()
	m.pokeWatchdog()
	m.log.Info("session cleared", "session", s.binding.SessionId.String(), "reason", why)
	save = noSave
	if s.idleVol != nil {
		save = m.queueVolumeLocked(*s.idleVol)
	}
	if notify {
		m.events.enqueue(controlclient.EventLocalSessionCleared, s.binding, m.clock.Now())
	}
	return save
}
