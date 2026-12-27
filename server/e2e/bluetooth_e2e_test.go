//go:build e2e

package e2e

// The whole Bluetooth audio path on the e2e stack (FEAT-044.7, ADR 0077 point 6): node-sim
// plays the capture node and uploads a 44.1 kHz tone through uploadCaptureAudio, the real
// decoder converts it to 48 kHz, snapserver plays it, and the software receiver captures it.
//
//	task test:e2e RUN='TestBluetooth'
//
// Verifies: FR-AUDIO-001, FR-AUDIO-002, NFR-AUDIO-006, FR-PLAY-004, FR-AUDIO-016.

import (
	"net/http"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const btToneFreq = 1000.0

// soundWindows counts the 100 ms windows of the capture that hold sound.
func soundWindows(pcm []byte) int { return loudWindows(pcm) }

// btSession is a Bluetooth session that is connected and heard by the receiver.
type btSession struct {
	sp          simSpeaker
	sid         string
	mediaClient string
}

// startBluetooth walks the pairing flow of FR-AUDIO-002 and returns the connected session.
func (f *playbackFixture) startBluetooth(name string) btSession {
	f.t.Helper()
	sp := f.addSpeaker(name)
	st := f.start("speaker", sp.speakerID)
	f.admin.want(st, 201, "", "startPlayback with a Bluetooth source")
	sid := st.str("id")
	f.waitLocal(sp, "the unmuted capture session", stateWithin, unmutedPlaying)
	if ls := f.localFor(sp, sid); ls.Role != simclient.RoleCapture {
		f.t.Fatalf("the node's role = %q, want capture", ls.Role)
	}

	ev, err := f.sim.EmitEvent(f.t.Context(), sp.simID, simclient.Event{Type: "bluetooth_pairing_requested"})
	if err != nil || ev.Status != http.StatusNoContent || ev.AttemptID == "" {
		f.t.Fatalf("bluetooth_pairing_requested: %v, %+v, want 204 and an attempt", err, ev)
	}
	var shown map[string]any
	waitFor(f.t, within5, "the pairing attempt in the session", func() bool {
		shown, _ = f.session(sid).body["bluetoothPairing"].(map[string]any)
		return shown != nil && shown["attemptId"] == ev.AttemptID
	})
	if shown["comparisonCode"] != ev.ComparisonCode || shown["status"] != "awaiting_answer" {
		f.t.Errorf("bluetoothPairing = %v, want code %s awaiting_answer", shown, ev.ComparisonCode)
	}
	f.admin.want(f.admin.send("POST", "/playback/sessions/"+sid+"/bluetooth-pairing/"+ev.AttemptID,
		map[string]any{"incarnation": f.session(sid).body["incarnation"], "accept": true}, nil), 200, "", "answerBluetoothPairing")
	f.waitLocal(sp, "the node's pairing result accepted", stateWithin, func(ls *simclient.LocalSession) bool {
		return ls != nil && ls.PendingPairing != nil && ls.PendingPairing.Result == simclient.PairingAccepted
	})
	ev, err = f.sim.EmitEvent(f.t.Context(), sp.simID, simclient.Event{Type: "bluetooth_pairing_ended", AttemptID: ev.AttemptID, Outcome: "paired"})
	if err != nil || ev.Status != http.StatusNoContent {
		f.t.Fatalf("bluetooth_pairing_ended: %v, %+v, want 204", err, ev)
	}
	ev, err = f.sim.EmitEvent(f.t.Context(), sp.simID, simclient.Event{Type: "source_connected"})
	if err != nil || ev.Status != http.StatusNoContent {
		f.t.Fatalf("source_connected: %v, %+v, want 204", err, ev)
	}
	waitFor(f.t, within5, "sourceStatus connected", func() bool { return f.session(sid).str("sourceStatus") == "connected" })
	mc := f.waitJoined(sp)
	f.receiver.truncate(mc)
	return btSession{sp: sp, sid: sid, mediaClient: mc}
}

func (f *playbackFixture) streamStart(sp simSpeaker, req simclient.CaptureStreamRequest) {
	f.t.Helper()
	req.Action = "start"
	if req.Rate == 0 {
		req.Rate = 44100
	}
	if req.FrequencyHz == 0 {
		req.FrequencyHz = int(btToneFreq)
	}
	if _, err := f.sim.StreamCapture(f.t.Context(), sp.simID, req); err != nil {
		f.t.Fatalf("capture-stream start: %v", err)
	}
}

// waitUploadEnded waits until the node's last capture upload ended and returns its state.
func (f *playbackFixture) waitUploadEnded(sp simSpeaker, within time.Duration) simclient.CaptureUploadState {
	f.t.Helper()
	var up *simclient.CaptureUploadState
	waitFor(f.t, within, "the capture upload ending", func() bool {
		up = getSim(f.t, f.sim, sp.simID).CaptureUpload
		return up != nil && !up.Running
	})
	return *up
}

// Verifies: FR-PLAY-004, NFR-AUDIO-006 (authority lapse silences the Bluetooth capture).
func TestBluetoothCaptureAuthorityLapse(t *testing.T) {
	t.Parallel()
	validity, renew := 10*time.Second, 4*time.Second
	f := newPlaybackFixtureWith(t, validity, renew)
	bt := f.startBluetooth("Lapsing speaker")
	f.streamStart(bt.sp, simclient.CaptureStreamRequest{})
	f.awaitCapture(bt.mediaClient, heardWithin, "the tone", func(pcm []byte) bool { return soundWindows(pcm) >= 10 })

	// The node goes offline: it stops renewing and its upload ends.
	if _, err := f.sim.Lifecycle(t.Context(), bt.sp.simID, simclient.LifecycleRequest{Action: "offline"}); err != nil {
		t.Fatal(err)
	}
	lapse := time.Now()
	up := f.waitUploadEnded(bt.sp, stateWithin)
	t.Logf("upload end after going offline: reason %s status %d", up.EndReason, up.Status)
	// The receiver goes silent within the authority bound.
	f.waitNotJoined(bt.sp)
	d := time.Since(lapse)
	t.Logf("the receiver dropped the node %s after the lapse (authority %s)", d.Round(100*time.Millisecond), validity)
	if bound := validity + renewalBound; d > bound {
		t.Errorf("the node stayed in the stream %s, want under %s", d, bound)
	}
	f.requireCaptureStable(bt.mediaClient, 3*time.Second)
}

// Verifies: FR-AUDIO-008, NFR-AUDIO-006 (a node that stays online but gets no
// renewal ends the capture upload at the authority deadline; FEAT-044.7 as an
// end-to-end check, FEAT-062).
func TestBluetoothCaptureEndsAtAuthorityLapseOnline(t *testing.T) {
	t.Parallel()
	validity, renew := 10*time.Second, 4*time.Second
	f := newPlaybackFixtureWith(t, validity, renew)
	bt := f.startBluetooth("Lapsing online speaker")
	f.streamStart(bt.sp, simclient.CaptureStreamRequest{})
	f.awaitCapture(bt.mediaClient, heardWithin, "the tone", func(pcm []byte) bool { return soundWindows(pcm) >= 10 })

	// The node stays online (heartbeats go on) and sends no more renewals.
	if err := f.sim.SetFault(t.Context(), bt.sp.simID, "renewPlaybackAuthority", simclient.Fault{Kind: simclient.FaultNoRenewal}); err != nil {
		t.Fatal(err)
	}
	lapse := time.Now()
	up := f.waitUploadEnded(bt.sp, validity+renewalBound+stateWithin)
	t.Logf("upload end at the lapse: reason %s status %d after %s", up.EndReason, up.Status, time.Since(lapse).Round(100*time.Millisecond))
	if up.EndReason != simclient.UploadAuthorityExpired {
		t.Errorf("upload end reason = %q, want %q", up.EndReason, simclient.UploadAuthorityExpired)
	}
	f.waitLocal(bt.sp, "the node clearing at the lapse", stateWithin, cleared)
	f.waitNotJoined(bt.sp)
	if d := time.Since(lapse); d > validity+renewalBound {
		t.Errorf("the node stayed in the stream %s after the last renewal, want under %s", d, validity+renewalBound)
	}
	if st := getSim(t, f.sim, bt.sp.simID); st.Mode != "online" {
		t.Errorf("node mode = %q, want online: the fault must not take the node offline", st.Mode)
	}
	f.requireCaptureStable(bt.mediaClient, 3*time.Second)
}
