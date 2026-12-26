package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// floodProbe is the fake probe whose GetStatus list follows a fake flood.
type floodProbe struct {
	*fakeProbe
	fl *fakeFlooder
}

func (p floodProbe) Clients(context.Context) ([]SnapClient, error) {
	cs := []SnapClient{{ID: "issued-1", Connected: true, StreamID: "s1"}, {ID: "issued-2", Connected: true, StreamID: "s1"}}
	return append(cs, p.fl.unknown()...), nil
}

// fakeFlooder starts n clients that GetStatus lists until they are stopped
// and then lingers for `linger` further readings.
type fakeFlooder struct {
	startErr    error
	reach       *floodStart // nil: what was asked
	stream      string      // stream of the unknown clients
	linger      int
	running     int
	listed      int
	stopped     bool
	startedWith [2]int
}

func (f *fakeFlooder) StartFlood(_ context.Context, clients, idle int, _ time.Duration) (floodStart, error) {
	f.startedWith = [2]int{clients, idle}
	if f.startErr != nil {
		return floodStart{}, f.startErr
	}
	st := floodStart{Clients: clients, Idle: idle}
	if f.reach != nil {
		st = *f.reach
	}
	f.running, f.listed = st.Clients, st.Clients
	return st, nil
}

func (f *fakeFlooder) StopFlood(context.Context) error {
	f.stopped = true
	f.running = 0
	return nil
}

func (f *fakeFlooder) unknown() []SnapClient {
	var out []SnapClient
	if f.stopped {
		if f.linger <= 0 {
			return nil
		}
		f.linger--
		for i := 0; i < f.listed; i++ {
			out = append(out, SnapClient{ID: "unknown-" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Connected: false, StreamID: "lobby"})
		}
		return out
	}
	stream := f.stream
	if stream == "" {
		stream = "lobby"
	}
	for i := 0; i < f.listed; i++ {
		out = append(out, SnapClient{ID: "unknown-" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Connected: true, StreamID: stream})
	}
	return out
}

func floodTestConfig(t *testing.T) floodConfig {
	return floodConfig{
		Duration: 30 * time.Second, Interval: 10 * time.Second, Clients: 5, Idle: 20, Dir: t.TempDir(), Project: "motif-load",
		Receivers: []receiverRef{{Name: "s1", HostID: "aa", WantHz: 440}, {Name: "s2", HostID: "bb", WantHz: 440}},
		Sessions:  []sessionRef{{Name: "session-1", Receivers: 2}}, MinToneWindows: 30,
		Main: []ServiceStats{{Service: "server", CPUMean: 10}, {Service: "audio", CPUMean: 20}},
	}
}

func floodFakeProbe(fl *fakeFlooder) floodProbe {
	offset := map[string]*int{"aa": new(int), "bb": new(int)}
	p := &fakeProbe{session: playingState, capture: func(id string, _ int) []byte { return toneChunk(440, 10, offset[id]) }}
	return floodProbe{p, fl}
}

// Verifies: CON-AUDIO-001, NFR-SYS-003 (unknown clients on the lobby, records gone after the stop, sessions play: the flood passes)
func TestRunFloodPasses(t *testing.T) {
	fl := &fakeFlooder{}
	cfg := floodTestConfig(t)
	clk := &fakeClock{now: time.Unix(9000, 0)}
	res, err := runFlood(t.Context(), fl, clk, floodFakeProbe(fl), cfg, func() httpReport { return httpReport{Status: map[int]int{200: 5}} })
	if err != nil {
		t.Fatal(err)
	}
	if fl.startedWith != [2]int{5, 20} || !fl.stopped {
		t.Errorf("started with %v, stopped %v", fl.startedWith, fl.stopped)
	}
	if res.RandomClients != 5 || res.IdleConnections != 20 || res.UnknownSeenMax != 5 || res.UnknownConnectedMax != 5 {
		t.Errorf("counts = %+v", res)
	}
	if !res.AllOnLobby || res.RecordsLeft != 0 || res.GapsDuringFlood != 0 || !res.SessionsStayedPlaying || res.Notes != "" {
		t.Errorf("result = %+v", res)
	}
	if res.AudioCPUBeforeMean != 20 || res.ServerCPUBeforeMean != 10 || res.AudioCPUMax != 30 || res.ServerCPUMax != 12 {
		t.Errorf("cpu = %+v", res)
	}
	in := goodInput()
	in.Flood = &res
	if tg := findTarget(t, BuildSummary(in), "flood"); !tg.Pass {
		t.Errorf("flood target failed: %s", tg.Detail)
	}
	for _, f := range []string{"flood-samples.csv", "flood-receivers.csv", "flood-clients.csv"} {
		if _, err := os.Stat(filepath.Join(cfg.Dir, f)); err != nil {
			t.Errorf("no %s", f)
		}
	}
	b, _ := os.ReadFile(filepath.Join(cfg.Dir, "flood-clients.csv"))
	if !strings.Contains(string(b), ",2,5,5\n") {
		t.Errorf("flood-clients.csv does not show 2 issued and 5 unknown:\n%s", b)
	}
}

func findTarget(t *testing.T, s Summary, id string) Target {
	t.Helper()
	for _, tg := range s.Targets {
		if tg.ID == id {
			return tg
		}
	}
	t.Fatalf("no target %q in %+v", id, s.Targets)
	return Target{}
}
