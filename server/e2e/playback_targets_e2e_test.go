//go:build e2e

package e2e

// Places that join and leave a running playback, on the real engine
// (FEAT-159.7, FR-PLAY-013, ADR 0126): proven by what the software receiver
// captured.
//
// The songs are sines whose loudness changes at random every 100 ms, so any
// stretch of a capture has one place in its song. Where it lies tells which
// song a speaker plays, whether it went on without a gap or a jump, whether
// two speakers play the same place at the same time, and at what level.

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	songRate = 44100
	// hopsPerSecond is the resolution of the envelopes: one value per 10 ms.
	hopsPerSecond = 100
	hopBytes      = captureRate / hopsPerSecond * captureFrameBytes
	// silentRMS is below every level a member of these tests plays at.
	silentRMS = 0.01
	// matchResidual bounds the part of a stretch's energy that its place in the
	// song does not explain; a wrong place leaves about 0.1.
	matchResidual = 0.04
	// togetherWithin bounds how far apart two receivers of one stream are, the
	// two capture reads included. It shows one shared timeline, far below the
	// stream buffer a late joiner would lag without it; it says nothing of
	// NFR-AUDIO-001, which is about physical outputs.
	togetherWithin = 200 * time.Millisecond
	levelWithinDB  = 1.5
	// joinHeardWithin is the "few seconds" from the addition to the first sound.
	joinHeardWithin = 10 * time.Second
	// The server's authority here: long enough that a node which cannot renew
	// still holds its media client while the removal is listened to, short
	// enough that a crashed node is missed soon.
	targetsValidity    = 10 * time.Second
	targetsRenewWithin = 4 * time.Second
)

// song is a file and its envelope (RMS, full scale 1.0, per 10 ms).
type song struct {
	wav []byte
	env []float64
}

func newSong(freq float64, seed uint64, seconds int) song {
	r := rand.New(rand.NewPCG(seed, seed)) //nolint:gosec // a repeatable test signal
	var s song
	data := make([]byte, 0, seconds*songRate*2)
	var amp float64
	for i := range seconds * songRate {
		if i%(songRate/10) == 0 {
			amp = 0.2 + 0.4*r.Float64()
		}
		if i%(songRate/hopsPerSecond) == 0 {
			s.env = append(s.env, amp/math.Sqrt2)
		}
		v := int16(amp * 32767 * math.Sin(2*math.Pi*freq*float64(i)/songRate))
		data = binary.LittleEndian.AppendUint16(data, uint16(v)) //nolint:gosec // reinterprets the sample's bits
	}
	s.wav = monoWAV(data, songRate)
	return s
}

// envelope is the RMS of every whole 10 ms of a capture.
func envelope(pcm []byte) []float64 {
	out := make([]float64, 0, len(pcm)/hopBytes)
	for i := 0; i+hopBytes <= len(pcm); i += hopBytes {
		var sum float64
		for f := i; f < i+hopBytes; f += captureFrameBytes {
			l := float64(int16(binary.LittleEndian.Uint16(pcm[f:])))   //nolint:gosec // reinterprets the sample's bits
			r := float64(int16(binary.LittleEndian.Uint16(pcm[f+2:]))) //nolint:gosec // reinterprets the sample's bits
			v := (l + r) / 2 / 32768
			sum += v * v
		}
		out = append(out, math.Sqrt(sum/(hopBytes/captureFrameBytes)))
	}
	return out
}

// place is where a stretch of a capture lies in a song: the hop it starts at,
// the gain it was played with and the part of its energy left unexplained.
type place struct {
	at             int
	gain, residual float64
}

func (s song) find(env []float64) place {
	best := place{residual: math.Inf(1)}
	var cc float64
	for _, c := range env {
		cc += c * c
	}
	for at := 0; at+len(env) <= len(s.env); at++ {
		var cs, ss float64
		for i, c := range env {
			cs += c * s.env[at+i]
			ss += s.env[at+i] * s.env[at+i]
		}
		if r := 1 - cs*cs/(cc*ss); r < best.residual {
			best = place{at: at, gain: cs / ss, residual: r}
		}
	}
	return best
}

// continuous fails when the capture, from its first sound on, has a silence, a
// jump or a stretch that is not this song.
func continuous(t *testing.T, s song, pcm []byte, what string) {
	t.Helper()
	env := envelope(pcm)
	for len(env) > 0 && env[0] < silentRMS {
		env = env[1:]
	}
	if len(env) < 4*hopsPerSecond {
		t.Fatalf("%s: only %d x 10 ms of sound", what, len(env))
	}
	env = env[10 : len(env)-2] // the edges of a running capture
	for i, v := range env {
		if v < silentRMS {
			t.Errorf("%s: silent %d ms into %d ms of sound", what, i*10, len(env)*10)
			return
		}
	}
	first, worst := 0, 0.0
	for i := 0; i+hopsPerSecond <= len(env); i += hopsPerSecond {
		p := s.find(env[i : i+hopsPerSecond])
		if i == 0 {
			first = p.at
		}
		worst = max(worst, p.residual)
		if off := p.at - i - first; p.residual > matchResidual || off < -5 || off > 5 {
			t.Errorf("%s: second %d is off by %d ms (residual %.3f), want the song to go on", what, i/hopsPerSecond, off*10, p.residual)
			return
		}
	}
	t.Logf("%s: %d s without a gap or jump (worst residual %.3f)", what, len(env)/hopsPerSecond, worst)
}

// lastPlace locates the last 2 s of a capture.
func lastPlace(t *testing.T, s song, pcm []byte, what string) place {
	t.Helper()
	env := envelope(pcm)
	if len(env) < 2*hopsPerSecond {
		t.Fatalf("%s: the capture holds only %d x 10 ms", what, len(env))
	}
	p := s.find(env[len(env)-2*hopsPerSecond:])
	if p.residual > matchResidual {
		t.Fatalf("%s: the last 2 s are not the song (residual %.3f)", what, p.residual)
	}
	return p
}

// Verifies: FR-PLAY-013 (BUG-188: a capture that is just long enough for heard is found in its song, wherever in a
// 100 ms window the sound begins)
func TestHeardIsEnoughForLastPlace(t *testing.T) {
	s := newSong(784, 2, 5)
	for silence := range hopsPerSecond / 10 {
		var pcm []byte
		for hop := 0; loudWindows(pcm) < heardWindows; hop++ {
			var amp float64
			if hop >= silence {
				amp = s.env[hop-silence] * math.Sqrt2
			}
			for i := range hopBytes / captureFrameBytes {
				v := int16(amp * 32767 * math.Sin(2*math.Pi*784*float64(i)/captureRate))
				pcm = binary.LittleEndian.AppendUint16(pcm, uint16(v)) //nolint:gosec // reinterprets the sample's bits
				pcm = binary.LittleEndian.AppendUint16(pcm, uint16(v)) //nolint:gosec // reinterprets the sample's bits
			}
		}
		lastPlace(t, s, pcm, fmt.Sprintf("a capture with %d ms of silence before the song", silence*10))
	}
}

// together fails when the two media clients do not play the same place of the
// song now; it returns their gains. The captures need 3 s of sound.
func (f *playbackFixture) together(s song, mcA, mcB, what string) (gainA, gainB float64) {
	f.t.Helper()
	time.Sleep(3 * time.Second)
	a, b := f.receiver.capture(mcA), f.receiver.capture(mcB)
	pa, pb := lastPlace(f.t, s, a, what), lastPlace(f.t, s, b, what)
	apart := time.Duration(pa.at-pb.at) * 10 * time.Millisecond
	f.t.Logf("%s: %s apart", what, apart)
	if apart.Abs() > togetherWithin {
		f.t.Errorf("%s: the two speakers are %s apart, want at most %s", what, apart, togetherWithin)
	}
	return pa.gain, pb.gain
}

// wantLevel checks a gain against the gain ref of a speaker at level 100 and
// the quadratic volume curve of ADR 0076.
func wantLevel(t *testing.T, gain, ref float64, level int, what string) {
	t.Helper()
	got, want := 20*math.Log10(gain/ref), 40*math.Log10(float64(level)/100)
	t.Logf("%s: %.1f dB, want %.1f dB (level %d)", what, got, want, level)
	if math.Abs(got-want) > levelWithinDB {
		t.Errorf("%s plays at %.1f dB, want %.1f dB", what, got, want)
	}
}

func (f *playbackFixture) addPlace(sid, kind, id string, takeOver bool) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions/"+sid+"/targets", map[string]any{"target": map[string]any{"kind": kind, "id": id}, "takeOver": takeOver}, nil)
}

func (f *playbackFixture) removePlace(sid, kind, id string) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions/"+sid+"/targets/remove", map[string]any{"target": map[string]any{"kind": kind, "id": id}}, nil)
}

// removeOK takes a speaker out and checks what its node answered.
func (f *playbackFixture) removeOK(sid string, sp simSpeaker, result string) {
	f.t.Helper()
	a := f.removePlace(sid, "speaker", sp.speakerID)
	f.admin.want(a, http.StatusOK, "", "removePlaybackTarget")
	if got := stopResults(a); len(got) != 1 || got[sp.speakerID] != result {
		f.t.Errorf("removePlaybackTarget members = %v, want %s %s", got, sp.speakerID, result)
	}
}

func (f *playbackFixture) savedVolume(sp simSpeaker, volume int) {
	f.t.Helper()
	f.admin.want(f.admin.send("PATCH", "/speakers/"+sp.speakerID, map[string]any{"savedVolume": volume}, nil), http.StatusOK, "", "updateSpeaker savedVolume")
}

// heardWindows is how much sound heard waits for, in 100 ms windows: more than
// the 2 s that lastPlace reads. The first window may begin in the silence
// before the song, and no place of a song has silence before it (BUG-188).
const heardWindows = 25

// heard waits for more than 2 s of sound in the capture of a media client.
func (f *playbackFixture) heard(mediaClient, what string) {
	f.t.Helper()
	f.awaitCapture(mediaClient, heardWithin, what, func(pcm []byte) bool { return loudWindows(pcm) >= heardWindows })
}

// silentFor empties the capture and fails when sound arrives within d.
func (f *playbackFixture) silentFor(mediaClient string, d time.Duration, what string) {
	f.t.Helper()
	f.receiver.truncate(mediaClient)
	time.Sleep(d)
	if n := loudWindows(f.receiver.capture(mediaClient)); n != 0 {
		f.t.Errorf("%s: %d x 100 ms of sound within %s, want none", what, n, d)
	}
}

// Verifies: FR-PLAY-013, FR-PLAY-012, FR-AUDIO-010, NFR-AUDIO-006 (on the real snapserver, decoder,
// node-sim and software receiver: an added room plays the same song at the same time at saved volume x
// master, a removed speaker is silent even when its node never hears of it, takeover, addition while
// paused, a node that restarts or crashes while it joins, a Bluetooth receiver; the others play on
// without a gap)
// Expected run time: about 90 s, the stack included.
func TestPlaybackTargets(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixtureWith(t, targetsValidity, targetsRenewWithin)
	a, b := f.addSpeaker("Kitchen"), f.addSpeaker("Office speaker")
	c, d := f.addSpeaker("Deck"), f.addSpeaker("Grill")
	office := mustCreate(f, "/rooms", map[string]any{"name": "Office"}, "createRoom")
	f.admin.want(f.admin.send("POST", "/rooms/"+office+"/members", map[string]any{"addSpeakerIds": []string{b.speakerID}}, nil), 200, "", "changeRoomMembers")
	party := mustCreate(f, "/speaker-groups", map[string]any{"name": "Party", "speakerIds": []string{c.speakerID, d.speakerID}}, "createSpeakerGroup")
	f.savedVolume(b, 60)
	lib := f.newLibrary("Targets library")
	one, two := newSong(587, 1, 200), newSong(784, 2, 90)
	oneID, twoID := f.upload(lib, "", "one.wav", one.wav), f.upload(lib, "", "two.wav", two.wav)

	// Smoke 1: add a room.
	sid, mcA := f.startFileOK(a, lib, oneID)
	f.heard(mcA, "the song on the first speaker")
	pos0, t0 := positionMs(f.session(sid)), time.Now()
	f.admin.want(f.addPlace(sid, "room", office, false), http.StatusOK, "", "addPlaybackTarget of a room")
	added := time.Now()
	mcB := f.waitJoined(b)
	f.awaitCapture(mcB, joinHeardWithin, "sound in the added room", func(pcm []byte) bool { return loudWindows(pcm) > 0 })
	t.Logf("the added room was heard %s after the addition", time.Since(added).Round(100*time.Millisecond))
	f.waitPlaying(sid, 2)
	gainA, gainB := f.together(one, mcA, mcB, "the first speaker and the added room")
	wantLevel(t, gainB, gainA, 60, "the added room")
	pos1, t1 := positionMs(f.session(sid)), time.Now()
	if drift := time.Duration(pos1-pos0)*time.Millisecond - t1.Sub(t0); drift.Abs() > 1500*time.Millisecond {
		t.Errorf("the reported position went from %d to %d ms in %s, want no jump", pos0, pos1, t1.Sub(t0))
	}
	continuous(t, one, f.receiver.capture(mcA), "the first speaker while the room joined")

	// Smoke 2: take the first speaker out.
	f.removeOK(sid, a, "confirmed")
	if pb, _ := f.admin.send("GET", "/speakers/"+a.speakerID, nil, nil).body["playback"].(map[string]any); pb["state"] != "idle" {
		t.Errorf("the removed speaker's playback = %v, want idle", pb)
	}
	time.Sleep(time.Second) // what was under way to the receiver
	f.silentFor(mcA, 2*time.Second, "the removed speaker")
	cur := f.session(sid)
	if origin, _ := cur.body["origin"].(map[string]any); cur.str("originName") != "Office" || origin["kind"] != "room" || origin["id"] != office {
		t.Errorf("after the removal the origin is %v (%q), want the room Office", cur.body["origin"], cur.str("originName"))
	}
	other, mcOther := f.startFileOK(a, lib, twoID)
	f.heard(mcOther, "another song on the freed speaker")
	lastPlace(t, two, f.receiver.capture(mcOther), "the freed speaker's own song")
	continuous(t, one, f.receiver.capture(mcB), "the room while the first speaker left")
	f.release(a, other)

	// Takeover of one speaker of another playback.
	st := f.startFile("speakerGroup", party, lib, twoID)
	f.admin.want(st, 201, "", "startPlayback on the group")
	group := st.str("id")
	f.waitPlaying(group, 2)
	oldC, mcD := f.waitJoined(c), f.waitJoined(d)
	f.heard(oldC, "the group's song on Deck")
	f.receiver.truncate(mcD)
	f.heard(mcD, "the group's song on Grill")
	f.admin.want(f.addPlace(sid, "speaker", c.speakerID, false), http.StatusConflict, "speaker_busy", "addPlaybackTarget of a busy speaker without takeOver")
	f.receiver.truncate(mcB)
	f.admin.want(f.addPlace(sid, "speaker", c.speakerID, true), http.StatusOK, "", "addPlaybackTarget with takeOver")
	f.waitPlaying(sid, 2)
	f.waitPlaying(group, 1)
	var mcC string
	waitFor(t, heardWithin, "Deck joining the other stream", func() bool {
		mr := getSim(t, f.sim, c.simID).MediaReceiver
		if mr == nil || !mr.Joined || mr.MediaClientID == oldC {
			return false
		}
		mcC = mr.MediaClientID
		return true
	})
	f.heard(mcC, "the first song on Deck")
	f.together(one, mcB, mcC, "the room and the speaker taken over")
	continuous(t, two, f.receiver.capture(mcD), "the other speaker of the group during the takeover")
	continuous(t, one, f.receiver.capture(mcB), "the room during the takeover")
	f.release(d, group)
	f.removeOK(sid, c, "confirmed")

	// Added while paused: nothing sounds before the resume. With a master of
	// 80, the added speaker's saved 80 plays at level 64.
	f.savedVolume(d, 80)
	f.admin.want(f.control(sid, "pause"), http.StatusOK, "", "pausePlayback")
	f.admin.want(f.admin.send("PUT", "/playback/sessions/"+sid+"/master-volume", map[string]any{"incarnation": f.incarnationOf(sid), "volume": 80}, nil), http.StatusOK, "", "setMasterVolume")
	f.receiver.truncate(mcB)
	f.admin.want(f.addPlace(sid, "speaker", d.speakerID, false), http.StatusOK, "", "addPlaybackTarget while paused")
	mcD = f.waitJoined(d)
	f.silentFor(mcD, 3*time.Second, "the speaker added while paused")
	if n := loudWindows(f.receiver.capture(mcB)); n > 10 { // what was under way at the pause
		t.Errorf("the paused room sounded for %d x 100 ms, want silence", n)
	}
	f.receiver.truncate(mcB)
	f.admin.want(f.control(sid, "resume"), http.StatusOK, "", "resumePlayback")
	f.waitPlaying(sid, 2)
	f.heard(mcD, "the added speaker after the resume")
	f.heard(mcB, "the room after the resume")
	gainB, gainD := f.together(one, mcB, mcD, "the room and the speaker added while paused")
	wantLevel(t, gainB, gainA, 48, "the room under the master volume")
	wantLevel(t, gainD, gainA, 64, "the speaker added while paused")
	f.receiver.truncate(mcB) // continuity of the room from here to the end

	// A node that restarts while it joins: its prepares never get through
	// until after the restart.
	f.removeOK(sid, d, "confirmed")
	setFault(t, f.sim, d.simID, "prepareNodeSession", simclient.Fault{Kind: "drop", Sticky: true})
	prepares := countRecv(f, d, "prepareNodeSession")
	f.admin.want(f.addPlace(sid, "speaker", d.speakerID, false), http.StatusOK, "", "addPlaybackTarget of a node that cannot be prepared")
	waitFor(t, stateWithin, "a prepare of the joining node", func() bool { return countRecv(f, d, "prepareNodeSession") > prepares })
	if got := f.memberStatus(sid, d); got == "playing" || got == "" {
		t.Errorf("member status while the node cannot be prepared = %q, want a member that does not play", got)
	}
	f.lifecycle(d, "restart")
	f.joinsAfterFault(sid, d, "after the restart")

	// A node that crashes while it joins: prepared, not yet granted.
	f.removeOK(sid, d, "confirmed")
	f.waitNotJoined(d)
	setFault(t, f.sim, d.simID, "renewPlaybackAuthority", simclient.Fault{Kind: simclient.FaultNoRenewal})
	f.admin.want(f.addPlace(sid, "speaker", d.speakerID, false), http.StatusOK, "", "addPlaybackTarget before a crash")
	f.waitLocal(d, "prepared joining node", stateWithin, func(ls *simclient.LocalSession) bool { return ls != nil && ls.SessionID == sid })
	f.lifecycle(d, "crash")
	mcD = f.joinsAfterFault(sid, d, "after the crash")
	f.together(one, mcB, mcD, "the room and the node that crashed")

	// A node that hears nothing of its removal keeps its media client until its
	// authority lapses; the server has taken it off the stream all the same.
	setFault(t, f.sim, d.simID, "renewPlaybackAuthority", simclient.Fault{Kind: simclient.FaultNoRenewal})
	setFault(t, f.sim, d.simID, "stopNodeSession", simclient.Fault{Kind: "drop", Sticky: true})
	f.removeOK(sid, d, "unconfirmed")
	time.Sleep(time.Second)
	f.silentFor(mcD, 3*time.Second, "the speaker whose node did not answer the removal")
	if mr := getSim(t, f.sim, d.simID).MediaReceiver; mr == nil || !mr.Joined || mr.MediaClientID != mcD {
		t.Errorf("the node's media client = %+v, want %s still running, so that only the server can have silenced it", mr, mcD)
	}
	if err := f.sim.ClearFaults(t.Context(), d.simID); err != nil {
		t.Fatal(err)
	}
	continuous(t, one, f.receiver.capture(mcB), "the room through the joins and the removals")
	f.release(b, sid)

	// Bluetooth: an added receiver hears the phone; the phone's speaker stays.
	bt := f.startBluetooth("Phone speaker")
	f.streamStart(bt.sp, simclient.CaptureStreamRequest{})
	f.heard(bt.mediaClient, "the phone on its speaker")
	f.admin.want(f.addPlace(bt.sid, "speaker", a.speakerID, false), http.StatusOK, "", "addPlaybackTarget to a Bluetooth session")
	mcA = f.waitJoined(a)
	f.receiver.truncate(mcA)
	f.heard(mcA, "the phone on the added speaker")
	f.admin.want(f.removePlace(bt.sid, "speaker", bt.sp.speakerID), http.StatusConflict, "member_required", "removePlaybackTarget of the phone's speaker")
	f.waitPlaying(bt.sid, 2)
	f.receiver.truncate(mcA)
	f.receiver.truncate(bt.mediaClient)
	f.heard(mcA, "the added speaker after the refusal")
	f.heard(bt.mediaClient, "the phone's speaker after the refusal")
	f.stopIfLive(bt.sid)
}

// joinsAfterFault clears the node's faults, waits until the added speaker
// plays and is heard, and returns its media client.
func (f *playbackFixture) joinsAfterFault(sid string, sp simSpeaker, what string) string {
	f.t.Helper()
	if err := f.sim.ClearFaults(f.t.Context(), sp.simID); err != nil {
		f.t.Fatal(err)
	}
	f.waitMember(sid, sp, "playing", targetsValidity+stateWithin)
	mc := f.waitJoined(sp)
	f.receiver.truncate(mc)
	f.heard(mc, "the joining speaker "+what)
	return mc
}
