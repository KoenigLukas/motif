//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// The playback tests run the real server image and node-sim containers
// through the Compose stack. The stack allows short heartbeat, offline and
// node-call timings only (compose.sim.yaml); the playback timings stay at
// their defaults (authority valid 30 s, renewed 10 s before expiry, so a
// node renews about every 5 s after the first, immediate renewal).
const (
	playbackNodeCallLimit = time.Second
	// stateWithin bounds a change that one node call or one renewal causes.
	stateWithin = 15 * time.Second
	// renewalBound is the longest a node takes to try its next renewal: half of
	// the renew-within period (5 s), plus a full period of margin and slack.
	renewalBound = 5*time.Second + heartbeat + 4*time.Second
)

// playbackFixture is a stack with an administrator and node-sim, in which the
// tests adopt simulated speakers.
type playbackFixture struct {
	t         *testing.T
	s         *stack
	dir       string
	httpsPort int
	origin    string
	sim       *simclient.Client
	admin     *browser
	receiver  *receiverClient // the software receiver's control interface (FEAT-040.7)
}

// simSpeaker is one adopted, online simulated speaker.
type simSpeaker struct{ simID, speakerID string }

func newPlaybackFixture(t *testing.T) *playbackFixture {
	t.Helper()
	return newPlaybackFixtureWith(t, 0, 0)
}

// newPlaybackFixtureWith is newPlaybackFixture with the server's authority
// timings (playback.authority_validity and authority_renew_within, FEAT-043.5);
// zero keeps the image defaults (30 s and 10 s). env are further settings of the
// stack ("NAME=value"); they win over the fixture's own.
func newPlaybackFixtureWith(t *testing.T, authorityValidity, renewWithin time.Duration, env ...string) *playbackFixture {
	t.Helper()
	return newPlaybackFixtureFrom(t, []string{"compose.yaml", "compose.sim.yaml"}, authorityValidity, renewWithin, env...)
}

// newPlaybackFixtureFrom is newPlaybackFixtureWith on a stack of these Compose files.
func newPlaybackFixtureFrom(t *testing.T, files []string, authorityValidity, renewWithin time.Duration, env ...string) *playbackFixture {
	t.Helper()
	validity, renew := "30s", "10s"
	if authorityValidity > 0 {
		validity, renew = authorityValidity.String(), renewWithin.String()
	}
	docker(t, "image", "inspect", releaseImage)
	docker(t, "image", "inspect", nodeSimImage)
	docker(t, "image", "inspect", receiverImage)
	dir := secrets(t, "staging")
	controlCert, err := keys.ReadCertificate("control", filepath.Join(dir, keys.ControlCertFile))
	if err != nil {
		t.Fatal(err)
	}
	httpsPort, httpPort, clientPort, simPort, receiverPort := freePort(t), freePort(t), freePort(t), freePort(t), freePort(t)
	origin := "https://localhost:" + strconv.Itoa(httpsPort)
	s := &stack{
		t: t, project: "motif-e2e-playback-" + strconv.Itoa(httpsPort),
		files:    files,
		profiles: []string{"sim"},
		env: []string{
			"MOTIF_SERVER_IMAGE=" + releaseImage, "MOTIF_SECRETS_DIR=" + dir,
			"MOTIF_PUBLIC_ORIGIN=" + origin,
			"MOTIF_HTTPS_PORT=" + strconv.Itoa(httpsPort), "MOTIF_HTTP_PORT=" + strconv.Itoa(httpPort),
			"MOTIF_CLIENT_PORT=" + strconv.Itoa(clientPort),
			"MOTIF_NODE_SIM_IMAGE=" + nodeSimImage, "MOTIF_SIM_CONTROL_PORT=" + strconv.Itoa(simPort),
			"MOTIF_RECEIVER_IMAGE=" + receiverImage, "MOTIF_RECEIVER_PORT=" + strconv.Itoa(receiverPort),
			"MOTIF_SIM_SERVER_FINGERPRINT=" + keys.SPKIFingerprint(controlCert),
			"MOTIF_SIM_HEARTBEAT_INTERVAL=" + heartbeat.String(), "MOTIF_SIM_OFFLINE_TIMEOUT=" + offlineTimeout.String(),
			"MOTIF_SIM_NODE_CALL_TIMEOUT=" + playbackNodeCallLimit.String(),
			"MOTIF_SIM_AUTHORITY_VALIDITY=" + validity, "MOTIF_SIM_AUTHORITY_RENEW_WITHIN=" + renew,
		},
	}
	s.env = append(s.env, env...)
	s.up()
	// Runs before the teardown of up. A silent receiver cannot be explained
	// without what the server and snapserver did (BUG-055).
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := s.compose(append(s.profileArgs(), "logs", "--no-color", "--timestamps", "--tail", "300")...)
			t.Logf("--- logs of %s ---\n%s", s.project, logs)
		}
	})
	f := &playbackFixture{t: t, s: s, dir: dir, httpsPort: httpsPort, origin: origin}
	f.receiver = &receiverClient{t: t, base: "http://127.0.0.1:" + strconv.Itoa(receiverPort), http: &http.Client{Timeout: 10 * time.Second}}
	if _, code := runOnTerminal(t, s.composeCmd("exec", "server", "/motif-server", "setup-admin"),
		[]string{"Administrator username: ", "Password (not shown): ", "Repeat the password: "},
		[]string{"e2eadmin", "admin-pass-1", "admin-pass-1"}); code != 0 {
		t.Fatalf("setup-admin exit %d (output not printed: it holds the reset code)", code)
	}
	f.admin = newBrowser(t, dir, httpsPort, origin)
	f.admin.want(f.admin.send("POST", "/auth/login", map[string]any{"username": "e2eadmin", "password": "admin-pass-1"}, nil), 200, "", "login as the administrator")
	f.sim = simclient.New("http://127.0.0.1:"+strconv.Itoa(simPort), nil)
	waitFor(t, 30*time.Second, "answer from node-sim's control interface", func() bool {
		_, err := f.sim.List(t.Context())
		return err == nil
	})
	return f
}

// newUser signs up a standard user without any rights and signs in.
func (f *playbackFixture) newUser(name string) *browser {
	f.t.Helper()
	inv := f.admin.send("POST", "/invitations", nil, nil)
	f.admin.want(inv, 201, "", "createInvitation")
	b := newBrowser(f.t, f.dir, f.httpsPort, f.origin)
	b.want(b.send("POST", "/auth/signup", map[string]any{"token": strings.TrimPrefix(inv.str("link"), f.origin+"/signup#token="), "username": name, "password": "user-pass-one"}, nil), 201, "", "signup")
	b.want(b.send("POST", "/auth/login", map[string]any{"username": name, "password": "user-pass-one"}, nil), 200, "", "login as the user")
	return b
}

// addSpeaker creates a Bluetooth-capable node, adopts it and waits until the
// server shows it online.
func (f *playbackFixture) addSpeaker(name string) simSpeaker {
	f.t.Helper()
	return f.addSpeakerWithMediaClient(name, "")
}

// addSpeakerWithMediaClient is addSpeaker for a node that reports the given
// media client release (empty: the default, 0.31.0).
func (f *playbackFixture) addSpeakerWithMediaClient(name, version string) simSpeaker {
	f.t.Helper()
	n, err := f.sim.Create(f.t.Context(), simclient.CreateRequest{Bluetooth: true, MediaClientVersion: version})
	if err != nil {
		f.t.Fatal(err)
	}
	waitSim(f.t, f.sim, n.SimID, "pending")
	st := waitSim(f.t, f.sim, n.SimID, "pairing_code")
	f.admin.want(f.admin.send("POST", "/pending-speakers/"+st.SpeakerID+"/adopt", map[string]any{"pairingCode": st.PairingCode.Code, "name": name}, nil), 200, "", "adoptSpeaker "+name)
	waitSim(f.t, f.sim, n.SimID, "credential")
	waitSim(f.t, f.sim, n.SimID, "online")
	sp := simSpeaker{simID: n.SimID, speakerID: st.SpeakerID}
	f.waitOnline(sp)
	return sp
}

func (f *playbackFixture) waitOnline(sp simSpeaker) {
	f.t.Helper()
	waitFor(f.t, stateWithin, "online speaker "+sp.speakerID, func() bool {
		a := f.admin.send("GET", "/speakers/"+sp.speakerID, nil, nil)
		return a.status == 200 && a.body["online"] == true
	})
}

// start sends startPlayback with a Bluetooth source.
func (f *playbackFixture) start(kind, id string) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions", map[string]any{
		"target": map[string]any{"kind": kind, "id": id},
		"source": map[string]any{"kind": "bluetooth"},
	}, nil)
}

// session reads a session as the administrator.
func (f *playbackFixture) session(id string) answer {
	f.t.Helper()
	return f.admin.send("GET", "/playback/sessions/"+id, nil, nil)
}

func (f *playbackFixture) stop(id string) answer {
	f.t.Helper()
	return f.admin.send("POST", "/playback/sessions/"+id+"/stop", nil, nil)
}

// memberStatuses maps the speaker IDs of a session answer to their statuses.
func memberStatuses(a answer) map[string]string {
	out := map[string]string{}
	raw, _ := a.body["members"].([]any)
	for _, r := range raw {
		m, _ := r.(map[string]any)
		sp, _ := m["speaker"].(map[string]any)
		id, _ := sp["id"].(string)
		st, _ := m["status"].(string)
		out[id] = st
	}
	return out
}

// stopResults maps the speaker IDs of a StopResult to their results.
func stopResults(a answer) map[string]string {
	out := map[string]string{}
	raw, _ := a.body["members"].([]any)
	for _, r := range raw {
		m, _ := r.(map[string]any)
		id, _ := m["speakerId"].(string)
		res, _ := m["result"].(string)
		out[id] = res
	}
	return out
}

// waitPlaying waits until every member of the session is playing (its first
// authority grant came through renewPlaybackAuthority).
func (f *playbackFixture) waitPlaying(sessionID string, n int) answer {
	f.t.Helper()
	var last answer
	waitFor(f.t, stateWithin, "all "+strconv.Itoa(n)+" members of session "+sessionID+" playing", func() bool {
		last = f.session(sessionID)
		if last.status != 200 {
			return false
		}
		st := memberStatuses(last)
		return len(st) == n && !slices.ContainsFunc(slices.Collect(mapValues(st)), func(s string) bool { return s != "playing" })
	})
	return last
}

func mapValues(m map[string]string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}

// waitLocal waits until the node's local session satisfies pred.
func (f *playbackFixture) waitLocal(sp simSpeaker, what string, within time.Duration, pred func(*simclient.LocalSession) bool) {
	f.t.Helper()
	waitFor(f.t, within, what+" on node "+sp.simID, func() bool { return pred(getSim(f.t, f.sim, sp.simID).LocalSession) })
}

func cleared(ls *simclient.LocalSession) bool { return ls == nil }

func unmutedPlaying(ls *simclient.LocalSession) bool {
	return ls != nil && !ls.Muted && ls.State == simclient.SessionPlaying
}

// localFor asserts the node holds this session and returns it.
func (f *playbackFixture) localFor(sp simSpeaker, sessionID string) *simclient.LocalSession {
	f.t.Helper()
	ls := getSim(f.t, f.sim, sp.simID).LocalSession
	if ls == nil || ls.SessionID != sessionID {
		f.t.Fatalf("node %s local session = %+v, want session %s", sp.simID, ls, sessionID)
	}
	return ls
}

func mustCreate(f *playbackFixture, path string, body map[string]any, what string) string {
	f.t.Helper()
	a := f.admin.send("POST", path, body, nil)
	f.admin.want(a, 201, "", what)
	return a.str("id")
}

var mediaClientIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// checkTransport asserts the typed session transport the node's prepare carried
// (IR-AUDIO-002, CON-AUDIO-001): Snapcast 0.31.0 at the configured media host
// (the host of the public origin) and port, a media client ID not in seen, and
// the session binding of the start. It records the ID in seen.
func (f *playbackFixture) checkTransport(sp simSpeaker, sessionID string, seen map[string]string) {
	f.t.Helper()
	ls := f.localFor(sp, sessionID)
	tp := ls.Transport
	if tp.Engine != "snapcast" || tp.EngineVersion != "0.31.0" || tp.Host != "audio" || tp.Port != 1704 {
		f.t.Errorf("node %s transport = %+v, want snapcast 0.31.0 at audio:1704", sp.simID, tp)
	}
	if !mediaClientIDPattern.MatchString(tp.MediaClientID) {
		f.t.Errorf("node %s mediaClientId %q, want 32 lower-case hex digits", sp.simID, tp.MediaClientID)
	}
	if other, dup := seen[tp.MediaClientID]; dup {
		f.t.Errorf("node %s shares mediaClientId %s with %s", sp.simID, tp.MediaClientID, other)
	}
	seen[tp.MediaClientID] = sp.simID
	p := received(journal(f.t, f.sim, sp.simID), "prepareNodeSession")
	if len(p) == 0 || p[len(p)-1].Session == nil || p[len(p)-1].Session.SessionID != sessionID {
		f.t.Errorf("node %s last prepareNodeSession = %+v, want one bound to session %s (transport.session equals the binding)", sp.simID, p, sessionID)
	}
}

func countRecv(f *playbackFixture, sp simSpeaker, op string) int {
	return len(received(journal(f.t, f.sim, sp.simID), op))
}

// Verifies: FR-PLAY-001 (start on a speaker, a room and a speaker group; Bluetooth source answers once
// prepared, with sourceStatus waiting), FR-PLAY-002 (any user with Use stops; without Use: 404),
// FR-PLAY-003 (removeSpeaker ends a live session first), FR-PLAY-004 (compensation of prepared members
// when one prepare fails), FR-PLAY-005 (a speaker kept by a stopping session is busy), FR-PLAY-006
// (start on online members), FR-PLAY-007 (session reads: starting, then playing; list and get), NFR-PLAY-001
// (compensation visible in node-sim), NFR-PLAY-002 (504 node_timeout within the node-call limits),
// IR-PLAY-001, IR-PLAY-002 (refused prepare is 502 node_refused), IR-PLAY-003, D-048, D-159
// (cleanup_fails keeps the member, 200 with refused; stopping again after the fault is cleared ends it),
// FR-AUDIO-010 (master volume reaches the nodes; a speaker session has none), FR-AUDIO-004 (without the
// Spotify service there is no receiver) against the real server
// image and node-sim containers
func TestPlaybackFlowsWithNodeSim(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	userB := f.newUser("e2e.user")
	a := f.addSpeaker("Solo")
	b1, b2 := f.addSpeaker("Room one"), f.addSpeaker("Room two")
	d1, d2 := f.addSpeaker("Group one"), f.addSpeaker("Group two")

	roomID := mustCreate(f, "/rooms", map[string]any{"name": "Lounge"}, "createRoom")
	f.admin.want(f.admin.send("POST", "/rooms/"+roomID+"/members", map[string]any{"addSpeakerIds": []string{b1.speakerID, b2.speakerID}}, nil), 200, "", "changeRoomMembers")
	// This stack has no Spotify service (FR-AUDIO-004): nothing is there to be switched on.
	if spotify := f.admin.send("GET", "/spotify", nil, nil); spotify.status != 200 || spotify.body["enabled"] != false {
		t.Errorf("getSpotifySettings without the service answered %d %v, want 200 and not enabled", spotify.status, spotify.body)
	}
	f.admin.want(f.admin.send("PUT", "/speakers/"+a.speakerID+"/spotify-visibility", map[string]any{"visible": true}, nil), 404, "not_found", "setSpeakerSpotifyVisibility without the service")

	groupID := mustCreate(f, "/speaker-groups", map[string]any{"name": "Party", "speakerIds": []string{d1.speakerID, d2.speakerID}}, "createSpeakerGroup")

	// 1a. A speaker: 201 once prepared, waiting for the phone; then playing after the first grant.
	st := f.start("speaker", a.speakerID)
	f.admin.want(st, 201, "", "startPlayback on a speaker")
	sid := st.str("id")
	if st.str("sourceStatus") != "waiting" || st.str("lifecycle") != "active" || !strings.HasSuffix(st.header.Get("Location"), "/playback/sessions/"+sid) {
		t.Errorf("startPlayback answered %v, Location %q; want active, waiting, Location of the session", st.body, st.header.Get("Location"))
	}
	seen := map[string]string{}
	f.checkTransport(a, sid, seen)
	if ls := f.localFor(a, sid); ls.Role != simclient.RoleCapture || ls.SourceKind != "bluetooth" {
		t.Errorf("node-sim local session = %+v, want a Bluetooth capture session", ls)
	}
	f.waitPlaying(sid, 1)
	f.waitLocal(a, "unmuted playing session", stateWithin, unmutedPlaying)
	if sp := f.admin.send("GET", "/speakers/"+a.speakerID, nil, nil); sp.body["playback"].(map[string]any)["state"] != "playing" { //nolint:forcetypeassert // checked by the test
		t.Errorf("getSpeaker playback = %v, want playing", sp.body["playback"])
	}
	list := f.admin.send("GET", "/playback/sessions", nil, nil)
	f.admin.want(list, 200, "", "listPlaybackSessions")
	if !hasID(items(list), sid) {
		t.Errorf("listPlaybackSessions = %v lacks %s", list.body, sid)
	}
	// Denial cases: a user without Use neither sees, stops nor starts.
	if hasID(items(userB.send("GET", "/playback/sessions", nil, nil)), sid) {
		t.Error("listPlaybackSessions shows the session to a user without Use")
	}
	userB.want(userB.send("GET", "/playback/sessions/"+sid, nil, nil), 404, "not_found", "getPlaybackSession without Use")
	userB.want(userB.send("POST", "/playback/sessions/"+sid+"/stop", nil, nil), 404, "not_found", "stopPlayback without Use")
	userB.want(userB.send("POST", "/playback/sessions", map[string]any{"target": map[string]any{"kind": "speaker", "id": a.speakerID}, "source": map[string]any{"kind": "bluetooth"}}, nil), 404, "not_found", "startPlayback without Use")
	// The speaker is busy for a second start; a speaker session has no master volume.
	f.admin.want(f.start("speaker", a.speakerID), 409, "speaker_busy", "startPlayback on a busy speaker")
	inc := int(f.session(sid).body["incarnation"].(float64)) //nolint:forcetypeassert // number in JSON
	f.admin.want(f.admin.send("PUT", "/playback/sessions/"+sid+"/master-volume", map[string]any{"incarnation": inc, "volume": 50}, nil), 400, "validation_failed", "setMasterVolume on a speaker session")
	// Stop: confirmed, the node's session cleared, the session gone.
	res := f.stop(sid)
	f.admin.want(res, 200, "", "stopPlayback")
	if got := stopResults(res); len(got) != 1 || got[a.speakerID] != "confirmed" {
		t.Errorf("stopPlayback results = %v, want %s confirmed", got, a.speakerID)
	}
	f.waitLocal(a, "cleared session after the stop", stateWithin, cleared)
	f.admin.want(f.session(sid), 404, "not_found", "getPlaybackSession after the stop")

	// 1b. A room (one capture node, the other an output) with a master volume (scenario 6).
	st = f.start("room", roomID)
	f.admin.want(st, 201, "", "startPlayback on a room")
	sid = st.str("id")
	f.checkTransport(b1, sid, seen)
	f.checkTransport(b2, sid, seen)
	roles := []string{getSim(t, f.sim, b1.simID).LocalSession.Role, getSim(t, f.sim, b2.simID).LocalSession.Role}
	slices.Sort(roles)
	if !slices.Equal(roles, []string{simclient.RoleCapture, simclient.RoleOutput}) {
		t.Errorf("room node roles = %v, want one capture and one output", roles)
	}
	cur := f.waitPlaying(sid, 2)
	if cur.body["masterVolume"] != float64(100) {
		t.Errorf("room session masterVolume = %v, want 100", cur.body["masterVolume"])
	}
	before := countRecv(f, b1, "setNodeVolume") + countRecv(f, b2, "setNodeVolume")
	vol := f.admin.send("PUT", "/playback/sessions/"+sid+"/master-volume", map[string]any{"incarnation": int(cur.body["incarnation"].(float64)), "volume": 50}, nil) //nolint:forcetypeassert // number in JSON
	f.admin.want(vol, 200, "", "setMasterVolume")
	if vol.body["masterVolume"] != float64(50) {
		t.Errorf("setMasterVolume answered masterVolume %v, want 50", vol.body["masterVolume"])
	}
	for _, m := range vol.body["members"].([]any) { //nolint:forcetypeassert // contract shape
		mm := m.(map[string]any) //nolint:forcetypeassert // contract shape
		ind, out := mm["individualVolume"].(float64), mm["outputVolume"].(float64)
		if want := float64(int(ind*50/100 + 0.5)); out != want {
			t.Errorf("member output %v with individual %v and master 50, want %v", out, ind, want)
		}
	}
	waitFor(t, stateWithin, "setNodeVolume on both room nodes", func() bool {
		return countRecv(f, b1, "setNodeVolume")+countRecv(f, b2, "setNodeVolume") >= before+2
	})
	for _, sp := range []simSpeaker{b1, b2} {
		calls := received(journal(t, f.sim, sp.simID), "setNodeVolume")
		last := calls[len(calls)-1]
		if last.Status != http.StatusOK || last.Session == nil || last.Session.SessionID != sid || last.Session.Incarnation == nil || float64(*last.Session.Incarnation) != vol.body["incarnation"] {
			t.Errorf("node %s last setNodeVolume = %+v, want 200 bound to session %s at incarnation %v", sp.simID, last, sid, vol.body["incarnation"])
		}
	}
	f.admin.want(f.admin.send("PUT", "/playback/sessions/"+sid+"/master-volume", map[string]any{"incarnation": 0, "volume": 40}, nil), 409, "stale_incarnation", "setMasterVolume with a stale incarnation")
	res = f.stop(sid)
	f.admin.want(res, 200, "", "stopPlayback of the room session")
	if got := stopResults(res); got[b1.speakerID] != "confirmed" || got[b2.speakerID] != "confirmed" {
		t.Errorf("room stop results = %v, want both confirmed", got)
	}
	f.waitLocal(b1, "cleared room node", stateWithin, cleared)
	f.waitLocal(b2, "cleared room node", stateWithin, cleared)

	// 1c. A speaker group.
	st = f.start("speakerGroup", groupID)
	f.admin.want(st, 201, "", "startPlayback on a group")
	sid = st.str("id")
	f.checkTransport(d1, sid, seen)
	f.checkTransport(d2, sid, seen)
	f.waitPlaying(sid, 2)
	f.admin.want(f.stop(sid), 200, "", "stopPlayback of the group session")
	f.waitLocal(d1, "cleared group node", stateWithin, cleared)
	f.waitLocal(d2, "cleared group node", stateWithin, cleared)

	// 2a. A refused prepare on one member: 502 node_refused, the other prepared member is stopped.
	setFault(t, f.sim, d1.simID, "prepareNodeSession", simclient.Fault{Kind: "refuse", Code: "output_unavailable"})
	stopsBefore := countRecv(f, d2, "stopNodeSession")
	bad := f.start("speakerGroup", groupID)
	f.admin.want(bad, 502, "node_refused", "startPlayback with a refusing member")
	if refused := bad.body["error"].(map[string]any)["details"]; refused == nil || !strings.Contains(fmt.Sprint(refused), d1.speakerID) { //nolint:forcetypeassert // error envelope
		t.Errorf("502 details = %v, want to name %s", refused, d1.speakerID)
	}
	waitFor(t, stateWithin, "the compensation reaching the prepared member", func() bool {
		return countRecv(f, d2, "stopNodeSession") > stopsBefore
	})
	f.waitLocal(d2, "cleared prepared member after the compensation", stateWithin, cleared)
	if p := received(journal(t, f.sim, d1.simID), "prepareNodeSession"); len(p) == 0 || p[len(p)-1].Status != http.StatusConflict {
		t.Errorf("refusing node's last prepareNodeSession = %v, want one answered 409", p)
	}
	if l := f.admin.send("GET", "/playback/sessions", nil, nil); len(items(l)) != 0 {
		t.Errorf("sessions after the failed start = %v, want none", l.body)
	}

	// 2b. A prepare slower than the node-call limit: 504 node_timeout, then compensation.
	setFault(t, f.sim, d1.simID, "prepareNodeSession", simclient.Fault{Kind: "delay", DelayMs: int((3 * playbackNodeCallLimit).Milliseconds())})
	stopsBefore = countRecv(f, d2, "stopNodeSession")
	t0 := time.Now()
	slow := f.start("speakerGroup", groupID)
	f.admin.want(slow, 504, "node_timeout", "startPlayback with a slow member")
	if took, bound := time.Since(t0), 2*playbackNodeCallLimit+heartbeat+2*time.Second; took > bound {
		t.Errorf("the slow start took %s, want at most two node-call limits plus margin (%s)", took, bound)
	}
	waitFor(t, stateWithin, "the compensation reaching the prepared member", func() bool {
		return countRecv(f, d2, "stopNodeSession") > stopsBefore
	})
	f.waitLocal(d2, "cleared prepared member after the timeout", stateWithin, cleared)
	// The late prepare of the slow node is not renewed: the server answers 409 and the node clears.
	f.waitLocal(d1, "cleared slow node", stateWithin+renewalBound, cleared)
	if err := f.sim.ClearFaults(t.Context(), d1.simID); err != nil {
		t.Fatal(err)
	}
	if l := f.admin.send("GET", "/playback/sessions", nil, nil); len(items(l)) != 0 {
		t.Errorf("sessions after the timed-out start = %v, want none", l.body)
	}

	// 3. cleanup_fails on one member (D-159).
	st = f.start("speakerGroup", groupID)
	f.admin.want(st, 201, "", "startPlayback on the group again")
	sid = st.str("id")
	f.waitPlaying(sid, 2)
	setFault(t, f.sim, d2.simID, "stopNodeSession", simclient.Fault{Kind: "cleanup_fails"})
	res = f.stop(sid)
	f.admin.want(res, 200, "", "stopPlayback with a failing member")
	if got := stopResults(res); got[d1.speakerID] != "confirmed" || got[d2.speakerID] != "refused" {
		t.Errorf("stop results = %v, want %s confirmed and %s refused", got, d1.speakerID, d2.speakerID)
	}
	cur = f.session(sid)
	f.admin.want(cur, 200, "", "getPlaybackSession of the kept session")
	if got := memberStatuses(cur); cur.str("lifecycle") != "stopping" || len(got) != 1 || got[d2.speakerID] != "stop_unconfirmed" {
		t.Errorf("kept session = lifecycle %q, members %v, want stopping holding only %s as stop_unconfirmed", cur.str("lifecycle"), got, d2.speakerID)
	}
	f.waitLocal(d1, "cleared confirmed member", stateWithin, cleared)
	// The member that refused stays reserved: it cannot start another session.
	f.admin.want(f.start("speaker", d2.speakerID), 409, "speaker_busy", "startPlayback on the speaker that refused its cleanup")
	if err := f.sim.ClearFaults(t.Context(), d2.simID); err != nil {
		t.Fatal(err)
	}
	res = f.stop(sid)
	f.admin.want(res, 200, "", "stopPlayback again after the fault was cleared")
	if got := stopResults(res); got[d2.speakerID] != "confirmed" {
		t.Errorf("second stop results = %v, want %s confirmed", got, d2.speakerID)
	}
	f.admin.want(f.session(sid), 404, "not_found", "getPlaybackSession after the retried stop")
	f.waitLocal(d2, "cleared member after the retried stop", stateWithin, cleared)

	// 7. removeSpeaker with a live session ends the session first.
	st = f.start("speaker", a.speakerID)
	f.admin.want(st, 201, "", "startPlayback before the removal")
	sid = st.str("id")
	f.waitPlaying(sid, 1)
	userB.want(userB.send("DELETE", "/speakers/"+a.speakerID, nil, nil), 404, "not_found", "removeSpeaker without rights")
	rem := f.admin.send("DELETE", "/speakers/"+a.speakerID, nil, nil)
	f.admin.want(rem, 200, "", "removeSpeaker with a live session")
	stopped, _ := rem.body["stoppedSession"].(map[string]any)
	if stopped == nil || stopped["sessionId"] != sid {
		t.Errorf("removeSpeaker answered %v, want stoppedSession %s", rem.body, sid)
	}
	f.waitLocal(a, "cleared node of the removed speaker", stateWithin, cleared)
	f.admin.want(f.session(sid), 404, "not_found", "getPlaybackSession after the removal")
	f.admin.want(f.admin.send("GET", "/speakers/"+a.speakerID, nil, nil), 404, "not_found", "getSpeaker after the removal")

	// 8. A file session on a whole library (no itemId, App API 1.8.0, D-206, D-207, D-224): the queue holds
	// the root files first, then the folders' files, each with its library and folder names, and the tagged
	// FLAC of the fixture library with its title (FR-APP-016, ADR 0096); the last Next with repeat off ends the
	// session as queue_finished. Own speaker, left idle.
	root := f.addSpeaker("Veranda")
	lib := f.newLibrary("Whole library")
	long := sineWAV(440, 20, 44100) // long enough that no file ends by itself while the step runs
	f.upload(lib, "", "00-root.wav", long)
	album := f.newFolder(lib, "Album")
	f.upload(lib, album, "01-first.wav", long)
	tagged, err := os.ReadFile(filepath.Join(serverDir(t), "deploy", "library-fixture", "music", "Album", "02-second.flac")) // #nosec G304 -- a fixed fixture name.
	if err != nil {
		t.Fatal(err)
	}
	f.upload(lib, album, "02-second.flac", tagged) // 60 s, tagged TITLE=Second Light
	st = f.admin.send("POST", "/playback/sessions", map[string]any{
		"target": map[string]any{"kind": "speaker", "id": root.speakerID},
		"source": map[string]any{"kind": "file", "libraryId": lib},
	}, nil)
	f.admin.want(st, 201, "", "startPlayback of a whole library (no itemId)")
	sid = st.str("id")
	if got := st.str("originName"); got != "Veranda" {
		t.Errorf("originName = %q, want the speaker's name %q", got, "Veranda")
	}
	// The display name never names the library; as for a folder start, it is the origin's name.
	if src, _ := st.body["source"].(map[string]any); src["displayName"] != "Veranda" {
		t.Errorf("source = %v, want displayName the speaker's name %q, not the library's", src, "Veranda")
	}
	f.waitPlaying(sid, 1)
	q := f.admin.send("GET", "/playback/sessions/"+sid+"/queue", nil, nil)
	f.admin.want(q, 200, "", "getQueue of the whole-library session")
	type wantItem struct {
		file    string
		folders []any
	}
	wantItems := []wantItem{{"00-root.wav", []any{}}, {"01-first.wav", []any{"Album"}}, {"02-second.flac", []any{"Album"}}}
	qItems, _ := q.body["items"].([]any)
	if len(qItems) != len(wantItems) {
		t.Fatalf("whole-library queue = %v, want %d items", q.body["items"], len(wantItems))
	}
	for i, w := range wantItems {
		it, _ := qItems[i].(map[string]any)
		folders, _ := it["folderNames"].([]any)
		if it["fileName"] != w.file || it["libraryName"] != "Whole library" || folders == nil || !slices.Equal(folders, w.folders) {
			t.Errorf("queue item %d = %v, want %s in library %q with folderNames %v", i, it, w.file, "Whole library", w.folders)
		}
	}
	first, _ := qItems[0].(map[string]any)
	if it, _ := qItems[2].(map[string]any); it["title"] != "Second Light" || it["artist"] != "The Fixture Band" || first["title"] != nil {
		t.Errorf("queue items = %v, want the title and artist on 02-second.flac only", qItems)
	}
	nextItem := func() answer {
		cur := f.session(sid)
		f.admin.want(cur, 200, "", "getPlaybackSession before Next")
		inc, _ := cur.body["incarnation"].(float64)
		return f.admin.send("POST", "/playback/sessions/"+sid+"/next", map[string]any{"incarnation": int(inc)}, nil)
	}
	for i := 1; i < len(wantItems); i++ {
		f.admin.want(nextItem(), 200, "", "nextQueueItem")
		waitFor(t, stateWithin, "the queue at its item "+strconv.Itoa(i), func() bool {
			pos, _ := f.admin.send("GET", "/playback/sessions/"+sid+"/queue", nil, nil).body["currentPosition"].(float64)
			return int(pos) == i
		})
	}
	// The current item's title in the session view (FR-APP-016).
	at := f.session(sid)
	f.admin.want(at, 200, "", "getPlaybackSession at the tagged item")
	if file, _ := at.body["file"].(map[string]any); file["currentTitle"] != "Second Light" || file["currentArtist"] != "The Fixture Band" {
		t.Errorf("file = %v, want currentTitle Second Light and currentArtist The Fixture Band", file)
	}
	// Next at the last item with repeat off ends the session; a row that is already gone (404) is fine too.
	end := nextItem()
	f.admin.want(end, 200, "", "nextQueueItem at the last item")
	if lc := end.str("lifecycle"); lc == "stopping" || lc == "ending" {
		if got := end.str("endReason"); got != "queue_finished" {
			t.Errorf("endReason after Next at the last item = %q, want queue_finished", got)
		}
	}
	waitFor(t, stateWithin, "the whole-library session gone", func() bool {
		cur := f.session(sid)
		if cur.status == http.StatusNotFound {
			return true
		}
		if r := cur.str("endReason"); r != "" && r != "queue_finished" {
			t.Errorf("endReason = %q while ending, want queue_finished", r)
		}
		return false
	})
	f.waitLocal(root, "cleared node after the queue finished", stateWithin, cleared)
}

// Verifies: NFR-AUDIO-006 (a node renews its playback authority through renewPlaybackAuthority and
// plays; after the session ended without the node hearing of it, its next renewal gets 409 and it
// mutes and clears), IR-PLAY-003 (source events reach the session through reportSessionEvent),
// D-048 (a member that did not confirm the stop is reported unconfirmed and released)
func TestPlaybackAuthorityWithNodeSim(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	a := f.addSpeaker("Solo")

	st := f.start("speaker", a.speakerID)
	f.admin.want(st, 201, "", "startPlayback")
	sid := st.str("id")
	f.waitPlaying(sid, 1)
	f.waitLocal(a, "unmuted playing session", stateWithin, unmutedPlaying)
	renewals := func() []simclient.JournalEntry {
		var out []simclient.JournalEntry
		for _, e := range getSim(t, f.sim, a.simID).SentCalls {
			if e.Operation == "renewPlaybackAuthority" {
				out = append(out, e)
			}
		}
		return out
	}
	if r := renewals(); len(r) == 0 || r[0].Status != 200 {
		t.Fatalf("renewPlaybackAuthority calls = %v, want the first answered 200", r)
	}
	// The node keeps renewing about every 5 s (half of the 10 s renew-within).
	n := len(renewals())
	waitFor(t, renewalBound+stateWithin, "a further renewal", func() bool { return len(renewals()) > n })
	if last := renewals(); last[len(last)-1].Status != 200 {
		t.Errorf("a renewal of a live session answered %d, want 200", last[len(last)-1].Status)
	}

	// reportSessionEvent: the phone connects and disconnects.
	ev, err := f.sim.EmitEvent(t.Context(), a.simID, simclient.Event{Type: "source_connected"})
	if err != nil || ev.Status != http.StatusNoContent {
		t.Fatalf("source_connected: %v, %+v, want 204", err, ev)
	}
	waitFor(t, within5, "sourceStatus connected", func() bool { return f.session(sid).str("sourceStatus") == "connected" })
	ev, err = f.sim.EmitEvent(t.Context(), a.simID, simclient.Event{Type: "source_disconnected"})
	if err != nil || ev.Status != http.StatusNoContent {
		t.Fatalf("source_disconnected: %v, %+v, want 204", err, ev)
	}
	waitFor(t, within5, "sourceStatus reconnect_wait", func() bool { return f.session(sid).str("sourceStatus") == "reconnect_wait" })

	// The stop never reaches the node (the connection is dropped): the server reports it
	// unconfirmed and releases it, but the node still holds its session and renews.
	setFault(t, f.sim, a.simID, "stopNodeSession", simclient.Fault{Kind: "drop"})
	// The media client the node holds while it has authority (empty when the receiver never got it).
	var heard string
	if mr := getSim(t, f.sim, a.simID).MediaReceiver; mr != nil && mr.Joined {
		heard = mr.MediaClientID
	}
	// The mark is taken before the stop: a renewal may already get its 409
	// between the stop and the next read, and must still count.
	mark := 0
	if all := getSim(t, f.sim, a.simID).SentCalls; len(all) > 0 {
		mark = all[len(all)-1].Seq
	}
	res := f.stop(sid)
	f.admin.want(res, 200, "", "stopPlayback with an unreachable member")
	if got := stopResults(res); got[a.speakerID] != "unconfirmed" {
		t.Errorf("stop results = %v, want %s unconfirmed", got, a.speakerID)
	}
	f.admin.want(f.session(sid), 404, "not_found", "getPlaybackSession after the stop")
	// Its next renewal gets 409 session_not_active: it mutes and clears.
	f.waitLocal(a, "the node clearing after a 409 renewal", renewalBound+stateWithin, cleared)
	// FEAT-040.11, NFR-AUDIO-006: without authority the node leaves the media stream (node-sim has the
	// software receiver drop its client) and its capture stops growing.
	f.waitNotJoined(a)
	if heard != "" {
		f.requireCaptureStable(heard, 2*time.Second)
	}
	if !slices.ContainsFunc(getSim(t, f.sim, a.simID).SentCalls, func(e simclient.JournalEntry) bool {
		return e.Seq > mark && e.Operation == "renewPlaybackAuthority" && e.Status == http.StatusConflict
	}) {
		t.Error("no renewPlaybackAuthority answered 409 after the session ended")
	}
	// The released speaker is free again.
	if err := f.sim.ClearFaults(t.Context(), a.simID); err != nil {
		t.Fatal(err)
	}
	st = f.start("speaker", a.speakerID)
	f.admin.want(st, 201, "", "startPlayback on the released speaker")
	f.admin.want(f.stop(st.str("id")), 200, "", "stopPlayback")
}

const within5 = 5 * time.Second
