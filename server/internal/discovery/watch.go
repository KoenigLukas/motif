package discovery

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/logging"
)

// HostName is the host name a Watcher announces (motif.local). It is never the
// machine's own: Avahi announces that one on Raspberry Pi OS, and a second
// owner with other records is a conflict (ADR 0122).
const HostName = "motif"

const (
	// pollInterval is the pause between two polls of the server.
	pollInterval = 5 * time.Second
	// maxFailures is how many polls in a row must fail before the
	// announcement is withdrawn, so a short outage does not make it flap.
	maxFailures = 3
	// restartPolls is how many polls pass before a responder that ended by
	// itself is started again.
	restartPolls = 12
	// maxWithdrawals is how many withdrawals end the Watcher: in dnssd 1.2.14
	// each one leaks a goroutine and, while the responder still probes, two
	// sockets. A new process starts without them.
	maxWithdrawals = 20
)

// Watcher announces a server that runs in another process: it polls the
// server and the network, announces while the server is ready and withdraws the
// announcement when it is not (`motif-server announce`, ADR 0122).
type Watcher struct {
	// Ready returns nil while the server is ready.
	Ready func(context.Context) error
	// Link returns the interface and address to announce.
	Link func() (Link, error)
	// Options are those of the announcement; Host and Link are set by the
	// Watcher.
	Options Options
	// Clock waits between two polls; clock.Real when nil.
	Clock clock.Clock

	// begin starts an announcement; tests replace it.
	begin func(context.Context, Options) (announcement, error)

	log      *slog.Logger
	current  announcement // nil while nothing is announced
	link     Link         // of current
	failures int          // failed polls in a row
	hold     int          // polls to skip before the next start
	ended    int          // announcements that ended, for maxWithdrawals
	state    string       // root cause logged last
}

// announcement is a running Announcer.
type announcement interface {
	alive() bool
	Stop()
}

func beginAnnouncer(ctx context.Context, o Options) (announcement, error) {
	a := New(o)
	if err := a.start(ctx); err != nil {
		return nil, err
	}
	return a, nil
}

// Run polls until ctx ends, then withdraws the announcement and returns once
// the goodbye packets are sent. No fault ends it: it logs and tries again. It
// also returns, with nothing announced, after maxWithdrawals withdrawals; the
// caller ends the process and has it started again.
func (w *Watcher) Run(ctx context.Context) {
	w.log = logging.OrDiscard(w.Options.Logger)
	if w.Clock == nil {
		w.Clock = clock.Real{}
	}
	if w.begin == nil {
		w.begin = beginAnnouncer
	}
	for ctx.Err() == nil {
		w.poll(ctx)
		if w.ended >= maxWithdrawals && w.current == nil {
			w.log.Info("ending for a fresh start", slog.Int("withdrawals", w.ended))
			return
		}
		if w.Clock.Sleep(ctx, pollInterval) != nil {
			break
		}
	}
	if w.current != nil {
		w.withdraw("stopping", nil)
	}
}

func (w *Watcher) poll(ctx context.Context) {
	readyErr := w.Ready(ctx)
	if ctx.Err() != nil {
		return // stopping; the failed request says nothing about the server
	}
	if readyErr != nil {
		w.failures++
	} else {
		w.failures = 0
	}
	link, linkErr := w.Link()

	if w.current != nil {
		switch {
		case !w.current.alive():
			// The Announcer logged why.
			w.end()
			w.hold, w.state = restartPolls, ""
		case linkErr != nil:
			w.withdraw("no usable network", linkErr)
		case link != w.link:
			w.withdraw("the network address changed", nil)
		case w.failures >= maxFailures:
			w.withdraw("the server is not ready", readyErr)
		}
	}
	if w.current != nil || w.ended >= maxWithdrawals {
		return
	}
	if w.hold > 0 {
		w.hold--
		return
	}
	switch {
	case readyErr != nil:
		w.note("waiting for the server", readyErr)
	case linkErr != nil:
		w.note("waiting for the network", linkErr)
	default:
		w.announce(ctx, link)
	}
}

func (w *Watcher) announce(ctx context.Context, link Link) {
	o := w.Options
	o.Host, o.Link = HostName, link
	a, err := w.begin(ctx, o)
	if err != nil {
		w.note("cannot announce", err)
		return
	}
	w.current, w.link, w.state = a, link, ""
}

// end stops the current announcement and returns once its goodbyes are out.
func (w *Watcher) end() {
	w.current.Stop()
	w.current = nil
	w.ended++
}

func (w *Watcher) withdraw(reason string, err error) {
	w.end()
	if err == nil {
		w.log.Info("announcement withdrawn", slog.String("reason", reason))
		return
	}
	w.state = rootCause(err)
	w.log.Warn("announcement withdrawn", slog.String("reason", reason), slog.String("error", err.Error()))
}

// note logs why the server is not announced, once until the root cause
// changes.
func (w *Watcher) note(msg string, err error) {
	if cause := rootCause(err); cause != w.state {
		w.state = cause
		w.log.Warn(msg, slog.String("error", err.Error()))
	}
}

// rootCause is the text of the innermost error: the outer ones may name a
// local port, which is another one in every poll.
func rootCause(err error) string {
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return err.Error()
}
