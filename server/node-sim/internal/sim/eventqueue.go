package sim

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// The node's own session events (output_fault, output_recovered) go through
// one FIFO queue per node, delivered as the agent's event sender does
// (node-agent internal/session/events.go): in order, one at a time, retried
// with the same eventId and a doubling delay, rebound after 409
// stale_incarnation, kept while offline and dropped once older than
// detectedAgoMs allows. Test-driven events ("Emit event") bypass it.

const (
	// eventMaxAge drops an event not delivered by then (Timing.EventMaxAge,
	// the detectedAgoMs maximum).
	eventMaxAge = clientapi.RuleSessionEventDetectedAgoMsMaximum * time.Millisecond
	// eventRetryMin and eventRetryMax bound the doubling retry delay, in
	// heartbeat "seconds" (Timing.EventRetryMin 1 s, EventRetryMax 30 s).
	eventRetryMin = 1
	eventRetryMax = 30
	// immediateRebinds is how many rebinds in a row are sent again at once.
	immediateRebinds = 3
	// closeReportTimeout bounds the local_session_cleared of a graceful
	// restart (Timing.CloseReport).
	closeReportTimeout = time.Second
)

// queuedEvent is one undelivered event the node detected itself.
type queuedEvent struct {
	id       string
	typ      string
	b        binding
	detected time.Time
	rebinds  int
}

// enqueueEventLocked queues an event of type typ for s. The caller holds n.mu.
func (n *Node) enqueueEventLocked(s *localSession, typ string, detected time.Time) {
	n.events = append(n.events, queuedEvent{
		id: newID(), typ: typ, b: binding{s.sessionID, s.runtimeID, s.incarnation}, detected: detected,
	})
	select {
	case n.eventKick <- struct{}{}:
	default:
	}
}

// dropEventsLocked drops the queued events of sessionID, or all of them for
// "". The caller holds n.mu.
func (n *Node) dropEventsLocked(sessionID string) int {
	kept := n.events[:0:0]
	for _, e := range n.events {
		if sessionID != "" && e.b.sessionID != sessionID {
			kept = append(kept, e)
		}
	}
	dropped := len(n.events) - len(kept)
	n.events = kept
	return dropped
}

// eventIndexLocked is the queue position of id, or -1. The caller holds n.mu.
func (n *Node) eventIndexLocked(id string) int {
	for i := range n.events {
		if n.events[i].id == id {
			return i
		}
	}
	return -1
}

func (n *Node) removeEvent(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if i := n.eventIndexLocked(id); i >= 0 {
		n.events = append(n.events[:i:i], n.events[i+1:]...)
	}
}

// startEventSenderLocked starts the node's event sender. The caller holds n.mu.
func (n *Node) startEventSenderLocked(ctx context.Context) {
	n.eventWG.Add(1)
	go func() {
		defer n.eventWG.Done()
		n.sendEvents(ctx)
	}()
}

// sendEvents delivers the queue until ctx ends.
func (n *Node) sendEvents(ctx context.Context) {
	var delay time.Duration
	for {
		n.mu.Lock()
		if len(n.events) == 0 {
			n.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-n.eventKick:
				continue
			}
		}
		p := n.events[0]
		canSend := n.mode != modeOffline && n.credential != ""
		unit := n.cfg.unit
		n.mu.Unlock()

		now := time.Now()
		if now.Sub(p.detected) > eventMaxAge {
			n.cfg.log.Warn("session event dropped, not delivered in time", "simId", n.id, "type", p.typ)
			n.removeEvent(p.id)
			delay = 0
			continue
		}
		status, code, current, err := 0, "", (*int64)(nil), error(nil)
		if canSend {
			ago := min(max(now.Sub(p.detected).Milliseconds(), 0), int64(clientapi.RuleSessionEventDetectedAgoMsMaximum))
			var raw []byte
			status, raw, err = n.postEvent(p.b.ref(), p.typ, eventBody(p.id, p.typ, ago, p.b), 0)
			code, current = errDetailsOf(raw)
		}
		if ctx.Err() != nil {
			return
		}
		n.mu.Lock()
		i := n.eventIndexLocked(p.id)
		n.mu.Unlock()
		if i < 0 { // dropped while it was being sent: never sent again
			delay = 0
			continue
		}
		rebound := false
		if err == nil && status == http.StatusConflict && code == string(errcode.StaleIncarnation) {
			if inc, ok := n.rebindEvent(p.b, current); ok {
				before, queued := n.setEventIncarnation(p.id, inc)
				if !queued {
					delay = 0
					continue
				}
				n.cfg.log.Info("session event rebound to a newer incarnation", "simId", n.id, "type", p.typ, "from", p.b.incarnation, "to", inc)
				rebound = true
				if before < immediateRebinds {
					delay = 0
					continue
				}
			}
		}
		if !rebound && canSend && err == nil && (status/100 == 2 || finalEventAnswer(status, code)) {
			if status/100 != 2 {
				n.cfg.log.Info("session event refused", "simId", n.id, "type", p.typ, "status", status, "code", code)
			}
			n.removeEvent(p.id)
			delay = 0
			continue
		}
		if delay == 0 {
			delay = eventRetryMin * unit
		} else {
			delay = min(delay*2, eventRetryMax*unit)
		}
		n.cfg.log.Warn("session event not delivered, retrying", "simId", n.id, "type", p.typ, "status", status, "error", err, "offline", !canSend)
		t := time.NewTimer(max(time.Until(now.Add(delay)), 0)) // from the attempt's start
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// rebindEvent is the incarnation to send a stale event with again: the
// higher of the answer's currentIncarnation and the held session's, when the
// node still holds the event's session. ok is false when neither is above
// the one sent.
func (n *Node) rebindEvent(sent binding, current *int64) (int64, bool) {
	best := sent.incarnation
	if current != nil && *current >= 0 {
		best = max(best, *current)
	}
	n.mu.Lock()
	if s := n.sess; s != nil && s.sessionID == sent.sessionID && s.runtimeID == sent.runtimeID {
		best = max(best, s.incarnation)
	}
	n.mu.Unlock()
	return best, best > sent.incarnation
}

// setEventIncarnation rebinds the queued event id and reports how often it
// was rebound before; ok is false when it is no longer queued.
func (n *Node) setEventIncarnation(id string, inc int64) (before int, ok bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	i := n.eventIndexLocked(id)
	if i < 0 {
		return 0, false
	}
	e := &n.events[i]
	e.b.incarnation = inc
	e.rebinds++
	return e.rebinds - 1, true
}

// finalEventAnswer reports an answer a retry cannot change: session_not_active,
// stale_incarnation (with no newer incarnation) and the other 4xx except
// 401, 408 and 429.
func finalEventAnswer(status int, code string) bool {
	if code == string(errcode.SessionNotActive) || code == string(errcode.StaleIncarnation) {
		return true
	}
	switch status {
	case http.StatusUnauthorized, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return status >= 400 && status < 500
}

// eventBody is a reportSessionEvent body without the pairing members.
func eventBody(id, typ string, ago int64, b binding) map[string]any {
	return map[string]any{
		"eventId": id, "type": typ, "detectedAgoMs": ago,
		"session": map[string]any{"sessionId": b.sessionID, "runtimeId": b.runtimeID, "incarnation": b.incarnation},
	}
}

// errDetailsOf reads the code and details.currentIncarnation of an error envelope.
func errDetailsOf(body []byte) (string, *int64) {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				CurrentIncarnation *int64 `json:"currentIncarnation"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return e.Error.Code, e.Error.Details.CurrentIncarnation
}

// reportClearedAtRestart sends local_session_cleared for b once, bounded by
// closeReportTimeout, as the agent's shutdown does; a failure is only logged.
func (n *Node) reportClearedAtRestart(b binding) {
	n.mu.Lock()
	canSend := n.mode != modeOffline && n.credential != ""
	n.mu.Unlock()
	if !canSend {
		n.cfg.log.Warn("local_session_cleared not sent at restart: the node cannot reach the server", "simId", n.id)
		return
	}
	status, _, err := n.postEvent(b.ref(), "local_session_cleared", eventBody(newID(), "local_session_cleared", 0, b), closeReportTimeout)
	if err != nil || status/100 != 2 {
		n.cfg.log.Warn("local_session_cleared not delivered at restart", "simId", n.id, "status", status, "error", err)
	}
}
