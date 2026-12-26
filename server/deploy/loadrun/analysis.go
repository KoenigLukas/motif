// Package main (loadrun) is the load run of FEAT-047: it seeds the stack at the
// D-083 scale, samples it for the planned duration and writes a summary. This
// file is the pure analysis part. It has no stack access: it parses what
// `docker stats`, Snapserver and the software receivers produce, finds
// delivery gaps in receiver captures, classifies snapclient log lines, and
// the summary (summary.go) turns the aggregates into PASS or FAIL per target.
// The formats were recorded by the contact test (server/e2e/testdata/contact/load).
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- docker stats

// DockerStat is one parsed `docker stats --no-stream --format '{{json .}}'` line.
type DockerStat struct {
	Name            string  // container name, e.g. motif-load-1-server-1
	CPUPercent      float64 // 2.18 for "2.18%"; may exceed 100 on several cores
	MemUsedBytes    uint64
	MemLimitBytes   uint64
	NetRxBytes      uint64
	NetTxBytes      uint64
	BlockReadBytes  uint64
	BlockWriteBytes uint64
	PIDs            int
	// Unparsed marks a line of another project's container that showed `--`
	// values (it was starting or exiting); only Name is set.
	Unparsed bool
}

// ownServices are the services of the load stack (compose.yaml, compose.sim.yaml
// and compose.load.yaml).
const ownServices = "server|audio|decoder|db|node-sim|receiver"

// isOwnContainer reports whether name is a container of the project's stack:
// `<project>-<service>-<n>` with a known service, so that another project that
// merely starts with the prefix (motif-load-x-review-server-1) is not matched.
func isOwnContainer(name, project string) bool {
	return regexp.MustCompile("^" + regexp.QuoteMeta(project) + "-(" + ownServices + ")-[0-9]+$").MatchString(name)
}

// ParseDockerStats parses the output of `docker stats --no-stream`, one JSON
// object per line. An unparsable line of another project's container (a
// starting or exiting one shows `--`) becomes an Unparsed entry; one of the
// project's own containers fails the call.
func ParseDockerStats(out []byte, project string) ([]DockerStat, error) {
	var stats []DockerStat
	for _, line := range bytes.Split(out, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		s, err := ParseDockerStat(line)
		if err != nil {
			if isOwnContainer(s.Name, project) {
				return stats, err
			}
			stats = append(stats, DockerStat{Name: s.Name, Unparsed: true})
			continue
		}
		stats = append(stats, s)
	}
	return stats, nil
}

type rawStat struct {
	BlockIO  string `json:"BlockIO"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"`
	Name     string `json:"Name"`
	NetIO    string `json:"NetIO"`
	PIDs     string `json:"PIDs"`
}

// ParseDockerStat parses one JSON line of `docker stats`.
func ParseDockerStat(line []byte) (DockerStat, error) {
	var r rawStat
	if err := json.Unmarshal(line, &r); err != nil {
		return DockerStat{}, fmt.Errorf("docker stats line: %w", err)
	}
	var s DockerStat
	var err error
	s.Name = r.Name
	if s.CPUPercent, err = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(r.CPUPerc), "%"), 64); err != nil {
		return s, fmt.Errorf("CPUPerc %q: %w", r.CPUPerc, err)
	}
	if s.MemUsedBytes, s.MemLimitBytes, err = parseSizePair(r.MemUsage); err != nil {
		return s, fmt.Errorf("MemUsage: %w", err)
	}
	if s.NetRxBytes, s.NetTxBytes, err = parseSizePair(r.NetIO); err != nil {
		return s, fmt.Errorf("NetIO: %w", err)
	}
	if s.BlockReadBytes, s.BlockWriteBytes, err = parseSizePair(r.BlockIO); err != nil {
		return s, fmt.Errorf("BlockIO: %w", err)
	}
	if s.PIDs, err = strconv.Atoi(strings.TrimSpace(r.PIDs)); err != nil {
		return s, fmt.Errorf("PIDs %q: %w", r.PIDs, err)
	}
	return s, nil
}

func parseSizePair(v string) (uint64, uint64, error) {
	a, b, ok := strings.Cut(v, "/")
	if !ok {
		return 0, 0, fmt.Errorf("%q has no '/'", v)
	}
	x, err := ParseSize(a)
	if err != nil {
		return 0, 0, err
	}
	y, err := ParseSize(b)
	if err != nil {
		return 0, 0, err
	}
	return x, y, nil
}

var sizeUnits = map[string]float64{
	"B": 1, "kB": 1e3, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
	"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40,
}

// ParseSize parses a docker size such as "2.68MB", "47.41MiB" or "0B".
func ParseSize(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] == '.' || (s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, fmt.Errorf("size %q: %w", s, err)
	}
	mult, ok := sizeUnits[strings.TrimSpace(s[i:])]
	if !ok {
		return 0, fmt.Errorf("size %q: unknown unit", s)
	}
	return uint64(math.Round(n * mult)), nil
}

// ServiceName maps a container name to its Compose service: it strips the
// "<project>-" prefix and the "-<n>" replica suffix.
func ServiceName(container, project string) string {
	n := strings.TrimPrefix(container, project+"-")
	if i := strings.LastIndex(n, "-"); i >= 0 {
		if _, err := strconv.Atoi(n[i+1:]); err == nil {
			n = n[:i]
		}
	}
	return n
}

// ServiceSeries collects the samples of one service over a run and computes
// the aggregates the summary needs.
type ServiceSeries struct {
	Service string
	at      []time.Time
	cpu     []float64
	memMax  uint64
	tx      []uint64
}

// Add records one sample of the service.
func (s *ServiceSeries) Add(at time.Time, st DockerStat) {
	s.at = append(s.at, at)
	s.cpu = append(s.cpu, st.CPUPercent)
	if st.MemUsedBytes > s.memMax {
		s.memMax = st.MemUsedBytes
	}
	s.tx = append(s.tx, st.NetTxBytes)
}

// Stats computes mean, p95 (nearest rank) and max of the CPU, the memory
// maximum and the mean and maximum TX rate over the samples.
func (s *ServiceSeries) Stats() ServiceStats {
	out := ServiceStats{Service: s.Service, MemMaxBytes: s.memMax, Samples: len(s.cpu)}
	if len(s.cpu) == 0 {
		return out
	}
	sorted := append([]float64(nil), s.cpu...)
	sort.Float64s(sorted)
	sum := 0.0
	for _, v := range s.cpu {
		sum += v
	}
	out.CPUMean = sum / float64(len(s.cpu))
	out.CPUMax = sorted[len(sorted)-1]
	rank := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if rank < 0 {
		rank = 0
	}
	out.CPUP95 = sorted[rank]
	if n := len(s.at); n >= 2 {
		if d := s.at[n-1].Sub(s.at[0]).Seconds(); d > 0 && s.tx[n-1] >= s.tx[0] {
			out.NetTxMeanBps = float64(s.tx[n-1]-s.tx[0]) / d
		}
		for i := 1; i < n; i++ {
			d := s.at[i].Sub(s.at[i-1]).Seconds()
			if d <= 0 || s.tx[i] < s.tx[i-1] { // counter reset
				continue
			}
			if r := float64(s.tx[i]-s.tx[i-1]) / d; r > out.NetTxMaxBps {
				out.NetTxMaxBps = r
			}
		}
	}
	return out
}

// ------------------------------------------------------------------- GetStatus

// SnapClient is a client in a Snapserver status.
type SnapClient struct {
	ID        string
	Connected bool
	StreamID  string // the stream of the client's group
}

// ParseGetStatus decodes the first JSON value of a raw HTTP response text of
// `Server.GetStatus`. Snapserver 0.31 follows it with a second, empty HTTP
// response, which is ignored. Headers before the JSON are skipped.
func ParseGetStatus(raw []byte) ([]SnapClient, error) {
	i := strings.IndexByte(string(raw), '{')
	if i < 0 {
		return nil, fmt.Errorf("GetStatus: no JSON in response")
	}
	var doc struct {
		Result struct {
			Server struct {
				Groups []struct {
					StreamID string `json:"stream_id"`
					Clients  []struct {
						ID        string `json:"id"`
						Connected bool   `json:"connected"`
					} `json:"clients"`
				} `json:"groups"`
			} `json:"server"`
		} `json:"result"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw[i:])))
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("GetStatus: %w", err)
	}
	var out []SnapClient
	for _, g := range doc.Result.Server.Groups {
		for _, c := range g.Clients {
			out = append(out, SnapClient{ID: c.ID, Connected: c.Connected, StreamID: g.StreamID})
		}
	}
	return out, nil
}

// --------------------------------------------------------------------- capture

const (
	// CaptureRate, CaptureFrameBytes and CaptureBytesPerSecond describe the
	// receiver capture: s16le, stereo, 48 kHz.
	CaptureRate           = 48000
	CaptureFrameBytes     = 4
	CaptureBytesPerSecond = CaptureRate * CaptureFrameBytes // 192000

	// MinGapFrames is the shortest run of exact-zero frames that counts as a
	// delivery gap: 10 ms.
	MinGapFrames = CaptureRate / 100
	// ShortfallRatio is the share of the nominal byte rate below which a
	// sample interval counts as a rate shortfall.
	ShortfallRatio = 0.95

	toneWindowFrames = CaptureRate / 10 // 100 ms
	toneLoudRMS      = 0.02             // full scale 1.0; silence is exactly zero
	toneDominance    = 10.0             // wanted tone's power over every other tone
)

// SessionTones are the eight distinct tones, one per session, in Hz. The
// library of FEAT-047.3 uses session i's tone SessionTones[i].
var SessionTones = []float64{262, 330, 392, 440, 523, 659, 784, 880}

// Gap is a run of exact-zero frames of at least 10 ms inside the audio.
type Gap struct {
	StartMs    int64     `json:"startMs"` // offset from the first non-zero sample
	LengthMs   int64     `json:"lengthMs"`
	DetectedAt time.Time `json:"detectedAt"` // time of the chunk that ended the run
	// ChunkOffsetMs is where the zero run began, from the start of the chunk
	// that ended it (negative: it began in an earlier chunk), and ChunkMs the
	// length of that chunk. With the read time they place the gap in real time
	// (the capture is written at real speed), independent of when it was read
	// (FEAT-047.6).
	ChunkOffsetMs int64 `json:"chunkOffsetMs"`
	ChunkMs       int64 `json:"chunkMs"`
}

// EstimatedStart is the wall-clock time the zero run began, assuming the chunk
// ends at DetectedAt and was written at real speed.
func (g Gap) EstimatedStart() time.Time {
	return g.DetectedAt.Add(time.Duration(g.ChunkOffsetMs-g.ChunkMs) * time.Millisecond)
}

// Shortfall is a sample interval whose bytes were below 95 % of nominal.
type Shortfall struct {
	At       time.Time `json:"at"`
	Interval float64   `json:"intervalSeconds"`
	Bytes    int       `json:"bytes"`
}

// CaptureAnalyser analyses one receiver's capture as a stream of chunks. It
// carries partial frames and the open zero run across chunk boundaries.
type CaptureAnalyser struct {
	TotalBytes int64
	Gaps       []Gap
	Shortfalls []Shortfall
	// ToneWindows counts the 100 ms windows in which one tone clearly
	// dominated, keyed by frequency.
	ToneWindows map[float64]int

	started  bool
	pos      int64 // frames since the first non-zero frame
	zeroRun  int64
	carry    []byte
	win      []float64
	lastAt   time.Time
	haveLast bool

	abs        int64 // frames fed so far, leading silence included
	chunkStart int64 // abs at the start of the chunk being fed
	chunkMs    int64
}

// newGap describes the zero run that ends before frame abs (or at Close).
func (a *CaptureAnalyser) newGap(at time.Time, end int64) Gap {
	return Gap{
		StartMs:       (a.pos - a.zeroRun) * 1000 / CaptureRate,
		LengthMs:      a.zeroRun * 1000 / CaptureRate,
		DetectedAt:    at,
		ChunkOffsetMs: (end - a.zeroRun - a.chunkStart) * 1000 / CaptureRate,
		ChunkMs:       a.chunkMs,
	}
}

// NewCaptureAnalyser returns an empty analyser.
func NewCaptureAnalyser() *CaptureAnalyser {
	return &CaptureAnalyser{ToneWindows: map[float64]int{}}
}

// Feed adds the next chunk, read at `at`. The time since the previous Feed is
// the sample interval for the rate check; the first chunk has none.
func (a *CaptureAnalyser) Feed(at time.Time, chunk []byte) {
	a.TotalBytes += int64(len(chunk))
	if a.haveLast {
		interval := at.Sub(a.lastAt).Seconds()
		if interval > 0 && float64(len(chunk)) < ShortfallRatio*CaptureBytesPerSecond*interval {
			a.Shortfalls = append(a.Shortfalls, Shortfall{At: at, Interval: interval, Bytes: len(chunk)})
		}
	}
	a.lastAt, a.haveLast = at, true
	a.chunkStart = a.abs
	a.chunkMs = int64(len(chunk)) * 1000 / CaptureBytesPerSecond

	buf := chunk
	if len(a.carry) > 0 {
		buf = append(a.carry, chunk...)
	}
	n := len(buf) / CaptureFrameBytes
	for i := 0; i < n; i++ {
		l := int16(binary.LittleEndian.Uint16(buf[i*4:]))   //nolint:gosec // a two-complement reinterpretation of the sample
		r := int16(binary.LittleEndian.Uint16(buf[i*4+2:])) //nolint:gosec // a two-complement reinterpretation of the sample
		a.frame(at, l, r)
	}
	a.carry = append([]byte(nil), buf[n*CaptureFrameBytes:]...)
}

func (a *CaptureAnalyser) frame(at time.Time, l, r int16) {
	zero := l == 0 && r == 0
	idx := a.abs
	a.abs++
	if !a.started {
		if zero {
			return // the lobby before the session starts
		}
		a.started = true
	}
	if zero {
		a.zeroRun++
	} else {
		if a.zeroRun >= MinGapFrames {
			a.Gaps = append(a.Gaps, a.newGap(at, idx))
		}
		a.zeroRun = 0
	}
	a.pos++
	a.win = append(a.win, float64(l)/32768)
	if len(a.win) == toneWindowFrames {
		if f, ok := dominantTone(a.win); ok {
			a.ToneWindows[f]++
		}
		a.win = a.win[:0]
	}
}

// Close ends the capture. A zero run still open is trailing silence: if the
// end of the session was announced (announcedEnd) it is ignored, otherwise it
// counts as a gap when long enough.
func (a *CaptureAnalyser) Close(at time.Time, announcedEnd bool) {
	if a.started && !announcedEnd && a.zeroRun >= MinGapFrames {
		a.Gaps = append(a.Gaps, a.newGap(at, a.abs))
	}
	a.zeroRun = 0
}

// OpenZeroMs is the length of the zero run that is still open, in ms.
func (a *CaptureAnalyser) OpenZeroMs() int64 { return a.zeroRun * 1000 / CaptureRate }

// GapTotals returns the number of gaps, their total length and the longest, in ms.
func (a *CaptureAnalyser) GapTotals() (count int, totalMs, longestMs int64) {
	for _, g := range a.Gaps {
		count++
		totalMs += g.LengthMs
		if g.LengthMs > longestMs {
			longestMs = g.LengthMs
		}
	}
	return
}

// DominantTone returns the tone that dominated most windows and the number of
// windows; 0, 0 if there was none.
func (a *CaptureAnalyser) DominantTone() (hz float64, windows int) {
	for _, f := range SessionTones {
		if n := a.ToneWindows[f]; n > windows {
			hz, windows = f, n
		}
	}
	return
}

// HearsTone reports whether the wanted tone is the dominant one, in at least
// minWindows windows and in at least 90 % of all windows with a clear tone.
func (a *CaptureAnalyser) HearsTone(want float64, minWindows int) bool {
	total := 0
	for _, n := range a.ToneWindows {
		total += n
	}
	got := a.ToneWindows[want]
	return got >= minWindows && got > 0 && float64(got) >= 0.9*float64(total)
}

func goertzelPower(x []float64, freq float64) float64 {
	w := 2 * math.Pi * freq / CaptureRate
	coeff := 2 * math.Cos(w)
	var s1, s2 float64
	for _, v := range x {
		s := v + coeff*s1 - s2
		s2, s1 = s1, s
	}
	p := s1*s1 + s2*s2 - coeff*s1*s2
	n := float64(len(x))
	return p / (n * n)
}

// dominantTone returns the session tone that is toneDominance times stronger
// than every other, if the window is loud enough to count as sound.
func dominantTone(x []float64) (float64, bool) {
	var sq float64
	for _, v := range x {
		sq += v * v
	}
	if math.Sqrt(sq/float64(len(x))) < toneLoudRMS {
		return 0, false
	}
	best, bestP, second := 0.0, 0.0, 0.0
	for _, f := range SessionTones {
		p := goertzelPower(x, f)
		if p > bestP {
			best, second, bestP = f, bestP, p
		} else if p > second {
			second = p
		}
	}
	if bestP >= toneDominance*second {
		return best, true
	}
	return 0, false
}

// ------------------------------------------------------------------ log lines

// LogKind is the class of a snapclient log line.
type LogKind string

const (
	LogNoChunks        LogKind = "no-chunks"         // (Stream) No chunks available
	LogNotEnoughFrames LogKind = "not-enough-frames" // (Stream) Exception: Not enough frames available
	LogMiniBuffer      LogKind = "minibuffer"        // pMiniBuffer->full()
	LogOther           LogKind = "other"
)

// ClassifyLogLine maps one snapclient line to its kind.
func ClassifyLogLine(line string) LogKind {
	switch {
	case strings.Contains(line, "Not enough frames available"):
		return LogNotEnoughFrames
	case strings.Contains(line, "No chunks available"):
		return LogNoChunks
	case strings.Contains(line, "pMiniBuffer->full()"):
		return LogMiniBuffer
	}
	return LogOther
}

// LogCounts counts log lines per kind for one receiver.
type LogCounts struct {
	NoChunks        int `json:"noChunks"`
	NotEnoughFrames int `json:"notEnoughFrames"`
	MiniBuffer      int `json:"miniBuffer"`
	Other           int `json:"other"`
}

// AddLine classifies the line and counts it.
func (c *LogCounts) AddLine(line string) LogKind {
	k := ClassifyLogLine(line)
	switch k {
	case LogNoChunks:
		c.NoChunks++
	case LogNotEnoughFrames:
		c.NotEnoughFrames++
	case LogMiniBuffer:
		c.MiniBuffer++
	default:
		c.Other++
	}
	return k
}

// Starved is the number of lines that show a starved receiver.
func (c LogCounts) Starved() int { return c.NoChunks + c.NotEnoughFrames + c.MiniBuffer }
