// Package lifecycle takes a node from a fresh identity to adopted and
// heartbeating (FR-DISC-001, FR-DISC-002, FR-DISC-004, IR-DISC-001,
// ADR 0015, ADR 0072). It runs in two modes over the same state directory:
//
//   - Setup is `motif-node setup`: it registers, requests and reports
//     pairing codes, claims the credential and returns once adopted.
//   - Run is the service: it never requests a code; it registers while
//     pending, claims the credential when adopted without one, and
//     heartbeats (NFR-DISC-001, NFR-DISC-005).
//
// Every change of the node's state is saved to the state directory, and a
// copy is kept in memory for Current. A removed, rejected or already claimed
// node is persisted as "needs setup" (ADR 0072 point 5) and both modes
// return a *NeedsSetupError; the caller keeps the Node API up.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/errcode"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/discovery"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// DefaultIntervalSeconds is the heartbeat period until the server's first
// answer names one (Client API settled point 4, NFR-DISC-001).
const DefaultIntervalSeconds = 10

// The reasons persisted in state.NeedsSetupReason.
const (
	// ReasonRemoved: sendHeartbeat answered 404, the server no longer knows
	// the identity (removed, or its data was reset).
	ReasonRemoved = "removed"
	// ReasonRejected: an administrator rejected the speaker.
	ReasonRejected = "rejected"
	// ReasonCredentialClaimed: issueNodeCredential answered 409
	// credential_already_claimed (D-028).
	ReasonCredentialClaimed = string(errcode.CredentialAlreadyClaimed)
	// ReasonNotSetUp: Run found no identity, no server address or no state.
	ReasonNotSetUp = "not_set_up"
)

// ErrNeedsSetup is wrapped by every *NeedsSetupError.
var ErrNeedsSetup = errors.New("node needs a fresh setup: run motif-node setup")

// NeedsSetupError ends Setup or Run when the node cannot continue without a
// fresh setup. Reason is one of the Reason constants.
type NeedsSetupError struct {
	Reason string
}

func (e *NeedsSetupError) Error() string {
	return fmt.Sprintf("node needs a fresh setup (%s): run motif-node setup", e.Reason)
}

// Unwrap makes errors.Is(err, ErrNeedsSetup) true.
func (e *NeedsSetupError) Unwrap() error { return ErrNeedsSetup }

// API is the part of the Client API the lifecycle calls.
// *controlclient.Client implements it.
type API interface {
	Register(ctx context.Context, nodeAPIPort int) (controlclient.RegisterResult, error)
	RequestPairingCode(ctx context.Context) (controlclient.Code, error)
	IssueCredential(ctx context.Context) (controlclient.Credential, error)
	Heartbeat(ctx context.Context, credential string) (controlclient.HeartbeatResult, error)
	UploadLogs(ctx context.Context, credential string, lines []controlclient.LogLine) error
}

// NewAPIFunc builds the API from options the lifecycle fills in: BaseURL
// and PinnedFingerprint from the state, Identity from Deps, and OnPin,
// which persists and reports the trust-on-first-use pin.
type NewAPIFunc func(controlclient.Options) (API, error)

// NewClient is the default NewAPIFunc: a *controlclient.Client.
func NewClient(o controlclient.Options) (API, error) {
	c, err := controlclient.New(o)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Reporter receives what setup shows the owner. Pairing codes go only
// here, never to the logger (NFR-OPS-002).
type Reporter interface {
	// Pinned is the server control key fingerprint: the configured pin at
	// the start, or the key pinned at the first handshake.
	Pinned(fingerprint string)
	// PairingCode is a fresh code and its expiry.
	PairingCode(code string, expires time.Time)
	// Refused is called when the server takes no registration now and the
	// next one waits longer than a period, until next.
	Refused(next time.Time)
	// Adopted is called once the credential is claimed and saved.
	Adopted(speakerID string)
}

// NopReporter reports nothing; Run uses it when Deps.Reporter is nil.
type NopReporter struct{}

// Pinned does nothing.
func (NopReporter) Pinned(string) {}

// PairingCode does nothing.
func (NopReporter) PairingCode(string, time.Time) {}

// Refused does nothing.
func (NopReporter) Refused(time.Time) {}

// Adopted does nothing.
func (NopReporter) Adopted(string) {}

// Clock is the time source; tests replace it.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Deps is what a Lifecycle works with.
type Deps struct {
	// Dir is the state directory. The caller holds its Lock for the
	// Lifecycle's whole use.
	Dir *state.Dir
	// Identity is the node key.
	Identity *identity.Identity
	// NewAPI builds the Client API client; nil means NewClient.
	NewAPI NewAPIFunc
	// NodeAPIPort is sent with every registration.
	NodeAPIPort int
	// Logger gets the call failures and state changes; nil discards them.
	Logger *slog.Logger
	// Clock; nil means the real clock.
	Clock Clock
	// Reporter; nil means NopReporter.
	Reporter Reporter
	// Logs is the upload queue Run ships after each heartbeat while paired
	// (ADR 0075 point 5); nil uploads nothing. Logger should be the logger
	// that feeds it, so upload failures bypass it (logging.WithoutUpload).
	Logs LogQueue
	// Browse lists the servers announced on the network, for Run's search for
	// a server that moved (findServer); nil never searches.
	Browse discovery.Browser
}

// Lifecycle runs Setup or Run over one state directory.
type Lifecycle struct {
	dir      *state.Dir
	id       *identity.Identity
	newAPI   NewAPIFunc
	port     int
	log      *slog.Logger
	clock    Clock
	reporter Reporter
	browse   discovery.Browser
	// unit is the length of one interval second; tests shorten it.
	unit time.Duration
	// up ships the logs; nil without Deps.Logs.
	up *uploader

	mu  sync.Mutex
	cur state.State
}

// New loads the state from d.Dir. A missing state.json is an empty state.
func New(d Deps) (*Lifecycle, error) {
	if d.Dir == nil {
		return nil, errors.New("lifecycle: no state directory")
	}
	st, _, err := d.Dir.Load()
	if err != nil {
		return nil, fmt.Errorf("lifecycle: %w", err)
	}
	l := &Lifecycle{
		dir: d.Dir, id: d.Identity, newAPI: d.NewAPI, port: d.NodeAPIPort,
		log: d.Logger, clock: d.Clock, reporter: d.Reporter, browse: d.Browse, unit: time.Second, cur: st,
	}
	if l.newAPI == nil {
		l.newAPI = NewClient
	}
	if l.log == nil {
		l.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if l.clock == nil {
		l.clock = systemClock{}
	}
	if l.reporter == nil {
		l.reporter = NopReporter{}
	}
	if d.Logs != nil {
		l.up = newUploader(d.Logs, l.log)
	}
	return l, nil
}

// Current returns a copy of the node's current state. It is safe to call
// while Setup or Run runs.
func (l *Lifecycle) Current() state.State {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur
}

// update applies f to the state and saves it when it changed. The memory
// copy changes only when the save succeeds.
func (l *Lifecycle) update(f func(*state.State)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.cur
	f(&next)
	if next == l.cur {
		return nil
	}
	if err := l.dir.Save(next); err != nil {
		return err
	}
	l.cur = next
	return nil
}

// onPin persists the trust-on-first-use pin before the first request is
// sent (ADR 0072 point 2); a failed save aborts that handshake.
func (l *Lifecycle) onPin(fp string) error {
	if err := l.update(func(s *state.State) { s.ServerFingerprint = fp }); err != nil {
		return err
	}
	l.log.Info("server control key pinned", "fingerprint", fp)
	l.reporter.Pinned(fp)
	return nil
}

func (l *Lifecycle) api(st state.State) (API, error) {
	return l.newAPI(controlclient.Options{
		BaseURL:           st.ServerURL,
		Identity:          l.id,
		PinnedFingerprint: st.ServerFingerprint,
		OnPin:             l.onPin,
	})
}

// period is the heartbeat period from the saved interval, or the default.
func (l *Lifecycle) period() time.Duration {
	s := l.Current().HeartbeatIntervalSeconds
	if s <= 0 {
		s = DefaultIntervalSeconds
	}
	return time.Duration(s) * l.unit
}

// sleepUntil waits until t or the end of ctx; false means ctx ended.
func (l *Lifecycle) sleepUntil(ctx context.Context, t time.Time) bool {
	d := max(t.Sub(l.clock.Now()), 0)
	select {
	case <-ctx.Done():
		return false
	case <-l.clock.After(d):
		return ctx.Err() == nil
	}
}

// terminal persists "needs setup" and returns the error that ends the
// Client API loop (ADR 0072 point 5).
func (l *Lifecycle) terminal(reason string, adoption state.AdoptionState) error {
	err := l.update(func(s *state.State) {
		s.NeedsSetup = true
		s.NeedsSetupReason = reason
		if adoption != state.AdoptionNone {
			s.AdoptionState = adoption
		}
	})
	if err != nil {
		l.log.Error("save state", "err", err)
	}
	l.log.Error("the node needs a fresh setup: run motif-node setup", "reason", reason)
	return &NeedsSetupError{Reason: reason}
}

// refusedUntil is the earliest time of the next registration after err: the
// end of the wait a 429 asked for (NFR-DISC-005), counted from now, or zero.
func (l *Lifecycle) refusedUntil(err error) time.Time {
	d, ok := controlclient.RetryAfterOf(err)
	if !ok {
		return time.Time{}
	}
	return l.clock.Now().Add(d)
}

// saveRegistration records a registration answer.
func (l *Lifecycle) saveRegistration(r controlclient.RegisterResult) error {
	return l.update(func(s *state.State) {
		if r.SpeakerID != "" {
			s.SpeakerID = r.SpeakerID
		}
		s.AdoptionState = r.AdoptionState
		if r.HeartbeatIntervalSeconds > 0 {
			s.HeartbeatIntervalSeconds = r.HeartbeatIntervalSeconds
		}
	})
}

// claim runs the pairing exchange (IR-DISC-001) and saves the credential.
// It returns a *NeedsSetupError for 409 credential_already_claimed, a save
// error, or nil with ok false for a transient failure.
func (l *Lifecycle) claim(ctx context.Context, api API, period time.Duration) (ok bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, period)
	c, cerr := api.IssueCredential(cctx)
	cancel()
	if cerr != nil {
		if controlclient.IsCredentialClaimed(cerr) {
			return false, l.terminal(ReasonCredentialClaimed, state.AdoptionNone)
		}
		l.log.Warn("credential call failed, retrying at the next period", "err", cerr)
		return false, nil
	}
	err = l.update(func(s *state.State) {
		s.Credential = c.Value
		if c.SpeakerID != "" {
			s.SpeakerID = c.SpeakerID
		}
		if c.HeartbeatIntervalSeconds > 0 {
			s.HeartbeatIntervalSeconds = c.HeartbeatIntervalSeconds
		}
		s.AdoptionState = state.AdoptionAdopted
		s.Paired = true
	})
	if err != nil {
		return false, fmt.Errorf("save credential: %w", err)
	}
	l.log.Info("node credential claimed", "speakerId", l.Current().SpeakerID)
	return true, nil
}

// Setup is `motif-node setup` (ADR 0072 point 1). The caller has saved a
// state with ServerURL and, optionally, the configured ServerFingerprint.
// It registers every period, keeps a valid pairing code reported while
// pending, claims the credential once adopted and returns nil. A rejected
// or already claimed node returns a *NeedsSetupError; ctx ending returns
// ctx.Err(). Other failures are logged and retried at the next period, a
// registration refused with 429 not before the server's Retry-After.
func (l *Lifecycle) Setup(ctx context.Context) error {
	st := l.Current()
	if st.ServerURL == "" || l.id == nil {
		return errors.New("setup: no server address or node identity")
	}
	if st.NeedsSetup {
		// ADR 0072 point 5: a node marked needs-setup never registers again
		// until a fresh setup wipes its state.
		return &NeedsSetupError{Reason: st.NeedsSetupReason}
	}
	if st.Credential != "" && st.Paired && !st.NeedsSetup {
		l.reporter.Adopted(st.SpeakerID)
		return nil
	}
	if st.ServerFingerprint != "" {
		l.reporter.Pinned(st.ServerFingerprint)
	}
	api, err := l.api(st)
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	var codeEnd time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := l.clock.Now()
		period := l.period()
		wake := start.Add(period)

		rctx, cancel := context.WithTimeout(ctx, period)
		r, rerr := api.Register(rctx, l.port)
		cancel()
		switch {
		case rerr != nil:
			if until := l.refusedUntil(rerr); until.After(wake) {
				wake = until
				l.reporter.Refused(until)
			}
			l.log.Warn("registration failed, retrying later", "next", wake, "err", rerr)
		default:
			if err := l.saveRegistration(r); err != nil {
				return fmt.Errorf("setup: save state: %w", err)
			}
			period = l.period()
			wake = start.Add(period)
			switch r.AdoptionState {
			case state.AdoptionRejected:
				return l.terminal(ReasonRejected, state.AdoptionRejected)
			case state.AdoptionAdopted:
				ok, err := l.claim(ctx, api, period)
				if err != nil {
					return err
				}
				if ok {
					l.reporter.Adopted(l.Current().SpeakerID)
					return nil
				}
			default: // pending
				if !l.clock.Now().Before(codeEnd) {
					codeEnd = l.requestCode(ctx, api, period)
				}
				if codeEnd.After(l.clock.Now()) && codeEnd.Before(wake) {
					wake = codeEnd
				}
			}
		}
		if !l.sleepUntil(ctx, wake) {
			return ctx.Err()
		}
	}
}

// requestCode gets and reports a fresh pairing code and returns when it ends
// on this node's clock, which need not show the server's time; or it logs the
// failure and returns the zero time.
func (l *Lifecycle) requestCode(ctx context.Context, api API, period time.Duration) time.Time {
	asked := l.clock.Now()
	cctx, cancel := context.WithTimeout(ctx, period)
	c, err := api.RequestPairingCode(cctx)
	cancel()
	if err != nil {
		l.log.Warn("pairing code request failed, retrying at the next period", "err", err)
		return time.Time{}
	}
	l.log.Info("new pairing code shown", "expiresAt", c.ExpiresAt)
	l.reporter.PairingCode(c.Code, c.ExpiresAt)
	if c.ValidFor > 0 {
		return asked.Add(c.ValidFor)
	}
	return c.ExpiresAt
}

// Run is the service's Client API loop. It refuses with a *NeedsSetupError
// when the node is not set up or needs a fresh setup. It never requests a
// pairing code. Each period it registers while not adopted, claims the
// credential when adopted without one, and otherwise heartbeats; each call
// is bounded by one period and the next starts one period after the start
// of the last (NFR-DISC-005), a registration after a 429 not before the
// server's Retry-After. A heartbeat the server did not answer (no
// connection, the time bound) is retried sooner, every retrySpacing, while
// the retry starts within retryWindow periods of the last answer (D-233),
// so a node back from a short network loss is online again within a few
// seconds instead of up to a period later. A paired node whose server stays
// silent longer looks for it at a new address, every searchEvery periods
// (findServer). After each answered heartbeat
// it ships the queued logs until the next one is due (uploadLogs, ADR 0075 point 5).
// It returns nil when ctx ends, and a
// *NeedsSetupError on a terminal answer (ADR 0072 point 5).
func (l *Lifecycle) Run(ctx context.Context) error {
	st := l.Current()
	if st.NeedsSetup {
		reason := st.NeedsSetupReason
		if reason == "" {
			reason = ReasonNotSetUp
		}
		l.log.Error("the node needs a fresh setup: run motif-node setup", "reason", reason)
		return &NeedsSetupError{Reason: reason}
	}
	if st.ServerURL == "" || l.id == nil {
		l.log.Error("the node is not set up: run motif-node setup")
		return &NeedsSetupError{Reason: ReasonNotSetUp}
	}
	api, err := l.api(st)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	// The service start counts as an answer, so a node that boots before
	// its network is up retries soon too.
	answered := l.clock.Now()
	var searched time.Time // the start of the last search
	for {
		if ctx.Err() != nil {
			return nil
		}
		start := l.clock.Now()
		heard, notBefore, err := l.runOnce(ctx, api, start)
		if err != nil {
			return err
		}
		next := start.Add(l.period())
		if notBefore.After(next) {
			next = notBefore
		}
		if heard {
			answered = start
		} else if retry := start.Add(retrySpacing * l.unit); retry.Before(answered.Add(retryWindow * l.period())) {
			next = retry
		} else if now := l.clock.Now(); l.mayFind() && !now.Before(l.nextSearch(answered, searched)) {
			searched = now
			if found := l.findServer(ctx); found != nil {
				api = found
				continue // its answer is handled by the next heartbeat, now
			}
		}
		if !l.sleepUntil(ctx, next) {
			return nil
		}
	}
}

// retrySpacing (in units of l.unit) is the time from the start of a
// heartbeat the server did not answer to the start of the next attempt,
// and retryWindow the number of periods after the last answer within
// which such a retry may start (NFR-DISC-005, D-233): the server's offline
// timeout, so the retries stop once the speaker is shown offline anyway.
const (
	retrySpacing = 2
	retryWindow  = 3
)

// runOnce is one period of Run, which started at start. heard is false
// only when a heartbeat got no answer from the server at all. notBefore is
// set when a registration was refused with 429 (refusedUntil).
func (l *Lifecycle) runOnce(ctx context.Context, api API, start time.Time) (heard bool, notBefore time.Time, err error) {
	period := l.period()
	if cred := l.Current().Credential; cred != "" {
		ok, heard, err := l.heartbeat(ctx, api, cred, period)
		if ok {
			// Until the next heartbeat's start, from the interval it answered.
			l.uploadLogs(ctx, api, cred, start.Add(l.period()))
		}
		return heard, time.Time{}, err
	}
	rctx, cancel := context.WithTimeout(ctx, period)
	r, err := api.Register(rctx, l.port)
	cancel()
	if err != nil {
		until := l.refusedUntil(err)
		if until.IsZero() {
			l.log.Warn("registration failed, retrying at the next period", "err", err)
		} else {
			l.log.Warn("registration refused, waiting as long as the server asks", "until", until, "err", err)
		}
		return true, until, nil
	}
	if err := l.saveRegistration(r); err != nil {
		l.log.Error("save state", "err", err)
	}
	switch r.AdoptionState {
	case state.AdoptionRejected:
		return true, time.Time{}, l.terminal(ReasonRejected, state.AdoptionRejected)
	case state.AdoptionAdopted:
		_, err := l.claim(ctx, api, l.period())
		var ns *NeedsSetupError
		if errors.As(err, &ns) {
			return true, time.Time{}, err
		}
		if err != nil {
			l.log.Error("claim credential", "err", err)
		}
	}
	return true, time.Time{}, nil
}

// heartbeat sends one heartbeat; ok reports that the server accepted it,
// heard that the server answered at all (a refusal is an answer, a failed
// connection or the time bound is not).
func (l *Lifecycle) heartbeat(ctx context.Context, api API, cred string, period time.Duration) (ok, heard bool, err error) {
	hctx, cancel := context.WithTimeout(ctx, period)
	h, err := api.Heartbeat(hctx, cred)
	cancel()
	_, _, answered := controlclient.StatusOf(err)
	switch {
	case controlclient.IsNotFound(err):
		return false, true, l.terminal(ReasonRemoved, state.AdoptionNone)
	case controlclient.IsUnauthorized(err):
		l.log.Warn("heartbeat refused as unauthenticated, retrying at the next period", "err", err)
		return false, true, nil
	case err != nil && answered:
		l.log.Warn("heartbeat failed, retrying at the next period", "err", err)
		return false, true, nil
	case err != nil:
		l.log.Warn("heartbeat got no answer, retrying soon", "err", err)
		return false, false, nil
	}
	if err := l.update(func(s *state.State) {
		if h.SpeakerID != "" {
			s.SpeakerID = h.SpeakerID
		}
		if h.HeartbeatIntervalSeconds > 0 {
			s.HeartbeatIntervalSeconds = h.HeartbeatIntervalSeconds
		}
	}); err != nil {
		l.log.Error("save state", "err", err)
	}
	return true, true, nil
}
