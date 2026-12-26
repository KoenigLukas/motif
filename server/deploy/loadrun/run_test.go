package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/common"
)

// fakeWorld is a stack that exists only in memory.
type fakeWorld struct {
	clk      *fakeClock
	p        *fakeProbe
	upErr    error
	seedErr  error
	calls    []string
	spk, acc Outcome
}

func (w *fakeWorld) note(s string) { w.calls = append(w.calls, s) }

func (w *fakeWorld) Describe(context.Context) map[string]any { return map[string]any{"docker": "fake"} }

func (w *fakeWorld) Up(context.Context) error { w.note("up"); return w.upErr }

func (w *fakeWorld) Seed(context.Context) (*seedResult, error) {
	w.note("seed")
	if w.seedErr != nil {
		return nil, w.seedErr
	}
	g := seededGroup{Name: "g1", ID: common.Id{1}, Speakers: []seededSpeaker{{Name: "s1"}, {Name: "s2"}}}
	return &seedResult{Admin: seededAccount{Username: "admin"}, Users: []seededAccount{{Username: "u1"}}, Groups: []seededGroup{g}}, nil
}

func (w *fakeWorld) StartSessions(context.Context, *seedResult, int) (runPlan, error) {
	w.note("start")
	return runPlan{
		Sessions:  []sessionRef{{Name: "session-1", Receivers: 2}},
		Receivers: []receiverRef{{Name: "s1", HostID: "aa", WantHz: 440}, {Name: "s2", HostID: "bb", WantHz: 440}},
	}, nil
}

func (w *fakeWorld) Probe() probe { return w.p }

func (w *fakeWorld) EndChecks(context.Context, *seedResult) (Outcome, Outcome) {
	w.note("endchecks")
	return w.spk, w.acc
}

func (w *fakeWorld) StopSessions(context.Context) error { w.note("stop"); return nil }

func (w *fakeWorld) HTTPReport() httpReport {
	return httpReport{Status: map[int]int{200: 50, 201: 8}}
}

func (w *fakeWorld) SaveLogs(context.Context, string) error { w.note("logs"); return nil }

func (w *fakeWorld) Down(context.Context) error { w.note("down"); return nil }

func newFakeWorld() *fakeWorld {
	offset := map[string]*int{"aa": new(int), "bb": new(int)}
	p := &fakeProbe{session: playingState, capture: func(id string, _ int) []byte { return toneChunk(440, 10, offset[id]) }}
	ok := Outcome{Accepted: true, Status: 200}
	return &fakeWorld{clk: &fakeClock{now: time.Unix(7000, 0)}, p: p, spk: ok, acc: Outcome{Accepted: true, Status: 201}}
}

func testOptions(t *testing.T) options {
	return options{Duration: 20 * time.Second, Sessions: 1, Out: filepath.Join(t.TempDir(), "run"), Interval: 10 * time.Second}
}

func index(calls []string, s string) int {
	for i, c := range calls {
		if c == s {
			return i
		}
	}
	return -1
}

// Verifies: NFR-SYS-003, NFR-AUDIO-004, NFR-SEC-001 (a passing run writes the run directory and the summary, exits 0, and removes the stack after stopping the sessions)
func TestExecutePassingRun(t *testing.T) {
	w := newFakeWorld()
	o := testOptions(t)
	sum, err := execute(t.Context(), w, w.clk, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sum.AllPass || runExitCode(sum, err) != 0 {
		t.Fatalf("targets = %+v", sum.Targets)
	}
	for _, f := range []string{"env.json", "samples.csv", "receivers.csv", "events.jsonl", "http.json", "receiver-log.json", "summary.json", "summary.md"} {
		if _, err := os.Stat(filepath.Join(o.Out, f)); err != nil {
			t.Errorf("run directory lacks %s", f)
		}
	}
	// The order: up, seed, start, end checks, stop, logs, down.
	want := []string{"up", "seed", "start", "endchecks", "stop", "logs", "down"}
	if len(w.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", w.calls, want)
	}
	for i := range want {
		if w.calls[i] != want[i] {
			t.Fatalf("calls = %v, want %v", w.calls, want)
		}
	}
	if sum.Input.Speakers != 2 || sum.Input.Accounts != 2 || sum.Input.ExpectedSessions != 1 {
		t.Errorf("input = %d speakers, %d accounts, %d sessions", sum.Input.Speakers, sum.Input.Accounts, sum.Input.ExpectedSessions)
	}
	// Samples at 0, 10, 20 s and the last one after the end checks.
	if got := len(sum.Input.Timeline); got != 4 {
		t.Errorf("%d timeline points, want 4", got)
	}
	if sum.Input.Sessions[0].PlayingSamples != 4 {
		t.Errorf("session = %+v", sum.Input.Sessions[0])
	}
}

func TestExecuteRemovesTheStackAfterAnError(t *testing.T) {
	for name, set := range map[string]func(*fakeWorld){
		"up":   func(w *fakeWorld) { w.upErr = errors.New("compose failed") },
		"seed": func(w *fakeWorld) { w.seedErr = errors.New("not fresh") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newFakeWorld()
			set(w)
			sum, err := execute(t.Context(), w, w.clk, testOptions(t), nil)
			if err == nil || runExitCode(sum, err) != 1 {
				t.Fatalf("err = %v, want a failure with exit code 1", err)
			}
			if index(w.calls, "down") < 0 {
				t.Errorf("calls = %v: the stack was left behind", w.calls)
			}
			if index(w.calls, "start") >= 0 {
				t.Errorf("calls = %v: sessions started after the failure", w.calls)
			}
		})
	}
}
