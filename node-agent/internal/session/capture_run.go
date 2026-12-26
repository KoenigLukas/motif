package session

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// runCapture is the Bluetooth source of the capture session s (ADR 0077).
// It starts the controller and opens pairing for the initial source wait,
// which closes at the source's first connection, at sourceWait after the
// prepare by the monotonic clock, or at the session's end (IR-PLAY-003). It
// reports the pairing attempts and their outcomes (FR-AUDIO-002) and the
// source's connection, and calls the starter's remembered phones while
// pairing is open (FR-AUDIO-024); after a disconnect it pages the phone until it is
// back or the grace has passed since detection, and then reports
// source_failed and stays silent (FR-AUDIO-016). It reports the phone's
// song and state and hands each song's cover to the server (FR-AUDIO-023).
// A paused phone (idle transport) is no fault. While the node holds
// authority and the source is connected and active it runs the CaptureSink
// (NFR-AUDIO-006). It ends when ctx ends, after its stream, cover transfer,
// calls and paging ended.
func (m *Manager) runCapture(ctx context.Context, s *local, c *capRun) {
	defer close(c.done)
	var wg sync.WaitGroup
	defer wg.Wait()
	r := &captureRun{
		m: m, s: s, c: c, ctx: ctx, wg: &wg,
		bt: m.cfg.Bluetooth, p: s.req.Capture, sid: s.binding.SessionId.String(),
		declined: map[bluetooth.AttemptID]bool{},
	}
	if !r.startController() || !r.openWindow() {
		return
	}
	defer r.release()
	for r.step() {
	}
}

// captureRun is the state of one runCapture. Only its goroutine touches
// it; the calling, paging and stream goroutines it starts join wg.
type captureRun struct {
	m   *Manager
	s   *local
	c   *capRun
	ctx context.Context
	wg  *sync.WaitGroup // owned by runCapture, waited for before done closes
	bt  Bluetooth
	p   *CaptureParams
	sid string

	events <-chan bluetooth.Event // nil once the controller closed it

	connected, active, failed bool
	track                     controlclient.Track // the song last reported since the source connected, without its ID
	trackID                   common.Id           // of that song, zero for none
	handle                    string              // its cover handle now, "" for none
	playback                  bluetooth.Playback  // the state last reported since the source connected
	job                       *coverJob           // the one cover transfer
	coverDone                 coverKey            // nothing more to do for it
	sent                      sentCover           // the picture last handed over
	graceEnd                  time.Time           // paging ends, source_failed follows
	pageCancel                context.CancelFunc
	pageDone                  chan error // nil while no paging result is due
	callCancel                context.CancelFunc
	cur                       *stream
	retryAt                   time.Time // no new stream before
	// pairing: the window is open. closing: a ClosePairing failed and is
	// tried again at closeRetry until it succeeds.
	pairing, closing bool
	closeRetry       time.Time
	windowEnd        time.Time
	// declined holds the attempts the node declined itself after the
	// window; their end is not reported, they never were.
	declined map[bluetooth.AttemptID]bool
}

// startController starts the controller; false when runCapture must end.
func (r *captureRun) startController() bool {
	m := r.m
	events, err := r.bt.Start(r.ctx, bluetooth.Config{DeviceName: r.p.DeviceName, Phones: r.p.Phones})
	if errors.Is(err, bluetooth.ErrNotAtRest) {
		// Before done is closed: stopCapture must start and stop the
		// controller again, a plain Stop finds no session to stop.
		r.c.startNotAtRest = true
	}
	if r.ctx.Err() != nil {
		return false
	}
	if err != nil {
		m.closeWindow(r.c)
		m.log.Error("capture: the Bluetooth controller did not start", "session", r.sid, "error", err)
		m.captureEvent(r.s, EventSourceFailed, m.clock.Now(), nil, nil)
		return false
	}
	r.events = events
	return true
}

// openWindow opens pairing for the initial source wait, if it has not
// passed yet; false when runCapture must end.
func (r *captureRun) openWindow() bool {
	m := r.m
	r.windowEnd = r.s.preparedAt.Add(r.p.SourceWait)
	if !m.clock.Now().Before(r.windowEnd) {
		m.closeWindow(r.c)
		return true
	}
	if err := r.bt.OpenPairing(r.ctx); err != nil {
		if r.ctx.Err() != nil {
			return false
		}
		m.log.Error("capture: pairing could not be opened", "session", r.sid, "error", err)
		m.captureEvent(r.s, EventSourceFailed, m.clock.Now(), nil, nil)
		// Half open is open: closed again like any window.
		r.failed, r.pairing = true, true
		r.closePairing("pairing could not be opened")
		return true
	}
	r.pairing = true
	m.log.Info("capture: pairable until the source connects or the source wait ends", "session", r.sid)
	r.callPhones()
	return true
}

// callPhones calls the starter's remembered phones until the window ends. A
// session that ends or loses its authority ends the calls with r.ctx.
func (r *captureRun) callPhones() {
	if r.p.Phones == nil {
		return
	}
	var ctx context.Context
	ctx, r.callCancel = context.WithCancel(r.ctx)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		if err := r.bt.CallPhones(ctx); err != nil && ctx.Err() == nil {
			r.m.log.Warn("capture: calling the remembered phones ended", "session", r.sid, "error", err)
		}
	}()
}

func (r *captureRun) stopCalling() {
	if r.callCancel != nil {
		r.callCancel()
		r.callCancel = nil
	}
}

// closePairing ends the pairing window and closes pairing; a failed close
// is tried again at closeRetry. The calls end after it: the controller gives
// up a call under way once pairing is closed.
func (r *captureRun) closePairing(why string) {
	m := r.m
	defer r.stopCalling()
	if r.pairing {
		r.pairing = false
		m.closeWindow(r.c)
		m.log.Info("capture: the pairing window ended", "session", r.sid, "reason", why)
	}
	if err := r.bt.ClosePairing(r.ctx); err != nil {
		if r.ctx.Err() != nil {
			return
		}
		r.closing, r.closeRetry = true, m.clock.Now().Add(m.tm.RetryAfter)
		m.log.Warn("capture: pairing could not be closed; retrying", "session", r.sid, "error", err)
		return
	}
	r.closing = false
	m.log.Info("capture: pairing closed", "session", r.sid)
}

func (r *captureRun) stopPaging() {
	if r.pageCancel != nil {
		r.pageCancel()
		r.pageCancel = nil
	}
}

// release ends the calls, the paging, the cover transfer and the stream; runCapture
// then waits for them.
func (r *captureRun) release() {
	r.stopCalling()
	r.stopPaging()
	if r.job != nil {
		r.job.cancel()
	}
	if r.cur != nil {
		r.cur.cancel()
	}
}

// step runs one pass of the loop: deadlines, the stream, one wait and its
// outcome. It returns false once ctx ended.
func (r *captureRun) step() bool {
	m := r.m
	now := m.clock.Now()
	r.applyDeadlines(now)
	want := r.steerStream(now)
	r.steerCover()

	var timerC <-chan time.Time
	var timer Timer
	if wakeAt := r.nextWake(want); !wakeAt.IsZero() {
		timer = m.clock.TimerAt(wakeAt)
		timerC = timer.C()
	}
	var streamDone chan error
	if r.cur != nil {
		streamDone = r.cur.done
	}

	select {
	case <-r.ctx.Done():
	case <-r.c.wake:
	case <-timerC:
	case err := <-streamDone:
		r.onStreamDone(err)
	case picture := <-r.coverResult():
		r.onCover(picture)
	case err := <-r.pageDone:
		r.pageDone = nil
		if err != nil && r.ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			m.log.Warn("capture: paging the phone ended", "session", r.sid, "error", err)
		}
	case ev, ok := <-r.events:
		if !ok {
			r.events = nil
			break
		}
		r.onEvent(ev)
	}
	if timer != nil {
		timer.Stop()
	}
	return r.ctx.Err() == nil
}

// applyDeadlines closes the pairing window at its end, retries a failed
// close, and reports source_failed once the grace has passed.
func (r *captureRun) applyDeadlines(now time.Time) {
	switch {
	case r.pairing && !now.Before(r.windowEnd):
		r.closePairing("the source wait ended")
	case r.closing && !now.Before(r.closeRetry):
		r.closePairing("retry")
	}
	if !r.graceEnd.IsZero() && !now.Before(r.graceEnd) {
		r.graceEnd = time.Time{}
		r.stopPaging()
		r.failed = true
		r.m.log.Warn("capture: the phone did not come back within the grace", "session", r.sid)
		r.m.captureEvent(r.s, EventSourceFailed, now, nil, nil)
	}
}

// steerStream stops the stream when it is no longer wanted and starts one
// when it is and no retry pause runs; it returns whether one is wanted.
func (r *captureRun) steerStream(now time.Time) bool {
	binding, auth := r.m.holdsAuthority(r.s)
	want := r.connected && r.active && !r.failed && auth
	if r.cur != nil && !want {
		r.cur.stop()
	}
	if r.cur == nil && want && !now.Before(r.retryAt) {
		r.cur = r.m.startStream(r.ctx, r.wg, binding, r.c)
	}
	return want
}

// nextWake is the earliest deadline the loop must wake for, zero for none.
func (r *captureRun) nextWake(want bool) time.Time {
	var wakeAt time.Time
	if r.pairing {
		wakeAt = earliest(wakeAt, r.windowEnd)
	}
	if r.closing {
		wakeAt = earliest(wakeAt, r.closeRetry)
	}
	wakeAt = earliest(wakeAt, r.graceEnd)
	if r.cur == nil && want {
		wakeAt = earliest(wakeAt, r.retryAt)
	}
	return wakeAt
}

func (r *captureRun) onStreamDone(err error) {
	m := r.m
	byItself := !r.cur.cancelled
	r.cur = nil
	if err != nil && r.ctx.Err() == nil {
		m.log.Warn("capture: audio stream ended", "session", r.sid, "error", err)
	}
	if byItself {
		// The sink or the PCM ended while the conditions held: open it
		// again after a pause, never in a tight loop.
		r.retryAt = m.clock.Now().Add(m.tm.RetryAfter)
	}
}

func (r *captureRun) onEvent(ev bluetooth.Event) {
	switch ev.Kind {
	case bluetooth.PairingRequested:
		r.onPairingRequested(ev)
	case bluetooth.PairingEnded:
		if r.declined[ev.Attempt.ID] {
			delete(r.declined, ev.Attempt.ID)
			return
		}
		r.m.captureEvent(r.s, EventBluetoothPairingEnded, r.m.onClock(ev.At), nil,
			&PairingOutcome{AttemptID: common.Id(ev.Attempt.ID), Outcome: string(ev.Outcome)})
	case bluetooth.ControllerLost:
		r.onControllerLost(ev)
	case bluetooth.SourceConnected:
		r.onSourceConnected(ev)
	case bluetooth.SourceActive:
		r.active = true
	case bluetooth.SourceIdle:
		r.active = false // a paused phone: no grace, no fault (FR-AUDIO-016)
	case bluetooth.SourceDisconnected:
		r.onSourceDisconnected(ev)
	case bluetooth.TrackChanged:
		r.onTrackChanged(ev)
	case bluetooth.PlaybackChanged:
		r.onPlaybackChanged(ev)
	}
}

func (r *captureRun) onPairingRequested(ev bluetooth.Event) {
	m := r.m
	if !r.pairing {
		// After the window (or a pairing close that failed): declined at
		// once, never offered to the starter (IR-PLAY-003).
		r.declined[ev.Attempt.ID] = true
		if err := r.bt.Answer(ev.Attempt.ID, false); err != nil && r.ctx.Err() == nil {
			m.log.Warn("capture: a pairing attempt after the window could not be declined", "session", r.sid, "error", err)
		}
		m.log.Info("capture: a pairing attempt after the window declined", "session", r.sid)
		return
	}
	at := ev.Attempt.DetectedAt
	if at.IsZero() {
		at = ev.At
	}
	m.captureEvent(r.s, EventBluetoothPairingRequested, m.onClock(at),
		&PairingRequest{AttemptID: common.Id(ev.Attempt.ID), ComparisonCode: ev.Attempt.Code}, nil)
}

// onControllerLost: bluetoothd restarted, the source is gone for good; the
// stop brings the controller to rest (FR-AUDIO-008).
func (r *captureRun) onControllerLost(ev bluetooth.Event) {
	r.graceEnd = time.Time{}
	r.stopPaging()
	if r.pairing || r.closing {
		r.closePairing("the Bluetooth controller was lost")
	}
	if !r.failed {
		r.failed = true
		r.m.log.Warn("capture: the Bluetooth controller was lost", "session", r.sid)
		r.m.captureEvent(r.s, EventSourceFailed, r.m.onClock(ev.At), nil, nil)
	}
}

func (r *captureRun) onSourceConnected(ev bluetooth.Event) {
	if r.failed {
		r.m.log.Info("capture: the phone came back after the grace; ignored", "session", r.sid)
		return
	}
	r.connected, r.active = true, false
	r.track, r.trackID, r.handle = controlclient.Track{}, common.Id{}, ""
	r.playback = bluetooth.Playback{}
	r.graceEnd = time.Time{}
	r.stopPaging()
	r.m.sourceConnected(r.s, r.m.onClock(ev.At), ev.Phone)
	if r.pairing {
		r.closePairing("the source connected")
	}
}

// onSourceDisconnected reports the disconnect and pages the phone until
// the grace ends.
func (r *captureRun) onSourceDisconnected(ev bluetooth.Event) {
	if !r.connected || r.failed {
		return
	}
	m := r.m
	r.connected, r.active = false, false
	at := m.onClock(ev.At)
	r.graceEnd = at.Add(r.p.ReconnectGrace)
	m.captureEvent(r.s, EventSourceDisconnected, at, nil, nil)
	m.log.Info("capture: the phone disconnected; paging it during the grace", "session", r.sid)
	r.stopPaging()
	var pctx context.Context
	pctx, r.pageCancel = withClockDeadline(r.ctx, m.clock, r.graceEnd)
	done := make(chan error, 1)
	r.pageDone = done
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		done <- r.bt.Page(pctx)
	}()
}
