//go:build e2e

package e2e

import (
	"encoding/binary"
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// The two songs of TestSkipWithoutLeftover: each starts with skipStartMs of a
// tone of its own, so that a beginning that is cut off shows too. Every
// frequency has whole periods in a window of skipWindow.
const (
	skipStartMs = 200
	skipStart   = 1800.0
	skipWindow  = captureRate / 200 // 5 ms
)

var skipTones = [2]float64{600, 3000}

// skipSong is a WAV of skipStartMs of skipStart followed by a long tone.
func skipSong(tone float64) []byte {
	const seconds = 120
	data := make([]byte, 0, seconds*captureRate*2)
	for i := range seconds * captureRate {
		freq := tone
		if i < skipStartMs*captureRate/1000 {
			freq = skipStart
		}
		v := int16(0.25 * 32767 * math.Sin(2*math.Pi*freq*float64(i)/captureRate))
		data = binary.LittleEndian.AppendUint16(data, uint16(v)) //nolint:gosec // reinterprets the sample's bits
	}
	return monoWAV(data, captureRate)
}

// skipHeard measures the sound in pcm in steps of 5 ms: how long something else
// is heard before the beginning of a song, how long that beginning is, and how
// long the song's tone is heard after it. The steps begin with the first sound,
// so that none holds only the first few samples of a tone, which name no tone.
func skipHeard(pcm []byte) (before, start, tone time.Duration) {
	const step = 5 * time.Millisecond
	left := make([]float64, skipWindow)
	first := 0
	for first+captureFrameBytes <= len(pcm) && binary.LittleEndian.Uint16(pcm[first:]) == 0 {
		first += captureFrameBytes
	}
	for at := first; at+skipWindow*captureFrameBytes <= len(pcm); at += skipWindow * captureFrameBytes {
		sum := 0.0
		for i := range left {
			left[i] = float64(int16(binary.LittleEndian.Uint16(pcm[at+i*captureFrameBytes:]))) / 32768 //nolint:gosec // reinterprets the sample's bits
			sum += left[i] * left[i]
		}
		if math.Sqrt(sum/skipWindow) < loudRMS {
			continue
		}
		p := goertzel(left, skipStart, captureRate)
		switch {
		case p > goertzel(left, skipTones[0], captureRate) && p > goertzel(left, skipTones[1], captureRate):
			start += step
		case start == 0:
			before += step
		default:
			tone += step
		}
	}
	return before, start, tone
}

// Verifies: FR-AUDIO-017 (BUG-181: after Next, Previous, a chosen song, a jump in the song and a resume nothing of
// what played before is heard, and what comes is heard from its beginning)
// Expected run time: about 90 s for the stack and 60 s for the changes.
func TestSkipWithoutLeftover(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Skip speaker")
	lib := f.newLibrary("Skip library")
	folder := f.newFolder(lib, "Skip duo")
	for i, tone := range skipTones {
		f.upload(lib, folder, "0"+strconv.Itoa(i+1)+".wav", skipSong(tone))
	}
	sid, mc := f.startFileOK(sp, lib, folder)
	defer func() { f.release(sp, sid) }()
	f.repeat(sid, "all")
	playing := func(pcm []byte) bool { _, _, tone := skipHeard(pcm); return tone > 300*time.Millisecond }
	f.awaitCapture(mc, heardWithin, "the first song", playing)

	change := func(op string, body map[string]any) answer {
		body["incarnation"] = f.incarnationOf(sid)
		return f.admin.send("POST", "/playback/sessions/"+sid+"/"+op, body, nil)
	}
	changes := []struct {
		name string
		do   func(i int) answer
	}{
		{"next", func(int) answer { return change("next", map[string]any{}) }},
		{"play-item", func(i int) answer {
			q := f.admin.send("GET", "/playback/sessions/"+sid+"/queue", nil, nil)
			return change("play-item", map[string]any{"queueRevision": q.body["queueRevision"], "position": i % 2})
		}},
		{"seek", func(int) answer { return f.seek(sid, 0) }},
		{"previous", func(int) answer { return change("previous", map[string]any{}) }},
		{"resume", func(int) answer {
			f.admin.want(f.control(sid, "pause"), http.StatusOK, "", "pausePlayback")
			f.admin.want(f.seek(sid, 0), http.StatusOK, "", "seekPlayback while paused")
			return f.control(sid, "resume")
		}},
	}
	for i := range 5 * len(changes) {
		c := changes[i%len(changes)]
		f.admin.want(c.do(i), http.StatusOK, "", c.name)
		// What is written from now on is heard after the stream buffer of 1 s.
		time.Sleep(300 * time.Millisecond)
		f.receiver.truncate(mc)
		before, start, _ := skipHeard(f.awaitCapture(mc, heardWithin, "the song after "+c.name, playing))
		t.Logf("%s %d: %s of what played before, %s of the beginning", c.name, i, before, start)
		if before > 0 {
			t.Errorf("%s %d: %s of what played before is heard", c.name, i, before)
		}
		if start < (skipStartMs-10)*time.Millisecond {
			t.Errorf("%s %d: only %s of the first %d ms are heard", c.name, i, start, skipStartMs)
		}
	}
}
