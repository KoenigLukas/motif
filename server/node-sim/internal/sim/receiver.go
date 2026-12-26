package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// The software receiver (ADR 0073 point 8, contracts/node-sim.md): with
// -media-receiver set, a node that holds a session AND current playback
// authority makes the receiver join the session's media stream, and makes it
// leave when the node stops, clears its session, loses its authority or goes
// offline: the lifecycle the real agent follows. The calls are asynchronous
// and best effort, so a slow receiver never delays a Node API answer.

const (
	receiverAttempts = 3
	receiverTimeout  = 2 * time.Second
	// receiverBackoff is the pause before a retry (config.receiverBackoff overrides it).
	receiverBackoff = 200 * time.Millisecond
)

// receiverTarget is what the receiver should hold for one node.
type receiverTarget struct {
	mediaClientID string
	host          string
	port          int
}

// wantReceiverLocked is the join the node's state calls for; nil means "not joined".
// The caller holds n.mu.
func (n *Node) wantReceiverLocked() *receiverTarget {
	s := n.sess
	if s == nil || s.state == simclient.SessionCleanupFailed || n.mode == modeOffline {
		return nil
	}
	if s.authorityDeadline.IsZero() || !time.Now().Before(s.authorityDeadline) || s.outputDown {
		return nil
	}
	t := s.transport
	return &receiverTarget{mediaClientID: t.MediaClientID, host: t.Host, port: t.Port}
}

// syncReceiverLocked starts the worker when the receiver's state differs from
// the wanted one. It is called after every change of session, authority or
// mode. The caller holds n.mu.
func (n *Node) syncReceiverLocked() {
	if n.cfg.mediaReceiver == "" || n.recvBusy || n.stopped {
		return
	}
	want := n.wantReceiverLocked()
	if want == nil && n.recvHave == nil {
		return
	}
	if want != nil && n.recvHave != nil && *want == *n.recvHave {
		return
	}
	n.recvBusy = true
	done := make(chan struct{})
	n.recvDone = done
	n.authWG.Add(1)
	go func() {
		defer n.authWG.Done()
		defer close(done)
		n.receiverWorker()
	}()
}

// receiverWorker drives the receiver towards the wanted state, one call at a
// time, until it is reached or a call fails after its retries.
func (n *Node) receiverWorker() {
	for {
		n.mu.Lock()
		ctx := n.runCtx
		want, have := n.wantReceiverLocked(), n.recvHave
		if ctx == nil || ctx.Err() != nil || n.stopped ||
			(want == nil && have == nil) || (want != nil && have != nil && *want == *have) {
			n.recvBusy = false
			n.mu.Unlock()
			return
		}
		n.mu.Unlock()

		leaving := have != nil && (want == nil || *want != *have)
		if !leaving {
			n.mu.Lock()
			n.recvTried = want // a join cut short may still have started the client
			n.mu.Unlock()
		}
		var err error
		if leaving {
			err = n.receiverCall(ctx, http.MethodDelete, "/clients/"+url.PathEscape(have.mediaClientID), nil, http.StatusNoContent, http.StatusNotFound)
		} else {
			err = n.receiverCall(ctx, http.MethodPost, "/clients", map[string]any{
				"hostId": want.mediaClientID, "host": want.host, "port": want.port,
			}, http.StatusCreated, http.StatusOK)
		}

		n.mu.Lock()
		switch {
		case err == nil && leaving:
			n.recvHave, n.recvErr = nil, ""
			if n.recvTried != nil && *n.recvTried == *have {
				n.recvTried = nil
			}
			n.cfg.log.Info("media receiver left", "simId", n.id, "mediaClientId", have.mediaClientID)
		case err == nil:
			n.recvHave, n.recvErr = want, ""
			n.recvJoinedAt = time.Now()
			n.cfg.log.Info("media receiver joined", "simId", n.id, "mediaClientId", want.mediaClientID, "host", want.host, "port", want.port)
			n.clientStartedLocked()
		default:
			n.recvErr = err.Error()
			n.cfg.log.Warn("media receiver call failed", "simId", n.id, "error", err)
			if s, now := n.sess, n.wantReceiverLocked(); !leaving && s != nil && now != nil && *now == *want && ctx.Err() == nil {
				// A start that fails is an output fault, the first one after
				// the grant as well as a restart (the agent's startLocked).
				n.outputFaultLocked(s, time.Now(), "the media client did not start: "+err.Error())
			}
			// Give up unless the wanted state changed meanwhile.
			now := n.wantReceiverLocked()
			target := want
			if leaving {
				target = nil
			}
			if (now == nil) == (target == nil) && (now == nil || *now == *target) {
				n.recvBusy = false
				n.mu.Unlock()
				return
			}
		}
		n.mu.Unlock()
	}
}

// receiverCall makes one request to the receiver with a few tries. Any of the
// ok statuses is success.
func (n *Node) receiverCall(ctx context.Context, method, path string, body any, ok ...int) error {
	backoff := n.cfg.receiverBackoff
	if backoff <= 0 {
		backoff = receiverBackoff
	}
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	var last error
	for i := 0; i < receiverAttempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}
		last = func() error {
			cctx, cancel := context.WithTimeout(ctx, receiverTimeout)
			defer cancel()
			//nolint:gosec // the URL is the operator's -media-receiver flag, not request data
			req, err := http.NewRequestWithContext(cctx, method, n.cfg.mediaReceiver+path, bytes.NewReader(raw))
			if err != nil {
				return err
			}
			if raw != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			resp, err := http.DefaultClient.Do(req) //nolint:gosec // see above
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
			for _, s := range ok {
				if resp.StatusCode == s {
					return nil
				}
			}
			return fmt.Errorf("%s %s: status %d", method, path, resp.StatusCode)
		}()
		if last == nil {
			return nil
		}
	}
	return last
}

// mediaReceiverStateLocked is the receiver part of the read state; nil when
// the node simulator has no receiver. The caller holds n.mu.
func (n *Node) mediaReceiverStateLocked() *simclient.MediaReceiverState {
	if n.cfg.mediaReceiver == "" {
		return nil
	}
	st := &simclient.MediaReceiverState{LastError: n.recvErr}
	if n.recvHave != nil {
		st.Joined, st.MediaClientID = true, n.recvHave.mediaClientID
	}
	return st
}

// ---- the media client's exit (the agent's media supervisor) ----

// Defaults of the output fault episode: the agent's session timings
// (node-agent internal/session, Timing RestartMin, RestartMax, StableAfter).
const (
	receiverWatch      = 500 * time.Millisecond
	outputRestartFirst = 500 * time.Millisecond
	outputRestartMax   = 10 * time.Second
	outputStableAfter  = 10 * time.Second
)

// clientStartedLocked notes that the media client runs: the node plays (the
// agent's state with a handle), and after a fault output_recovered follows a
// run of stableAfter. The caller holds n.mu.
func (n *Node) clientStartedLocked() {
	s := n.sess
	if s == nil {
		return
	}
	if s.state == simclient.SessionMuted {
		s.state, s.muted = simclient.SessionPlaying, false
	}
	s.stableAt = time.Now().Add(n.cfg.stableAfter)
}

// outputFaultLocked is the agent's faultLocked: the media client is gone, the
// node mutes, reports output_fault once per episode and starts the client
// again after a doubling, capped delay. Authority renewal goes on. The
// caller holds n.mu.
func (n *Node) outputFaultLocked(s *localSession, now time.Time, why string) {
	n.recvHave = nil // the client is gone: nothing to leave
	s.outputDown, s.muted = true, true
	if s.state == simclient.SessionPlaying {
		s.state = simclient.SessionMuted
	}
	n.logLocked("warning", "session "+s.sessionID+": output fault, restarting the media client: "+why)
	if !s.faulted {
		s.faulted = true
		n.enqueueEventLocked(s, "output_fault", now)
	}
	if s.backoff == 0 {
		s.backoff = n.cfg.restartFirst
	} else {
		s.backoff = min(s.backoff*2, n.cfg.restartMax)
	}
	s.restartAt, s.stableAt = now.Add(s.backoff), time.Time{}
}

// receiverTick is one look of the receiver watch: running maps the media
// client IDs the receiver listed (fetched at fetchedAt; nil when the list
// could not be read, which says nothing) to whether each still runs. A
// joined client that is gone or no longer runs exited on its own, since the
// node's own leaves clear the join first. The tick also starts the client
// again and reports output_recovered when their times have come.
func (n *Node) receiverTick(running map[string]bool, fetchedAt, now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	s := n.sess
	if s == nil || n.stopped {
		return
	}
	if h := n.recvHave; running != nil && h != nil && !n.recvBusy && n.recvJoinedAt.Before(fetchedAt) && !running[h.mediaClientID] {
		n.outputFaultLocked(s, now, "the media client exited")
	}
	if s.outputDown && !now.Before(s.restartAt) {
		s.outputDown, s.restartAt = false, time.Time{}
		n.syncReceiverLocked()
	}
	if s.faulted && !s.outputDown && n.recvHave != nil && !s.stableAt.IsZero() && !now.Before(s.stableAt) {
		s.faulted, s.backoff, s.stableAt = false, 0, time.Time{}
		n.logLocked("info", "session "+s.sessionID+": output recovered")
		n.enqueueEventLocked(s, "output_recovered", now)
	}
}

// watchesReceiver reports whether a tick has anything to do for the node.
func (n *Node) watchesReceiver() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sess != nil && (n.recvHave != nil || n.sess.faulted)
}

// receiverClient is one media client of the receiver's GET /clients.
type receiverClient struct {
	HostID       string `json:"hostId"`
	Running      bool   `json:"running"`
	CaptureBytes int64  `json:"captureBytes"`
}

// listReceiverClients is readReceiverClients as whether each media client
// still runs.
func listReceiverClients(ctx context.Context, base string) (map[string]bool, error) {
	list, err := readReceiverClients(ctx, base)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, c := range list {
		out[c.HostID] = c.Running
	}
	return out, nil
}

// readReceiverClients reads GET /clients of the receiver.
func readReceiverClients(ctx context.Context, base string) ([]receiverClient, error) {
	cctx, cancel := context.WithTimeout(ctx, receiverTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, base+"/clients", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /clients: status %d", resp.StatusCode)
	}
	var list []receiverClient
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, fmt.Errorf("GET /clients: %w", err)
	}
	return list, nil
}

// endReceiverNow waits for the receiver worker, which leaves once the session
// is cleared, then ends what is left: a reboot's kill of the media client.
func (n *Node) endReceiverNow() {
	n.mu.Lock()
	done := n.recvDone
	if !n.recvBusy {
		done = nil
	}
	n.mu.Unlock()
	if done != nil {
		<-done
	}
	n.killReceiverNow()
}

// killReceiverNow ends the node's media clients at once, as the agent's
// Pdeathsig does when the agent dies: it is called when the node stops, after
// its loops and the receiver worker have ended, and by endReceiverNow.
func (n *Node) killReceiverNow() {
	n.mu.Lock()
	ids := map[string]bool{}
	for _, t := range []*receiverTarget{n.recvHave, n.recvTried} {
		if t != nil {
			ids[t.mediaClientID] = true
		}
	}
	n.recvHave, n.recvTried = nil, nil
	n.mu.Unlock()
	if n.cfg.mediaReceiver == "" {
		return
	}
	for id := range ids {
		if err := n.receiverCall(context.Background(), http.MethodDelete, "/clients/"+url.PathEscape(id), nil, http.StatusNoContent, http.StatusNotFound); err != nil {
			n.cfg.log.Warn("media receiver kill failed", "simId", n.id, "mediaClientId", id, "error", err)
		}
	}
}
