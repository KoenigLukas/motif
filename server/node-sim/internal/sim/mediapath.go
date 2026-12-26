package sim

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// The media path test (testNodeMediaPath, NFR-AUDIO-002, D-239, ADR 0120):
// the node dials the media port itself and, with the software receiver, runs
// a second media client beside any session. The session, its authority, the
// output and the volume are not touched.

const (
	// mediaTestDial bounds the connection to the media port.
	mediaTestDial = 1500 * time.Millisecond
	// mediaTestRun is how long the media client runs
	// (config.mediaTestRun overrides it).
	mediaTestRun = 2500 * time.Millisecond
	// mediaTestLimit bounds the dial and the run, and mediaTestLeave the end
	// of the client after it: together below the node-call limit of 5 s.
	mediaTestLimit = 4200 * time.Millisecond
	mediaTestLeave = 500 * time.Millisecond
	// mediaTestLeaveTries is how often a receiver that did not end the client
	// in that time is asked again, after the answer.
	mediaTestLeaveTries = 5
)

func (a *api) testMediaPath(r *http.Request) (any, *apiError) {
	obj, aerr := readObject(r)
	if aerr != nil {
		return nil, aerr
	}
	problems := unknownMembers(obj, "", "host", "port", "mediaClientId")
	host, p := hostField(obj)
	problems = append(problems, p...)
	port, p := portField(obj)
	problems = append(problems, p...)
	id, p := stringField(obj, "mediaClientId", nodeapi.RuleMediaPathTestRequestMediaClientId)
	if problems = append(problems, p...); len(problems) > 0 {
		return nil, invalid(problems)
	}

	n := a.n
	n.mu.Lock()
	if n.mediaTesting || n.stopped {
		n.mu.Unlock()
		return nil, fail(errcode.SpeakerBusy, "Another media path test is running.")
	}
	n.mediaTesting = true
	version := n.mediaClientVersionLocked()
	n.authWG.Add(1) // stop waits until the test's media client is gone
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.mediaTesting = false
		n.mu.Unlock()
		n.authWG.Done()
	}()

	ctx, cancel := context.WithTimeout(r.Context(), mediaTestLimit)
	defer cancel()
	res := nodeapi.MediaPathTestResult{MediaPort: n.dialMedia(ctx, host, port), MediaClientVersion: &version}
	if res.MediaPort == nodeapi.Reachable && version == string(nodeapi.N0310) && n.cfg.mediaReceiver != "" {
		res.StreamReceived = n.runTestClient(ctx, id, host, port)
	}
	return res, nil
}

// dialMedia opens and closes one TCP connection to the media port. A name
// that does not resolve is unreachable, also when the lookup ran into the
// limit.
func (n *Node) dialMedia(ctx context.Context, host string, port int) nodeapi.MediaPathTestResultMediaPort {
	ctx, cancel := context.WithTimeout(ctx, mediaTestDial)
	defer cancel()
	dial := n.cfg.mediaDial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	c, err := dial(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err == nil {
		_ = c.Close()
		return nodeapi.Reachable
	}
	var dns *net.DNSError
	var ne net.Error
	if !errors.As(err, &dns) && (errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()) {
		return nodeapi.Timeout
	}
	return nodeapi.Unreachable
}

// runTestClient runs the receiver's media client under id for the test's
// time and ends it. It reports whether the client received the stream
// header: snapclient creates its file player only once the header arrived,
// and the player then writes the silence of the lobby stream too, so a
// capture of an ID never used before has bytes only after the header.
func (n *Node) runTestClient(ctx context.Context, id, host string, port int) bool {
	run := time.NewTimer(n.cfg.mediaTestRun)
	defer run.Stop()
	// The ID is never logged; an error text can hold it in the URL.
	failed := func(what string, err error) {
		n.cfg.log.Warn("media path test: "+what, "simId", n.id, "error", strings.ReplaceAll(err.Error(), id, "<mediaClientId>"))
	}
	defer func() {
		// Also after a caller that went away or a join cut short, which may
		// still have started the client.
		leave := func(limit time.Duration) bool {
			lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
			defer cancel()
			for _, path := range []string{"/clients/", "/captures/"} {
				if err := n.receiverCall(lctx, http.MethodDelete, path+url.PathEscape(id), nil, http.StatusNoContent, http.StatusNotFound); err != nil {
					failed("the media client or its capture was not removed", err)
					return false
				}
			}
			return true
		}
		if leave(mediaTestLeave) {
			return
		}
		n.authWG.Add(1) // stop waits for it too
		go func() {
			defer n.authWG.Done()
			for range mediaTestLeaveTries {
				time.Sleep(mediaTestLeave)
				if leave(receiverTimeout) {
					return
				}
			}
		}()
	}()
	if err := n.receiverCall(ctx, http.MethodPost, "/clients", map[string]any{"hostId": id, "host": host, "port": port}, http.StatusCreated, http.StatusOK); err != nil {
		failed("the media client did not start", err)
		return false
	}
	select {
	case <-run.C:
	case <-ctx.Done():
		return false
	}
	list, err := readReceiverClients(ctx, n.cfg.mediaReceiver)
	if err != nil {
		failed("the media client was not read", err)
		return false
	}
	for _, c := range list {
		if c.HostID == id {
			return c.CaptureBytes > 0
		}
	}
	return false
}
