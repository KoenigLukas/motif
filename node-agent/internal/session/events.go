package session

import (
	"context"
	"crypto/rand"
	"net/http"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// pendingEvent is one reportSessionEvent not yet delivered. Retries keep its
// eventId, so the server acknowledges a repeat without effect (IR-PLAY-003).
type pendingEvent struct {
	ev         controlclient.SessionEvent
	binding    common.SessionBinding
	detectedAt time.Time
	rebinds    int // times rebound after 409 stale_incarnation

	// capture marks an event of the Bluetooth source, sent through
	// CaptureEventReporter with its payload (FR-AUDIO-002, ADR 0077).
	capture bool
	pairing *PairingRequest
	outcome *PairingOutcome
}

// The event types of the capture node's Bluetooth source (client-api.yaml
// 1.2.0 SessionEvent.type, ADR 0077).
const (
	EventSourceConnected           = controlclient.EventSourceConnected
	EventSourceDisconnected        = controlclient.EventSourceDisconnected
	EventSourceFailed              = controlclient.EventSourceFailed
	EventBluetoothPairingRequested = controlclient.EventBluetoothPairingRequested
	EventBluetoothPairingEnded     = controlclient.EventBluetoothPairingEnded
)

// PairingRequest is the pairing member of bluetooth_pairing_requested: the
// attempt and the six-digit code the starter compares (FR-AUDIO-002).
type PairingRequest struct {
	AttemptID      common.Id
	ComparisonCode string
}

// PairingOutcome is the pairingOutcome member of bluetooth_pairing_ended:
// paired, failed or expired (D-194).
type PairingOutcome struct {
	AttemptID common.Id
	Outcome   string
}

// CaptureEvent is one event of the Bluetooth source: the session event and,
// for the pairing events, its payload. The connected phone is in the session
// event itself (SessionEvent.Phone), its song (SessionEvent.Track) and state
// (SessionEvent.Playback) too.
type CaptureEvent struct {
	controlclient.SessionEvent
	Pairing *PairingRequest // bluetooth_pairing_requested only
	Outcome *PairingOutcome // bluetooth_pairing_ended only
}

// CaptureEventReporter is the Client API side of the capture events. An
// Authority that also implements it reports them; with one that does not,
// they are logged and dropped, so they never hold up the output events
// queued behind them.
type CaptureEventReporter interface {
	ReportCaptureEvent(ctx context.Context, credential string, session common.SessionBinding, ev CaptureEvent) error
}

// immediateRebinds is how many times in a row a stale event is sent again
// at once; later rebinds wait the retry delay, so a server that keeps
// naming a higher incarnation cannot make the sender spin.
const immediateRebinds = 3

// sender delivers session events in order, one at a time, retrying an
// undelivered one with a doubling delay until it is older than EventMaxAge
// (for example local_session_cleared after the network returns). An event
// answered 409 stale_incarnation is rebound to a higher known incarnation
// and sent again at once with the same eventId (rebind). A song and a state
// of the phone (capture_track.go) give way to every other event.
type sender struct {
	m     *Manager
	mu    sync.Mutex
	queue []pendingEvent
	kick  chan struct{}
	// abort cancels the soft attempt in flight, nil when none is or when it
	// was used. Guarded by mu.
	abort context.CancelFunc

	track, playback pacer
}

func newSender(m *Manager) *sender {
	return &sender{
		m: m, kick: make(chan struct{}, 1),
		track: pacer{interval: trackInterval}, playback: pacer{interval: playbackInterval},
	}
}

// pending is the number of queued, undelivered events.
func (q *sender) pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.queue)
}

// enqueue queues an event of type t for binding, detected at detectedAt.
func (q *sender) enqueue(t controlclient.SessionEventType, binding common.SessionBinding, detectedAt time.Time) {
	q.push(pendingEvent{
		ev:      controlclient.SessionEvent{EventID: newEventID(), Type: t},
		binding: binding, detectedAt: detectedAt,
	})
}

// enqueueCapture queues a capture event of type t with its payload.
func (q *sender) enqueueCapture(t controlclient.SessionEventType, binding common.SessionBinding, detectedAt time.Time, pairing *PairingRequest, outcome *PairingOutcome) {
	q.push(pendingEvent{
		ev:      controlclient.SessionEvent{EventID: newEventID(), Type: t},
		binding: binding, detectedAt: detectedAt,
		capture: true, pairing: pairing, outcome: outcome,
	})
}

func (q *sender) push(p pendingEvent) {
	q.mu.Lock()
	q.makeWayLocked(p)
	q.queue = append(q.queue, p)
	q.mu.Unlock()
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

func (q *sender) head() (pendingEvent, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) == 0 {
		return pendingEvent{}, false
	}
	return q.queue[q.firstLocked()], true
}

// index is the queue position of the event id, or -1 when it was dropped.
// Called with q.mu held.
func (q *sender) index(id common.Id) int {
	for i := range q.queue {
		if q.queue[i].ev.EventID == id {
			return i
		}
	}
	return -1
}

// queued reports whether the event id is still queued (dropSession may
// remove it while it is being sent).
func (q *sender) queued(id common.Id) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.index(id) >= 0
}

// setIncarnation rebinds the queued event id to incarnation inc and reports
// how often it was rebound before; ok is false when it is no longer queued.
func (q *sender) setIncarnation(id common.Id, inc int) (before int, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index(id)
	if i < 0 {
		return 0, false
	}
	h := &q.queue[i]
	h.binding.Incarnation = inc
	h.rebinds++
	return h.rebinds - 1, true
}

// remove drops the event id from the queue, if it is still there.
func (q *sender) remove(id common.Id) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := q.index(id); i >= 0 {
		q.queue = append(q.queue[:i:i], q.queue[i+1:]...)
	}
}

// dropSession drops every queued event bound to sessionID, the one being
// sent included: it is not sent again (ADR 0078 point 4). It returns how
// many it dropped.
func (q *sender) dropSession(sessionID common.Id) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.queue[:0:0]
	for _, p := range q.queue {
		if p.binding.SessionId != sessionID {
			kept = append(kept, p)
		}
	}
	n := len(q.queue) - len(kept)
	q.queue = kept
	return n
}

func (q *sender) run(ctx context.Context) {
	m := q.m
	delay := time.Duration(0)
	for {
		p, ok := q.head()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-q.kick:
				continue
			}
		}
		now := m.clock.Now()
		if now.Sub(p.detectedAt) > m.tm.EventMaxAge {
			m.log.Warn("session: event dropped, not delivered in time", "type", string(p.ev.Type))
			q.remove(p.ev.EventID)
			delay = 0
			continue
		}
		if isSoft(p) && !q.awaitSoft(ctx, p, now) {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		p.ev.DetectedAgo = now.Sub(p.detectedAt)
		var rep CaptureEventReporter
		if p.capture {
			var ok bool
			if rep, ok = m.cfg.Authority.(CaptureEventReporter); !ok {
				m.log.Warn("session: capture event not reported: the Client API side cannot send it", "type", string(p.ev.Type))
				q.remove(p.ev.EventID)
				delay = 0
				continue
			}
		}
		cctx, cancel := withClockDeadline(ctx, m.clock, now.Add(m.tm.CallTimeout))
		if isSoft(p) && !q.beginSoft(p, now, cancel) {
			cancel()
			continue
		}
		var err error
		if rep != nil {
			err = rep.ReportCaptureEvent(cctx, m.cfg.Credential(), p.binding, CaptureEvent{SessionEvent: p.ev, Pairing: p.pairing, Outcome: p.outcome})
		} else {
			err = m.cfg.Authority.ReportSessionEvent(cctx, m.cfg.Credential(), p.binding, p.ev)
		}
		cancel()
		aborted := isSoft(p) && q.endSoft()
		if ctx.Err() != nil {
			return
		}
		// An event dropped while it was being sent (its session was
		// prepared again) is never sent again, whatever the answer.
		if !q.queued(p.ev.EventID) {
			delay = 0
			continue
		}
		// A stale event whose session has a newer incarnation is not
		// obsolete: it is sent again, bound to that incarnation.
		rebound := false
		if controlclient.IsStaleIncarnation(err) {
			if inc, ok := q.rebind(p.binding, err); ok {
				before, queued := q.setIncarnation(p.ev.EventID, inc)
				if !queued {
					delay = 0
					continue
				}
				m.log.Info("session: event rebound to a newer incarnation", "type", string(p.ev.Type),
					"from", p.binding.Incarnation, "to", inc)
				rebound = true
				if before < immediateRebinds {
					if isSoft(p) {
						q.pacerOf(p).next = now
					}
					delay = 0
					continue
				}
			}
		}
		if isTrack(p) && refusedBody(err) && q.dropTrackID(p.ev.EventID) {
			continue // the song without its trackId, so without a cover
		}
		if !rebound && (err == nil || final(err)) {
			if err != nil {
				m.log.Info("session: event refused", "type", string(p.ev.Type), "error", err)
			} else if t := p.ev.Track; t != nil && t.TrackID != (common.Id{}) {
				m.trackAcked(p.binding.SessionId, t.TrackID)
			}
			q.remove(p.ev.EventID)
			q.serverAnswered()
			delay = 0
			continue
		}
		if aborted {
			continue // the other event goes first, then the song again
		}
		if isSoft(p) {
			q.softFailed(p)
			m.log.Warn("session: event not delivered, retrying", "type", string(p.ev.Type), "error", err)
			continue
		}
		if delay == 0 {
			delay = m.tm.EventRetryMin
		} else {
			delay = min(delay*2, m.tm.EventRetryMax)
		}
		m.log.Warn("session: event not delivered, retrying", "type", string(p.ev.Type), "error", err)
		t := m.clock.TimerAt(now.Add(delay)) // from the attempt's start
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		}
	}
}

// rebind is the incarnation to send a stale event with again: the higher of
// the held session's incarnation, when the node still holds the event's
// session (same sessionId and runtimeId), and the answer's
// details.currentIncarnation. The server counts as stale any incarnation
// below the node's last grant and raises the incarnation on many changes, so
// an event queued before a renewal (or in flight while one is recorded) is
// stale without being obsolete. false, and the event is dropped, when no
// incarnation above the one sent is known: the session is gone and the
// answer names none, or rebinding would not change the binding.
func (q *sender) rebind(sent common.SessionBinding, err error) (int, bool) {
	best := sent.Incarnation
	if cur, ok := controlclient.StaleCurrentIncarnation(err); ok {
		best = max(best, cur)
	}
	q.m.mu.Lock()
	if s := q.m.sess; s != nil && sameSession(s.binding, sent) {
		best = max(best, s.binding.Incarnation)
	}
	q.m.mu.Unlock()
	return best, best > sent.Incarnation
}

// final reports an answer a retry cannot change: session_not_active,
// stale_incarnation (once rebind found no newer incarnation) and the other
// 4xx except 401, 408 and 429.
func final(err error) bool {
	if controlclient.IsSessionNotActive(err) || controlclient.IsStaleIncarnation(err) {
		return true
	}
	_, status, ok := controlclient.StatusOf(err)
	if !ok {
		return false
	}
	switch status {
	case http.StatusUnauthorized, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return status >= 400 && status < 500
}

// refusedBody reports a 400 answer: the server does not take the body.
func refusedBody(err error) bool {
	_, status, ok := controlclient.StatusOf(err)
	return ok && status == http.StatusBadRequest
}

// newEventID is a random (version 4) UUID; event IDs need only be unique.
func newEventID() common.Id {
	var id common.Id
	_, _ = rand.Read(id[:]) // crypto/rand.Read does not fail (Go 1.24)
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}
