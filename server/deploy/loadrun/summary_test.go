package main

import (
	"strings"
	"testing"
	"time"
)

func goodInput() RunInput {
	start := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	in := RunInput{
		Started: start, PlannedSeconds: 1800, ActualSeconds: 1801,
		Speakers: 2, Accounts: 20, ExpectedSessions: 2,
		Services: []ServiceStats{{Service: "server", Samples: 180, CPUMean: 12.5, CPUP95: 20, CPUMax: 31, MemMaxBytes: 100 << 20, NetTxMeanBps: 1e6, NetTxMaxBps: 2e6}},
		Sessions: []SessionResult{
			{Name: "s1", Receivers: 16, Samples: 180, PlayingSamples: 180, LastState: "playing"},
			{Name: "s2", Receivers: 2, Samples: 180, PlayingSamples: 180, LastState: "playing"},
		},
		Receivers: []ReceiverResult{
			{Name: "r1", Session: "s1", WantToneHz: 262, HeardHz: 262, ToneOK: true, Bytes: 345600000},
			{Name: "r2", Session: "s2", WantToneHz: 330, HeardHz: 330, ToneOK: true, Bytes: 345600000},
		},
		HTTPStatus: map[int]int{200: 5000, 204: 20},
		Speaker33:  Outcome{Accepted: true, Status: 201},
		Account21:  Outcome{Accepted: true, Status: 201},
		Timeline:   []LoadPoint{{At: start.Add(10 * time.Second), Load: "2 sessions, server CPU 10%"}, {At: start.Add(600 * time.Second), Load: "2 sessions, server CPU 31%"}},
	}
	return in
}

// Verifies: NFR-AUDIO-004, NFR-SYS-003
func TestSummaryFailNamesTheLimit(t *testing.T) {
	in := goodInput()
	in.Sessions[1].PlayingSamples = 100
	in.Sessions[1].LastState = "stopped"
	in.Sessions[1].FirstNotPlaying = in.Started.Add(605 * time.Second)
	in.Receivers[0].Gaps = []Gap{{StartMs: 5000, LengthMs: 40, DetectedAt: in.Started.Add(610 * time.Second)}}
	in.Receivers[1].ToneOK = false
	in.Receivers[1].HeardHz = 262
	in.HTTPStatus[429] = 3
	in.FirstHTTPErrorAt, in.FirstHTTPErrorStatus = in.Started.Add(20*time.Second), 429
	in.Account21 = Outcome{Accepted: false, Status: 429, Detail: "rate limited", At: in.Started.Add(1800 * time.Second)}
	in.Flood = &FloodResult{DurationSeconds: 600, Receivers: 2, RandomClients: 100, IdleConnections: 500, GapsDuringFlood: 1, SessionsStayedPlaying: true}
	s := BuildSummary(in)
	if s.AllPass {
		t.Fatal("expected FAIL")
	}
	md := s.Markdown()
	for _, want := range []string{
		"# Load run 2026-11-27 10:00:00Z: FAIL",
		"- **FAIL** 2 sessions playing for the whole duration: not playing: s2 (100 of 180 samples playing, last state stopped). First seen 605 s into the run at load: 2 sessions, server CPU 31%",
		"- **FAIL** zero gaps at every receiver: 1 gaps and 0 rate shortfalls at 1 of 2 receivers. First gap at r1 (610 s into the run), load: 2 sessions, server CPU 31%",
		"- **FAIL** zero 429 and 5xx responses: 3 responses of 429 or 5xx or without an answer (0 of them network errors or timeouts). First: status 429 20 s into the run, load: 2 sessions, server CPU 10%",
		"- **PASS** 33rd speaker accepted",
		"- **FAIL** 21st account accepted: refused (status 429) rate limited. 1800 s into the run",
		"- **FAIL** every receiver hears its session's tone: 1 of 2 receivers: r2 wanted 330 Hz, heard 262 Hz",
		"- **FAIL** sessions unaffected by the flood phase: 1 gaps",
		"## Flood phase",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in\n%s", want, md)
		}
	}
}
