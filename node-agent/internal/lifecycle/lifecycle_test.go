package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

const (
	serverURL = "https://server.test:8443"
	pinFP     = "sha256:ab00000000000000000000000000000000000000000000000000000000000000"
	otherFP   = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	speakerID = "6f1c2b3a-0000-4000-8000-000000000001"
	cred      = "node-credential-value" //nolint:gosec // a test value
)

var t0 = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

// fakeClock advances by the full wait on every After, so the loops run in
// virtual time without real sleeps.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.now = c.now.Add(d)
	t := c.now
	c.mu.Unlock()
	ch := make(chan time.Time, 1)
	ch <- t
	return ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// call is one recorded API call.
type call struct {
	op       string
	at       time.Time     // virtual time at the start
	bound    time.Duration // the call context's remaining time at the start
	cred     string        // Heartbeat's credential
	callerOK bool          // the context had a deadline
}

// fakeAPI answers with the scripted functions; n is the call's index among
// calls of the same operation. It cancels ctx after maxCalls calls.
type fakeAPI struct {
	clock  *fakeClock
	cancel context.CancelFunc
	opts   controlclient.Options

	register  func(n int) (controlclient.RegisterResult, error)
	code      func(n int) (controlclient.Code, error)
	issue     func(n int) (controlclient.Credential, error)
	heartbeat func(n int) (controlclient.HeartbeatResult, error)
	// upload answers UploadLogs; nil stores every batch.
	upload func(n int, lines []logging.Line) error
	// uploadLeft records, per upload, the time its context had left.
	uploadLeft []time.Duration
	// handshake, when set, runs before the first call, as the TLS
	// handshake under trust on first use does.
	handshake func(o controlclient.Options) error
	maxCalls  int

	mu      sync.Mutex
	calls   []call
	counts  map[string]int
	shaken  bool
	created int
	batches [][]logging.Line // every UploadLogs batch, stored or not
}

func (f *fakeAPI) factory(o controlclient.Options) (API, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opts = o
	f.created++
	return f, nil
}

func (f *fakeAPI) record(ctx context.Context, op, credential string) (int, error) {
	f.mu.Lock()
	if !f.shaken && f.handshake != nil {
		f.shaken = true
		o := f.opts
		f.mu.Unlock()
		if err := f.handshake(o); err != nil {
			return 0, err
		}
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	if f.counts == nil {
		f.counts = map[string]int{}
	}
	n := f.counts[op]
	f.counts[op]++
	dl, ok := ctx.Deadline()
	f.calls = append(f.calls, call{op: op, at: f.clock.Now(), bound: time.Until(dl), cred: credential, callerOK: ok})
	if f.maxCalls > 0 && len(f.calls) >= f.maxCalls {
		f.cancel()
	}
	return n, nil
}

func (f *fakeAPI) Register(ctx context.Context, _ int) (controlclient.RegisterResult, error) {
	n, err := f.record(ctx, "register", "")
	if err != nil {
		return controlclient.RegisterResult{}, err
	}
	return f.register(n)
}

func (f *fakeAPI) RequestPairingCode(ctx context.Context) (controlclient.Code, error) {
	n, err := f.record(ctx, "code", "")
	if err != nil {
		return controlclient.Code{}, err
	}
	return f.code(n)
}

func (f *fakeAPI) IssueCredential(ctx context.Context) (controlclient.Credential, error) {
	n, err := f.record(ctx, "issue", "")
	if err != nil {
		return controlclient.Credential{}, err
	}
	return f.issue(n)
}

func (f *fakeAPI) Heartbeat(ctx context.Context, credential string) (controlclient.HeartbeatResult, error) {
	n, err := f.record(ctx, "heartbeat", credential)
	if err != nil {
		return controlclient.HeartbeatResult{}, err
	}
	return f.heartbeat(n)
}

func (f *fakeAPI) UploadLogs(ctx context.Context, credential string, lines []controlclient.LogLine) error {
	if dl, ok := ctx.Deadline(); ok {
		f.mu.Lock()
		f.uploadLeft = append(f.uploadLeft, time.Until(dl))
		f.mu.Unlock()
	}
	n, err := f.record(ctx, "upload", credential)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.batches = append(f.batches, toLogging(lines))
	f.mu.Unlock()
	if f.upload == nil {
		return nil
	}
	return f.upload(n, toLogging(lines))
}

func toLogging(ls []controlclient.LogLine) []logging.Line {
	out := make([]logging.Line, len(ls))
	for i, l := range ls {
		out[i] = logging.Line(l)
	}
	return out
}

func (f *fakeAPI) ops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.op
	}
	return out
}

func (f *fakeAPI) callsOf(op string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.op == op {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeAPI) count(op string) int { return len(f.callsOf(op)) }

type report struct {
	pins     []string
	codes    []string
	expiries []time.Time
	refused  []time.Time
	adopted  []string
}

type fakeReporter struct {
	mu sync.Mutex
	r  report
}

func (r *fakeReporter) Pinned(fp string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.r.pins = append(r.r.pins, fp)
}

func (r *fakeReporter) PairingCode(code string, exp time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.r.codes = append(r.r.codes, code)
	r.r.expiries = append(r.r.expiries, exp)
}

func (r *fakeReporter) Refused(next time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.r.refused = append(r.r.refused, next)
}

func (r *fakeReporter) Adopted(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.r.adopted = append(r.r.adopted, id)
}

func (r *fakeReporter) get() report {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.r
}

var (
	idOnce sync.Once
	testID *identity.Identity
)

func nodeIdentity(t *testing.T) *identity.Identity {
	t.Helper()
	idOnce.Do(func() {
		var err error
		testID, err = identity.Generate()
		if err != nil {
			panic(err)
		}
	})
	return testID
}

type harness struct {
	dir   *state.Dir
	clock *fakeClock
	api   *fakeAPI
	rep   *fakeReporter
	logs  *syncBuffer
	l     *Lifecycle
	ctx   context.Context
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newHarness saves initial (when it has a server address) and builds a
// Lifecycle over a fake API whose context ends after 200 calls.
func newHarness(t *testing.T, initial state.State) *harness {
	t.Helper()
	dir, err := state.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if initial != (state.State{}) {
		if err := dir.Save(initial); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clock := &fakeClock{now: t0}
	api := &fakeAPI{clock: clock, cancel: cancel, maxCalls: 200}
	h := &harness{dir: dir, clock: clock, api: api, rep: &fakeReporter{}, logs: &syncBuffer{}, ctx: ctx}
	h.l, err = New(Deps{
		Dir: dir, Identity: nodeIdentity(t), NewAPI: api.factory, NodeAPIPort: 7443,
		Logger: slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Clock:  clock, Reporter: h.rep,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) saved(t *testing.T) state.State {
	t.Helper()
	s, found, err := h.dir.Load()
	if err != nil || !found {
		t.Fatalf("load state: found=%v err=%v", found, err)
	}
	return s
}

func apiErr(op string, status int, code string) error {
	return fmt.Errorf("%s: %w", op, &controlclient.APIError{Status: status, Code: code})
}

func pending(int) (controlclient.RegisterResult, error) {
	return controlclient.RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionPending, HeartbeatIntervalSeconds: 10}, nil
}

func adopted(int) (controlclient.RegisterResult, error) {
	return controlclient.RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionAdopted, HeartbeatIntervalSeconds: 10}, nil
}

func issued(int) (controlclient.Credential, error) {
	return controlclient.Credential{Value: cred, SpeakerID: speakerID, HeartbeatIntervalSeconds: 10}, nil
}

func beatOK(int) (controlclient.HeartbeatResult, error) {
	return controlclient.HeartbeatResult{SpeakerID: speakerID, AdoptionState: state.AdoptionAdopted, HeartbeatIntervalSeconds: 10}, nil
}

func adoptedState() state.State {
	return state.State{
		ServerURL: serverURL, ServerFingerprint: pinFP, SpeakerID: speakerID,
		AdoptionState: state.AdoptionAdopted, Credential: cred, HeartbeatIntervalSeconds: 10, Paired: true,
	}
}

// Verifies: FR-DISC-001, FR-DISC-002, IR-DISC-001 (setup registers, shows a
// code, renews it on expiry, claims and saves the credential once adopted)
func TestSetupRenewsCodeAndClaimsCredential(t *testing.T) {
	h := newHarness(t, state.State{ServerURL: serverURL})
	h.api.register = func(n int) (controlclient.RegisterResult, error) {
		if n < 6 {
			return pending(n)
		}
		return adopted(n)
	}
	h.api.code = func(n int) (controlclient.Code, error) {
		return controlclient.Code{Code: fmt.Sprintf("CODE-%d", n), ExpiresAt: h.clock.Now().Add(25 * time.Second)}, nil
	}
	h.api.issue = issued
	h.api.heartbeat = func(int) (controlclient.HeartbeatResult, error) {
		t.Error("setup sent a heartbeat")
		return controlclient.HeartbeatResult{}, errors.New("unexpected")
	}

	if err := h.l.Setup(h.ctx); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	codes := h.api.callsOf("code")
	if len(codes) != 2 {
		t.Fatalf("code requests = %d, want 2 (one renewal); ops %v", len(codes), h.api.ops())
	}
	if got := codes[1].at.Sub(codes[0].at); got != 25*time.Second {
		t.Errorf("renewal %v after the first code, want at its expiry 25s", got)
	}
	r := h.rep.get()
	if strings.Join(r.codes, ",") != "CODE-0,CODE-1" {
		t.Errorf("reported codes %v", r.codes)
	}
	if len(r.adopted) != 1 || r.adopted[0] != speakerID {
		t.Errorf("adopted reports %v", r.adopted)
	}
	if h.api.count("issue") != 1 {
		t.Errorf("issue calls = %d, want 1", h.api.count("issue"))
	}
	s := h.saved(t)
	if s.Credential != cred || !s.Paired || s.SpeakerID != speakerID || s.AdoptionState != state.AdoptionAdopted || s.NeedsSetup {
		t.Errorf("saved state %+v", s)
	}
	if h.l.Current() != s {
		t.Errorf("Current %+v differs from the saved state", h.l.Current())
	}
	if strings.Contains(h.logs.String(), "CODE-") || strings.Contains(h.logs.String(), cred) {
		t.Errorf("a pairing code or the credential reached the log:\n%s", h.logs.String())
	}
}

// Verifies: FR-DISC-002 (BUG-166: a node whose clock is wrong, as after a
// start without a network, shows each code for as long as it is valid)
func TestSetupKeepsTheCodeOnAWrongClock(t *testing.T) {
	for name, off := range map[string]time.Duration{"ahead": -48 * time.Hour, "behind": 48 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, state.State{ServerURL: serverURL})
			h.api.register = func(n int) (controlclient.RegisterResult, error) {
				if n < 6 {
					return pending(n)
				}
				return adopted(n)
			}
			h.api.code = func(int) (controlclient.Code, error) {
				return controlclient.Code{Code: "C", ExpiresAt: h.clock.Now().Add(off + 25*time.Second), ValidFor: 25 * time.Second}, nil
			}
			h.api.issue = issued
			if err := h.l.Setup(h.ctx); err != nil {
				t.Fatalf("Setup: %v", err)
			}
			codes := h.api.callsOf("code")
			if len(codes) != 2 || codes[1].at.Sub(codes[0].at) != 25*time.Second {
				t.Errorf("code requests %v, want one more after 25 s", codes)
			}
		})
	}
}

// Verifies: NFR-DISC-005, NFR-DISC-001 (10 s until the server answers, then
// its interval; transient errors retried at the next period, no backoff)
func TestSetupRetriesTransientErrorsAtThePeriod(t *testing.T) {
	h := newHarness(t, state.State{ServerURL: serverURL})
	errs := []error{
		errors.New("register: dial tcp: connection refused"),
		apiErr("register", http.StatusServiceUnavailable, "database_unavailable"),
	}
	h.api.register = func(n int) (controlclient.RegisterResult, error) {
		switch {
		case n < len(errs):
			return controlclient.RegisterResult{}, errs[n]
		case n < 5:
			r, _ := pending(n)
			r.HeartbeatIntervalSeconds = 4
			return r, nil
		case n == 5:
			return controlclient.RegisterResult{}, fmt.Errorf("register: %w", &controlclient.PinMismatchError{Seen: otherFP, Pinned: pinFP})
		default:
			return adopted(n)
		}
	}
	h.api.code = func(int) (controlclient.Code, error) {
		return controlclient.Code{Code: "C", ExpiresAt: h.clock.Now().Add(time.Hour)}, nil
	}
	h.api.issue = func(n int) (controlclient.Credential, error) {
		if n == 0 {
			return controlclient.Credential{}, apiErr("credential", http.StatusInternalServerError, "internal_error")
		}
		return issued(n)
	}
	if err := h.l.Setup(h.ctx); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	regs := h.api.callsOf("register")
	var gaps []time.Duration
	for i := 1; i < len(regs); i++ {
		gaps = append(gaps, regs[i].at.Sub(regs[i-1].at))
	}
	want := []time.Duration{10 * time.Second, 10 * time.Second, 4 * time.Second, 4 * time.Second, 4 * time.Second, 4 * time.Second, 10 * time.Second}
	if fmt.Sprint(gaps) != fmt.Sprint(want) {
		t.Errorf("register gaps %v, want %v", gaps, want)
	}
	for _, c := range regs {
		if !c.callerOK || c.bound > 10*time.Second {
			t.Errorf("register call not bounded by one period: deadline=%v remaining %v", c.callerOK, c.bound)
		}
	}
	if h.api.count("code") != 1 {
		t.Errorf("code requests = %d, want 1 (the code does not expire)", h.api.count("code"))
	}
	if h.api.count("issue") != 2 {
		t.Errorf("issue calls = %d, want 2", h.api.count("issue"))
	}
}

// refusedFor is registerNode's 429 with the given Retry-After.
func refusedFor(d time.Duration) error {
	return fmt.Errorf("register: %w", &controlclient.RateLimitedError{
		API: &controlclient.APIError{Status: http.StatusTooManyRequests, Code: "rate_limited"}, RetryAfter: d,
	})
}

// Verifies: NFR-DISC-005 (a registration refused with 429 is repeated when
// the server's Retry-After has passed, never before the next period; setup
// tells the owner about a wait longer than that)
func TestSetupWaitsForRetryAfter(t *testing.T) {
	h := newHarness(t, state.State{ServerURL: serverURL})
	h.api.register = func(n int) (controlclient.RegisterResult, error) {
		switch n {
		case 0:
			return controlclient.RegisterResult{}, refusedFor(time.Hour)
		case 1:
			return controlclient.RegisterResult{}, refusedFor(time.Second)
		}
		return adopted(n)
	}
	h.api.issue = issued
	if err := h.l.Setup(h.ctx); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	regs := h.api.callsOf("register")
	if len(regs) != 3 || regs[1].at.Sub(regs[0].at) != time.Hour || regs[2].at.Sub(regs[1].at) != 10*time.Second {
		t.Fatalf("registrations %+v, want the second after 1 h and the third after 10 s", regs)
	}
	if got := h.rep.get().refused; len(got) != 1 || !got[0].Equal(regs[1].at) {
		t.Fatalf("reported waits %v, want one until %v", got, regs[1].at)
	}
}

// Verifies: NFR-DISC-005 (the service waits for Retry-After too, and goes
// back to its period after it)
func TestRunWaitsForRetryAfter(t *testing.T) {
	h := newHarness(t, state.State{ServerURL: serverURL, ServerFingerprint: pinFP, AdoptionState: state.AdoptionPending})
	h.api.maxCalls = 4
	h.api.register = func(n int) (controlclient.RegisterResult, error) {
		if n < 2 {
			return controlclient.RegisterResult{}, refusedFor([]time.Duration{25 * time.Minute, time.Second}[n])
		}
		return pending(n)
	}
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	regs := h.api.callsOf("register")
	var gaps []time.Duration
	for i := 1; i < len(regs); i++ {
		gaps = append(gaps, regs[i].at.Sub(regs[i-1].at))
	}
	if want := []time.Duration{25 * time.Minute, 10 * time.Second, 10 * time.Second}; fmt.Sprint(gaps) != fmt.Sprint(want) {
		t.Fatalf("register gaps %v, want %v", gaps, want)
	}
}

// Verifies: ADR 0015, ADR 0072 point 2 (the TOFU pin is saved and reported
// once, before the first request)
func TestSetupPersistsTOFUPinOnce(t *testing.T) {
	h := newHarness(t, state.State{ServerURL: serverURL})
	h.api.handshake = func(o controlclient.Options) error {
		if o.PinnedFingerprint != "" {
			t.Errorf("PinnedFingerprint %q, want empty for trust on first use", o.PinnedFingerprint)
		}
		if err := o.OnPin(pinFP); err != nil {
			return err
		}
		s, _, _ := h.dir.Load()
		if s.ServerFingerprint != pinFP {
			t.Errorf("pin not saved before the first request: %q", s.ServerFingerprint)
		}
		return nil
	}
	h.api.register = func(n int) (controlclient.RegisterResult, error) {
		if n < 2 {
			return pending(n)
		}
		return adopted(n)
	}
	h.api.code = func(int) (controlclient.Code, error) {
		return controlclient.Code{Code: "C", ExpiresAt: h.clock.Now().Add(time.Hour)}, nil
	}
	h.api.issue = issued
	if err := h.l.Setup(h.ctx); err != nil {
		t.Fatal(err)
	}
	if h.api.opts.BaseURL != serverURL || h.api.opts.Identity == nil {
		t.Errorf("client options %+v", h.api.opts)
	}
	if r := h.rep.get(); len(r.pins) != 1 || r.pins[0] != pinFP {
		t.Errorf("pin reports %v, want one %s", r.pins, pinFP)
	}
	if s := h.saved(t); s.ServerFingerprint != pinFP {
		t.Errorf("saved pin %q", s.ServerFingerprint)
	}
}

// Verifies: FR-DISC-002, D-028, ADR 0072 point 5 (rejected and an already
// claimed credential end setup as "needs setup")
func TestSetupTerminalStates(t *testing.T) {
	cases := []struct {
		name   string
		reg    func(int) (controlclient.RegisterResult, error)
		issue  func(int) (controlclient.Credential, error)
		reason string
		adopt  state.AdoptionState
	}{
		{"rejected", func(int) (controlclient.RegisterResult, error) {
			return controlclient.RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionRejected}, nil
		}, nil, ReasonRejected, state.AdoptionRejected},
		{"credential claimed", adopted, func(int) (controlclient.Credential, error) {
			return controlclient.Credential{}, apiErr("credential", http.StatusConflict, controlclient.CodeCredentialAlreadyClaimed)
		}, ReasonCredentialClaimed, state.AdoptionAdopted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, state.State{ServerURL: serverURL})
			h.api.register = tc.reg
			h.api.issue = tc.issue
			err := h.l.Setup(h.ctx)
			var ns *NeedsSetupError
			if !errors.As(err, &ns) || ns.Reason != tc.reason || !errors.Is(err, ErrNeedsSetup) {
				t.Fatalf("Setup = %v, want NeedsSetupError(%s)", err, tc.reason)
			}
			s := h.saved(t)
			if !s.NeedsSetup || s.NeedsSetupReason != tc.reason || s.AdoptionState != tc.adopt || s.Paired {
				t.Errorf("saved state %+v", s)
			}
			if r := h.rep.get(); len(r.adopted) != 0 || len(r.codes) != 0 {
				t.Errorf("reports %+v", r)
			}
		})
	}
}

// Verifies: NFR-DISC-001, NFR-DISC-003, NFR-DISC-005 (after a restart Run
// heartbeats with the saved credential every period measured from each
// call's start, each call bounded by the period, and adopts a new interval)
func TestRunHeartbeatCadenceFromSavedState(t *testing.T) {
	h := newHarness(t, adoptedState())
	h.api.maxCalls = 8
	h.api.heartbeat = func(n int) (controlclient.HeartbeatResult, error) {
		r, _ := beatOK(n)
		if n == 1 {
			h.clock.Advance(3 * time.Second) // a slow answer
		}
		if n >= 3 {
			r.HeartbeatIntervalSeconds = 5
		}
		return r, nil
	}
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatalf("Run = %v, want nil when ctx ends", err)
	}
	if ops := h.api.ops(); strings.Count(strings.Join(ops, ","), "heartbeat") != len(ops) {
		t.Errorf("Run made other calls than heartbeats: %v", ops)
	}
	if h.api.created != 1 || h.api.opts.PinnedFingerprint != pinFP {
		t.Errorf("client built %d times with pin %q", h.api.created, h.api.opts.PinnedFingerprint)
	}
	beats := h.api.callsOf("heartbeat")
	var gaps []time.Duration
	for i := 1; i < len(beats); i++ {
		gaps = append(gaps, beats[i].at.Sub(beats[i-1].at))
	}
	want := []time.Duration{10 * time.Second, 10 * time.Second, 10 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second}
	if fmt.Sprint(gaps) != fmt.Sprint(want) {
		t.Errorf("heartbeat gaps %v, want %v", gaps, want)
	}
	for i, b := range beats {
		if b.cred != cred {
			t.Errorf("heartbeat %d credential %q", i, b.cred)
		}
		limit := 10 * time.Second
		if i > 3 {
			limit = 5 * time.Second
		}
		if !b.callerOK || b.bound > limit {
			t.Errorf("heartbeat %d not bounded by its period %v: remaining %v", i, limit, b.bound)
		}
	}
	if s := h.saved(t); s.HeartbeatIntervalSeconds != 5 {
		t.Errorf("saved interval %d, want 5", s.HeartbeatIntervalSeconds)
	}
}

// Verifies: NFR-DISC-005 (a hung server connection does not stop
// heartbeats: each call ends after one period and the next starts)
func TestRunHungHeartbeatIsBounded(t *testing.T) {
	dir, err := state.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Save(adoptedState()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	started := 0
	hung := &hangingAPI{onBeat: func(ctx context.Context) {
		mu.Lock()
		started++
		if started >= 3 {
			cancel()
		}
		mu.Unlock()
		<-ctx.Done() // never answers
	}}
	l, err := New(Deps{Dir: dir, Identity: nodeIdentity(t), NewAPI: func(controlclient.Options) (API, error) { return hung, nil }})
	if err != nil {
		t.Fatal(err)
	}
	l.unit = time.Millisecond // a 10 ms period
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return")
	}
	mu.Lock()
	defer mu.Unlock()
	if started < 3 {
		t.Errorf("heartbeats started = %d, want at least 3 (the outer context ended first)", started)
	}
}

// Verifies: NFR-DISC-005, NFR-DISC-001 (D-233: a heartbeat the server did
// not answer is retried 2 s after its start while the retry starts within
// three periods of the last answer; an error answer waits for the next
// period; a slow failed call is retried as soon as it ends)
func TestRunRetriesUnansweredHeartbeatSoon(t *testing.T) {
	lost := fmt.Errorf("heartbeat: %w", errors.New("dial tcp: connect: network is unreachable"))
	type beat struct {
		err  error
		slow time.Duration // the call takes this long before it fails
	}
	ok := beat{}
	gone := beat{err: lost}
	refused := beat{err: apiErr("heartbeat", 500, "internal")}
	for _, tc := range []struct {
		name  string
		beats []beat
		want  []time.Duration // the gaps between heartbeat starts, in seconds
	}{
		{"a short loss", []beat{ok, gone, gone, gone, gone, ok, ok},
			[]time.Duration{10, 2, 2, 2, 2, 10}},
		{"retries stop three periods after the last answer",
			[]beat{ok, gone, gone, gone, gone, gone, gone, gone, gone, gone, gone, gone, ok, ok},
			[]time.Duration{10, 2, 2, 2, 2, 2, 2, 2, 2, 2, 10, 10, 10}},
		{"an error answer waits for the next period", []beat{ok, refused, ok},
			[]time.Duration{10, 10}},
		{"no network at service start", []beat{gone, gone, ok, ok},
			[]time.Duration{2, 2, 10}},
		{"a slow failed call is retried when it ends", []beat{ok, {err: lost, slow: 5 * time.Second}, ok},
			[]time.Duration{10, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, adoptedState())
			h.api.maxCalls = len(tc.beats)
			h.api.heartbeat = func(n int) (controlclient.HeartbeatResult, error) {
				b := tc.beats[n]
				h.clock.Advance(b.slow)
				if b.err != nil {
					return controlclient.HeartbeatResult{}, b.err
				}
				return beatOK(n)
			}
			if err := h.l.Run(h.ctx); err != nil {
				t.Fatalf("Run = %v, want nil when ctx ends", err)
			}
			beats := h.api.callsOf("heartbeat")
			var gaps, want []time.Duration
			for i := 1; i < len(beats); i++ {
				gaps = append(gaps, beats[i].at.Sub(beats[i-1].at))
			}
			for _, w := range tc.want {
				want = append(want, w*time.Second)
			}
			if fmt.Sprint(gaps) != fmt.Sprint(want) {
				t.Errorf("heartbeat gaps %v, want %v", gaps, want)
			}
			for i, b := range beats {
				if !b.callerOK || b.bound > 10*time.Second {
					t.Errorf("heartbeat %d not bounded by its period: remaining %v", i, b.bound)
				}
			}
		})
	}
}

type hangingAPI struct {
	onBeat func(ctx context.Context)
}

func (*hangingAPI) Register(context.Context, int) (controlclient.RegisterResult, error) {
	return controlclient.RegisterResult{}, errors.New("unexpected")
}

func (*hangingAPI) RequestPairingCode(context.Context) (controlclient.Code, error) {
	return controlclient.Code{}, errors.New("unexpected")
}

func (*hangingAPI) IssueCredential(context.Context) (controlclient.Credential, error) {
	return controlclient.Credential{}, errors.New("unexpected")
}

func (a *hangingAPI) Heartbeat(ctx context.Context, _ string) (controlclient.HeartbeatResult, error) {
	a.onBeat(ctx)
	return controlclient.HeartbeatResult{}, fmt.Errorf("heartbeat: %w", ctx.Err())
}

func (*hangingAPI) UploadLogs(context.Context, string, []controlclient.LogLine) error {
	return errors.New("unexpected")
}

// Verifies: IR-DISC-001, D-028, ADR 0072 point 5 (heartbeat 404 persists
// "needs setup", Run returns ErrNeedsSetup and calls nothing more)
func TestRunHeartbeatNotFoundNeedsSetup(t *testing.T) {
	h := newHarness(t, adoptedState())
	h.api.heartbeat = func(n int) (controlclient.HeartbeatResult, error) {
		if n < 2 {
			return beatOK(n)
		}
		return controlclient.HeartbeatResult{}, apiErr("heartbeat", http.StatusNotFound, controlclient.CodeNotFound)
	}
	err := h.l.Run(h.ctx)
	var ns *NeedsSetupError
	if !errors.Is(err, ErrNeedsSetup) || !errors.As(err, &ns) || ns.Reason != ReasonRemoved {
		t.Fatalf("Run = %v, want NeedsSetupError(removed)", err)
	}
	if ops := h.api.ops(); len(ops) != 3 {
		t.Errorf("calls %v, want three heartbeats and nothing after the 404", ops)
	}
	s := h.saved(t)
	if !s.NeedsSetup || s.NeedsSetupReason != ReasonRemoved {
		t.Errorf("saved state %+v", s)
	}
	if !strings.Contains(h.logs.String(), "run motif-node setup") {
		t.Errorf("log does not tell to run setup:\n%s", h.logs.String())
	}
	// A restart refuses without calling the server.
	l2, err := New(Deps{Dir: h.dir, Identity: nodeIdentity(t), NewAPI: h.api.factory, Clock: h.clock})
	if err != nil {
		t.Fatal(err)
	}
	if err := l2.Run(context.Background()); !errors.As(err, &ns) || ns.Reason != ReasonRemoved {
		t.Errorf("Run after restart = %v", err)
	}
	if h.api.created != 1 {
		t.Errorf("a client was built after needs setup")
	}
}

// Verifies: FR-DISC-001, IR-DISC-001 (Run registers while pending, never
// requests a code, claims the credential once adopted, then heartbeats)
func TestRunPendingThenAdopted(t *testing.T) {
	h := newHarness(t, state.State{ServerURL: serverURL, ServerFingerprint: pinFP, SpeakerID: speakerID, AdoptionState: state.AdoptionPending})
	h.api.maxCalls = 7
	h.api.register = func(n int) (controlclient.RegisterResult, error) {
		if n < 3 {
			return pending(n)
		}
		return adopted(n)
	}
	h.api.code = func(int) (controlclient.Code, error) {
		t.Error("Run requested a pairing code")
		return controlclient.Code{}, errors.New("unexpected")
	}
	h.api.issue = issued
	h.api.heartbeat = beatOK
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if got := strings.Join(h.api.ops(), ","); got != "register,register,register,register,issue,heartbeat,heartbeat" {
		t.Errorf("calls %s", got)
	}
	if s := h.saved(t); s.Credential != cred || !s.Paired || s.AdoptionState != state.AdoptionAdopted {
		t.Errorf("saved state %+v", s)
	}
	if h.api.callsOf("heartbeat")[0].cred != cred {
		t.Error("heartbeat without the claimed credential")
	}
}

// Verifies: FR-DISC-002, D-028, ADR 0072 point 5 (rejected and an already
// claimed credential stop Run as "needs setup")
func TestRunTerminalStates(t *testing.T) {
	cases := []struct {
		name   string
		reg    func(int) (controlclient.RegisterResult, error)
		reason string
	}{
		{"rejected", func(int) (controlclient.RegisterResult, error) {
			return controlclient.RegisterResult{SpeakerID: speakerID, AdoptionState: state.AdoptionRejected}, nil
		}, ReasonRejected},
		{"credential claimed", func(int) (controlclient.RegisterResult, error) {
			r, _ := adopted(0)
			r.PairingComplete = true
			return r, nil
		}, ReasonCredentialClaimed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, state.State{ServerURL: serverURL, ServerFingerprint: pinFP, AdoptionState: state.AdoptionPending})
			h.api.register = tc.reg
			h.api.issue = func(int) (controlclient.Credential, error) {
				return controlclient.Credential{}, apiErr("credential", http.StatusConflict, controlclient.CodeCredentialAlreadyClaimed)
			}
			err := h.l.Run(h.ctx)
			var ns *NeedsSetupError
			if !errors.As(err, &ns) || ns.Reason != tc.reason {
				t.Fatalf("Run = %v, want NeedsSetupError(%s)", err, tc.reason)
			}
			if s := h.saved(t); !s.NeedsSetup || s.NeedsSetupReason != tc.reason {
				t.Errorf("saved state %+v", s)
			}
			if h.api.count("code") != 0 || h.api.count("heartbeat") != 0 {
				t.Errorf("calls %v", h.api.ops())
			}
		})
	}
}
