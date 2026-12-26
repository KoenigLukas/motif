//go:build e2e

package e2e

// Helpers of the tests of a node that fails and comes back during a session
// (FEAT-043, ADR 0078). The tests that need the authority lapse shorten the
// server's authority timings (newRejoinFixture: valid 6 s, renewed within 2 s,
// so a node renews every second).
//
// node-sim's `crash` clears the node's session and keeps the node online and
// heartbeating, as a crash and reboot of the agent inside the offline timeout
// does (BUG-001): the node sends nothing, and only the authority lapse tells
// the server. `restart` is the graceful reboot, which reports
// local_session_cleared first.

import (
	"net/http"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	rejoinValidity    = 6 * time.Second
	rejoinRenewWithin = 2 * time.Second
)

func newRejoinFixture(t *testing.T) *playbackFixture {
	t.Helper()
	return newPlaybackFixtureWith(t, rejoinValidity, rejoinRenewWithin)
}

// memberStatus is the status of one speaker in the session ("" when it is no member).
func (f *playbackFixture) memberStatus(sid string, sp simSpeaker) string {
	f.t.Helper()
	return memberStatuses(f.session(sid))[sp.speakerID]
}

func (f *playbackFixture) waitMember(sid string, sp simSpeaker, want string, within time.Duration) {
	f.t.Helper()
	waitFor(f.t, within, "member "+sp.speakerID+" "+want, func() bool { return f.memberStatus(sid, sp) == want })
}

func (f *playbackFixture) lifecycle(sp simSpeaker, action string) {
	f.t.Helper()
	if _, err := f.sim.Lifecycle(f.t.Context(), sp.simID, simclient.LifecycleRequest{Action: action}); err != nil {
		f.t.Fatalf("%s node %s: %v", action, sp.simID, err)
	}
}

func (f *playbackFixture) setIndividualVolume(sp simSpeaker, volume int) {
	f.t.Helper()
	a := f.admin.send("PUT", "/speakers/"+sp.speakerID+"/session-volume", map[string]any{"volume": volume}, nil)
	f.admin.want(a, http.StatusOK, "", "setSpeakerSessionVolume")
}
