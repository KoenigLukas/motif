package session

import (
	"context"
	"errors"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

var errExited = errors.New("the media client exited")

type renewResult struct {
	sentAt time.Time
	grant  controlclient.AuthorityGrant
	err    error
}

// run is the authority loop of s (NFR-AUDIO-006, D-067, ADR 0069 point 8).
// It renews at once and then at half of renewWithin; the deadline is the
// reading of the monotonic clock taken before sending plus validFor, so no
// late, duplicate or replayed answer extends it. The media client runs only
// while the deadline holds. On 409 session_not_active or at the deadline it
// kills the client at once and clears the session (FR-AUDIO-008); any other
// failure leaves the session as it is until the deadline. A session never
// granted is cleared the same way at grantBy, the hard bound after its
// prepare, and its media client never starts (ADR 0078 point 8). It also
// supervises the client: a fault while authority holds is output_fault and
// a restart with backoff, a stable run afterwards output_recovered
// (ADR 0076 point 5). It ends when s is no longer the held session.
//
// The loop is not the only guard: the media client and the capture upload
// also end by themselves at the deadline (Handle.Extend, cutOff), as long as
// the process runs. A frozen process is killed by systemd (AuthorityLeft).
func (m *Manager) run(ctx context.Context, s *local) {
	defer close(s.done)
	defer func() {
		// The idle volume of a session the loop cleared, without m.mu.
		if s.save == nil {
			return
		}
		if err := s.save(); err != nil {
			m.log.Warn("session: idle volume not stored", "error", err)
		}
	}()
	results := make(chan renewResult, 1)
	inFlight := false
	var callCancel context.CancelFunc
	defer func() {
		if callCancel != nil {
			callCancel()
		}
	}()
	next := m.clock.Now() // the first renewal goes out at once

	for {
		m.mu.Lock()
		if m.sess != s {
			m.mu.Unlock()
			return
		}
		if why := s.endWhy; why != "" && !s.cleanup {
			// Authority ended on a capture session: the controller goes
			// to rest before the session is cleared
			// (FR-AUDIO-008); stopped without the lock.
			if callCancel != nil {
				callCancel()
			}
			m.mu.Unlock()
			err := m.stopCapture(s)
			m.mu.Lock()
			if m.sess != s {
				m.mu.Unlock()
				return
			}
			s.endWhy = ""
			switch {
			case err != nil:
				m.enterCleanupLocked(s, err)
			case s.cleanup:
				// A Stop that ran out of its wait meanwhile answered
				// cleanup_failed; the cleanup retry clears the session
				// and reports local_session_cleared, which the server
				// then waits for.
			default:
				m.revokeLocked(s, why)
			}
			m.mu.Unlock()
			continue
		}
		now := m.clock.Now()
		var wakeAt time.Time
		if s.cleanup {
			if callCancel != nil {
				callCancel() // no renewal for a session being cleaned up
			}
			if m.retryCleanupLocked(s) {
				m.mu.Unlock()
				return
			}
			wakeAt = now.Add(m.tm.CleanupRetry)
		} else {
			if !s.deadline.IsZero() && !now.Before(s.deadline) {
				m.revokeLocked(s, "authority expired")
				m.mu.Unlock()
				continue
			}
			if s.deadline.IsZero() && !now.Before(s.grantBy) {
				m.revokeLocked(s, "no authority granted within the hard bound")
				m.mu.Unlock()
				continue
			}
			if s.handle == nil && !s.restartAt.IsZero() && !now.Before(s.restartAt) {
				s.restartAt = time.Time{}
				m.startLocked(s, now)
			}
			if s.handle != nil && s.faulted && !s.stableAt.IsZero() && !now.Before(s.stableAt) {
				s.faulted, s.backoff, s.stableAt = false, 0, time.Time{}
				m.log.Info("session: output recovered", "session", s.binding.SessionId.String())
				m.events.enqueue(controlclient.EventOutputRecovered, s.binding, now)
			}
			if !inFlight && !now.Before(next) {
				inFlight = true
				callCancel = m.sendRenewal(ctx, s, now, results)
			}
			for _, t := range []time.Time{s.deadline, s.restartAt, s.stableAt} {
				wakeAt = earliest(wakeAt, t)
			}
			if s.deadline.IsZero() {
				wakeAt = earliest(wakeAt, s.grantBy)
			}
			if !inFlight {
				wakeAt = earliest(wakeAt, next)
			}
		}
		h := s.handle
		var faults <-chan error
		var exited <-chan struct{}
		if h != nil {
			faults, exited = h.Faults(), h.Exited()
		}
		m.mu.Unlock()

		var timerC <-chan time.Time
		var timer Timer
		if !wakeAt.IsZero() {
			timer = m.clock.TimerAt(wakeAt)
			timerC = timer.C()
		}
		select {
		case <-ctx.Done():
		case <-timerC:
		case <-s.wake:
		case r := <-results:
			inFlight = false
			callCancel()
			callCancel = nil
			if t, ok := m.onRenewal(s, r); ok {
				next = t
			}
			if m.onRenewed != nil {
				m.onRenewed()
			}
		case err := <-faults:
			m.onFault(s, h, err)
		case <-exited:
			m.onFault(s, h, errExited)
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
	}
}

func earliest(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

// sendRenewal sends one renewPlaybackAuthority call. sentAt is read before
// sending; the call ends by the current deadline at the latest.
func (m *Manager) sendRenewal(ctx context.Context, s *local, sentAt time.Time, results chan<- renewResult) context.CancelFunc {
	end := sentAt.Add(m.tm.CallTimeout)
	if !s.deadline.IsZero() {
		end = earliest(end, s.deadline)
	}
	cctx, cancel := withClockDeadline(ctx, m.clock, end)
	binding := s.binding
	go func() {
		g, err := m.cfg.Authority.RenewAuthority(cctx, m.cfg.Credential(), binding)
		results <- renewResult{sentAt: sentAt, grant: g, err: err}
	}()
	return cancel
}

// onRenewal applies the answer of a renewal and returns when to renew next;
// ok is false when the session ended.
func (m *Manager) onRenewal(s *local, r renewResult) (next time.Time, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess != s || s.cleanup {
		return time.Time{}, false
	}
	now := m.clock.Now()
	if !s.deadline.IsZero() && !now.Before(s.deadline) {
		m.revokeLocked(s, "authority expired")
		return time.Time{}, false
	}
	if s.deadline.IsZero() && !now.Before(s.grantBy) {
		m.revokeLocked(s, "no authority granted within the hard bound")
		return time.Time{}, false
	}
	if r.err != nil {
		if controlclient.IsSessionNotActive(r.err) {
			m.revokeLocked(s, "the server answered session_not_active")
			return time.Time{}, false
		}
		// Non-authoritative: the session and the client stay as they are
		// until the deadline (ADR 0076 point 2).
		m.log.Warn("session: authority renewal failed", "session", s.binding.SessionId.String(), "error", r.err)
		return now.Add(m.tm.RetryAfter), true
	}
	g := r.grant
	if !sameSession(g.Binding, s.binding) || g.ValidFor <= 0 || g.RenewWithin <= 0 {
		m.log.Warn("session: authority grant ignored: it names another session or has no validity",
			"session", s.binding.SessionId.String())
		return now.Add(m.tm.RetryAfter), true
	}
	until := r.sentAt.Add(min(g.ValidFor, maxEnforced))
	if !now.Before(until) {
		m.log.Warn("session: authority grant arrived after its validity", "session", s.binding.SessionId.String())
		return now, true
	}
	first := s.deadline.IsZero()
	s.deadline = until
	if s.handle != nil {
		s.handle.Extend(until.Sub(m.clock.Now()))
	}
	if s.capture != nil {
		s.capture.until.Store(&until)
	}
	if g.Binding.Incarnation > s.binding.Incarnation {
		s.binding.Incarnation = g.Binding.Incarnation
	}
	if first {
		m.log.Info("session: authority granted", "session", s.binding.SessionId.String())
		s.pokeCapture()
	}
	if s.handle == nil && s.restartAt.IsZero() {
		m.startLocked(s, now)
	}
	if first {
		m.pokeWatchdog()
	}
	// Renew at half of renewWithin, so one lost call still leaves a retry
	// before the bound; never later than half the remaining validity.
	return now.Add(min(g.RenewWithin, until.Sub(now)) / 2), true
}

// startLocked starts the media client; a failure is an output fault.
func (m *Manager) startLocked(s *local, now time.Time) {
	if s.stopping || s.endWhy != "" {
		return // the session is ending
	}
	h, err := m.cfg.Runner.Start(m.ctx, s.req.Media, s.deadline.Sub(m.clock.Now()))
	if err != nil {
		m.faultLocked(s, now, err)
		return
	}
	s.handle = h
	if s.faulted { // else nothing would clear it, and the loop would spin on it
		s.stableAt = now.Add(m.tm.StableAfter)
	}
}

// onFault handles a fault or exit of h.
func (m *Manager) onFault(s *local, h Handle, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess != s || s.handle != h || s.cleanup {
		return
	}
	if kerr := h.Kill(); kerr != nil {
		m.enterCleanupLocked(s, kerr)
		return
	}
	s.handle = nil
	now := m.clock.Now()
	if !now.Before(s.deadline) {
		// The client's own deadline ended it before the loop did.
		m.revokeLocked(s, "authority expired")
		return
	}
	m.faultLocked(s, now, err)
}

// faultLocked reports output_fault once per fault episode and schedules a
// restart with a doubling, capped delay. The client is not running.
func (m *Manager) faultLocked(s *local, now time.Time, err error) {
	m.log.Warn("session: output fault, restarting the media client", "session", s.binding.SessionId.String(), "error", err)
	if !s.faulted {
		s.faulted = true
		m.events.enqueue(controlclient.EventOutputFault, s.binding, now)
	}
	if s.backoff == 0 {
		s.backoff = m.tm.RestartMin
	} else {
		s.backoff = min(s.backoff*2, m.tm.RestartMax)
	}
	s.restartAt = now.Add(s.backoff)
	s.stableAt = time.Time{}
}

// revokeLocked ends authority: it kills the client at once and clears the
// session, or enters cleanup_failed when the kill fails. While a Stop is
// bringing the controller to rest (stopping) the server is ending the
// session itself, so the clear is not reported with local_session_cleared.
func (m *Manager) revokeLocked(s *local, why string) {
	if s.handle != nil {
		if err := s.handle.Kill(); err != nil {
			m.enterCleanupLocked(s, err)
			return
		}
		s.handle = nil
	}
	if !captureAtRestLocked(s) {
		// The loop stops the controller without the lock and then
		// clears the session (run).
		s.endWhy = why
		s.restartAt, s.stableAt = time.Time{}, time.Time{}
		s.pokeCapture()
		s.poke()
		return
	}
	s.save = m.clearLocked(s, !s.stopping, why)
}

// retryCleanupLocked clears a session in cleanup_failed once its client is
// gone and reports whether it cleared. While the client runs it starts
// another kill, outside m.mu and one at a time, and never waits itself: a
// client stuck past SIGKILL must not hold the lock for the kill wait every
// retry, or stopNodeSession and getNodeStatus would run into the server's
// node-call limit.
func (m *Manager) retryCleanupLocked(s *local) bool {
	if !captureAtRestLocked(s) {
		// The controller goes to rest whether or not the media client has
		// ended yet: the session is over either way (FR-AUDIO-008).
		m.retryCaptureLocked(s)
	}
	if h := s.handle; h != nil {
		if !hasExited(h) {
			if !s.killing && m.killAsyncLocked(s, h, func() { s.killing = false }) {
				s.killing = true
			}
			return false
		}
		s.handle = nil
	}
	if !captureAtRestLocked(s) {
		return false
	}
	s.cleanup = false
	s.save = m.clearLocked(s, true, "cleanup succeeded on retry")
	return true
}
