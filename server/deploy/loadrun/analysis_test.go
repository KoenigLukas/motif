package main

import (
	"bufio"
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureDir = "../../e2e/testdata/contact/load"

// Verifies: NFR-SYS-003
func TestParseDockerStatFixtures(t *testing.T) {
	f, err := os.Open(filepath.Join(fixtureDir, "docker-stats.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var stats []DockerStat
	for sc.Scan() {
		s, err := ParseDockerStat(sc.Bytes())
		if err != nil {
			t.Fatalf("%s: %v", sc.Text(), err)
		}
		stats = append(stats, s)
	}
	if len(stats) != 6 {
		t.Fatalf("got %d lines", len(stats))
	}
	// The fixture is re-recorded now and then, so check the shape, not the
	// recorded values; ParseSize's units are pinned by TestParseSize.
	s := stats[0]
	project, ok := strings.CutSuffix(s.Name, "-server-1")
	if !ok || !strings.HasPrefix(project, "motif-e2e-") {
		t.Fatalf("server line name %q", s.Name)
	}
	if got := ServiceName(s.Name, project); got != "server" {
		t.Errorf("service %q", got)
	}
	if s.CPUPercent <= 0 || s.CPUPercent > 800 || s.PIDs < 1 {
		t.Errorf("server line: %+v", s)
	}
	if s.MemUsedBytes < 1<<20 || s.MemLimitBytes < 1<<30 || s.MemUsedBytes >= s.MemLimitBytes || s.NetRxBytes == 0 || s.NetTxBytes == 0 {
		t.Errorf("sizes: %+v", s)
	}
	if got := ServiceName(stats[2].Name, project); got != "audio" || stats[2].MemUsedBytes == 0 || stats[2].MemLimitBytes != s.MemLimitBytes {
		t.Errorf("audio line %q: mem %d / %d", got, stats[2].MemUsedBytes, stats[2].MemLimitBytes)
	}
}

// ------------------------------------------------------------------- capture

func pcm(frames int, f func(i int) (int16, int16)) []byte {
	b := make([]byte, frames*4)
	for i := 0; i < frames; i++ {
		l, r := f(i)
		binary.LittleEndian.PutUint16(b[i*4:], uint16(l))   //nolint:gosec // a two-complement reinterpretation
		binary.LittleEndian.PutUint16(b[i*4+2:], uint16(r)) //nolint:gosec // a two-complement reinterpretation
	}
	return b
}

func sound(frames int) []byte {
	return pcm(frames, func(i int) (int16, int16) { return int16(1000 + i%7), int16(1000 + i%5) })
}

func silence(frames int) []byte { return pcm(frames, func(int) (int16, int16) { return 0, 0 }) }

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var t0 = time.Unix(2000, 0)

// Verifies: NFR-AUDIO-004
func TestGapAcrossChunkBoundaryAndLeadingZerosSkipped(t *testing.T) {
	a := NewCaptureAnalyser()
	// Lobby zeros, then 1 s of sound, then 20 ms of zeros, then sound; the
	// stream is cut into chunks at awkward byte offsets (also mid-frame).
	data := cat(silence(48000*3), sound(48000), silence(960), sound(4800))
	cut := []int{1000, 48000*3*4 + 48000*4 + 480*4 + 2, len(data)}
	prev := 0
	for i, c := range cut {
		a.Feed(t0.Add(time.Duration(i)*10*time.Second), data[prev:c])
		prev = c
	}
	a.Close(t0.Add(time.Minute), false)
	if len(a.Gaps) != 1 {
		t.Fatalf("gaps: %+v", a.Gaps)
	}
	g := a.Gaps[0]
	if g.StartMs != 1000 || g.LengthMs != 20 {
		t.Errorf("gap %+v", g)
	}
	if a.TotalBytes != int64(len(data)) {
		t.Errorf("bytes %d", a.TotalBytes)
	}
}

func sineNoise(frames int, hz, amp float64, rng *rand.Rand, offset int) []byte {
	return pcm(frames, func(i int) (int16, int16) {
		v := amp*math.Sin(2*math.Pi*hz*float64(i+offset)/CaptureRate) + 0.02*(rng.Float64()*2-1)
		s := int16(v * 32767)
		if s == 0 {
			s = 1
		}
		return s, s
	})
}

// Verifies: NFR-AUDIO-004
func TestToneIdentityOnSineWithNoise(t *testing.T) {
	rng := rand.New(rand.NewSource(1)) //nolint:gosec // a seeded generator for a repeatable test signal
	for _, hz := range SessionTones {
		a := NewCaptureAnalyser()
		data := sineNoise(CaptureRate*3, hz, 0.2, rng, 0)
		a.Feed(t0, data[:len(data)/2+6]) // mid-frame cut
		a.Feed(t0.Add(10*time.Second), data[len(data)/2+6:])
		got, n := a.DominantTone()
		if got != hz || n < 25 {
			t.Errorf("%v Hz: heard %v in %d windows", hz, got, n)
		}
		if !a.HearsTone(hz, 20) {
			t.Errorf("%v Hz not accepted", hz)
		}
		other := SessionTones[0]
		if hz == other {
			other = SessionTones[1]
		}
		if a.HearsTone(other, 1) {
			t.Errorf("%v Hz heard as %v", hz, other)
		}
	}
}

// ------------------------------------------------------------------ log lines
