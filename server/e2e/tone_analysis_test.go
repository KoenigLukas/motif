//go:build e2e

package e2e

// Analysis of what the software receiver captured (FEAT-040.11): which of the
// seven fixture tones (server/deploy/library-fixture/tones/README.md) is in a
// raw s16le, 48 kHz, stereo capture.

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"time"
)

const (
	captureRate       = 48000 // the receiver's snapclient output: s16le, 48 kHz, stereo
	captureFrameBytes = 4
	windowFrames      = captureRate / 10 // 100 ms
	windowBytes       = windowFrames * captureFrameBytes
	// loudRMS is the floor (full scale 1.0) above which a window counts as
	// sound. The fixture tones have an amplitude of 1/8 to 1/4 of full scale
	// (RMS 0.09 to 0.18); the silence of a snapclient is exactly zero.
	loudRMS = 0.02
	// dominance is how many times stronger the wanted tone's Goertzel power
	// must be than that of every other fixture tone in a window.
	dominance = 10.0
)

// fixtureTones are the frequencies of the seven fixture files, in Hz.
var fixtureTones = []float64{440, 523, 587, 659, 698, 784, 880}

// goertzel returns the power of x at freq (the squared magnitude of one DFT
// bin, not normalised by the window length).
func goertzel(x []float64, freq float64, rate int) float64 {
	k := 2 * math.Cos(2*math.Pi*freq/float64(rate))
	var s1, s2 float64
	for _, v := range x {
		s0 := v + k*s1 - s2
		s2, s1 = s1, s0
	}
	return s1*s1 + s2*s2 - k*s1*s2
}

// window is the analysis of one 100 ms window of the capture.
type window struct {
	index int
	rms   float64
	loud  bool
	// freq is the fixture tone with the most power in the window, ratio how
	// many times stronger it is than the next one. Both are zero for a
	// window that is not loud.
	freq  float64
	ratio float64
}

// pure reports a loud window whose strongest fixture tone dominates the others.
func (w window) pure() bool { return w.loud && w.ratio >= dominance }

// analyseWindows splits the capture into whole 100 ms windows (a trailing
// partial window is ignored), mixes left and right into one channel and
// measures each window.
func analyseWindows(pcm []byte) []window {
	var out []window
	mono := make([]float64, windowFrames)
	for i := 0; (i+1)*windowBytes <= len(pcm); i++ {
		chunk := pcm[i*windowBytes : (i+1)*windowBytes]
		var sum float64
		for f := range windowFrames {
			l := float64(int16(binary.LittleEndian.Uint16(chunk[f*4:]))) / 32768   //nolint:gosec // reinterprets the sample's bits
			r := float64(int16(binary.LittleEndian.Uint16(chunk[f*4+2:]))) / 32768 //nolint:gosec // reinterprets the sample's bits
			mono[f] = (l + r) / 2
			sum += mono[f] * mono[f]
		}
		w := window{index: i, rms: math.Sqrt(sum / windowFrames)}
		if w.rms > loudRMS {
			w.loud = true
			var best, second float64
			for _, ft := range fixtureTones {
				p := goertzel(mono, ft, captureRate)
				if p > best {
					best, second, w.freq = p, best, ft
				} else if p > second {
					second = p
				}
			}
			w.ratio = best / math.Max(second, 1e-12)
		}
		out = append(out, w)
	}
	return out
}

// medianRMS is the median RMS (full scale 1.0) of the 100 ms windows of pcm.
func medianRMS(pcm []byte) float64 {
	var r []float64
	for _, w := range analyseWindows(pcm) {
		r = append(r, w.rms)
	}
	if len(r) == 0 {
		return 0
	}
	slices.Sort(r)
	return r[len(r)/2]
}

// loudWindows counts the windows above the floor.
func loudWindows(pcm []byte) int {
	n := 0
	for _, w := range analyseWindows(pcm) {
		if w.loud {
			n++
		}
	}
	return n
}

// checkTone verifies that the capture, ignoring its leading and trailing
// silence and the first and last loud window (a tone starts and ends inside a
// window), holds at least minWindows loud windows and that in every one the
// wanted tone dominates the other six by the factor `dominance`.
func checkTone(pcm []byte, want float64, minWindows int) error {
	var loud []window
	for _, w := range analyseWindows(pcm) {
		if w.loud {
			loud = append(loud, w)
		}
	}
	if len(loud) < minWindows+2 {
		return fmt.Errorf("%d loud windows (100 ms each) in the capture of %d bytes, want at least %d", len(loud), len(pcm), minWindows+2)
	}
	for _, w := range loud[1 : len(loud)-1] {
		if w.freq != want || !w.pure() {
			return fmt.Errorf("window %d (rms %.3f): strongest tone %.0f Hz at %.1fx the next, want %.0f Hz at least %.0fx", w.index, w.rms, w.freq, w.ratio, want, dominance)
		}
	}
	return nil
}

// longestQuiet is the longest stretch of near silence in pcm.
func longestQuiet(pcm []byte) time.Duration {
	const quiet = 328 // 1 % of full scale, far below the fixture tones
	longest, run := 0, 0
	for i := 0; i+captureFrameBytes <= len(pcm); i += captureFrameBytes {
		v := int16(binary.LittleEndian.Uint16(pcm[i:])) //nolint:gosec // reinterprets the sample's bits
		if v > quiet || v < -quiet {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return time.Duration(longest) * time.Second / captureRate
}

// toneRun is a stretch of consecutive pure windows of one fixture tone.
type toneRun struct {
	freq    float64
	start   int // index of the first window
	windows int
}

// toneRuns returns the runs of at least minWindows pure windows, in order.
// A silent, mixed or other-tone window ends a run.
func toneRuns(pcm []byte, minWindows int) []toneRun {
	var runs []toneRun
	var cur *toneRun
	flush := func() {
		if cur != nil && cur.windows >= minWindows {
			runs = append(runs, *cur)
		}
		cur = nil
	}
	for _, w := range analyseWindows(pcm) {
		switch {
		case !w.pure():
			flush()
		case cur != nil && cur.freq == w.freq:
			cur.windows++
		default:
			flush()
			cur = &toneRun{freq: w.freq, start: w.index, windows: 1}
		}
	}
	flush()
	return runs
}

// runFreqs lists the frequencies of the runs.
func runFreqs(runs []toneRun) []float64 {
	var out []float64
	for _, r := range runs {
		out = append(out, r.freq)
	}
	return out
}
