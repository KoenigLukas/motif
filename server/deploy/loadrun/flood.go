package main

// The flood phase of the load run (FEAT-047.5): clients the server never
// issued, and idle connections, on the media port 1704 while the legitimate
// receivers keep playing (CON-AUDIO-001, ADR 0069: no admission at TCP level;
// an unknown client is parked on the lobby and hears silence; its record is
// deleted on reconcile once it is gone).

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
)

const (
	// The planned size of the phase (FEAT-047): 100 random-ID snapclients and
	// 500 idle connections.
	floodClients = 100
	floodIdle    = 500
	// floodSettle is how long the records of unknown clients may take to
	// disappear after the clients are stopped.
	floodSettle      = 30 * time.Second
	floodSettlePoll  = 2 * time.Second
	floodTruncateGap = 2 * time.Second
	floodLobby       = "lobby"
)

// floodStart is what starting the flood reached; it may be less than planned.
type floodStart struct {
	Clients int    // snapclients started
	Idle    int    // idle connections established
	Note    string // what was scaled down or failed, for the summary
}

// flooder is the part of the world that creates the flood. The live world
// implements it; a world that does not has no flood phase.
type flooder interface {
	StartFlood(ctx context.Context, clients, idle int, hold time.Duration) (floodStart, error)
	StopFlood(ctx context.Context) error
}

// floodConfig is what the phase needs from the run.
type floodConfig struct {
	Duration       time.Duration
	Interval       time.Duration
	Clients, Idle  int
	Dir            string // run directory
	Project        string
	Receivers      []receiverRef
	Canary         *vmCanary // optional; the VM-stall columns of flood-samples.csv
	Sessions       []sessionRef
	MinToneWindows int
	Events         io.Writer
	Console        io.Writer
	Main           []ServiceStats // the main run, for CPU before
}

// unknownWatch wraps the probe: every GetStatus reading is split into the
// clients the server issued and the others, which are the flood's.
type unknownWatch struct {
	probe
	issued map[string]bool
	log    io.Writer // flood-clients.csv

	mu           sync.Mutex
	seen         map[string]bool
	seenMax      int
	connectedMax int
	notLobby     map[string]string // unknown ID to a stream other than the lobby
	rows         int
}

func newUnknownWatch(p probe, issued map[string]bool, log io.Writer) *unknownWatch {
	if log == nil {
		log = io.Discard
	}
	w := &unknownWatch{probe: p, issued: issued, log: log, seen: map[string]bool{}, notLobby: map[string]string{}}
	fmt.Fprintln(log, "time,issued_listed,unknown_listed,unknown_connected")
	return w
}

func (w *unknownWatch) Clients(ctx context.Context) ([]SnapClient, error) {
	cs, err := w.probe.Clients(ctx)
	if err != nil {
		return cs, err
	}
	w.observe(time.Now(), cs)
	return cs, nil
}

func (w *unknownWatch) observe(at time.Time, cs []SnapClient) {
	w.mu.Lock()
	defer w.mu.Unlock()
	issued, unknown, connected := 0, 0, 0
	for _, c := range cs {
		if w.issued[c.ID] {
			issued++
			continue
		}
		unknown++
		w.seen[c.ID] = true
		if c.Connected {
			connected++
			if c.StreamID != floodLobby {
				w.notLobby[c.ID] = c.StreamID
			}
		}
	}
	w.seenMax = max(w.seenMax, unknown)
	w.connectedMax = max(w.connectedMax, connected)
	w.rows++
	fmt.Fprintf(w.log, "%s,%d,%d,%d\n", at.UTC().Format(time.RFC3339), issued, unknown, connected)
}

func (w *unknownWatch) unknownIn(cs []SnapClient) int {
	n := 0
	for _, c := range cs {
		if !w.issued[c.ID] {
			n++
		}
	}
	return n
}

// floodObservation is everything the phase saw; buildFloodResult turns it
// into the FloodResult.
type floodObservation struct {
	Duration       time.Duration
	Planned        [2]int // clients, idle
	Started        floodStart
	StartErr       error
	UnknownSeenMax int
	UnknownConnMax int
	NotLobby       map[string]string
	RecordsLeft    int
	SettleReadErr  error
	Receivers      []ReceiverResult
	Sessions       []SessionResult
	SessionsAtEnd  []SessionState
	SessionsWanted []int
	HTTPErrors     int
	MainServiceCPU map[string]float64 // mean CPU of the main run by service
	FloodServices  []ServiceStats
	FloodSamples   int
}

// buildFloodResult decides what the phase found. It does not decide pass or
// fail; the target in BuildSummary does.
func buildFloodResult(o floodObservation) FloodResult {
	r := FloodResult{
		Receivers:       len(o.Receivers),
		DurationSeconds: o.Duration.Seconds(),
		RandomClients:   o.Started.Clients, IdleConnections: o.Started.Idle,
		PlannedClients: o.Planned[0], PlannedIdle: o.Planned[1],
		UnknownSeenMax: o.UnknownSeenMax, UnknownConnectedMax: o.UnknownConnMax,
		AllOnLobby:  len(o.NotLobby) == 0,
		RecordsLeft: o.RecordsLeft,
		HTTPErrors:  o.HTTPErrors, Samples: o.FloodSamples,
	}
	for _, rc := range o.Receivers {
		r.GapsDuringFlood += len(rc.Gaps)
		r.ShortfallsDuringFlood += len(rc.Shortfalls)
		if !rc.ToneOK {
			r.WrongToneDuringFlood++
		}
	}
	// Sessions: every flood sample saw them playing and the check after the stop does too.
	r.SessionsStayedPlaying = len(o.Sessions) > 0
	for _, s := range o.Sessions {
		if s.Samples == 0 || s.PlayingSamples != s.Samples {
			r.SessionsStayedPlaying = false
		}
	}
	r.SessionsPlayingAtEnd = len(o.SessionsAtEnd) > 0
	for i, st := range o.SessionsAtEnd {
		if i >= len(o.SessionsWanted) || !st.IsPlaying(o.SessionsWanted[i]) {
			r.SessionsPlayingAtEnd = false
		}
	}
	r.SessionsStayedPlaying = r.SessionsStayedPlaying && r.SessionsPlayingAtEnd
	for _, s := range o.FloodServices {
		switch s.Service {
		case "server":
			r.ServerCPUMean, r.ServerCPUMax = s.CPUMean, s.CPUMax
		case "audio":
			r.AudioCPUMean, r.AudioCPUMax = s.CPUMean, s.CPUMax
		}
	}
	r.ServerCPUBeforeMean, r.AudioCPUBeforeMean = o.MainServiceCPU["server"], o.MainServiceCPU["audio"]

	var notes []string
	if o.Started.Note != "" {
		notes = append(notes, o.Started.Note)
	}
	if o.StartErr != nil {
		notes = append(notes, "start failed: "+o.StartErr.Error())
	}
	if o.Started.Clients < o.Planned[0] || o.Started.Idle < o.Planned[1] {
		notes = append(notes, fmt.Sprintf("scaled down: %d of %d clients and %d of %d idle connections reached", o.Started.Clients, o.Planned[0], o.Started.Idle, o.Planned[1]))
	}
	if len(o.NotLobby) > 0 {
		ids := make([]string, 0, len(o.NotLobby))
		for id := range o.NotLobby {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		if len(ids) > 3 {
			ids = ids[:3]
		}
		var ex []string
		for _, id := range ids {
			ex = append(ex, fmt.Sprintf("%s on %q", id[:min(8, len(id))], o.NotLobby[id]))
		}
		notes = append(notes, fmt.Sprintf("%d unknown clients not on the lobby, for example %s", len(o.NotLobby), strings.Join(ex, ", ")))
	}
	if o.SettleReadErr != nil {
		notes = append(notes, "GetStatus after the stop: "+o.SettleReadErr.Error())
	}
	for i, st := range o.SessionsAtEnd {
		if i < len(o.SessionsWanted) && !st.IsPlaying(o.SessionsWanted[i]) {
			notes = append(notes, fmt.Sprintf("after the stop session %d: %s", i+1, st.Text()))
		}
	}
	r.Notes = strings.Join(notes, "; ")
	return r
}

func meanCPU(ss []ServiceStats) map[string]float64 {
	m := map[string]float64{}
	for _, s := range ss {
		m[s.Service] = s.CPUMean
	}
	return m
}

func httpErrorCount(r httpReport) int {
	n := 0
	for code, c := range r.Status {
		if code == 0 || code == http.StatusTooManyRequests || code >= 500 { // 0: no answer
			n += c
		}
	}
	return n
}

// runFlood runs the phase: it starts the flood, samples for the duration with
// a loop of its own (the main run is already summarised), stops the flood and
// waits for the records of unknown clients to go.
func runFlood(ctx context.Context, f flooder, clk clock.Clock, p probe, cfg floodConfig, report func() httpReport) (FloodResult, error) {
	console := cfg.Console
	if console == nil {
		console = io.Discard
	}
	issued := map[string]bool{}
	if cs, err := p.Clients(ctx); err == nil {
		for _, c := range cs {
			issued[c.ID] = true
		}
	}
	for _, r := range cfg.Receivers {
		issued[r.HostID] = true
	}

	openCSV := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(cfg.Dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- the run directory.
	}
	var files []*os.File
	defer func() {
		for _, fl := range files {
			_ = fl.Close()
		}
	}()
	var outs [3]io.Writer
	for i, n := range []string{"flood-samples.csv", "flood-receivers.csv", "flood-clients.csv"} {
		fl, err := openCSV(n)
		if err != nil {
			return FloodResult{}, err
		}
		files = append(files, fl)
		outs[i] = fl
	}
	watch := newUnknownWatch(p, issued, outs[2])
	loop := newSampleLoop(sampleConfig{
		Project: cfg.Project, Receivers: cfg.Receivers, Sessions: cfg.Sessions,
		Interval: cfg.Interval, MinToneWindows: cfg.MinToneWindows, Canary: cfg.Canary,
	}, clk, watch, sampleOutput{Samples: outs[0], Receivers: outs[1], Events: cfg.Events, Console: console})

	obs := floodObservation{Duration: cfg.Duration, Planned: [2]int{cfg.Clients, cfg.Idle}, MainServiceCPU: meanCPU(cfg.Main)}
	errsBefore := httpErrorCount(report())

	loop.Event(clk.Now(), "flood-start", fmt.Sprintf("%d random-ID clients and %d idle connections on 1704", cfg.Clients, cfg.Idle))
	stopped := false
	stop := func() error {
		if stopped {
			return nil
		}
		stopped = true
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		return f.StopFlood(bg)
	}
	defer func() { _ = stop() }()

	st, err := f.StartFlood(ctx, cfg.Clients, cfg.Idle, cfg.Duration+floodSettle+5*time.Minute)
	obs.Started, obs.StartErr = st, err
	loop.Event(clk.Now(), "flood-started", fmt.Sprintf("%d clients, %d idle connections %s", st.Clients, st.Idle, st.Note))

	var runErr error
	if err == nil {
		runErr = loop.Run(ctx, cfg.Duration)
	}
	loop.Finish(false) // the sessions still play: a zero run open at the last sample is a gap
	services, receivers, sessions, _ := loop.Results()
	obs.FloodServices, obs.Receivers, obs.Sessions, obs.FloodSamples = services, receivers, sessions, loop.samples
	obs.HTTPErrors = httpErrorCount(report()) - errsBefore

	// Stop the flood and see that the server cleans up behind it.
	loop.Event(clk.Now(), "flood-stop", "stopping the clients and closing the idle connections")
	if serr := stop(); serr != nil {
		loop.Event(clk.Now(), "flood-stop-error", serr.Error())
	}
	deadline := clk.Now().Add(floodSettle)
	for {
		cs, cerr := p.Clients(ctx)
		obs.SettleReadErr = cerr
		if cerr == nil {
			obs.RecordsLeft = watch.unknownIn(cs)
			watch.observe(clk.Now(), cs)
			if obs.RecordsLeft == 0 {
				break
			}
		}
		if !clk.Now().Before(deadline) || ctx.Err() != nil {
			break
		}
		if werr := clk.Sleep(ctx, floodSettlePoll); werr != nil {
			break
		}
	}
	for i := range cfg.Sessions {
		s, serr := p.Session(ctx, i)
		if serr != nil {
			s = SessionState{Err: serr.Error()}
		}
		obs.SessionsAtEnd = append(obs.SessionsAtEnd, s)
		obs.SessionsWanted = append(obs.SessionsWanted, cfg.Sessions[i].Receivers)
	}
	watch.mu.Lock()
	obs.UnknownSeenMax, obs.UnknownConnMax = watch.seenMax, watch.connectedMax
	obs.NotLobby = watch.notLobby
	watch.mu.Unlock()

	res := buildFloodResult(obs)
	loop.Event(clk.Now(), "flood-end", fmt.Sprintf("unknown seen max %d, left after stop %d, gaps %d", res.UnknownSeenMax, res.RecordsLeft, res.GapsDuringFlood))
	return res, runErr
}

// ------------------------------------------------------------------- live part

// floodState is what the live world holds of a running flood.
type floodState struct {
	ids       []string
	idle      *exec.Cmd
	idleIn    io.WriteCloser
	idleDone  chan struct{}
	cancelAll context.CancelFunc
	wg        sync.WaitGroup
}

// StartFlood starts the random-ID snapclients in the receiver container and
// holds the idle connections from inside the audio container, as the contact
// test did.
func (w *liveWorld) StartFlood(ctx context.Context, clients, idle int, hold time.Duration) (floodStart, error) {
	var st floodStart
	var notes []string
	fs := &floodState{}
	w.flood = fs
	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	fs.cancelAll = cancel

	// The clients, ten requests at a time.
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	for range clients {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return st, err
		}
		id := hex.EncodeToString(b)
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			body, _ := json.Marshal(map[string]any{"hostId": id, "host": "audio", "port": 1704})
			code, out, err := w.recvDo(ctx, http.MethodPost, "/clients", body)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				firstErr = orErr(firstErr, err)
			case code != http.StatusCreated:
				firstErr = orErr(firstErr, fmt.Errorf("receiver answered %d %s", code, snippet(out)))
			default:
				fs.ids = append(fs.ids, id)
			}
		}()
	}
	wg.Wait()
	st.Clients = len(fs.ids)
	if firstErr != nil {
		notes = append(notes, fmt.Sprintf("%d of %d clients not started: %v", clients-st.Clients, clients, firstErr))
	}

	// Their captures are truncated every 2 s: 100 clients write 19 MB/s into a 512 MiB tmpfs.
	fs.wg.Add(1)
	go func() {
		defer fs.wg.Done()
		t := time.NewTicker(floodTruncateGap)
		defer t.Stop()
		for {
			select {
			case <-bg.Done():
				return
			case <-t.C:
				fs.truncateAll(bg, w)
			}
		}
	}()

	// The idle connections; bash holds them until its stdin closes.
	if idle > 0 {
		script := fmt.Sprintf(`ulimit -n 4096 2>/dev/null; n=0; for i in $(seq 10 %d); do eval "exec $i<>/dev/tcp/127.0.0.1/1704" 2>/dev/null || break; n=$((n+1)); done; `+
			`echo opened $n; sleep 2; awk '$2 ~ /^0100007F:06A8$/ && $4=="01"' /proc/net/tcp | wc -l; read -t %d _`, 9+idle, int(hold.Seconds()))
		// Not tied to bg: StopFlood ends it by closing its stdin, then kills it after 15 s.
		cmd := exec.Command("docker", "exec", "-i", loadProject+"-audio-1", "bash", "-c", script) //nolint:gosec // fixed program, the script is built here from numbers.
		cmd.Env = w.env
		in, err := cmd.StdinPipe()
		if err != nil {
			return st, err
		}
		outPipe, err := cmd.StdoutPipe()
		if err != nil {
			return st, err
		}
		if err := cmd.Start(); err != nil {
			notes = append(notes, "idle connections not started: "+err.Error())
		} else {
			fs.idle, fs.idleIn, fs.idleDone = cmd, in, make(chan struct{})
			lines := make(chan string, 4)
			go func() {
				defer close(lines)
				buf := make([]byte, 0, 256)
				tmp := make([]byte, 128)
				for {
					n, rerr := outPipe.Read(tmp)
					buf = append(buf, tmp[:n]...)
					for {
						i := bytes.IndexByte(buf, '\n')
						if i < 0 {
							break
						}
						lines <- strings.TrimSpace(string(buf[:i]))
						buf = buf[i+1:]
					}
					if rerr != nil {
						return
					}
				}
			}()
			var opened, established int
			deadline := time.After(60 * time.Second)
		read:
			for got := 0; got < 2; got++ {
				select {
				case l, ok := <-lines:
					if !ok {
						break read
					}
					if got == 0 {
						_, _ = fmt.Sscanf(l, "opened %d", &opened)
					} else {
						_, _ = fmt.Sscanf(l, "%d", &established)
					}
				case <-deadline:
					break read
				}
			}
			go func() { _ = cmd.Wait(); close(fs.idleDone) }()
			st.Idle = established
			if opened < idle || established < idle {
				notes = append(notes, fmt.Sprintf("idle connections: %d opened and %d established of %d", opened, established, idle))
			}
		}
	}
	st.Note = strings.Join(notes, "; ")
	if st.Clients == 0 && clients > 0 {
		return st, fmt.Errorf("no client started: %w", firstErr)
	}
	return st, nil
}

func orErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (fs *floodState) truncateAll(ctx context.Context, w *liveWorld) {
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	for _, id := range fs.ids {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			_, _, _ = w.recvDo(ctx, http.MethodDelete, "/captures/"+id, nil)
		}()
	}
	wg.Wait()
}

// StopFlood closes the idle connections and stops the snapclients.
func (w *liveWorld) StopFlood(ctx context.Context) error {
	fs := w.flood
	if fs == nil {
		return nil
	}
	fs.cancelAll()
	fs.wg.Wait()
	var errs []string
	if fs.idle != nil {
		_ = fs.idleIn.Close()
		select {
		case <-fs.idleDone:
		case <-time.After(15 * time.Second):
			if fs.idle.Process != nil {
				_ = fs.idle.Process.Kill()
			}
			errs = append(errs, "the idle-connection holder did not end by itself")
		}
	}
	var mu sync.Mutex
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	for _, id := range fs.ids {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			code, _, err := w.recvDo(ctx, http.MethodDelete, "/clients/"+id, nil)
			if err != nil || (code != http.StatusNoContent && code != http.StatusNotFound) {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("stop %s: %d %v", id[:8], code, err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	// The captures of the flood clients are not needed any more.
	for _, id := range fs.ids {
		_, _, _ = w.recvDo(ctx, http.MethodDelete, "/captures/"+id, nil)
	}
	fs.ids = nil
	w.flood = nil
	if len(errs) > 0 {
		if len(errs) > 3 {
			errs = append(errs[:3], fmt.Sprintf("and %d more", len(errs)-3))
		}
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// recvDo is a request to the receiver's control API.
func (w *liveWorld) recvDo(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, loadReceiverURL+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := w.recv.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	return resp.StatusCode, out, err
}
