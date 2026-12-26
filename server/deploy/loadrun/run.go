package main

// The run of the load run (FEAT-047.4): the steps in order, behind the world
// interface so that tests run them on fakes, and the live world that drives
// Docker Compose, the App API, node-sim and the software receiver.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
)

// options are the flags of the command.
type options struct {
	Duration       time.Duration
	Sessions       int
	Out            string
	Keep           bool
	LibrarySeconds int           // 0: the duration plus two minutes, at least three
	Flood          bool          // the flood phase after the main run (FEAT-047.5)
	FloodDuration  time.Duration // how long the flood phase samples
	Interval       time.Duration
	// DiagPhases is a diagnostic for FEAT-047.6 (-diag-phases full,captures,none):
	// the sampling duration is cut into equal parts sampled in those modes.
	DiagPhases []string
}

const (
	loadProject = "motif-load"
	// minToneWindows is 3 s of sound in 100 ms windows: far less than a
	// receiver hears in a run, so it only guards against a silent one.
	minToneWindows = 30
)

// librarySeconds is the length of the generated files.
func (o options) librarySeconds() int {
	if o.LibrarySeconds > 0 {
		return o.LibrarySeconds
	}
	d := o.Duration + 2*time.Minute
	if o.Flood {
		// The sessions play on through the flood phase and its settling.
		d += o.FloodDuration + time.Minute
	}
	s := int((d + time.Second - 1) / time.Second)
	return max(s, 3*60)
}

// runPlan is what starting the sessions made.
type runPlan struct {
	Receivers []receiverRef
	Sessions  []sessionRef
}

// httpReport is what the run's own requests received.
type httpReport struct {
	Status         map[int]int            `json:"status"`
	ByOperation    map[string]map[int]int `json:"byOperation"`
	FirstErrorAt   time.Time              `json:"firstErrorAt,omitempty"`
	FirstErrorCode int                    `json:"firstErrorStatus,omitempty"`
	StreamOpens    int64                  `json:"eventStreamOpens"`
	StreamEvents   int64                  `json:"eventStreamEvents"`
}

// world is the stack and the people on it.
type world interface {
	// Describe is the environment for env.json: Docker's resources, the commit.
	Describe(ctx context.Context) map[string]any
	// Up builds the library and the secrets, starts the stack and creates the administrator.
	Up(ctx context.Context) error
	// Seed fills the fresh stack.
	Seed(ctx context.Context) (*seedResult, error)
	// StartSessions signs the 20 accounts in, opens their event streams and
	// reads, starts n sessions and waits until they play.
	StartSessions(ctx context.Context, res *seedResult, n int) (runPlan, error)
	Probe() probe
	// EndChecks adopts the spare speaker and creates the 21st account.
	EndChecks(ctx context.Context, res *seedResult) (speaker33, account21 Outcome)
	// StopSessions ends the accounts' activity and stops every session.
	StopSessions(ctx context.Context) error
	HTTPReport() httpReport
	// SaveLogs writes the tail of the stack's logs into dir.
	SaveLogs(ctx context.Context, dir string) error
	// Down removes the stack and its volumes.
	Down(ctx context.Context) error
}

// execute is the run: up, seed, start, sample, check, stop, summarise, and
// down unless o.Keep. It returns the summary; its error means the run itself
// failed, not that a target did.
func execute(ctx context.Context, w world, clk clock.Clock, o options, console io.Writer) (sum Summary, err error) {
	if console == nil {
		console = io.Discard
	}
	if err := os.MkdirAll(o.Out, 0o750); err != nil {
		return sum, err
	}
	up := false
	defer func() {
		// Also after Ctrl-C or an error: the stack is not left behind.
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		if up {
			if lerr := w.SaveLogs(bg, o.Out); lerr != nil {
				fmt.Fprintf(console, "could not save the logs: %v\n", lerr)
			}
		}
		if o.Keep {
			fmt.Fprintf(console, "the stack stays up (-keep); remove it with `task load:down`\n")
			return
		}
		if derr := w.Down(bg); derr != nil {
			fmt.Fprintf(console, "could not remove the stack: %v\n", derr)
			err = errors.Join(err, fmt.Errorf("remove the stack: %w", derr))
		}
	}()

	started := clk.Now()
	up = true // Down must also clean up a half-started stack
	if err := w.Up(ctx); err != nil {
		return sum, fmt.Errorf("start the stack: %w", err)
	}
	res, err := w.Seed(ctx)
	if err != nil {
		return sum, fmt.Errorf("seed: %w", err)
	}
	env := w.Describe(ctx)
	env["started"] = started.UTC().Format(time.RFC3339)
	env["options"] = map[string]any{
		"duration": o.Duration.String(), "sessions": o.Sessions, "keep": o.Keep, "flood": o.Flood, "floodDuration": o.FloodDuration.String(),
		"librarySeconds": o.librarySeconds(), "interval": o.Interval.String(),
	}
	if err := writeJSONFile(filepath.Join(o.Out, "env.json"), env); err != nil {
		return sum, err
	}

	plan, err := w.StartSessions(ctx, res, o.Sessions)
	if err != nil {
		return sum, fmt.Errorf("start the sessions: %w", err)
	}

	files, closeFiles, err := openRunFiles(o.Out, console)
	if err != nil {
		return sum, err
	}
	defer closeFiles()
	canary := &vmCanary{}
	canaryCtx, stopCanary := context.WithCancel(ctx)
	defer stopCanary()
	loop := newSampleLoop(sampleConfig{
		Project: loadProject, Receivers: plan.Receivers, Sessions: plan.Sessions,
		Interval: o.Interval, MinToneWindows: minToneWindows, Phases: o.DiagPhases, Canary: canary,
	}, clk, w.Probe(), files)
	canary.onStall = func(at time.Time, late time.Duration) {
		loop.Event(at, "vm-stall", fmt.Sprintf("a 5 ms tick came %d ms late", late.Milliseconds()))
	}
	go canary.Run(canaryCtx)

	loopStart := clk.Now()
	fmt.Fprintf(console, "sampling every %s for %s: %d sessions, %d receivers\n", o.Interval, o.Duration, len(plan.Sessions), len(plan.Receivers))
	if err := loop.Run(ctx, o.Duration); err != nil {
		return sum, fmt.Errorf("sampling: %w", err)
	}
	// The end of the run: the 33rd speaker and the 21st account while the sessions play.
	loop.Event(clk.Now(), "end-checks", "adopting the 33rd speaker and creating the 21st account")
	speaker33, account21 := w.EndChecks(ctx, res)
	loop.Event(clk.Now(), "speaker33", fmt.Sprintf("accepted=%v status=%d %s", speaker33.Accepted, speaker33.Status, speaker33.Detail))
	loop.Event(clk.Now(), "account21", fmt.Sprintf("accepted=%v status=%d %s", account21.Accepted, account21.Status, account21.Detail))
	loop.Sample(ctx) // the last sample sees the sessions still playing
	actual := clk.Now().Sub(loopStart).Seconds()
	loop.Finish(false) // the sessions still play: a zero run open at the last sample is a gap
	// The main run is summarised before the flood: the flood has a loop and
	// files of its own, and its numbers are in its own block.
	services, receivers, sessions, timeline := loop.Results()
	rep := w.HTTPReport()

	var flood *FloodResult
	if o.Flood {
		if fl, ok := w.(flooder); ok {
			fmt.Fprintf(console, "flood phase for %s\n", o.FloodDuration)
			res, ferr := runFlood(ctx, fl, clk, w.Probe(), floodConfig{
				Duration: o.FloodDuration, Interval: o.Interval, Clients: floodClients, Idle: floodIdle,
				Dir: o.Out, Project: loadProject, Receivers: plan.Receivers, Sessions: plan.Sessions,
				MinToneWindows: minToneWindows, Events: files.Events, Console: console, Main: services, Canary: canary,
			}, w.HTTPReport)
			if ferr != nil {
				loop.Event(clk.Now(), "flood-error", ferr.Error())
				res.Notes = strings.TrimPrefix(res.Notes+"; run error: "+ferr.Error(), "; ")
			}
			flood = &res
		} else {
			loop.Event(clk.Now(), "flood-error", "this world cannot flood")
			flood = &FloodResult{Notes: "this world cannot flood"}
		}
	}
	if err := w.StopSessions(ctx); err != nil {
		loop.Event(clk.Now(), "stop-error", err.Error())
	}
	if err := writeJSONFile(filepath.Join(o.Out, "http.json"), rep); err != nil {
		return sum, err
	}
	if err := writeJSONFile(filepath.Join(o.Out, "receiver-log.json"), loop.LogTotals()); err != nil {
		return sum, err
	}
	// Session i plays on group i, so the receivers expected are the speakers
	// of the first o.Sessions groups.
	speakers, expected := 0, 0
	for i, g := range res.Groups {
		speakers += len(g.Speakers)
		if i < o.Sessions {
			expected += len(g.Speakers)
		}
	}
	sum, err = WriteSummary(o.Out, RunInput{
		// Started is the first sample: the summary's "N s into the run" counts
		// from the load, not from the stack start and the seed.
		Started: loopStart, PlannedSeconds: o.Duration.Seconds(), ActualSeconds: actual,
		Speakers: speakers, ExpectedReceivers: expected, Accounts: 1 + len(res.Users), ExpectedSessions: o.Sessions,
		Services: services, Receivers: receivers, Sessions: sessions,
		HTTPStatus: rep.Status, FirstHTTPErrorAt: rep.FirstErrorAt, FirstHTTPErrorStatus: rep.FirstErrorCode,
		Speaker33: speaker33, Account21: account21, Timeline: timeline,
		VMCanary: true, VMStalls: canary.Stalls(),
		Flood: flood, Host: loop.Host(), StarvedLogLines: loop.LogTotals().Starved(),
	})
	if err != nil {
		return sum, err
	}
	fmt.Fprintf(console, "summary: %s\n", filepath.Join(o.Out, "summary.md"))
	return sum, nil
}

// runExitCode is 0 only when the run finished and every target passed.
func runExitCode(sum Summary, err error) int {
	if err != nil || !sum.AllPass {
		return 1
	}
	return 0
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600) //nolint:gosec // a file of the run directory
}

// openRunFiles opens samples.csv, receivers.csv and events.jsonl in dir.
func openRunFiles(dir string, console io.Writer) (sampleOutput, func(), error) {
	var files []*os.File
	closeAll := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	open := func(name string) (*os.File, error) {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- the run directory.
		if err == nil {
			files = append(files, f)
		}
		return f, err
	}
	s, err := open("samples.csv")
	if err != nil {
		return sampleOutput{}, closeAll, err
	}
	r, err := open("receivers.csv")
	if err != nil {
		closeAll()
		return sampleOutput{}, func() {}, err
	}
	e, err := open("events.jsonl")
	if err != nil {
		closeAll()
		return sampleOutput{}, func() {}, err
	}
	return sampleOutput{Samples: s, Receivers: r, Events: e, Console: console}, closeAll, nil
}
