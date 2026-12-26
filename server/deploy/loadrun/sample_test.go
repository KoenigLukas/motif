package main

import (
	"bytes"
	"context"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
)

// fakeClock moves only when the loop waits.
type fakeClock struct {
	now   time.Time
	waits []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	return nil
}

// fakeProbe answers from memory and records what the loop asked.
type fakeProbe struct {
	statsErr  error
	capture   func(hostID string, call int) []byte
	session   SessionState
	logLines  []string
	captures  map[string]int
	truncated []string
	logSpans  [][2]time.Time
	sessions  int
}

func (p *fakeProbe) Stats(context.Context) ([]DockerStat, error) {
	if p.statsErr != nil {
		return nil, p.statsErr
	}
	return []DockerStat{
		{Name: "motif-load-server-1", CPUPercent: 12, MemUsedBytes: 100 << 20, NetTxBytes: 1000},
		{Name: "motif-load-audio-1", CPUPercent: 30, MemUsedBytes: 50 << 20, NetTxBytes: 5000},
	}, nil
}

func (p *fakeProbe) Clients(context.Context) ([]SnapClient, error) {
	return []SnapClient{{ID: "a", Connected: true}, {ID: "b", Connected: true}}, nil
}

func (p *fakeProbe) Capture(_ context.Context, id string) ([]byte, error) {
	if p.captures == nil {
		p.captures = map[string]int{}
	}
	p.captures[id]++
	if p.capture == nil {
		return nil, nil
	}
	return p.capture(id, p.captures[id]), nil
}

func (p *fakeProbe) Truncate(_ context.Context, id string) error {
	p.truncated = append(p.truncated, id)
	return nil
}

func (p *fakeProbe) ReceiverLog(_ context.Context, since, until time.Time) ([]string, error) {
	p.logSpans = append(p.logSpans, [2]time.Time{since, until})
	return p.logLines, nil
}

func (p *fakeProbe) Session(context.Context, int) (SessionState, error) {
	p.sessions++
	return p.session, nil
}

var playingState = SessionState{Lifecycle: "active", SourceStatus: "connected", Members: 2, Playing: 2}

// toneChunk is `seconds` of the session tone hz with a little noise, at the
// nominal rate.
func toneChunk(hz float64, seconds int, offset *int) []byte {
	return toneFrames(hz, seconds*CaptureRate, offset)
}

func toneFrames(hz float64, frames int, offset *int) []byte {
	rng := rand.New(rand.NewSource(int64(hz))) //nolint:gosec // a seeded generator for a repeatable test signal
	b := sineNoise(frames, hz, 0.3, rng, *offset)
	*offset += frames
	return b
}

func testLoop(t *testing.T, p probe, clk clock.Clock) (*sampleLoop, *bytes.Buffer, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var samples, recv, events bytes.Buffer
	l := newSampleLoop(sampleConfig{
		Project:   "motif-load",
		Receivers: []receiverRef{{Name: "speaker-1", Session: 0, HostID: "aa", WantHz: 440}},
		Sessions:  []sessionRef{{Name: "session-1", Receivers: 2}},
		Interval:  10 * time.Second, MinToneWindows: 30,
	}, clk, p, sampleOutput{Samples: &samples, Receivers: &recv, Events: &events})
	return l, &samples, &recv, &events
}

// Verifies: NFR-SYS-003, NFR-AUDIO-004 (a sample every 10 s for the duration, each capture read, analysed and truncated, the load stated per sample)
func TestSampleCadenceTruncationAndTimeline(t *testing.T) {
	clk := &fakeClock{now: time.Unix(5000, 0)}
	offset := 0
	p := &fakeProbe{session: playingState, capture: func(string, int) []byte { return toneChunk(440, 10, &offset) }}
	l, samples, recv, events := testLoop(t, p, clk)

	if err := l.Run(t.Context(), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	// Samples at 0, 10, 20 and 30 s: three waits of ten seconds.
	if len(clk.waits) != 3 || clk.waits[0] != 10*time.Second || clk.waits[2] != 10*time.Second {
		t.Errorf("waits = %v, want three of 10 s", clk.waits)
	}
	if got := len(p.truncated); got != 4 {
		t.Errorf("%d truncations, want one per sample (4)", got)
	}
	if p.sessions != 4 || len(p.logSpans) != 4 {
		t.Errorf("%d session reads and %d log reads, want 4 each", p.sessions, len(p.logSpans))
	}
	// The log windows follow each other without a gap.
	for i := 1; i < len(p.logSpans); i++ {
		if !p.logSpans[i][0].Equal(p.logSpans[i-1][1]) {
			t.Errorf("log window %d starts at %v, the previous ended at %v", i, p.logSpans[i][0], p.logSpans[i-1][1])
		}
	}
	lines := strings.Split(strings.TrimSpace(samples.String()), "\n")
	if len(lines) != 5 || !strings.Contains(lines[0], "audio_cpu_pct") || !strings.Contains(lines[0], "server_net_tx_bytes") {
		t.Errorf("samples.csv has %d lines, header %q", len(lines), lines[0])
	}
	if got := len(strings.Split(strings.TrimSpace(recv.String()), "\n")); got != 5 {
		t.Errorf("receivers.csv has %d lines, want a header and 4 rows", got)
	}
	if strings.Contains(events.String(), "gap") {
		t.Errorf("events: %s", events.String())
	}

	l.Finish(true)
	services, receivers, sessions, timeline := l.Results()
	if len(services) != 2 || services[0].Service != "audio" || services[1].Service != "server" || services[1].CPUMax != 12 {
		t.Errorf("services = %+v", services)
	}
	if len(timeline) != 4 || !strings.Contains(timeline[0].Load, "1 of 1 sessions playing") || !strings.Contains(timeline[0].Load, "server CPU 12%") {
		t.Errorf("timeline = %+v", timeline)
	}
	if sessions[0].Samples != 4 || sessions[0].PlayingSamples != 4 {
		t.Errorf("session = %+v", sessions[0])
	}
	r := receivers[0]
	if !r.ToneOK || len(r.Gaps) != 0 || len(r.Shortfalls) != 0 || r.Bytes != 4*10*CaptureBytesPerSecond {
		t.Errorf("receiver = tone %v, %d gaps, %d shortfalls, %d bytes", r.ToneOK, len(r.Gaps), len(r.Shortfalls), r.Bytes)
	}
}
