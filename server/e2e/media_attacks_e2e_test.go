//go:build e2e

package e2e

// Attacks on the media path of the running stack, and the path diagnostic
// (FEAT-042.5, ADR 0069 points 4, 5, 7 and 8, ADR 0120): the app server admits
// the clients, node-sim's receiver runs a real snapclient per speaker, and the
// attacker is the raw client of snapcast_client_test.go. What snapserver alone
// does is recorded by TestMediaProtectionContact.
//
//	task test:e2e RUN='TestMediaAdmission|TestRemovedSpeakerFallsSilent|TestMediaPathDiagnostic|TestOnlyMediaPortAnswersOnLAN'
//
// Expected run time: about 4 min, most of it for the three stacks.

import (
	"net"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// attackWindow is how long a client is watched for audio: ten reconciles.
const attackWindow = 5 * time.Second

// oneEvent bounds the sound one attack on a captured ID costs its speaker.
const oneEvent = 4500 * time.Millisecond

// engine reaches the stack's snapserver by its container address: the stack
// publishes no port of it, and the toolchain shares the engine's network.
func (f *playbackFixture) engine() *snapEngine {
	f.t.Helper()
	id := f.s.container("audio")
	ip := docker(f.t, "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", id)
	return &snapEngine{name: id, media: net.JoinHostPort(ip, "1704"), ctl: &audio.Client{BaseURL: "http://" + net.JoinHostPort(ip, "1780")}}
}

// lostSound runs attack while the speaker plays and returns for how much of
// the time from its start until the window ended the speaker's snapclient
// played nothing: silence in its capture and time it wrote nothing.
// profile shows the capture's 100 ms windows: # sound, - below the floor, . silence.
func (f *playbackFixture) lostSound(mediaClient string, window time.Duration, attack func()) (lost time.Duration, profile string) {
	f.t.Helper()
	f.receiver.truncate(mediaClient)
	start := time.Now()
	attack()
	time.Sleep(time.Until(start.Add(window)))
	took := time.Since(start)
	pcm := f.receiver.capture(mediaClient)
	for _, w := range analyseWindows(pcm) {
		switch {
		case w.loud:
			profile += "#"
		case w.rms > 0:
			profile += "-"
		default:
			profile += "."
		}
	}
	return max(0, took-time.Duration(loudWindows(pcm))*100*time.Millisecond), profile
}

// Verifies: NFR-AUDIO-005 (scenarios "An unknown receiver gets silence", "A receiver of another session
// stays apart" and "An ended session's ID admits nothing", and what a captured ID can do to its speaker)
func TestMediaAdmission(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	a, b := f.addSpeaker("Admitted"), f.addSpeaker("Neighbour")
	lib := f.newLibrary("Attack library")
	itemA := f.upload(lib, "", "long-587.wav", sineWAV(587, 180, 44100))
	itemB := f.upload(lib, "", "long-659.wav", sineWAV(659, 180, 44100))
	sidA, mcA := f.startFileOK(a, lib, itemA)
	sidB, mcB := f.startFileOK(b, lib, itemB)
	loud := func(pcm []byte) bool { return loudWindows(pcm) >= minToneWindows+2 }
	e := f.engine()

	// Verifies: NFR-AUDIO-005
	t.Run("two_sessions_stay_apart", func(t *testing.T) {
		defer f.as(t)()
		for mc, freq := range map[string]float64{mcA: 587, mcB: 659} {
			if err := checkTone(f.awaitCapture(mc, heardWithin, "sound of both sessions", loud), freq, minToneWindows); err != nil {
				t.Errorf("the client of the %.0f Hz session: %v", freq, err)
			}
		}
	})
	f.release(b, sidB)

	// Verifies: NFR-AUDIO-005
	t.Run("unknown_and_ended_ids_get_nothing", func(t *testing.T) {
		defer f.as(t)()
		foreign := map[string]*snapConn{
			"an unknown ID":                          dialSnap(t, e.media, "0123456789abcdef0123456789abcb01"),
			"the ID of the neighbour's last session": dialSnap(t, e.media, mcB),
		}
		f.receiver.truncate(mcA)
		time.Sleep(attackWindow)
		if err := checkTone(f.receiver.capture(mcA), 587, int(attackWindow/(100*time.Millisecond))*8/10); err != nil {
			t.Errorf("the playing speaker lost its tone: %v", err)
		}
		for who, c := range foreign {
			if got := c.stats(); got.Codec == "" || got.Chunks != 0 || got.Closed != nil {
				t.Errorf("%s: codec %q, %d chunks, closed %v; want the stream header, no audio, open", who, got.Codec, got.Chunks, got.Closed)
			}
		}
	})

	// Verifies: NFR-AUDIO-005
	t.Run("captured_id_of_the_playing_speaker", func(t *testing.T) {
		defer f.as(t)()
		// Other than the 100 the attacker reports, and well above the loud floor.
		f.setIndividualVolume(a, 70)
		waitFor(t, stateWithin, "the speaker at volume 70", func() bool {
			cl, _, _ := e.client(t, mcA)
			return cl.Connected && cl.Config.Volume.Percent == 70
		})
		before, stream, _ := e.client(t, mcA)
		// connect returns once the second connection is served: with the stream
		// header, and with the speaker's audio unless earlier attacks parked the ID.
		connect := func(audio bool) *snapConn {
			c := dialSnap(t, e.media, mcA)
			waitFor(t, stateWithin, "the attacker's connection served", func() bool {
				got := c.stats()
				return got.Codec != "" && (!audio || got.Chunks > 0)
			})
			return c
		}
		// repeat runs step for 10 s: the last 6 s of a 16 s window show the recovery.
		repeat := func(step func()) {
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
				step()
			}
		}
		var second *snapConn
		for _, tc := range []struct {
			name         string
			window       time.Duration
			attack       func()
			atLeast, max time.Duration // of lost sound
		}{
			// The control: what the measurement itself loses.
			{"does not exist", 4 * time.Second, func() {}, 0, 700 * time.Millisecond},
			// One report or one disconnect costs up to two reconciles, one time
			// message of the real client (1 s) and the stream buffer (1 s), and more
			// on a loaded host. A disconnect may cost nothing: the real client's time
			// message can come before the next reconcile.
			{"connects, reports muted and stays", 7 * time.Second, func() { second = connect(true); second.sendClientInfo(t, 100, true) }, 300 * time.Millisecond, oneEvent},
			{"then closes", 7 * time.Second, func() { second.close() }, 0, oneEvent},
			{"connects and closes", 7 * time.Second, func() { connect(true).close() }, 0, oneEvent},
			{"reports volume 100, closes and connects again", 7 * time.Second, func() {
				c := connect(true)
				c.sendClientInfo(t, 100, false)
				time.Sleep(100 * time.Millisecond)
				c.close()
				second = connect(false)
			}, 0, oneEvent},
			{"then closes again", 7 * time.Second, func() { second.close() }, 0, oneEvent},
			// Repeated, both keep the speaker silent for most of the time they go on,
			// longer than any single event: a captured ID is an open limit of the
			// media path, recorded here.
			{"connects and closes every 0.5 s", 16 * time.Second, func() {
				repeat(func() { connect(false).close() })
			}, 6 * time.Second, 10*time.Second + oneEvent},
			{"reports muted every 0.5 s", 16 * time.Second, func() {
				c := connect(false)
				defer c.close()
				repeat(func() { c.sendClientInfo(t, 100, true) })
			}, 6 * time.Second, 10*time.Second + oneEvent},
		} {
			lost, profile := f.lostSound(mcA, tc.window, tc.attack)
			t.Logf("FACT a second connection with the playing speaker's ID %s: the speaker lost %s of %s", tc.name, lost.Round(100*time.Millisecond), tc.window)
			if lost < tc.atLeast || lost > tc.max {
				t.Errorf("%s: the speaker lost %s of its sound, want %s to %s\n%s", tc.name, lost, tc.atLeast, tc.max, profile)
			}
			if cl, on, _ := e.client(t, mcA); !cl.Connected || on != stream || cl.Config.Volume != before.Config.Volume {
				t.Errorf("%s: afterwards the speaker is connected %t on %q at %+v, want on %q at the server's volume %+v", tc.name, cl.Connected, on, cl.Config.Volume, stream, before.Config.Volume)
			}
		}
	})
	f.release(a, sidA)
}

// Verifies: FR-AUDIO-008, NFR-AUDIO-005 (removing a playing speaker ends the audio at every client with its
// media client ID, also at one that ignores the node's stop, and the old ID admits nothing on a reconnect)
func TestRemovedSpeakerFallsSilent(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	sp := f.addSpeaker("Removed")
	lib := f.newLibrary("Removal library")
	sid, mc := f.startFileOK(sp, lib, f.upload(lib, "", "long-587.wav", sineWAV(587, 90, 44100)))
	f.awaitCapture(mc, heardWithin, "sound before the removal", func(pcm []byte) bool { return loudWindows(pcm) >= minToneWindows })
	e := f.engine()
	stubborn := dialSnap(t, e.media, mc)
	waitFor(t, stateWithin, "audio at the client that will not stop", func() bool { return stubborn.stats().Chunks > 10 })

	rem := f.admin.send("DELETE", "/speakers/"+sp.speakerID, nil, nil)
	f.admin.want(rem, http.StatusOK, "", "removeSpeaker while it plays")
	time.Sleep(contactSettle) // chunks under way arrive
	again := dialSnap(t, e.media, mc)
	before := stubborn.stats().Chunks
	f.requireCaptureStable(mc, attackWindow)
	if got := stubborn.stats(); got.Chunks != before || got.Closed != nil {
		t.Errorf("the client that did not stop got %d chunks after the removal, closed %v; want none on an open connection", got.Chunks-before, got.Closed)
	}
	if got := again.stats(); got.Codec == "" || got.Chunks != 0 {
		t.Errorf("reconnect with the removed speaker's ID: codec %q, %d chunks; want the stream header and no audio", got.Codec, got.Chunks)
	}
	f.admin.want(f.session(sid), http.StatusNotFound, "not_found", "getPlaybackSession after the removal")
	f.waitNotJoined(sp)
}

// Verifies: NFR-AUDIO-002 (scenarios "Blocked endpoint" and "Authentication is distinct": each failing stage
// is reported as itself, the stages after it are not tested; the test makes no sound, disturbs no session
// and leaves no client in snapserver)
func TestMediaPathDiagnostic(t *testing.T) {
	t.Parallel()
	// node-sim's test takes 2.5 s: the node-call limit is the shipped one.
	f := newPlaybackFixtureWith(t, 0, 0, "MOTIF_SIM_NODE_CALL_TIMEOUT=5s")
	sp := f.addSpeaker("Diagnosed")
	old := f.addSpeakerWithMediaClient("Old release", "0.30.0")
	e := f.engine()

	// ask runs the test on a speaker; judge compares its answer.
	ask := func(who simSpeaker) (answer, time.Duration) {
		start := time.Now()
		got := f.admin.send("POST", "/speakers/"+who.speakerID+"/media-path-test", nil, nil)
		return got, time.Since(start)
	}
	judge := func(got answer, took time.Duration, what string, want map[string]any) {
		t.Helper()
		f.admin.want(got, http.StatusOK, "", "testSpeakerMediaPath, "+what)
		if took > 10*time.Second {
			t.Errorf("%s: the test took %s, want at most two node-call limits (10 s)", what, took)
		}
		for k, v := range want {
			if got.body[k] != v {
				t.Errorf("%s: %s = %v, want %v (%v)", what, k, got.body[k], v, got.body)
			}
		}
	}
	check := func(who simSpeaker, what string, want map[string]any) {
		t.Helper()
		got, took := ask(who)
		judge(got, took, what, want)
	}
	passed := map[string]any{"controlChannel": "reachable", "mediaPort": "reachable", "mediaClient": "connected", "engineVersions": "match", "serverEngineVersion": "0.31.0", "nodeEngineVersion": "0.31.0"}

	// No session: the test's client is watched in snapserver while it runs.
	done := make(chan struct{})
	streams, sound, captured := map[string]string{}, 0, 0
	var first answer
	var took time.Duration
	go func() {
		defer close(done)
		first, took = ask(sp)
	}()
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-time.After(200 * time.Millisecond):
		}
		st, err := e.ctl.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range st.Groups {
			for _, c := range g.Clients {
				streams[c.ID] = g.StreamID
				pcm := f.receiver.capture(c.ID)
				captured = max(captured, len(pcm))
				sound += loudWindows(pcm)
			}
		}
	}
	judge(first, took, "all stages", passed)
	if captured == 0 {
		t.Error("the receiver captured nothing of the test's client: its silence is not shown")
	}
	if len(streams) != 1 || slices.ContainsFunc(sortedKeys(streams), func(id string) bool { return streams[id] != audio.LobbyStream }) || sound != 0 {
		t.Errorf("clients during the test %v with %d loud windows, want one, on lobby, without a sound", streams, sound)
	}
	noClient := func() bool {
		st, err := e.ctl.Status(t.Context())
		return err == nil && len(st.Groups) == 0
	}
	waitFor(t, stateWithin, "snapserver without the test's client", noClient)

	// While the speaker plays, the test disturbs nothing.
	lib := f.newLibrary("Diagnosis library")
	sid, mc := f.startFileOK(sp, lib, f.upload(lib, "", "long-587.wav", sineWAV(587, 90, 44100)))
	f.awaitCapture(mc, heardWithin, "sound before the test", func(pcm []byte) bool { return loudWindows(pcm) >= minToneWindows })
	if lost, profile := f.lostSound(mc, 4*time.Second, func() { check(sp, "during a session", passed) }); lost > time.Second {
		t.Errorf("the speaker lost %s of its sound during the test\n%s", lost, profile)
	}
	f.release(sp, sid)

	check(old, "another media client release", map[string]any{"controlChannel": "reachable", "mediaPort": "reachable", "mediaClient": "not_tested", "engineVersions": "mismatch", "nodeEngineVersion": "0.30.0"})
	untested := func(channel string) map[string]any {
		return map[string]any{"controlChannel": channel, "mediaPort": "not_tested", "mediaClient": "not_tested", "engineVersions": "unknown", "serverEngineVersion": "0.31.0", "nodeEngineVersion": nil}
	}
	for _, tc := range []struct{ op, kind, channel string }{
		{simclient.AllOperations, simclient.FaultWrongKey, "authentication_failed"},
		{"getNodeStatus", simclient.FaultDrop, "unreachable"},
	} {
		setFault(t, f.sim, sp.simID, tc.op, simclient.Fault{Kind: tc.kind, Sticky: true})
		check(sp, "node fault "+tc.kind, untested(tc.channel))
		if err := f.sim.ClearFaults(t.Context(), sp.simID); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, stateWithin, "snapserver without a client after the faults", noClient)

	// The media port is gone: only the control channel passes.
	docker(t, "stop", e.name)
	check(sp, "media port unreachable", map[string]any{"controlChannel": "reachable", "mediaPort": "unreachable", "mediaClient": "not_tested", "engineVersions": "unknown", "serverEngineVersion": nil, "nodeEngineVersion": "0.31.0"})
}

// Verifies: NFR-AUDIO-005 (scenario "No control or source path on the LAN", for the server host: the audio
// service of the production compose.yaml, probed from a container on another Docker network, which reaches
// the host's published ports only)
func TestOnlyMediaPortAnswersOnLAN(t *testing.T) {
	t.Parallel()
	docker(t, "image", "inspect", audioImage)
	docker(t, "image", "inspect", receiverImage)
	port := strconv.Itoa(freePort(t))
	s := &stack{t: t, project: "motif-e2e-lan-" + port, files: []string{"compose.yaml"}, env: []string{"MOTIF_AUDIO_PORT=" + port}}
	s.up("audio")
	id := s.container("audio")

	// What Docker publishes of it: the media port and nothing else.
	for line := range strings.SplitSeq(docker(t, "port", id), "\n") {
		if !strings.HasPrefix(line, "1704/tcp -> ") {
			t.Errorf("the audio service publishes %q, want the media port only", line)
		}
	}

	lan := "motif-e2e-lan-" + port
	docker(t, "network", "create", lan)
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", lan).Run() }) // #nosec G204 -- a name made here.
	host := docker(t, "network", "inspect", "--format", "{{(index .IPAM.Config 0).Gateway}}", lan)
	ip := docker(t, "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", id)
	// Listeners of the container, beside Docker's own DNS on 127.0.0.11: where a TCP source would show.
	var listening []string
	for line := range strings.SplitSeq(docker(t, "exec", id, "cat", "/proc/net/tcp", "/proc/net/tcp6"), "\n") {
		if fs := strings.Fields(line); len(fs) > 3 && fs[3] == "0A" && !strings.HasPrefix(fs[1], "0B00007F:") {
			n, err := strconv.ParseUint(fs[1][strings.LastIndex(fs[1], ":")+1:], 16, 16)
			if err != nil {
				t.Fatalf("listener %q: %v", line, err)
			}
			listening = append(listening, strconv.FormatUint(n, 10))
		}
	}
	slices.Sort(listening)
	if listening = slices.Compact(listening); !slices.Equal(listening, []string{"1704", "1780"}) {
		t.Errorf("snapserver listens on %v, want the media port 1704 and the control port 1780 of the internal network only", listening)
	}
	probe := `for a in "$@"; do timeout 2 bash -c "exec 3<>/dev/tcp/${a%:*}/${a##*:}" 2>/dev/null && echo "$a"; done; true`
	open := docker(t, "run", "--rm", "--network", lan, "--entrypoint", "bash", receiverImage, "-c", probe, "probe",
		host+":"+port, host+":1705", host+":1780", ip+":1704", ip+":1705", ip+":1780")
	// Docker may also let the LAN side reach a published port at the container's own address.
	if open = strings.TrimSuffix(open, "\n"+ip+":1704"); open != host+":"+port {
		t.Errorf("from the LAN side %q answers, want only the published media port %s:%s", open, host, port)
	}
}
