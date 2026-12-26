package lifecycle

import (
	"context"
	"log/slog"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/discovery"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// searchEvery is the number of periods between the starts of two searches
// for a server that does not answer (findServer). The first one starts with
// the first unanswered heartbeat retryWindow periods after the last answer.
const searchEvery = 6

// probeTimeout bounds the heartbeat to one announced address. It is short,
// because the server is on the same network and Run sends no other heartbeat
// meanwhile.
const probeTimeout = 3 * time.Second

// findServer looks for the node's own server at a new address, for a paired
// node whose server stopped answering (FEAT-156, ADR 0022). It browses once
// and sends one heartbeat to each announced address other than the saved
// one. The pinned control key decides which server is the node's: the TLS
// handshake fails for any other before the credential is sent (ADR 0015), so
// several servers on the network are no obstacle and nothing is paired
// again. The first address that answers is saved and its client returned;
// Run's next heartbeat goes there and handles the answer. nil: not found.
func (l *Lifecycle) findServer(ctx context.Context) API {
	st := l.Current()
	seen, err := l.browse(ctx, discovery.Window)
	if err != nil {
		l.log.Debug("search for the server failed", "err", err)
		return nil
	}
	tried := map[string]bool{st.ServerURL: true}
	for _, e := range seen {
		url := e.URL()
		if ctx.Err() != nil || !e.Compatible() || tried[url] {
			continue
		}
		tried[url] = true
		next := st
		next.ServerURL = url
		api, err := l.api(next)
		if err == nil {
			hctx, cancel := context.WithTimeout(ctx, probeTimeout)
			_, err = api.Heartbeat(hctx, st.Credential)
			cancel()
		}
		if _, _, answered := controlclient.StatusOf(err); err != nil && !answered {
			l.log.Debug("an announced server is not this node's", "address", url, "err", err)
			continue
		}
		if err := l.update(func(s *state.State) { s.ServerURL = url }); err != nil {
			l.log.Error("save state", "err", err)
			return nil
		}
		l.log.Info("the server has a new address", slog.String("old", st.ServerURL), slog.String("new", url))
		return api
	}
	return nil
}

// mayFind reports whether findServer can find anything: only a paired node
// has a credential to show and a pinned key to recognize its server by.
func (l *Lifecycle) mayFind() bool {
	st := l.Current()
	return l.browse != nil && st.Credential != "" && st.ServerFingerprint != ""
}

// nextSearch is the earliest start of the next search.
func (l *Lifecycle) nextSearch(answered, searched time.Time) time.Time {
	first := answered.Add(retryWindow * l.period())
	if again := searched.Add(searchEvery * l.period()); !searched.IsZero() && again.After(first) {
		return again
	}
	return first
}
