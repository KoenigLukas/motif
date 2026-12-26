package main

// The sampling loop of the load run (FEAT-047.4). Every interval (10 s) it
// reads what the stack shows: `docker stats` of every service, the clients
// Snapserver counts as connected, the state of each session, each software
// receiver's capture (analysed, then truncated) and the new snapclient log
// lines. It keeps the aggregates the summary needs and appends rows to
// samples.csv, receivers.csv and events.jsonl. The loop touches the world only
// through probe and clock, so tests run it on a fake clock.

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
)

// SessionState is one reading of a session.
type SessionState struct {
	Lifecycle    string
	SourceStatus string
	Members      int // members listed
	Playing      int // of which `playing`
	Err          string
}

// IsPlaying reports an active session whose source is connected and whose
// `want` members all play.
func (s SessionState) IsPlaying(want int) bool {
	return s.Err == "" && s.Lifecycle == "active" && s.SourceStatus == "connected" && s.Members == want && s.Playing == want
}

// Text is the state as one phrase for the summary.
func (s SessionState) Text() string {
	if s.Err != "" {
		return "read failed: " + s.Err
	}
	return fmt.Sprintf("%s, source %s, %d of %d members playing", s.Lifecycle, s.SourceStatus, s.Playing, s.Members)
}

// probe is everything the loop reads from the stack.
type probe interface {
	// Stats is `docker stats --no-stream` of every running container on the
	// Docker host: the project's own and the others (host contention).
	Stats(ctx context.Context) ([]DockerStat, error)
	// Clients is Snapserver's `Server.GetStatus` client list.
	Clients(ctx context.Context) ([]SnapClient, error)
	// Capture is the receiver's capture of a media client; nil when it has none.
	Capture(ctx context.Context, hostID string) ([]byte, error)
	// Truncate empties that capture.
	Truncate(ctx context.Context, hostID string) error
	// ReceiverLog is the receiver container's log between the two times.
	ReceiverLog(ctx context.Context, since, until time.Time) ([]string, error)
	// Session reads session number idx (0-based) as its owner.
	Session(ctx context.Context, idx int) (SessionState, error)
}

// receiverRef is one software receiver (one snapclient) of the run.
type receiverRef struct {
	Name    string  // the speaker's name
	Session int     // index into the sessions
	HostID  string  // the media client ID
	WantHz  float64 // the tone of its session
}

// sessionRef is one session of the run.
type sessionRef struct {
	Name      string
	Receivers int // members that must play
}

type sampleConfig struct {
	Project        string
	Receivers      []receiverRef
	Sessions       []sessionRef
	Interval       time.Duration
	MinToneWindows int
	// Phases is a diagnostic (FEAT-047.6): the run is cut into len(Phases)
	// equal parts, each sampled in the named mode. Empty: always modeFull.
	Phases []string
	// Canary, if set, adds the VM-stall columns to samples.csv (FEAT-047.8).
	Canary *vmCanary
}

// hostContentionEventPct is the sum of the other containers' CPU above which
// a sample records the top three of them in events.jsonl.
const hostContentionEventPct = 50

// What a sample reads. Only modeFull is a measurement of the stack; the
// others take parts of the reading away to see whether the reading itself
// disturbs the audio.
const (
	modeFull     = "full"     // everything
	modeCaptures = "captures" // only the captures (no docker stats, exec, session reads, logs)
	modeNone     = "none"     // nothing: the captures grow until the next full sample
)

// phaseMode is the mode of the sample at offset into a run of length d.
func (c sampleConfig) phaseMode(offset, d time.Duration) string {
	n := len(c.Phases)
	if n == 0 || d <= 0 {
		return modeFull
	}
	i := int(int64(n) * int64(offset) / int64(d))
	if i >= n {
		i = n - 1
	}
	return c.Phases[i]
}

// sampleOutput are the three files of the run directory; nil discards.
type sampleOutput struct {
	Samples   io.Writer
	Receivers io.Writer
	Events    io.Writer
	// Console gets a line per sample and per event; nil discards.
	Console io.Writer
}

type sampleLoop struct {
	cfg sampleConfig
	clk clock.Clock
	p   probe
	out sampleOutput

	mu        sync.Mutex // guards events
	series    map[string]*ServiceSeries
	services  []string // columns of samples.csv, fixed by the first sample
	analysers []*CaptureAnalyser
	logs      LogCounts
	sessions  []SessionResult
	timeline  []LoadPoint
	host      []HostPoint
	samples   int
	csvS      *csv.Writer
	csvR      *csv.Writer
	lastLog   time.Time
	lastStart time.Time
	mode      string // of the sample being taken; "" is modeFull
	hostHot   bool   // the last full sample was above hostContentionEventPct
	// reported counts per receiver what was already announced as an event.
	reportedGaps, reportedShort []int
}

func newSampleLoop(cfg sampleConfig, clk clock.Clock, p probe, out sampleOutput) *sampleLoop {
	if out.Samples == nil {
		out.Samples = io.Discard
	}
	if out.Receivers == nil {
		out.Receivers = io.Discard
	}
	if out.Events == nil {
		out.Events = io.Discard
	}
	if out.Console == nil {
		out.Console = io.Discard
	}
	l := &sampleLoop{
		cfg: cfg, clk: clk, p: p, out: out,
		series:        map[string]*ServiceSeries{},
		csvS:          csv.NewWriter(out.Samples),
		csvR:          csv.NewWriter(out.Receivers),
		reportedGaps:  make([]int, len(cfg.Receivers)),
		reportedShort: make([]int, len(cfg.Receivers)),
	}
	for range cfg.Receivers {
		l.analysers = append(l.analysers, NewCaptureAnalyser())
	}
	for _, s := range cfg.Sessions {
		l.sessions = append(l.sessions, SessionResult{Name: s.Name, Receivers: s.Receivers})
	}
	_ = l.csvR.Write([]string{"time", "elapsed_s", "receiver", "session", "bytes", "sample_bytes", "gaps", "gap_ms", "shortfalls", "open_zero_ms"})
	l.csvR.Flush()
	return l
}

// Event appends a line to events.jsonl.
func (l *sampleLoop) Event(at time.Time, kind, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, _ := json.Marshal(struct {
		At     time.Time `json:"at"`
		Kind   string    `json:"kind"`
		Detail string    `json:"detail,omitempty"`
	}{at.UTC(), kind, detail})
	_, _ = l.out.Events.Write(append(b, '\n'))
	fmt.Fprintf(l.out.Console, "%s  %s  %s\n", at.UTC().Format("15:04:05"), kind, detail)
}

// Run samples at 0, Interval, 2*Interval ... up to and including d after the
// first sample. It returns the error of ctx when it is cancelled.
func (l *sampleLoop) Run(ctx context.Context, d time.Duration) error {
	start := l.clk.Now()
	for n := 0; ; n++ {
		offset := time.Duration(n) * l.cfg.Interval
		if offset > d {
			return nil
		}
		if w := start.Add(offset).Sub(l.clk.Now()); w > 0 {
			if err := l.clk.Sleep(ctx, w); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		l.mode = l.cfg.phaseMode(offset, d)
		l.Sample(ctx)
		l.mode = modeFull
	}
}

// Sample takes one sample. A failed reading becomes an event and the sample
// goes on without it.
func (l *sampleLoop) Sample(ctx context.Context) {
	at := l.clk.Now()
	if l.mode == modeNone {
		return
	}
	light := l.mode == modeCaptures
	l.samples++
	if l.lastStart.IsZero() {
		l.lastStart = at
	}
	row := []string{at.UTC().Format(time.RFC3339), strconv.FormatFloat(at.Sub(l.lastStart).Seconds(), 'f', 0, 64)}
	elapsed := row[1]

	// Containers.
	var stats []DockerStat
	var err error
	if !light {
		stats, err = l.p.Stats(ctx)
		if err != nil {
			l.Event(at, "sample-error", "docker stats: "+err.Error())
		}
	}
	byService := map[string]DockerStat{}
	var others []DockerStat
	unparsed := 0
	for _, s := range stats {
		if !isOwnContainer(s.Name, l.cfg.Project) {
			if s.Unparsed {
				unparsed++
			} else {
				others = append(others, s)
			}
			continue
		}
		name := ServiceName(s.Name, l.cfg.Project)
		byService[name] = s
		ser := l.series[name]
		if ser == nil {
			ser = &ServiceSeries{Service: name}
			l.series[name] = ser
		}
		ser.Add(at, s)
	}
	otherCPU, otherN := "", ""
	if !light && err == nil {
		pt := HostPoint{At: at, Containers: len(others)}
		for _, o := range others {
			pt.OtherCPU += o.CPUPercent
		}
		l.host = append(l.host, pt)
		otherCPU, otherN = strconv.FormatFloat(pt.OtherCPU, 'f', 2, 64), strconv.Itoa(pt.Containers)
		hot := pt.OtherCPU > hostContentionEventPct
		if !hot && l.hostHot {
			l.Event(at, "host-contention-end", fmt.Sprintf("containers outside %s use %.0f%% CPU", l.cfg.Project, pt.OtherCPU))
		}
		wasHot := l.hostHot
		l.hostHot = hot
		// Only the edges are events; samples.csv has the value of every sample.
		if hot && !wasHot {
			sort.Slice(others, func(i, j int) bool { return others[i].CPUPercent > others[j].CPUPercent })
			var top []string
			for _, o := range others[:min(3, len(others))] {
				top = append(top, fmt.Sprintf("%s %.1f%%", o.Name, o.CPUPercent))
			}
			l.Event(at, "host-contention", fmt.Sprintf("containers outside %s use %.0f%% CPU in total (%d containers); top: %s",
				l.cfg.Project, pt.OtherCPU, pt.Containers, strings.Join(top, ", ")))
		}
	}
	statsOK := !light && err == nil
	if l.services == nil && len(byService) > 0 {
		for n := range byService {
			l.services = append(l.services, n)
		}
		sort.Strings(l.services)
	}

	// Snapserver's view.
	connected, known := 0, 0
	var clients []SnapClient
	if !light {
		clients, err = l.p.Clients(ctx)
		if err != nil {
			l.Event(at, "sample-error", "GetStatus: "+err.Error())
		}
	}
	for _, c := range clients {
		known++
		if c.Connected {
			connected++
		}
	}

	// Sessions.
	playing := 0
	for i := range l.sessions {
		if light {
			continue
		}
		st, err := l.p.Session(ctx, i)
		if err != nil {
			st = SessionState{Err: err.Error()}
		}
		s := &l.sessions[i]
		s.Samples++
		s.LastState = st.Text()
		if st.IsPlaying(s.Receivers) {
			s.PlayingSamples++
			playing++
		} else {
			if s.FirstNotPlaying.IsZero() {
				s.FirstNotPlaying = at
			}
			l.Event(at, "session-not-playing", s.Name+": "+st.Text())
		}
	}

	// Captures: read, analyse, truncate.
	for i, r := range l.cfg.Receivers {
		l.sampleReceiver(ctx, i, r, at, elapsed)
	}

	// snapclient's log since the previous sample.
	if !light {
		since := l.lastLog
		if since.IsZero() {
			since = at.Add(-l.cfg.Interval)
		}
		lines, err := l.p.ReceiverLog(ctx, since, at)
		if err != nil {
			l.Event(at, "sample-error", "receiver log: "+err.Error())
		}
		before := l.logs.Starved()
		for _, ln := range lines {
			l.logs.AddLine(ln)
		}
		if d := l.logs.Starved() - before; d > 0 {
			l.Event(at, "snapclient-starved", fmt.Sprintf("%d starved log lines (total %d)", d, l.logs.Starved()))
		}
		l.lastLog = at
	}

	// samples.csv.
	if l.samples == 1 {
		hdr := []string{"time", "elapsed_s", "snap_clients_known", "snap_clients_connected", "sessions_playing", "other_cpu_pct", "other_containers", "other_unparsed", "vm_stall_max_ms", "vm_stall_count_20ms"}
		for _, n := range l.services {
			hdr = append(hdr, n+"_cpu_pct", n+"_mem_mib", n+"_net_rx_bytes", n+"_net_tx_bytes")
		}
		_ = l.csvS.Write(hdr)
	}
	row = append(row, strconv.Itoa(known), strconv.Itoa(connected), strconv.Itoa(playing), otherCPU, otherN)
	stallMax, stallCount := "", ""
	if l.cfg.Canary != nil {
		m, c := l.cfg.Canary.Take()
		stallMax, stallCount = strconv.FormatInt(m, 10), strconv.Itoa(c)
	}
	unp := ""
	if statsOK {
		unp = strconv.Itoa(unparsed)
	}
	row = append(row, unp, stallMax, stallCount)
	for _, n := range l.services {
		if s, ok := byService[n]; ok {
			row = append(row, strconv.FormatFloat(s.CPUPercent, 'f', 2, 64), strconv.FormatFloat(float64(s.MemUsedBytes)/(1<<20), 'f', 1, 64),
				strconv.FormatUint(s.NetRxBytes, 10), strconv.FormatUint(s.NetTxBytes, 10))
		} else {
			row = append(row, "", "", "", "")
		}
	}
	_ = l.csvS.Write(row)
	l.csvS.Flush()

	load := fmt.Sprintf("%d of %d sessions playing, %d of %d receivers connected, server CPU %.0f%%, audio CPU %.0f%%",
		playing, len(l.sessions), connected, len(l.cfg.Receivers), byService["server"].CPUPercent, byService["audio"].CPUPercent)
	l.timeline = append(l.timeline, LoadPoint{At: at, Load: load})
	if l.samples%6 == 1 { // a line a minute on the console
		fmt.Fprintf(l.out.Console, "%s  t+%ss  %s\n", at.UTC().Format("15:04:05"), elapsed, load)
	}
}

func (l *sampleLoop) sampleReceiver(ctx context.Context, i int, r receiverRef, at time.Time, elapsed string) {
	a := l.analysers[i]
	chunk, err := l.p.Capture(ctx, r.HostID)
	if err != nil {
		l.Event(at, "sample-error", "capture of "+r.Name+": "+err.Error())
		return
	}
	readAt := l.clk.Now()
	// A receiver that has not written anything yet has no interval to check.
	if len(chunk) > 0 || a.TotalBytes > 0 {
		a.Feed(readAt, chunk)
	}
	if len(chunk) > 0 {
		if err := l.p.Truncate(ctx, r.HostID); err != nil {
			l.Event(at, "sample-error", "truncate of "+r.Name+": "+err.Error())
		}
	}
	for ; l.reportedGaps[i] < len(a.Gaps); l.reportedGaps[i]++ {
		g := a.Gaps[l.reportedGaps[i]]
		mode := l.mode
		if mode == "" {
			mode = modeFull
		}
		l.Event(at, "gap", fmt.Sprintf("%s: %d ms of silence at %d ms into its capture (began %s, %d ms into a %d ms chunk read in mode %s)",
			r.Name, g.LengthMs, g.StartMs, g.EstimatedStart().UTC().Format("15:04:05.000"), g.ChunkOffsetMs, g.ChunkMs, mode))
	}
	for ; l.reportedShort[i] < len(a.Shortfalls); l.reportedShort[i]++ {
		s := a.Shortfalls[l.reportedShort[i]]
		l.Event(at, "shortfall", fmt.Sprintf("%s: %d bytes in %.1f s", r.Name, s.Bytes, s.Interval))
	}
	count, total, _ := a.GapTotals()
	_ = l.csvR.Write([]string{at.UTC().Format(time.RFC3339), elapsed, r.Name, l.cfg.Sessions[r.Session].Name,
		strconv.FormatInt(a.TotalBytes, 10), strconv.Itoa(len(chunk)), strconv.Itoa(count), strconv.FormatInt(total, 10),
		strconv.Itoa(len(a.Shortfalls)), strconv.FormatInt(a.OpenZeroMs(), 10)})
	l.csvR.Flush()
}

// Finish ends every capture; announcedEnd says the sessions were stopped on
// purpose, so the silence after the last sound is not a gap.
func (l *sampleLoop) Finish(announcedEnd bool) {
	at := l.clk.Now()
	for _, a := range l.analysers {
		a.Close(at, announcedEnd)
	}
}

// Host is the CPU of the containers outside the project at each full sample.
func (l *sampleLoop) Host() []HostPoint { return l.host }

// LogTotals are the snapclient log counts of the whole receiver container: the
// lines carry no client ID, so they cannot be told apart per receiver.
func (l *sampleLoop) LogTotals() LogCounts { return l.logs }

// Results are the aggregates for RunInput.
func (l *sampleLoop) Results() (services []ServiceStats, receivers []ReceiverResult, sessions []SessionResult, timeline []LoadPoint) {
	names := make([]string, 0, len(l.series))
	for n := range l.series {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		services = append(services, l.series[n].Stats())
	}
	for i, r := range l.cfg.Receivers {
		receivers = append(receivers, NewReceiverResult(r.Name, l.cfg.Sessions[r.Session].Name, r.WantHz, l.analysers[i], LogCounts{}, l.cfg.MinToneWindows))
	}
	return services, receivers, l.sessions, l.timeline
}
