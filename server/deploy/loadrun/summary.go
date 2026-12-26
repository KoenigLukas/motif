package main

// The summary of a load run: aggregates in, summary.json and summary.md out,
// with PASS or FAIL per target and, for a failed target, the observed limit.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ServiceStats are the aggregates of one Compose service (ServiceSeries.Stats).
type ServiceStats struct {
	Service      string  `json:"service"`
	Samples      int     `json:"samples"`
	CPUMean      float64 `json:"cpuMeanPercent"`
	CPUP95       float64 `json:"cpuP95Percent"`
	CPUMax       float64 `json:"cpuMaxPercent"`
	MemMaxBytes  uint64  `json:"memMaxBytes"`
	NetTxMeanBps float64 `json:"netTxMeanBytesPerSecond"`
	NetTxMaxBps  float64 `json:"netTxMaxBytesPerSecond"`
}

// ReceiverResult is one software receiver (one snapclient) over the run.
type ReceiverResult struct {
	Name       string      `json:"name"`
	Session    string      `json:"session"`
	WantToneHz float64     `json:"wantToneHz"`
	Bytes      int64       `json:"bytes"`
	Gaps       []Gap       `json:"gaps"`
	Shortfalls []Shortfall `json:"shortfalls"`
	HeardHz    float64     `json:"heardToneHz"` // dominant tone, 0 if none
	ToneOK     bool        `json:"toneOk"`
	Log        LogCounts   `json:"log"`
}

// NewReceiverResult builds the result of a receiver from its analyser.
func NewReceiverResult(name, session string, wantHz float64, a *CaptureAnalyser, log LogCounts, minToneWindows int) ReceiverResult {
	heard, _ := a.DominantTone()
	return ReceiverResult{
		Name: name, Session: session, WantToneHz: wantHz, Bytes: a.TotalBytes,
		Gaps: a.Gaps, Shortfalls: a.Shortfalls, HeardHz: heard,
		ToneOK: a.HearsTone(wantHz, minToneWindows), Log: log,
	}
}

// SessionResult is one session's state over the sample series.
type SessionResult struct {
	Name            string    `json:"name"`
	Receivers       int       `json:"receivers"`
	Samples         int       `json:"samples"`                   // samples taken
	PlayingSamples  int       `json:"playingSamples"`            // of which the session was playing
	FirstNotPlaying time.Time `json:"firstNotPlaying,omitempty"` // zero: always playing
	LastState       string    `json:"lastState"`
}

// Outcome is the result of one request at the end of the run.
type Outcome struct {
	Accepted bool      `json:"accepted"`
	Status   int       `json:"status"`
	Detail   string    `json:"detail,omitempty"`
	At       time.Time `json:"at,omitempty"`
}

// LoadPoint states the load at a sample time, as text for the limit lines.
type LoadPoint struct {
	At   time.Time `json:"at"`
	Load string    `json:"load"` // e.g. "8 sessions, 32 receivers, server CPU 41%"
}

// HostPoint is, at one sample, the CPU of the containers outside the load
// project on the Docker VM (host contention).
type HostPoint struct {
	At         time.Time `json:"at"`
	OtherCPU   float64   `json:"otherCpuPercent"`
	Containers int       `json:"otherContainers"`
}

// floodIdleTolerance is the share of the planned idle connections that may
// be missing (1 %: the runs reached 499 of 500).
const floodIdleTolerance = 100

// FloodResult is the optional flood phase (random-ID clients and idle
// connections on 1704, after the main run).
type FloodResult struct {
	DurationSeconds       float64 `json:"durationSeconds"`
	Receivers             int     `json:"receivers"`       // legitimate receivers measured in the phase
	RandomClients         int     `json:"randomClients"`   // snapclients started
	IdleConnections       int     `json:"idleConnections"` // idle connections established
	PlannedClients        int     `json:"plannedClients"`
	PlannedIdle           int     `json:"plannedIdle"`
	UnknownSeenMax        int     `json:"unknownSeenMax"`      // most unknown clients listed by one GetStatus
	UnknownConnectedMax   int     `json:"unknownConnectedMax"` // of which connected
	AllOnLobby            bool    `json:"allOnLobby"`          // every connected unknown client sat on the lobby
	RecordsLeft           int     `json:"recordsLeftAfterStop"`
	GapsDuringFlood       int     `json:"gapsDuringFlood"`
	ShortfallsDuringFlood int     `json:"shortfallsDuringFlood"` // of the legitimate receivers
	WrongToneDuringFlood  int     `json:"wrongToneDuringFlood"`  // receivers that did not hear their tone
	SessionsStayedPlaying bool    `json:"sessionsStayedPlaying"` // in every flood sample and after the stop
	SessionsPlayingAtEnd  bool    `json:"sessionsPlayingAtEnd"`
	HTTPErrors            int     `json:"httpErrors"` // 429 and 5xx in the phase
	Samples               int     `json:"samples"`
	ServerCPUMean         float64 `json:"serverCpuMeanPercent"`
	ServerCPUMax          float64 `json:"serverCpuMaxPercent"`
	ServerCPUBeforeMean   float64 `json:"serverCpuBeforeMeanPercent"` // main run
	AudioCPUMean          float64 `json:"audioCpuMeanPercent"`
	AudioCPUMax           float64 `json:"audioCpuMaxPercent"`
	AudioCPUBeforeMean    float64 `json:"audioCpuBeforeMeanPercent"`
	Notes                 string  `json:"notes,omitempty"`
}

// RunInput is everything the run loop (FEAT-047.4) hands over at the end.
type RunInput struct {
	Started        time.Time `json:"started"`
	PlannedSeconds float64   `json:"plannedSeconds"`
	ActualSeconds  float64   `json:"actualSeconds"`
	Speakers       int       `json:"speakers"`
	// ExpectedReceivers is the number of speakers in the sessions played: all
	// of them at full scale, fewer when -sessions steps the load down. Zero
	// means Speakers.
	ExpectedReceivers int              `json:"expectedReceivers,omitempty"`
	Accounts          int              `json:"accounts"`
	ExpectedSessions  int              `json:"expectedSessions"` // 8
	Services          []ServiceStats   `json:"services"`
	Receivers         []ReceiverResult `json:"receivers"`
	Sessions          []SessionResult  `json:"sessions"`
	// HTTPStatus counts the responses of the run's own requests by status.
	HTTPStatus map[int]int `json:"httpStatus"`
	// FirstHTTPError is the time and status of the first 429 or 5xx, if any.
	FirstHTTPErrorAt     time.Time `json:"firstHttpErrorAt,omitempty"`
	FirstHTTPErrorStatus int       `json:"firstHttpErrorStatus,omitempty"`
	Speaker33            Outcome   `json:"speaker33"`
	Account21            Outcome   `json:"account21"`
	// Timeline is the load per sample, in time order.
	Timeline []LoadPoint `json:"timeline,omitempty"`
	// Host is the other containers' CPU per full sample.
	Host []HostPoint `json:"host,omitempty"`
	// StarvedLogLines is the container-wide count of snapclient lines that show a starved receiver.
	StarvedLogLines int          `json:"starvedLogLines"`
	Flood           *FloodResult `json:"flood,omitempty"`
	// VMCanary says the VM-stall canary ran; VMStalls are its ticks late by 20 ms or more.
	VMCanary bool    `json:"vmCanary,omitempty"`
	VMStalls []Stall `json:"vmStalls,omitempty"`
}

// stallCoincidence is the count line "N of M gap groups coincide with a VM
// stall" for the gaps of all receivers, or "" without gaps or canary.
func (in RunInput) stallCoincidence() string {
	if !in.VMCanary {
		return ""
	}
	var starts []time.Time
	for _, r := range in.Receivers {
		for _, g := range r.Gaps {
			starts = append(starts, g.EstimatedStart())
		}
	}
	if len(starts) == 0 {
		return ""
	}
	groups, with := gapGroupStalls(starts, in.VMStalls)
	return fmt.Sprintf("%d of %d gap groups coincide with a VM stall (a canary tick 20 ms or more late within 2 s of the estimated start; %d stalls in the run)", with, groups, len(in.VMStalls))
}

// Target is one PASS or FAIL line.
type Target struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"` // the numbers; for a FAIL the observed limit
}

// Summary is the content of summary.json.
type Summary struct {
	Input   RunInput `json:"input"`
	Targets []Target `json:"targets"`
	AllPass bool     `json:"allPass"`
}

func (in RunInput) loadAt(t time.Time) string {
	load := ""
	for _, p := range in.Timeline {
		if p.At.After(t) {
			break
		}
		load = p.Load
	}
	if load == "" {
		return "load not recorded"
	}
	return load
}

func (in RunInput) offset(t time.Time) string {
	return fmt.Sprintf("%.0f s into the run", t.Sub(in.Started).Seconds())
}

// BuildSummary evaluates the targets.
func BuildSummary(in RunInput) Summary {
	var ts []Target

	// 1. Sessions playing for the whole duration.
	{
		t := Target{ID: "sessions", Title: fmt.Sprintf("%d sessions playing for the whole duration", in.ExpectedSessions), Pass: true}
		var bad []string
		var first time.Time
		for _, s := range in.Sessions {
			if s.Samples == 0 || s.PlayingSamples < s.Samples {
				bad = append(bad, fmt.Sprintf("%s (%d of %d samples playing, last state %s)", s.Name, s.PlayingSamples, s.Samples, s.LastState))
				if !s.FirstNotPlaying.IsZero() && (first.IsZero() || s.FirstNotPlaying.Before(first)) {
					first = s.FirstNotPlaying
				}
			}
		}
		switch {
		case len(in.Sessions) < in.ExpectedSessions:
			t.Pass = false
			t.Detail = fmt.Sprintf("only %d of %d sessions were started", len(in.Sessions), in.ExpectedSessions)
		case len(bad) > 0:
			t.Pass = false
			t.Detail = "not playing: " + strings.Join(bad, "; ")
			if !first.IsZero() {
				t.Detail += fmt.Sprintf(". First seen %s at load: %s", in.offset(first), in.loadAt(first))
			}
		default:
			t.Detail = fmt.Sprintf("%d of %d sessions playing in every sample", len(in.Sessions), in.ExpectedSessions)
		}
		ts = append(ts, t)
	}

	// 2. Zero gaps at every receiver.
	{
		t := Target{ID: "gaps", Title: "zero gaps at every receiver", Pass: true}
		total, withGaps := 0, 0
		var first time.Time
		var firstWho string
		for _, r := range in.Receivers {
			if len(r.Gaps) > 0 || len(r.Shortfalls) > 0 {
				withGaps++
			}
			total += len(r.Gaps)
			for _, g := range r.Gaps {
				if first.IsZero() || g.DetectedAt.Before(first) {
					first, firstWho = g.DetectedAt, r.Name
				}
			}
		}
		if len(in.Receivers) != in.expectedReceivers() {
			t.Pass = false
			t.Detail = fmt.Sprintf("%d receivers were measured, %d expected: nothing can be said about the others", len(in.Receivers), in.expectedReceivers())
		} else if total == 0 && withGaps == 0 {
			t.Detail = fmt.Sprintf("0 gaps at %d receivers", len(in.Receivers))
		} else {
			t.Pass = false
			t.Detail = fmt.Sprintf("%d gaps and %d rate shortfalls at %d of %d receivers", total, countShortfalls(in.Receivers), withGaps, len(in.Receivers))
			if !first.IsZero() {
				t.Detail += fmt.Sprintf(". First gap at %s (%s), load: %s", firstWho, in.offset(first), in.loadAt(first))
			}
			if s := in.stallCoincidence(); s != "" {
				t.Detail += ". " + s
			}
		}
		if c := in.contentionAtGaps(); c != "" {
			t.Detail += ". " + c
		}
		ts = append(ts, t)
	}

	// 3. Zero 429 and 5xx (and no request without an answer).
	{
		t := Target{ID: "http", Title: "zero 429 and 5xx responses", Pass: true}
		bad, noAnswer := 0, 0
		for st, n := range in.HTTPStatus {
			if st == 0 {
				noAnswer += n
			}
			if st == 0 || st == 429 || st >= 500 {
				bad += n
			}
		}
		switch {
		case sumCounts(in.HTTPStatus) == 0:
			t.Pass = false
			t.Detail = "no response was counted: nothing was measured"
		case bad == 0:
			t.Detail = fmt.Sprintf("%d responses, none refused", sumCounts(in.HTTPStatus))
		default:
			t.Pass = false
			t.Detail = fmt.Sprintf("%d responses of 429 or 5xx or without an answer (%d of them network errors or timeouts)", bad, noAnswer)
			if !in.FirstHTTPErrorAt.IsZero() {
				t.Detail += fmt.Sprintf(". First: status %d %s, load: %s", in.FirstHTTPErrorStatus, in.offset(in.FirstHTTPErrorAt), in.loadAt(in.FirstHTTPErrorAt))
			}
		}
		ts = append(ts, t)
	}

	// 4. The 33rd speaker and the 21st account.
	for _, c := range []struct {
		id, title string
		o         Outcome
	}{
		{"speaker33", "33rd speaker accepted", in.Speaker33},
		{"account21", "21st account accepted", in.Account21},
	} {
		t := Target{ID: c.id, Title: c.title, Pass: c.o.Accepted}
		if c.o.Accepted {
			t.Detail = fmt.Sprintf("accepted (status %d)", c.o.Status)
		} else {
			t.Detail = fmt.Sprintf("refused (status %d) %s", c.o.Status, c.o.Detail)
			if !c.o.At.IsZero() {
				t.Detail += fmt.Sprintf(". %s, load: %s", in.offset(c.o.At), in.loadAt(c.o.At))
			}
		}
		ts = append(ts, t)
	}

	// 5. Every receiver hears its own tone.
	{
		t := Target{ID: "tones", Title: "every receiver hears its session's tone", Pass: true}
		var bad []string
		for _, r := range in.Receivers {
			if !r.ToneOK {
				bad = append(bad, fmt.Sprintf("%s wanted %.0f Hz, heard %s", r.Name, r.WantToneHz, hzText(r.HeardHz)))
			}
		}
		if len(in.Receivers) != in.expectedReceivers() {
			t.Pass = false
			t.Detail = fmt.Sprintf("%d receivers were measured, %d expected", len(in.Receivers), in.expectedReceivers())
		} else if len(bad) == 0 {
			t.Detail = fmt.Sprintf("%d of %d receivers heard their tone", len(in.Receivers), len(in.Receivers))
		} else {
			t.Pass = false
			t.Detail = fmt.Sprintf("%d of %d receivers: %s", len(bad), len(in.Receivers), strings.Join(bad, "; "))
		}
		ts = append(ts, t)
	}

	// 6. Optional flood phase.
	if f := in.Flood; f != nil {
		// The flood must have reached its planned size (idle connections within 1 %).
		// Every legitimate receiver must have been measured, or "no gaps" says nothing about the others.
		full := f.Receivers == in.expectedReceivers() && f.RandomClients > 0 && f.RandomClients >= f.PlannedClients && f.IdleConnections >= f.PlannedIdle-f.PlannedIdle/floodIdleTolerance
		t := Target{ID: "flood", Title: "sessions unaffected by the flood phase", Pass: full && f.UnknownSeenMax > 0 &&
			f.GapsDuringFlood == 0 && f.ShortfallsDuringFlood == 0 && f.WrongToneDuringFlood == 0 &&
			f.SessionsStayedPlaying && f.HTTPErrors == 0 && f.AllOnLobby && f.RecordsLeft == 0}
		t.Detail = fmt.Sprintf("%d gaps, %d rate shortfalls, %d receivers without their tone, sessions playing: %v, %d 429 or 5xx, %d unknown clients seen (of %d started, %d planned), %d idle connections held (%d planned), all on the lobby: %v, %d records left after the stop",
			f.GapsDuringFlood, f.ShortfallsDuringFlood, f.WrongToneDuringFlood, f.SessionsStayedPlaying, f.HTTPErrors, f.UnknownSeenMax, f.RandomClients, f.PlannedClients,
			f.IdleConnections, f.PlannedIdle, f.AllOnLobby, f.RecordsLeft)
		if f.Receivers != in.expectedReceivers() {
			t.Detail += fmt.Sprintf(". %d receivers were measured in the phase, %d expected, so the phase does not pass", f.Receivers, in.expectedReceivers())
		} else if !full {
			t.Detail += ". The flood did not reach its planned size, so the phase does not pass"
		} else if f.IdleConnections < f.PlannedIdle {
			t.Detail += fmt.Sprintf(". %d of %d idle connections reached (within the 1 %% tolerance)", f.IdleConnections, f.PlannedIdle)
		}
		if f.Notes != "" {
			t.Detail += ". " + f.Notes
		}
		ts = append(ts, t)
	}

	all := true
	for _, t := range ts {
		all = all && t.Pass
	}
	return Summary{Input: in, Targets: ts, AllPass: all}
}

// contentionAtGaps compares the CPU of the containers outside the project at
// the samples where gaps began with its median over the run; "" if there is
// no gap or no host reading.
func (in RunInput) contentionAtGaps() string {
	if len(in.Host) == 0 {
		return ""
	}
	var cpus []float64
	for _, h := range in.Host {
		cpus = append(cpus, h.OtherCPU)
	}
	sort.Float64s(cpus)
	median := cpus[len(cpus)/2]
	if len(cpus)%2 == 0 {
		median = (cpus[len(cpus)/2-1] + cpus[len(cpus)/2]) / 2
	}
	var atGaps []string
	seen := map[int]bool{}
	for _, r := range in.Receivers {
		for _, g := range r.Gaps {
			// The sample that saw the gap: the first one at or after its detection.
			i := sort.Search(len(in.Host), func(i int) bool { return !in.Host[i].At.Before(g.DetectedAt) })
			i = min(i, len(in.Host)-1)
			if !seen[i] {
				seen[i] = true
				atGaps = append(atGaps, fmt.Sprintf("%.0f%% (%d containers)", in.Host[i].OtherCPU, in.Host[i].Containers))
			}
		}
	}
	if len(atGaps) == 0 {
		return ""
	}
	return fmt.Sprintf("CPU of containers outside the load project at the samples where gaps began: %s; median over the run %.0f%%", strings.Join(atGaps, ", "), median)
}

func hzText(hz float64) string {
	if hz == 0 {
		return "no clear tone"
	}
	return fmt.Sprintf("%.0f Hz", hz)
}

func sumCounts(m map[int]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func countShortfalls(rs []ReceiverResult) int {
	n := 0
	for _, r := range rs {
		n += len(r.Shortfalls)
	}
	return n
}

// Markdown renders summary.md.
func (s Summary) Markdown() string {
	in := s.Input
	var b strings.Builder
	verdict := "FAIL"
	if s.AllPass {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "# Load run %s: %s\n\n", in.Started.UTC().Format("2006-01-02 15:04:05Z"), verdict)
	fmt.Fprintf(&b, "Planned %.0f s, ran %.0f s. %d speakers, %d accounts, %d sessions.\n\n", in.PlannedSeconds, in.ActualSeconds, in.Speakers, in.Accounts, in.ExpectedSessions)

	b.WriteString("## Targets\n\n")
	for _, t := range s.Targets {
		r := "FAIL"
		if t.Pass {
			r = "PASS"
		}
		fmt.Fprintf(&b, "- **%s** %s: %s\n", r, t.Title, t.Detail)
	}

	b.WriteString("\n## Services\n\n| Service | CPU mean % | CPU p95 % | CPU max % | Mem max MiB | TX mean kB/s | TX max kB/s |\n|---|---|---|---|---|---|---|\n")
	for _, v := range in.Services {
		fmt.Fprintf(&b, "| %s | %.1f | %.1f | %.1f | %.1f | %.1f | %.1f |\n", v.Service, v.CPUMean, v.CPUP95, v.CPUMax,
			float64(v.MemMaxBytes)/(1<<20), v.NetTxMeanBps/1000, v.NetTxMaxBps/1000)
	}

	b.WriteString("\n## Receivers\n\n| Receiver | Session | Bytes | Gaps | Gap total ms | Longest ms | Shortfalls | Tone |\n|---|---|---|---|---|---|---|---|\n")
	for _, r := range in.Receivers {
		var total, longest int64
		for _, g := range r.Gaps {
			total += g.LengthMs
			if g.LengthMs > longest {
				longest = g.LengthMs
			}
		}
		tone := "ok"
		if !r.ToneOK {
			tone = "wrong: " + hzText(r.HeardHz)
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d | %s |\n", r.Name, r.Session, r.Bytes, len(r.Gaps), total, longest, len(r.Shortfalls), tone)
	}
	// The log lines carry no client ID: one count for the whole receiver container.
	fmt.Fprintf(&b, "\nStarved snapclient log lines, receiver container in total: %d.\n", in.StarvedLogLines)

	b.WriteString("\n## Sessions\n\n| Session | Receivers | Playing samples | Last state |\n|---|---|---|---|\n")
	for _, v := range in.Sessions {
		fmt.Fprintf(&b, "| %s | %d | %d of %d | %s |\n", v.Name, v.Receivers, v.PlayingSamples, v.Samples, v.LastState)
	}

	b.WriteString("\n## HTTP status counts\n\n")
	codes := make([]int, 0, len(in.HTTPStatus))
	for c := range in.HTTPStatus {
		codes = append(codes, c)
	}
	sort.Ints(codes)
	for _, c := range codes {
		fmt.Fprintf(&b, "- %d: %d\n", c, in.HTTPStatus[c])
	}

	if f := in.Flood; f != nil {
		b.WriteString("\n## Flood phase\n\n")
		fmt.Fprintf(&b, "%.0f s with %d random-ID clients started (planned %d) and %d idle connections held (planned %d) on 1704.\n\n", f.DurationSeconds, f.RandomClients, f.PlannedClients, f.IdleConnections, f.PlannedIdle)
		fmt.Fprintf(&b, "- Unknown clients listed by GetStatus, at most: %d (connected: %d); all connected ones on the lobby: %v; records left within 30 s after the stop: %d.\n", f.UnknownSeenMax, f.UnknownConnectedMax, f.AllOnLobby, f.RecordsLeft)
		fmt.Fprintf(&b, "- Gaps in the legitimate receivers during the phase: %d. Sessions stayed playing (every sample and after the stop): %v. 429 or 5xx: %d.\n", f.GapsDuringFlood, f.SessionsStayedPlaying, f.HTTPErrors)
		fmt.Fprintf(&b, "- CPU, flood vs main run (mean, max in the flood): server %.1f %% vs %.1f %% (max %.1f %%), audio %.1f %% vs %.1f %% (max %.1f %%).\n",
			f.ServerCPUMean, f.ServerCPUBeforeMean, f.ServerCPUMax, f.AudioCPUMean, f.AudioCPUBeforeMean, f.AudioCPUMax)
		if f.Notes != "" {
			b.WriteString("\n" + f.Notes + "\n")
		}
	}
	return b.String()
}

// WriteSummary builds the summary and writes summary.json and summary.md into dir.
func WriteSummary(dir string, in RunInput) (Summary, error) {
	s := BuildSummary(in)
	j, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return s, err
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), append(j, '\n'), 0o600); err != nil {
		return s, err
	}
	return s, os.WriteFile(filepath.Join(dir, "summary.md"), []byte(s.Markdown()), 0o600)
}

// expectedReceivers is ExpectedReceivers, or Speakers when it is not set.
func (in RunInput) expectedReceivers() int {
	if in.ExpectedReceivers > 0 {
		return in.ExpectedReceivers
	}
	return in.Speakers
}
