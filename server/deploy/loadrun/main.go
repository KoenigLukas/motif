package main

// The command and the live world of the load run (FEAT-047.4): the flags, and
// the code that drives Docker Compose, the App API as 20 signed-in accounts,
// node-sim and the software receiver.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/internal/appclient"
	"github.com/KoenigLukas/motif/server/deploy/internal/envvar"
	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr, time.Now))
}

var errUsage = errors.New("usage: loadrun [-duration 30m] [-sessions 8] [-out .load/<UTC stamp>] [-keep] [-library-seconds N] [-flood] [-flood-duration 10m]")

// parseOptions reads the flags; now names the default output folder.
func parseOptions(args []string, stderr io.Writer, now func() time.Time) (options, error) {
	fs := flag.NewFlagSet("loadrun", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o options
	fs.DurationVar(&o.Duration, "duration", 30*time.Minute, "how long to sample the running sessions")
	fs.IntVar(&o.Sessions, "sessions", 8, "sessions to start (fewer steps the load down)")
	fs.StringVar(&o.Out, "out", "", "output folder (default .load/<UTC stamp>)")
	fs.BoolVar(&o.Keep, "keep", false, "leave the stack up")
	fs.IntVar(&o.LibrarySeconds, "library-seconds", 0, "length of each library file (default: duration plus 2 minutes, at least 3)")
	fs.BoolVar(&o.Flood, "flood", false, "also run the flood phase after the main run (random-ID clients and idle connections on 1704)")
	fs.DurationVar(&o.FloodDuration, "flood-duration", 10*time.Minute, "how long the flood phase samples")
	var phases string
	fs.StringVar(&phases, "diag-phases", "", "diagnostic: cut the sampling into equal parts read in these modes, e.g. full,captures,none (default: always full)")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if phases != "" {
		for _, m := range strings.Split(phases, ",") {
			switch m = strings.TrimSpace(m); m {
			case modeFull, modeCaptures, modeNone:
				o.DiagPhases = append(o.DiagPhases, m)
			default:
				return o, fmt.Errorf("-diag-phases: unknown mode %q (full, captures, none)", m)
			}
		}
	}
	if fs.NArg() > 0 {
		return o, errUsage
	}
	if err := checkDiagPhases(o.DiagPhases, o.Duration); err != nil {
		return o, err
	}
	if o.Sessions < 1 || o.Sessions > len(seedGroupSizes) {
		return o, fmt.Errorf("-sessions must be 1 to %d, got %d", len(seedGroupSizes), o.Sessions)
	}
	if o.Duration <= 0 {
		return o, errors.New("-duration must be positive")
	}
	if o.FloodDuration <= 0 {
		return o, errors.New("-flood-duration must be positive")
	}
	if o.Out == "" {
		o.Out = filepath.Join(".load", now().UTC().Format("20060102T150405Z"))
	}
	o.Interval = 10 * time.Second
	return o, nil
}

// maxNonePhase bounds a stretch of `none` samples: the captures only grow in
// it, 32 of them at 192 kB/s into a 512 MiB tmpfs (60 s is about 370 MiB).
const maxNonePhase = 60 * time.Second

// checkDiagPhases refuses phases in which consecutive `none` parts last longer
// than maxNonePhase.
func checkDiagPhases(phases []string, d time.Duration) error {
	if len(phases) == 0 {
		return nil
	}
	part := d / time.Duration(len(phases))
	run := 0
	for i, m := range phases {
		if m == modeNone {
			run++
		} else {
			run = 0
		}
		if time.Duration(run)*part > maxNonePhase {
			return fmt.Errorf("-diag-phases: the `none` phase at part %d would last %s; at most %s, or the captures overflow the receiver's tmpfs", i+1, time.Duration(run)*part, maxNonePhase)
		}
	}
	return nil
}

func realMain(args []string, stdout, stderr io.Writer, now func() time.Time) int {
	o, err := parseOptions(args, stderr, now)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stderr, "loadrun: %v\n", err)
		}
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	w, err := newLiveWorld(o, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "loadrun: %v\n", err)
		return 1
	}
	sum, err := execute(ctx, w, clock.Real{}, o, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "loadrun: %v\n", err)
	} else if !sum.AllPass {
		fmt.Fprintf(stderr, "loadrun: targets failed, see %s\n", filepath.Join(o.Out, "summary.md"))
	}
	return runExitCode(sum, err)
}

// ------------------------------------------------------------------ live world

// The host ports of the load stack, all on 127.0.0.1. They are the variables
// compose.load.yaml and compose.sim.yaml read, so setting one in the
// environment moves both the stack and the run. The browser listener is not
// on 28443: the staging stack holds that one.
var (
	loadHTTPSPort   = envvar.Or("MOTIF_LOAD_HTTPS_PORT", "28444")
	loadOrigin      = "https://127.0.0.1:" + loadHTTPSPort
	loadSimURL      = "http://127.0.0.1:" + envvar.Or("MOTIF_SIM_CONTROL_PORT", "19090")
	loadReceiverURL = "http://127.0.0.1:" + envvar.Or("MOTIF_RECEIVER_PORT", "19091")
)

const (
	loadAdminUser = "load-admin"
	// loadAdminPassword is the administrator of a stack that listens on
	// 127.0.0.1 only and is removed at the end of the run.
	loadAdminPassword = "load-run-admin-password" //nolint:gosec // a throwaway local stack, removed at the end
	// loadReadEvery is how often each account reads (FEAT-047 design: every so often).
	loadReadEvery = 30 * time.Second
	// loadPlayWithin bounds the time from the start of the sessions to every member playing.
	loadPlayWithin = 3 * time.Minute

	imageServer   = "motif-server:local"
	imageAudio    = "motif-audio:local"
	imageNodeSim  = "motif-node-sim:local"
	imageReceiver = "motif-receiver:local"
)

type liveSession struct {
	name    string
	id      string
	owner   *account
	members int
	tone    int
	hosts   []string // media client IDs
}

type liveWorld struct {
	o       options
	out     io.Writer
	secrets string
	libDir  string
	env     []string
	counter *httpCounter
	sim     *simclient.Client
	recv    *http.Client
	admin   *account

	mu       sync.Mutex // guards sessions
	sessions []*liveSession

	flood        *floodState // the running flood phase, if any (flood.go)
	stopLoad     context.CancelFunc
	loadWG       sync.WaitGroup
	streamOpens  atomic.Int64
	streamEvents atomic.Int64
}

func newLiveWorld(o options, out io.Writer) (*liveWorld, error) {
	secrets, err := filepath.Abs(filepath.Join(".load", "secrets"))
	if err != nil {
		return nil, err
	}
	lib, err := filepath.Abs(filepath.Join(".load", fmt.Sprintf("library-%ds", o.librarySeconds())))
	if err != nil {
		return nil, err
	}
	w := &liveWorld{
		o: o, out: out, secrets: secrets, libDir: lib,
		sim:  simclient.New(loadSimURL, &http.Client{Timeout: 2 * time.Minute}),
		recv: &http.Client{Timeout: 30 * time.Second},
	}
	w.env = append(os.Environ(),
		"MOTIF_LOAD_LIBRARY_DIR="+lib,
		"MOTIF_SERVER_IMAGE="+imageServer, "MOTIF_NODE_SIM_IMAGE="+imageNodeSim, "MOTIF_RECEIVER_IMAGE="+imageReceiver,
		"MOTIF_SECRETS_DIR="+secrets,
		"MOTIF_PUBLIC_ORIGIN="+loadOrigin, "MOTIF_LOAD_HTTPS_PORT="+loadHTTPSPort,
		"MOTIF_SIM_SERVER_FINGERPRINT=",
	)
	return w, nil
}

func (w *liveWorld) setEnv(k, v string) {
	w.env = append(w.env, k+"="+v)
}

// composeArgs are the arguments of `docker compose` for the load stack.
func composeArgs(extra ...string) []string {
	args := []string{"compose", "-p", loadProject,
		"-f", "deploy/compose/compose.yaml", "-f", "deploy/compose/compose.sim.yaml", "-f", "deploy/compose/compose.load.yaml",
		"--profile", "sim"}
	return append(args, extra...)
}

// run runs a program with the compose environment and returns its output;
// the error names the tail of the output.
func (w *liveWorld) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the programs of the load run: docker, go, git.
	cmd.Env = w.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		tail := stderr.Bytes()
		if len(tail) == 0 {
			tail = stdout.Bytes()
		}
		if len(tail) > 1500 {
			tail = tail[len(tail)-1500:]
		}
		return stdout.Bytes(), fmt.Errorf("%s %s: %w\n%s", name, args[0], err, tail)
	}
	return stdout.Bytes(), nil
}

func (w *liveWorld) Describe(ctx context.Context) map[string]any {
	env := map[string]any{}
	if out, err := w.run(ctx, "docker", "info", "--format", "{{json .}}"); err == nil {
		var info map[string]any
		if json.Unmarshal(out, &info) == nil {
			pick := map[string]any{}
			for _, k := range []string{"NCPU", "MemTotal", "OperatingSystem", "OSType", "Architecture", "KernelVersion", "ServerVersion"} {
				pick[k] = info[k]
			}
			env["docker"] = pick
		}
	} else {
		env["dockerError"] = err.Error()
	}
	if out, err := w.run(ctx, "git", "rev-parse", "HEAD"); err == nil {
		env["gitCommit"] = strings.TrimSpace(string(out))
	}
	if out, err := w.run(ctx, "git", "status", "--porcelain"); err == nil {
		env["gitDirty"] = len(bytes.TrimSpace(out)) > 0
	}
	return env
}

func (w *liveWorld) Up(ctx context.Context) error {
	for _, img := range []string{imageServer, imageAudio, imageNodeSim, imageReceiver} {
		if _, err := w.run(ctx, "docker", "image", "inspect", img); err != nil {
			return fmt.Errorf("image %s is missing (run it as `task load:run`, which builds the images): %w", img, err)
		}
	}
	if _, err := generateLibrary(ctx, w.libDir, w.o.librarySeconds(), w.out, nil); err != nil {
		return err
	}
	// Fresh secrets every run: the administrator is created on a fresh database.
	if err := os.RemoveAll(w.secrets); err != nil {
		return err
	}
	if out, err := w.run(ctx, "go", "run", "./deploy/stackinit", "-dir", w.secrets, "-kind", "staging"); err != nil {
		return fmt.Errorf("stackinit: %w (%s)", err, out)
	}
	cert, err := keys.ReadCertificate("control", filepath.Join(w.secrets, keys.ControlCertFile))
	if err != nil {
		return err
	}
	w.setEnv("MOTIF_SIM_SERVER_FINGERPRINT", keys.SPKIFingerprint(cert))

	fmt.Fprintln(w.out, "starting the stack")
	if _, err := w.run(ctx, "docker", composeArgs("up", "-d", "--wait", "--wait-timeout", "300")...); err != nil {
		return err
	}
	// FR-AUTH-001: the administrator comes from setup-admin on a terminal.
	if out, err := w.run(ctx, "go", append([]string{"run", "./deploy/stackadmin", "-dir", w.secrets, "-username", loadAdminUser, "-password", loadAdminPassword, "--", "docker"},
		composeArgs("exec", "server", "/motif-server", "setup-admin")...)...); err != nil {
		return fmt.Errorf("stackadmin: %w (%s)", err, out)
	}
	tr, err := w.transport()
	if err != nil {
		return err
	}
	w.counter = &httpCounter{base: tr, status: map[int]int{}, byOp: map[string]map[int]int{}}
	return w.waitReady(ctx)
}

// transport is an HTTPS transport that accepts only a server
// that belongs to the browser certificate of the secrets folder (keys.Presents, NFR-SEC-008).
func (w *liveWorld) transport() (*http.Transport, error) {
	cert, err := keys.ReadCertificate("browser", filepath.Join(w.secrets, keys.BrowserCertFile))
	if err != nil {
		return nil, err
	}
	return &http.Transport{
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true, // #nosec G402 -- the pin below replaces CA verification.
			VerifyConnection: func(cs tls.ConnectionState) error {
				if leaf := cs.PeerCertificates[0]; !keys.Presents(cert, leaf) {
					return fmt.Errorf("certificate %s does not belong to %s", keys.CertFingerprint(leaf), keys.CertFingerprint(cert))
				}
				return nil
			},
		},
	}, nil
}

func (w *liveWorld) waitReady(ctx context.Context) error {
	hc := &http.Client{Transport: w.counter.base, Timeout: 5 * time.Second}
	deadline := time.Now().Add(90 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, loadOrigin+"/api/v1/health/ready", nil)
		resp, err := hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("getReadiness never answered 200: %w", err)
		}
		if err := (clock.Real{}).Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
	for {
		if _, err := w.sim.List(ctx); err == nil {
			return nil
		} else if time.Now().After(deadline) {
			return fmt.Errorf("node-sim's control interface never answered: %w", err)
		}
		if err := (clock.Real{}).Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

func (w *liveWorld) Seed(ctx context.Context) (*seedResult, error) {
	return seedStack(ctx, seedConfig{
		Server: loadOrigin, HTTP: &http.Client{Transport: w.counter, Timeout: 2 * time.Minute},
		SimURL: loadSimURL, AdminUser: loadAdminUser, AdminPassword: loadAdminPassword, Out: w.out,
	})
}

func (w *liveWorld) Down(ctx context.Context) error {
	// By project name: it needs no file and no variable.
	_, err := w.run(ctx, "docker", "compose", "-p", loadProject, "down", "--volumes", "--remove-orphans")
	if err != nil {
		return err
	}
	return os.RemoveAll(w.secrets)
}

func (w *liveWorld) SaveLogs(ctx context.Context, dir string) error {
	out, err := w.run(ctx, "docker", "compose", "-p", loadProject, "logs", "--no-color", "--tail", "300")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "compose-logs-tail.txt"), out, 0o600)
}

func (w *liveWorld) HTTPReport() httpReport {
	r := w.counter.report()
	r.StreamOpens, r.StreamEvents = w.streamOpens.Load(), w.streamEvents.Load()
	return r
}

// ----------------------------------------------------------------- the sessions

func (w *liveWorld) StartSessions(ctx context.Context, res *seedResult, n int) (runPlan, error) {
	// The 20 accounts sign in; from here on every request is counted.
	w.counter.on.Store(true)
	accounts := map[string]*account{}
	all := append([]seededAccount{res.Admin}, res.Users...)
	for _, sa := range all {
		a, err := newAccount(w.counter, sa.Username, sa.Password)
		if err != nil {
			return runPlan{}, err
		}
		if err := a.login(ctx); err != nil {
			return runPlan{}, err
		}
		accounts[sa.Username] = a
	}
	w.admin = accounts[res.Admin.Username]
	fmt.Fprintf(w.out, "%d accounts signed in\n", len(accounts))

	// Activity of every account: an event stream and a read every 30 s.
	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w.stopLoad = cancel
	i := 0
	for _, sa := range all {
		a := accounts[sa.Username]
		w.loadWG.Add(2)
		go func() { defer w.loadWG.Done(); w.streamLoop(lctx, a) }()
		go func(delay time.Duration) { defer w.loadWG.Done(); w.readLoop(lctx, a, delay) }(time.Duration(i) * 1500 * time.Millisecond)
		i++
	}

	// The sessions: session i is user i on speaker group i, playing the file of tone i.
	for i := range n {
		ps := res.Sessions[i]
		owner := accounts[ps.User.Username]
		ls := &liveSession{
			name:  fmt.Sprintf("session-%d (%s on %s, %d Hz)", i+1, ps.User.Username, ps.Group.Name, ps.Tone),
			owner: owner, members: len(ps.Group.Speakers), tone: ps.Tone,
		}
		body := map[string]any{
			"target": map[string]any{"kind": "speakerGroup", "id": ps.Group.ID},
			"source": map[string]any{"kind": "file", "libraryId": res.LibraryID, "itemId": ps.File},
		}
		began := time.Now()
		status, raw, err := owner.do(ctx, http.MethodPost, "/playback/sessions", body)
		if err != nil {
			return runPlan{}, fmt.Errorf("start %s: %w", ls.name, err)
		}
		if status != http.StatusCreated {
			return runPlan{}, fmt.Errorf("start %s: answer %d: %s", ls.name, status, snippet(raw))
		}
		var doc struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || doc.ID == "" {
			return runPlan{}, fmt.Errorf("start %s: no session ID in %s", ls.name, snippet(raw))
		}
		ls.id = doc.ID
		w.mu.Lock()
		w.sessions = append(w.sessions, ls)
		w.mu.Unlock()
		fmt.Fprintf(w.out, "started %s with %d speakers in %s\n", ls.name, ls.members, time.Since(began).Round(time.Millisecond))
	}

	if err := w.waitAllPlaying(ctx); err != nil {
		fmt.Fprintf(w.out, "warning: %v\n", err) // the summary shows it
	}
	return w.resolveReceivers(ctx, res)
}

// waitAllPlaying waits until every session is playing with every member.
func (w *liveWorld) waitAllPlaying(ctx context.Context) error {
	deadline := time.Now().Add(loadPlayWithin)
	for {
		bad := ""
		for i, s := range w.snapshot() {
			st, err := w.readSession(ctx, i)
			if err != nil {
				st = SessionState{Err: err.Error()}
			}
			if !st.IsPlaying(s.members) {
				bad = s.name + ": " + st.Text()
				break
			}
		}
		if bad == "" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not every session plays after %s: %s", loadPlayWithin, bad)
		}
		if err := (clock.Real{}).Sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
}

func (w *liveWorld) snapshot() []*liveSession {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]*liveSession(nil), w.sessions...)
}

// resolveReceivers finds the media client of every member from its node, and
// waits until the software receiver holds it.
func (w *liveWorld) resolveReceivers(ctx context.Context, res *seedResult) (runPlan, error) {
	var plan runPlan
	deadline := time.Now().Add(time.Minute)
	for i, s := range w.snapshot() {
		plan.Sessions = append(plan.Sessions, sessionRef{Name: s.name, Receivers: s.members})
		for _, sp := range res.Sessions[i].Group.Speakers {
			var id string
			for {
				st, err := w.sim.Get(ctx, sp.SimID)
				if err == nil && st.LocalSession != nil && st.LocalSession.Transport.MediaClientID != "" && st.MediaReceiver != nil && st.MediaReceiver.Joined {
					id = st.LocalSession.Transport.MediaClientID
					break
				}
				if time.Now().After(deadline) {
					return plan, fmt.Errorf("%s: the receiver does not hold the media client of node %s within a minute", s.name, sp.SimID)
				}
				if err := (clock.Real{}).Sleep(ctx, time.Second); err != nil {
					return plan, err
				}
			}
			s.hosts = append(s.hosts, id)
			plan.Receivers = append(plan.Receivers, receiverRef{Name: sp.Name, Session: i, HostID: id, WantHz: float64(s.tone)})
		}
	}
	fmt.Fprintf(w.out, "%d sessions play on %d receivers\n", len(plan.Sessions), len(plan.Receivers))
	return plan, nil
}

// readSession reads session idx as its owner.
func (w *liveWorld) readSession(ctx context.Context, idx int) (SessionState, error) {
	w.mu.Lock()
	if idx >= len(w.sessions) {
		w.mu.Unlock()
		return SessionState{}, fmt.Errorf("no session %d", idx)
	}
	s := w.sessions[idx]
	w.mu.Unlock()
	status, raw, err := s.owner.do(ctx, http.MethodGet, "/playback/sessions/"+s.id, nil)
	if err != nil {
		return SessionState{}, err
	}
	if status != http.StatusOK {
		return SessionState{Err: fmt.Sprintf("answer %d", status)}, nil
	}
	var doc struct {
		Lifecycle    string `json:"lifecycle"`
		SourceStatus string `json:"sourceStatus"`
		Members      []struct {
			Status string `json:"status"`
		} `json:"members"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return SessionState{}, fmt.Errorf("session answer: %w", err)
	}
	st := SessionState{Lifecycle: doc.Lifecycle, SourceStatus: doc.SourceStatus, Members: len(doc.Members)}
	for _, m := range doc.Members {
		if m.Status == "playing" {
			st.Playing++
		}
	}
	return st, nil
}

func (w *liveWorld) StopSessions(ctx context.Context) error {
	if w.stopLoad != nil {
		w.stopLoad()
		w.loadWG.Wait()
	}
	var errs []error
	for _, s := range w.snapshot() {
		status, raw, err := s.owner.do(ctx, http.MethodPost, "/playback/sessions/"+s.id+"/stop", nil)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("stop %s: %w", s.name, err))
		case status != http.StatusOK:
			errs = append(errs, fmt.Errorf("stop %s: answer %d: %s", s.name, status, snippet(raw)))
		}
	}
	return errors.Join(errs...)
}

// readLoop is the account's reading: the session list, and its own session.
func (w *liveWorld) readLoop(ctx context.Context, a *account, delay time.Duration) {
	if (clock.Real{}).Sleep(ctx, delay) != nil {
		return
	}
	for {
		_, _, _ = a.do(ctx, http.MethodGet, "/playback/sessions", nil)
		for _, s := range w.snapshot() {
			if s.owner == a {
				_, _, _ = a.do(ctx, http.MethodGet, "/playback/sessions/"+s.id, nil)
			}
		}
		if (clock.Real{}).Sleep(ctx, loadReadEvery) != nil {
			return
		}
	}
}

// streamLoop keeps the account's event stream open (streamEvents), reopening
// it with Last-Event-ID when it ends.
func (w *liveWorld) streamLoop(ctx context.Context, a *account) {
	lastID := ""
	for ctx.Err() == nil {
		// A refused or dropped stream shows in the status counts; try again soon.
		_, _ = a.stream(ctx, &lastID, func() { w.streamEvents.Add(1) }, func() { w.streamOpens.Add(1) })
		if (clock.Real{}).Sleep(ctx, 3*time.Second) != nil {
			return
		}
	}
}

// ------------------------------------------------------------- end-of-run checks

func (w *liveWorld) EndChecks(ctx context.Context, res *seedResult) (speaker33, account21 Outcome) {
	return w.adoptSpare(ctx, res), w.createAccount21(ctx)
}

// adoptSpare adopts the 33rd node as the 33rd speaker (NFR-SYS-003: at least 32 speakers must work; none may be refused at 33).
func (w *liveWorld) adoptSpare(ctx context.Context, res *seedResult) Outcome {
	fail := func(status int, format string, a ...any) Outcome {
		return Outcome{Status: status, Detail: fmt.Sprintf(format, a...), At: time.Now()}
	}
	st, err := w.sim.Wait(ctx, res.Spare.SimID, simclient.StatePairingCode, 2*time.Minute)
	if err != nil || st.PairingCode == nil {
		return fail(0, "the spare node shows no pairing code: %v", err)
	}
	status, raw, err := w.admin.do(ctx, http.MethodGet, "/pending-speakers", nil)
	if err != nil || status != http.StatusOK {
		return fail(status, "list pending speakers: %v %s", err, snippet(raw))
	}
	var list struct {
		Items []struct {
			ID           string `json:"id"`
			NodeIdentity string `json:"nodeIdentity"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return fail(status, "pending speakers: %v", err)
	}
	id := ""
	for _, it := range list.Items {
		if it.NodeIdentity == st.Identity {
			id = it.ID
		}
	}
	if id == "" {
		return fail(status, "the spare node is not among the pending speakers")
	}
	at := time.Now()
	status, raw, err = w.admin.do(ctx, http.MethodPost, "/pending-speakers/"+id+"/adopt", map[string]any{"name": "load-speaker-33", "pairingCode": st.PairingCode.Code})
	if err != nil {
		return Outcome{Detail: err.Error(), At: at}
	}
	o := Outcome{Accepted: status == http.StatusOK, Status: status, At: at}
	if !o.Accepted {
		o.Detail = snippet(raw)
	}
	return o
}

// createAccount21 invites and signs up a 21st account.
func (w *liveWorld) createAccount21(ctx context.Context) Outcome {
	at := time.Now()
	status, raw, err := w.admin.do(ctx, http.MethodPost, "/invitations", nil)
	if err != nil {
		return Outcome{Detail: err.Error(), At: at}
	}
	if status != http.StatusCreated {
		return Outcome{Status: status, Detail: "createInvitation: " + snippet(raw), At: at}
	}
	var inv struct {
		Link string `json:"link"`
	}
	if err := json.Unmarshal(raw, &inv); err != nil {
		return Outcome{Status: status, Detail: err.Error(), At: at}
	}
	token, err := appclient.LinkToken(inv.Link)
	if err != nil {
		return Outcome{Status: status, Detail: err.Error(), At: at}
	}
	anon, err := newAccount(w.counter, "load-user-20", seedPassword)
	if err != nil {
		return Outcome{Detail: err.Error(), At: at}
	}
	status, raw, err = anon.once(ctx, http.MethodPost, "/auth/signup", map[string]any{"token": token, "username": "load-user-20", "password": seedPassword})
	if err != nil {
		return Outcome{Detail: err.Error(), At: at}
	}
	o := Outcome{Accepted: status == http.StatusCreated, Status: status, At: at}
	if !o.Accepted {
		o.Detail = "signup: " + snippet(raw)
	}
	return o
}

func snippet(b []byte) string {
	b = bytes.TrimSpace(b)
	if len(b) > 300 {
		b = b[:300]
	}
	return string(b)
}

// ---------------------------------------------------------------------- probe

func (w *liveWorld) Probe() probe { return liveProbe{w} }

type liveProbe struct{ w *liveWorld }

func (p liveProbe) Stats(ctx context.Context) ([]DockerStat, error) {
	// Every running container: the sampling loop tells the project's own from
	// the others by the name prefix (host contention), in one call.
	out, err := p.w.run(ctx, "docker", "stats", "--no-stream", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	return ParseDockerStats(out, loadProject)
}

// Clients runs Server.GetStatus inside the audio container: Snapserver's
// control port 1780 is never published and the image has no curl, so bash
// opens the socket as the health check does.
func (p liveProbe) Clients(ctx context.Context) ([]SnapClient, error) {
	req := `{"id":1,"jsonrpc":"2.0","method":"Server.GetStatus"}`
	script := fmt.Sprintf(`exec 3<>/dev/tcp/127.0.0.1/1780; printf 'POST /jsonrpc HTTP/1.0\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s' >&3; cat <&3`, len(req), req)
	out, err := p.w.run(ctx, "docker", "exec", loadProject+"-audio-1", "bash", "-c", script)
	if err != nil {
		return nil, err
	}
	return ParseGetStatus(out)
}

func (p liveProbe) receiver(ctx context.Context, method, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, loadReceiverURL+path, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := p.w.recv.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

// Capture reads the whole capture; Truncate then empties it. Limit (D-5, kept
// on purpose): bytes snapclient appends between the GET and the DELETE are
// lost, at most one round-trip of audio (some ms) per 10 s and receiver. Reading
// by offset would not remove it: the 512 MiB tmpfs forces a truncation about
// every minute anyway, and truncating a file snapclient appends to cannot be
// made atomic from outside. A lost stretch shows as a splice, never as zeros,
// so it cannot create a gap; it can only hide one that fell into it.
func (p liveProbe) Capture(ctx context.Context, hostID string) ([]byte, error) {
	status, body, err := p.receiver(ctx, http.MethodGet, "/captures/"+hostID)
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusNotFound:
		return nil, nil
	case status != http.StatusOK:
		return nil, fmt.Errorf("receiver answered %d", status)
	}
	return body, nil
}

func (p liveProbe) Truncate(ctx context.Context, hostID string) error {
	status, _, err := p.receiver(ctx, http.MethodDelete, "/captures/"+hostID)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusNotFound {
		return fmt.Errorf("receiver answered %d", status)
	}
	return nil
}

func (p liveProbe) ReceiverLog(ctx context.Context, since, until time.Time) ([]string, error) {
	cmd := exec.CommandContext(ctx, "docker", "logs", "--since", since.UTC().Format(time.RFC3339Nano), "--until", until.UTC().Format(time.RFC3339Nano), loadProject+"-receiver-1") //nolint:gosec // fixed program; the times are formatted here.
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf // snapclient logs to stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("docker logs: %w", err)
	}
	var lines []string
	for _, l := range strings.Split(buf.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

func (p liveProbe) Session(ctx context.Context, idx int) (SessionState, error) {
	return p.w.readSession(ctx, idx)
}

// ----------------------------------------------------------------- HTTP counting

var uuidSegment = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// opKey names a request by method and path with the IDs replaced.
func opKey(method, path string) string {
	path = strings.TrimPrefix(path, "/api/v1")
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if uuidSegment.MatchString(p) {
			parts[i] = "{id}"
		}
	}
	return method + " " + strings.Join(parts, "/")
}

// httpCounter counts the status of every response, per operation, while on.
// A request that failed on the network counts as status 0, unless the run
// itself cancelled it.
type httpCounter struct {
	base http.RoundTripper
	on   atomic.Bool

	mu          sync.Mutex
	status      map[int]int
	byOp        map[string]map[int]int
	firstAt     time.Time
	firstStatus int
}

func (c *httpCounter) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(req)
	if !c.on.Load() {
		return resp, err
	}
	code := 0
	if err == nil {
		code = resp.StatusCode
	} else if req.Context().Err() != nil {
		return resp, err
	}
	key := opKey(req.Method, req.URL.Path)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status[code]++
	if c.byOp[key] == nil {
		c.byOp[key] = map[int]int{}
	}
	c.byOp[key][code]++
	if (code == 0 || code == http.StatusTooManyRequests || code >= 500) && c.firstAt.IsZero() { // 0: no answer at all
		c.firstAt, c.firstStatus = time.Now(), code
	}
	return resp, err
}

func (c *httpCounter) report() httpReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := httpReport{Status: map[int]int{}, ByOperation: map[string]map[int]int{}, FirstErrorAt: c.firstAt, FirstErrorCode: c.firstStatus}
	for k, v := range c.status {
		r.Status[k] = v
	}
	for op, m := range c.byOp {
		r.ByOperation[op] = map[int]int{}
		for k, v := range m {
			r.ByOperation[op][k] = v
		}
	}
	return r
}

// -------------------------------------------------------------------- accounts

// account is one signed-in user of the run. Its requests carry the Origin
// header and the session cookies (a jar); an expired access token is refreshed
// once for all requests of the account.
type account struct {
	name, password string
	hc, sse        *http.Client

	mu  sync.Mutex // serialises refreshes: a parallel refresh would end the session
	gen int
}

func newAccount(rt http.RoundTripper, name, password string) (*account, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &account{
		name: name, password: password,
		hc:  &http.Client{Transport: rt, Jar: jar, Timeout: 30 * time.Second},
		sse: &http.Client{Transport: rt, Jar: jar},
	}, nil
}

func (a *account) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, loadOrigin+"/api/v1"+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Origin", loadOrigin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// once sends one request and reads the whole answer.
func (a *account) once(ctx context.Context, method, path string, body any) (int, []byte, error) {
	req, err := a.newRequest(ctx, method, path, body)
	if err != nil {
		return 0, nil, err
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, raw, err
}

func (a *account) login(ctx context.Context) error {
	status, raw, err := a.once(ctx, http.MethodPost, "/auth/login", map[string]any{"username": a.name, "password": a.password})
	if err != nil {
		return fmt.Errorf("sign in %s: %w", a.name, err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("sign in %s: answer %d: %s", a.name, status, snippet(raw))
	}
	return nil
}

func (a *account) generation() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.gen
}

// refresh rotates the session credentials unless another request did already.
func (a *account) refresh(ctx context.Context, seen int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gen != seen {
		return nil
	}
	status, raw, err := a.once(ctx, http.MethodPost, "/auth/refresh", nil)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("refresh answered %d: %s", status, snippet(raw))
	}
	a.gen++
	return nil
}

// do sends a request; a 401 (an expired access token) is answered with one refresh and one retry.
func (a *account) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	gen := a.generation()
	status, raw, err := a.once(ctx, method, path, body)
	if err != nil || status != http.StatusUnauthorized {
		return status, raw, err
	}
	if rerr := a.refresh(ctx, gen); rerr != nil {
		return status, raw, nil
	}
	return a.once(ctx, method, path, body)
}

// stream opens the event stream and reads it until it ends; it reports each
// opening and each event. lastID carries Last-Event-ID across openings.
func (a *account) stream(ctx context.Context, lastID *string, onEvent, onOpen func()) (int, error) {
	gen := a.generation()
	req, err := a.newRequest(ctx, http.MethodGet, "/events", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if *lastID != "" {
		req.Header.Set("Last-Event-ID", *lastID)
	}
	resp, err := a.sse.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		_ = a.refresh(ctx, gen)
		return resp.StatusCode, nil
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	onOpen()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id:"):
			*lastID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			onEvent()
		}
	}
	return resp.StatusCode, sc.Err()
}
