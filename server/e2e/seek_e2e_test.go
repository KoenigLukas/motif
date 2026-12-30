//go:build e2e

package e2e

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func (f *playbackFixture) incarnationOf(sid string) int {
	f.t.Helper()
	inc, _ := f.session(sid).body["incarnation"].(float64)
	return int(inc)
}

// seek sends seekPlayback bound to the session's present incarnation.
func (f *playbackFixture) seek(sid string, positionMs int) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions/"+sid+"/seek", map[string]any{"incarnation": f.incarnationOf(sid), "positionMs": positionMs}, nil)
}

// control sends pausePlayback or resumePlayback bound to the session's present incarnation.
func (f *playbackFixture) control(sid, verb string) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions/"+sid+"/"+verb, map[string]any{"incarnation": f.incarnationOf(sid)}, nil)
}

func (f *playbackFixture) durationMs(sid string) int {
	f.t.Helper()
	d, _ := fileOf(f.session(sid))["mediaDurationMs"].(float64)
	return int(d)
}

// resumeHearing resumes the paused session and waits until the capture plays the first tone again.
func (f *playbackFixture) resumeHearing(sid, mc string) {
	f.t.Helper()
	f.receiver.truncate(mc)
	f.admin.want(f.control(sid, "resume"), http.StatusOK, "", "resumePlayback")
	f.waitPlaying(sid, 1)
	f.awaitCapture(mc, heardWithin, "the first tone again after the resume", func(pcm []byte) bool { return hears(pcm, 587) })
}

// Verifies: FR-AUDIO-017, IR-AUDIO-003 (seekPlayback on the real decoder: a seek while paused keeps the session
// paused at the new position and the resume plays from there; a seek to the last second of the first file ends
// it early and the second tone follows; ADR 0165: in a session that goes on by itself the server takes an
// item it had prepared)
// Expected run time: about 90 s for the stack and 30 s for the files.
func TestFileSeek(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Seek speaker")
	lib := f.newLibrary("Seek library")
	folder := f.newFolder(lib, "Seek duo")
	f.uploadTone(lib, folder, "tone-587hz-16bit.wav", "01-587.wav")
	f.uploadTone(lib, folder, "tone-659hz-24bit.wav", "02-659.wav")

	// The first file is 3 s long and has to be there still at every step, however slow the machine is.
	sid, mc := f.startRepeatingOK(sp, lib, folder)
	defer func() { f.release(sp, sid) }()
	f.awaitCapture(mc, heardWithin, "the first tone", func(pcm []byte) bool { return hears(pcm, 587) })

	// Paused: the answer stays paused at the chosen position, one incarnation step.
	f.admin.want(f.control(sid, "pause"), http.StatusOK, "", "pausePlayback")
	before := f.incarnationOf(sid)
	if dur := f.durationMs(sid); dur < 2000 {
		t.Fatalf("mediaDurationMs = %d, want a known duration of about 3000", dur)
	}
	a := f.seek(sid, 1000)
	f.admin.want(a, http.StatusOK, "", "seekPlayback while paused")
	if got := a.str("sourceStatus"); got != "paused" {
		t.Errorf("sourceStatus after a seek while paused = %q, want paused", got)
	}
	if p := positionMs(a); p != 1000 {
		t.Errorf("mediaPositionMs after the seek = %d, want 1000", p)
	}
	if inc, _ := a.body["incarnation"].(float64); int(inc) != before+1 {
		t.Errorf("incarnation after the seek = %v, want %d", a.body["incarnation"], before+1)
	}
	f.resumeHearing(sid, mc)

	// Connected: a seek to the last 700 ms ends the first file well before its natural end. From its start, so
	// that it does not end by itself once it no longer repeats.
	f.admin.want(f.seek(sid, 0), http.StatusOK, "", "seekPlayback to the start")
	f.repeat(sid, "off")
	f.waitFile(sid, "01-587.wav", heardWithin)
	start := time.Now()
	f.admin.want(f.seek(sid, f.durationMs(sid)-700), http.StatusOK, "", "seekPlayback while connected")
	f.waitFile(sid, "02-659.wav", heardWithin)
	t.Logf("the advance after the seek took %s", time.Since(start))
	f.awaitCapture(mc, heardWithin, "the second tone after the seek", func(pcm []byte) bool {
		runs := runFreqs(toneRuns(pcm, minToneWindows))
		return len(runs) > 0 && runs[len(runs)-1] == 659
	})

	// Around the queue again and again: a change of song comes every 3 s, so a slow look misses one, not all.
	f.release(sp, sid)
	sid, _ = f.startFileOK(sp, lib, folder)
	f.repeat(sid, "all")
	waitFor(t, heardWithin, "a prepared item taken by the server", func() bool {
		return slices.ContainsFunc(f.logLines("server"), func(l string) bool {
			return strings.Contains(l, "prepared item taken") && strings.Contains(l, sid)
		})
	})
}
