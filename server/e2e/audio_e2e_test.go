//go:build e2e

package e2e

// End-to-end tests of real sound (FEAT-040.11, ADR 0073): a file the server's
// decoder reads reaches node-sim's software receiver through snapserver, and
// the receiver's capture is analysed for the tone the file holds (see
// tone_analysis_test.go). They run in the playback fixture (real server image,
// the audio and decoder services, node-sim with -media-receiver, the receiver
// service). The tone files are uploaded into a server-created library, because
// the Compose files mount only deploy/library-fixture/music.
//
// Assumptions about the server's wiring (FEAT-040.8 and .9) are named in the
// comments of the tests that rely on them.

import (
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	receiverImage = "motif-receiver:local" // built by `task image:receiver`
	// heardWithin bounds start, preparation, joining, the stream buffer and the
	// first sound.
	heardWithin = 40 * time.Second
	// minToneWindows is 1.5 s of sound in 100 ms windows.
	minToneWindows = 15
	// maxSilence is the longest silence between two songs (ADR 0167). Without
	// the follower it is over a second.
	maxSilence = 30 * time.Millisecond
)

// receiverClient talks to the software receiver's control interface (the
// published 127.0.0.1 port of the receiver service).
type receiverClient struct {
	t    *testing.T
	base string
	http *http.Client
}

func (r *receiverClient) do(method, path string) (int, []byte) {
	r.t.Helper()
	req, err := http.NewRequestWithContext(r.t.Context(), method, r.base+path, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	resp, err := r.http.Do(req)
	if err != nil {
		r.t.Fatalf("receiver %s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

// capture returns the raw capture (s16le, 48 kHz, stereo) of a media client; nil when there is none.
func (r *receiverClient) capture(hostID string) []byte {
	r.t.Helper()
	code, body := r.do(http.MethodGet, "/captures/"+hostID)
	switch code {
	case http.StatusOK:
		return body
	case http.StatusNotFound:
		return nil
	}
	r.t.Fatalf("receiver GET /captures/%s answered %d", hostID, code)
	return nil
}

// truncate empties the capture of a media client (404, no capture, is fine).
func (r *receiverClient) truncate(hostID string) {
	r.t.Helper()
	if code, _ := r.do(http.MethodDelete, "/captures/"+hostID); code != http.StatusNoContent && code != http.StatusNotFound {
		r.t.Fatalf("receiver DELETE /captures/%s answered %d", hostID, code)
	}
}

// toneFile is one fixture file (deploy/library-fixture/tones/README.md).
type toneFile struct {
	file string
	freq float64
}

var toneFiles = []toneFile{
	{"tone-440hz.mp3", 440},
	{"tone-523hz.flac", 523},
	{"tone-587hz-16bit.wav", 587},
	{"tone-659hz-24bit.wav", 659},
	{"tone-698hz.m4a", 698},
	{"tone-784hz.ogg", 784},
	{"tone-880hz.opus", 880},
}

// readTone reads a committed tone fixture.
func readTone(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(serverDir(t), "deploy", "library-fixture", "tones", file)) // #nosec G304 -- a fixed fixture name.
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sineWAV is a 16-bit mono PCM WAV of a sine at a quarter of full scale: a long
// file for the tests that must not hit the natural end.
func sineWAV(freq float64, seconds, rate int) []byte {
	n := seconds * rate
	data := make([]byte, 0, n*2)
	for i := range n {
		v := int16(0.25 * 32767 * math.Sin(2*math.Pi*freq*float64(i)/float64(rate)))
		data = binary.LittleEndian.AppendUint16(data, uint16(v)) //nolint:gosec // reinterprets the sample's bits
	}
	return monoWAV(data, rate)
}

// monoWAV wraps 16-bit mono PCM samples in a WAV file.
func monoWAV(data []byte, rate int) []byte {
	le32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	le16 := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	fmtChunk := slices.Concat([]byte("fmt "), le32(16), le16(1), le16(1), le32(uint32(rate)), le32(uint32(rate*2)), le16(2), le16(16)) //nolint:gosec // small test sizes
	dataChunk := slices.Concat([]byte("data"), le32(uint32(len(data))), data)                                                          //nolint:gosec // small test sizes
	return slices.Concat([]byte("RIFF"), le32(uint32(4+len(fmtChunk)+len(dataChunk))), []byte("WAVE"), fmtChunk, dataChunk)            //nolint:gosec // small test sizes
}

// newLibrary creates and publishes a server-created (writable) library and
// returns its ID. Nothing plays from an unpublished one (FR-AUDIO-014).
func (f *playbackFixture) newLibrary(name string) string {
	f.t.Helper()
	cr := f.admin.send("POST", "/libraries", map[string]any{"name": name, "kind": "server_folder"}, nil)
	f.admin.want(cr, 201, "", "createLibrary "+name)
	id := cr.str("id")
	f.admin.want(f.admin.send("POST", "/libraries/"+id+"/publish", map[string]any{"audienceAcknowledged": true}, nil), 200, "", "publishLibrary "+name)
	return id
}

func (f *playbackFixture) newFolder(libID, name string) string {
	f.t.Helper()
	a := f.admin.send("POST", "/libraries/"+libID+"/folders", map[string]any{"parentFolderId": nil, "name": name}, nil)
	f.admin.want(a, 201, "", "createLibraryFolder "+name)
	return a.str("itemId")
}

// upload stores data as name in the folder ("" is the root) and returns its item ID.
func (f *playbackFixture) upload(libID, folderID, name string, data []byte) string {
	f.t.Helper()
	path := "/libraries/" + libID + "/files?name=" + url.QueryEscape(name)
	if folderID != "" {
		path += "&folderId=" + url.QueryEscape(folderID)
	}
	a := f.admin.sendRaw("POST", path, "application/octet-stream", data)
	f.admin.want(a, 201, "", "uploadLibraryFile "+name)
	return a.str("itemId")
}

// uploadTone uploads a committed tone fixture under the given name.
func (f *playbackFixture) uploadTone(libID, folderID, file, as string) string {
	f.t.Helper()
	return f.upload(libID, folderID, as, readTone(f.t, file))
}

// kill ends a media client as a crash of snapclient would (SIGKILL; it stays listed, not running).
func (r *receiverClient) kill(hostID string) {
	r.t.Helper()
	if code, _ := r.do(http.MethodDelete, "/clients/"+hostID); code != http.StatusNoContent {
		r.t.Fatalf("receiver DELETE /clients/%s answered %d", hostID, code)
	}
}

// startFile sends startPlayback with a file source: item is a file or a folder of the library.
func (f *playbackFixture) startFile(targetKind, targetID, libID, itemID string) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions", map[string]any{
		"target": map[string]any{"kind": targetKind, "id": targetID},
		"source": map[string]any{"kind": "file", "libraryId": libID, "itemId": itemID},
	}, nil)
}

// startFileOK starts a file session on one speaker and waits until it plays and
// the software receiver holds the node's media client. It returns the session
// ID and the media client ID.
func (f *playbackFixture) startFileOK(sp simSpeaker, libID, itemID string) (sid, mediaClient string) {
	f.t.Helper()
	st := f.startFile("speaker", sp.speakerID, libID, itemID)
	f.admin.want(st, 201, "", "startPlayback of a file")
	sid = st.str("id")
	f.waitPlaying(sid, 1)
	return sid, f.waitJoined(sp)
}

// repeat sets the repeat mode of a session.
func (f *playbackFixture) repeat(sid, mode string) {
	f.t.Helper()
	f.admin.want(f.admin.send("PUT", "/playback/sessions/"+sid+"/repeat", map[string]any{"incarnation": f.incarnationOf(sid), "mode": mode}, nil),
		http.StatusOK, "", "setPlaybackRepeat")
}

// startRepeatingOK is startFileOK for a file that plays again and again: a
// receiver that joins late on a loaded machine still hears all of it.
func (f *playbackFixture) startRepeatingOK(sp simSpeaker, libID, itemID string) (sid, mediaClient string) {
	f.t.Helper()
	st := f.startFile("speaker", sp.speakerID, libID, itemID)
	f.admin.want(st, 201, "", "startPlayback of a file")
	sid = st.str("id")
	f.waitPlaying(sid, 1)
	f.repeat(sid, "one")
	return sid, f.waitJoined(sp)
}

// hears says whether the first tone of the capture that lasts is freq. The
// file may have started again since.
func hears(pcm []byte, freq float64) bool {
	runs := toneRuns(pcm, minToneWindows)
	return len(runs) > 0 && runs[0].freq == freq
}

// waitJoined waits until node-sim reports that the receiver holds the node's
// media client and returns its ID.
func (f *playbackFixture) waitJoined(sp simSpeaker) string {
	f.t.Helper()
	var id string
	waitFor(f.t, heardWithin, "the software receiver joining node "+sp.simID+" to the media stream", func() bool {
		if mr := getSim(f.t, f.sim, sp.simID).MediaReceiver; mr != nil && mr.Joined {
			id = mr.MediaClientID
		} else {
			id = ""
		}
		return id != ""
	})
	return id
}

// waitNotJoined waits until the receiver no longer holds the node's media client.
func (f *playbackFixture) waitNotJoined(sp simSpeaker) {
	f.t.Helper()
	waitFor(f.t, stateWithin, "the software receiver dropping node "+sp.simID, func() bool {
		mr := getSim(f.t, f.sim, sp.simID).MediaReceiver
		return mr != nil && !mr.Joined
	})
}

// awaitCapture polls the capture of a media client until pred holds for it and
// returns it.
func (f *playbackFixture) awaitCapture(mediaClient string, within time.Duration, what string, pred func(pcm []byte) bool) []byte {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for {
		pcm := f.receiver.capture(mediaClient)
		if pred(pcm) {
			return pcm
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("no %s within %s; the capture holds %d bytes, %d loud windows, runs %v", what, within, len(pcm), loudWindows(pcm), runFreqs(toneRuns(pcm, 3)))
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// requireCaptureStable fails when the capture of a media client grows over d:
// nothing is written once the client is gone or the stream is silent in a
// lobby.
func (f *playbackFixture) requireCaptureStable(mediaClient string, d time.Duration) {
	f.t.Helper()
	before := len(f.receiver.capture(mediaClient))
	time.Sleep(d)
	if after := len(f.receiver.capture(mediaClient)); after != before {
		f.t.Errorf("the capture of %s grew from %d to %d bytes over %s, want no growth", mediaClient, before, after, d)
	}
}

// stopIfLive stops a session; one that already ended on its own (404) is fine.
func (f *playbackFixture) stopIfLive(sid string) {
	f.t.Helper()
	a := f.stop(sid)
	if a.status != http.StatusOK && a.status != http.StatusNotFound {
		f.t.Fatalf("stopPlayback of %s answered %d %q (%v), want 200 or 404", sid, a.status, a.code(), a.body)
	}
}

// release stops the session and waits until the node is clear and left the media stream.
func (f *playbackFixture) release(sp simSpeaker, sid string) {
	f.t.Helper()
	f.stopIfLive(sid)
	f.waitLocal(sp, "cleared node after the session", stateWithin, cleared)
	f.waitNotJoined(sp)
}

func fileOf(a answer) map[string]any {
	m, _ := a.body["file"].(map[string]any)
	return m
}

func currentFile(a answer) string {
	s, _ := fileOf(a)["currentFileName"].(string)
	return s
}

// positionMs is the media position of a session answer, -1 when it is absent.
func positionMs(a answer) int {
	p, ok := fileOf(a)["mediaPositionMs"].(float64)
	if !ok {
		return -1
	}
	return int(p)
}

// waitFile waits until the session's current file is name.
func (f *playbackFixture) waitFile(sid, name string, within time.Duration) {
	f.t.Helper()
	waitFor(f.t, within, "session "+sid+" playing "+name, func() bool { return currentFile(f.session(sid)) == name })
}

func runsAre(pcm []byte, minWindows int, want ...float64) bool {
	return slices.Equal(runFreqs(toneRuns(pcm, minWindows)), want)
}

// Verifies: FR-AUDIO-003, FR-AUDIO-011, NFR-AUDIO-004, CON-AUDIO-001 (every format of the profile - MP3,
// FLAC, WAV 16 and 24 bit, M4A, Ogg Vorbis, Opus - is decoded and the software receiver hears its tone and
// no other), and so the M4A and MP3 acceptances of FEAT-017
// Expected run time: about 90 s for the stack and 7 x 15 s for the files.
func TestFileToneEachFormat(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Tone speaker")
	lib := f.newLibrary("Tones")
	ids := map[string]string{}
	for _, tf := range toneFiles {
		ids[tf.file] = f.uploadTone(lib, "", tf.file, tf.file)
	}
	for _, tf := range toneFiles {
		sid, mc := f.startRepeatingOK(sp, lib, ids[tf.file])
		pcm := f.awaitCapture(mc, heardWithin, "1.5 s of one tone of "+tf.file, func(pcm []byte) bool { return len(toneRuns(pcm, minToneWindows)) > 0 })
		for _, freq := range runFreqs(toneRuns(pcm, 1)) {
			if freq != tf.freq {
				t.Errorf("%s: the capture holds a %.0f Hz tone, want %.0f Hz alone", tf.file, freq, tf.freq)
			}
		}
		f.release(sp, sid)
		f.receiver.truncate(mc) // the next file starts from an empty capture even if the client ID is reused
	}
}

// Verifies: FR-AUDIO-017, FR-AUDIO-003, IR-PLAY-003, CON-AUDIO-001 (a folder of two files with repeat off:
// without any control the second file becomes current and is heard after the first, and after the last the
// session ends normally), and so the natural end of FEAT-026 in server/e2e; ADR 0167 (no silence between them)
// Expected run time: about 90 s for the stack and 20 s for the two files.
func TestFileNaturalEndAdvances(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Natural end speaker")
	lib := f.newLibrary("Duo library")
	folder := f.newFolder(lib, "Duo")
	f.uploadTone(lib, folder, "tone-587hz-16bit.wav", "01-587.wav")
	f.uploadTone(lib, folder, "tone-659hz-24bit.wav", "02-659.wav")

	sid, mc := f.startFileOK(sp, lib, folder)
	if got := currentFile(f.session(sid)); got != "01-587.wav" {
		t.Errorf("the folder session starts with %q, want 01-587.wav", got)
	}
	// No control from here on: the first file ends (3 s) and the source reports it (D-187).
	f.waitFile(sid, "02-659.wav", heardWithin)
	f.awaitCapture(mc, heardWithin, "the second tone after the first", func(pcm []byte) bool { return runsAre(pcm, minToneWindows, 587, 659) })
	heard := f.receiver.capture(mc)
	if runs := toneRuns(heard, minToneWindows); len(runs) == 2 {
		// BUG-164: the start of the first song was over before the speaker had joined.
		if first := time.Duration(runs[0].windows) * 100 * time.Millisecond; first < 2800*time.Millisecond {
			t.Errorf("%s of the first song heard, want all 3 s", first)
		}
		between := heard[(runs[0].start+runs[0].windows-1)*windowBytes : (runs[1].start+1)*windowBytes]
		q := longestQuiet(between)
		t.Logf("%s of silence between the two songs", q)
		if q > maxSilence {
			t.Errorf("want at most %s of silence between the two songs", maxSilence)
		}
	}
	// After the last file the session ends normally: it is gone, the node clear and out of the stream.
	waitFor(t, heardWithin, "the session gone after the last file", func() bool { return f.session(sid).status == http.StatusNotFound })
	f.waitLocal(sp, "cleared node after the natural end", stateWithin, cleared)
	f.waitNotJoined(sp)
	final := f.receiver.capture(mc)
	if !runsAre(final, minToneWindows, 587, 659) {
		t.Errorf("tone runs in the capture = %v, want [587 659] and nothing else", runFreqs(toneRuns(final, minToneWindows)))
	}
}

// Verifies: BUG-001, FR-PLAY-012, FR-AUDIO-003, FR-AUDIO-008, NFR-PLAY-001 (a node that crashes and reboots
// during a file session loses its media client without a word to the server; after the lapse and the rejoin the receiver hears the 587 Hz tone again,
// at the session's current level and not at full level)
// The server's authority is valid 6 s here, so the lapse takes about 7 s. The level is the quadratic curve of
// ADR 0076: 60 is about -9 dB of level 100, so a rejoin at full level is far outside the 1.5 dB bound, and
// the tone stays above checkTone's absolute loudness floor (level 30, -21 dB, fell below it).
// Expected run time: about 90 s for the stack, 30 s for the levels, 10 s for the restart and the rejoin.
func TestRejoinedNodeHearsToneAtSessionLevel(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	sp := f.addSpeaker("Rejoin speaker")
	lib := f.newLibrary("Rejoin library")
	item := f.upload(lib, "", "long-587.wav", sineWAV(587, 90, 44100))
	sid, mc := f.startFileOK(sp, lib, item)
	f.awaitCapture(mc, heardWithin, "sound before the restart", func(pcm []byte) bool { return loudWindows(pcm) >= minToneWindows })
	const level = 60
	f.setIndividualVolume(sp, level)

	// measure takes the median RMS of 3 s of the capture, after the old level has left the stream buffer.
	measure := func(client string) float64 {
		t.Helper()
		time.Sleep(6 * time.Second)
		mark := len(f.receiver.capture(client)) &^ (captureFrameBytes - 1)
		time.Sleep(3 * time.Second)
		pcm := f.receiver.capture(client)
		if len(pcm) < mark+20*windowBytes {
			t.Fatalf("only %d bytes captured in 3 s", len(pcm)-mark)
		}
		if err := checkTone(pcm[mark:], 587, 20); err != nil {
			t.Errorf("the capture is not the 587 Hz tone: %v", err)
		}
		return medianRMS(pcm[mark:])
	}
	ref := measure(mc)
	if ref < loudRMS/4 {
		t.Fatalf("level %d measures RMS %.5f before the restart, want sound", level, ref)
	}

	f.lifecycle(sp, "crash")
	f.waitNotJoined(sp)
	// The lapse (about 7 s), the rejoin's prepare and the first grant come one after the other, so
	// the recovering member is too short to catch; the receiver joining the node again is the proof.
	mc2 := f.waitJoined(sp)
	f.waitMember(sid, sp, "playing", stateWithin)
	got := measure(mc2)
	gotDB := 20 * math.Log10(got/ref)
	t.Logf("after the rejoin: %.1f dB against the level before the restart", gotDB)
	if math.Abs(gotDB) > 1.5 {
		t.Errorf("the rejoined node plays at %.1f dB of its level before the restart, want within 1.5 dB (RMS %.5f against %.5f)", gotDB, got, ref)
	}
	f.release(sp, sid)
}

// Verifies: FR-PLAY-012, FR-PLAY-007, IR-PLAY-003 (a member's media client that exits on its own: node-sim
// reports output_fault, as the agent does, and the server shows the member output_fault while the session
// stays active; the node starts its client again, reports output_recovered after a stable run of 10 s, and
// the member plays and is heard again)
// Expected run time: about 90 s for the stack, 25 s for the fault and the recovery.
func TestMediaClientExitIsOutputFault(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Output fault speaker")
	lib := f.newLibrary("Output fault library")
	item := f.upload(lib, "", "long-587.wav", sineWAV(587, 90, 44100))
	sid, mc := f.startFileOK(sp, lib, item)
	loud := func(pcm []byte) bool { return loudWindows(pcm) >= minToneWindows }
	f.awaitCapture(mc, heardWithin, "sound before the fault", loud)

	f.receiver.kill(mc)
	f.waitMember(sid, sp, "output_fault", stateWithin)
	if a := f.session(sid); a.status != http.StatusOK || a.str("lifecycle") != "active" {
		t.Errorf("session during the output fault: status %d, lifecycle %q, want 200 active", a.status, a.str("lifecycle"))
	}
	// node-sim journals the event when its answer arrives, after the server committed it.
	var faults []simclient.JournalEntry
	waitFor(t, stateWithin, "journaled output_fault", func() bool {
		j, err := f.sim.Journal(t.Context(), sp.simID)
		if err != nil {
			t.Fatal(err)
		}
		faults = faults[:0]
		for _, e := range j.Sent {
			if e.Operation == "reportSessionEvent" && e.Event == "output_fault" {
				faults = append(faults, e)
			}
		}
		return len(faults) > 0
	})
	if len(faults) != 1 || faults[0].Status != http.StatusNoContent {
		t.Errorf("node-sim sent output_fault %+v, want once, answered 204", faults)
	}

	// The node restarts its client at once; output_recovered follows a stable run.
	f.waitMember(sid, sp, "playing", stateWithin+10*time.Second)
	f.receiver.truncate(mc)
	f.awaitCapture(mc, heardWithin, "sound after the recovery", loud)
	f.release(sp, sid)
}
