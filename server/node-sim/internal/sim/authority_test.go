package sim

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	attemptA = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a31"
	attemptB = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a32"
	eventA   = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a41"
)

// authFake scripts the renewPlaybackAuthority and reportSessionEvent answers
// of the fake Client API (guarded by fakeServer.mu).
type authFake struct {
	status        int // 0 grants; 409 answers session_not_active; any other is that status
	valid, renew  int // grant, in ms
	inc           int // incarnation in the grant
	delay         time.Duration
	reqs          []authReq
	events        []map[string]any
	eventStatus   int // 0 answers 204
	eventErrorKey string
	eventCurrent  *int          // details.currentIncarnation of a 409 answer
	eventDelay    time.Duration // before an event is answered
	onEvent       func()        // called as an event arrives, outside f.mu
}

type authReq struct {
	session, runtime, bearer string
	answeredAt               time.Time
	delay                    time.Duration
}

// noAnswer ends a handler whose client has left, without an answer. A plain return sends an empty 200, and
// net/http still takes it when it arrives before the client has closed the connection.
func noAnswer() { panic(http.ErrAbortHandler) }

func (f *fakeServer) RenewPlaybackAuthority(w http.ResponseWriter, r *http.Request) {
	f.enter(r, "renewPlaybackAuthority")
	var req map[string]string
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	a := f.auth
	f.mu.Unlock()
	if a.delay > 0 {
		select {
		case <-time.After(a.delay):
		case <-r.Context().Done():
			noAnswer()
		}
	}
	f.mu.Lock()
	f.auth.reqs = append(f.auth.reqs, authReq{
		session: req["sessionId"], runtime: req["runtimeId"], bearer: r.Header.Get("Authorization"),
		answeredAt: time.Now(), delay: a.delay,
	})
	f.mu.Unlock()
	switch {
	case r.Header.Get("Authorization") != "Bearer "+testCred:
		reply(w, 401, map[string]any{"error": map[string]any{"code": "unauthenticated", "message": "x"}})
	case a.status == 409:
		reply(w, 409, map[string]any{"error": map[string]any{"code": "session_not_active", "message": "x"}})
	case a.status != 0:
		reply(w, a.status, map[string]any{"error": map[string]any{"code": "internal_error", "message": "x"}})
	default:
		reply(w, 200, map[string]any{
			"sessionId": req["sessionId"], "runtimeId": req["runtimeId"], "incarnation": a.inc,
			"validForMs": a.valid, "renewWithinMs": a.renew,
		})
	}
}

func (f *fakeServer) ReportSessionEvent(w http.ResponseWriter, r *http.Request) {
	f.enter(r, "reportSessionEvent")
	var ev map[string]any
	_ = json.NewDecoder(r.Body).Decode(&ev)
	f.mu.Lock()
	f.auth.events = append(f.auth.events, ev)
	st, code, cur, delay, hook := f.auth.eventStatus, f.auth.eventErrorKey, f.auth.eventCurrent, f.auth.eventDelay, f.auth.onEvent
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			noAnswer()
		}
	}
	switch {
	case r.Header.Get("Authorization") != "Bearer "+testCred:
		reply(w, 401, map[string]any{"error": map[string]any{"code": "unauthenticated", "message": "x"}})
	case st == 409:
		if code == "" {
			code = "session_not_active"
		}
		e := map[string]any{"code": code, "message": "x"}
		if cur != nil {
			e["details"] = map[string]any{"currentIncarnation": *cur}
		}
		reply(w, 409, map[string]any{"error": e})
	case st != 0:
		reply(w, st, map[string]any{"error": map[string]any{"code": "internal_error", "message": "x"}})
	default:
		w.WriteHeader(204)
	}
}

func (f *fakeServer) authReqs() []authReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]authReq(nil), f.auth.reqs...)
}

func (f *fakeServer) eventsSeen() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.auth.events...)
}

// authNode is an adopted, online node whose fake server grants authority
// (validForMs, renewWithinMs) from the start. unit is the heartbeat period.
func authNode(t *testing.T, bluetooth bool, unit time.Duration, valid, renew int) (*Node, *tls.Certificate, *fakeServer) {
	t.Helper()
	_, n, key, f := authNodeM(t, bluetooth, unit, valid, renew)
	return n, key, f
}

func authNodeM(t *testing.T, bluetooth bool, unit time.Duration, valid, renew int) (*Manager, *Node, *tls.Certificate, *fakeServer) {
	t.Helper()
	f := newFakeServer(t)
	f.set(func() { f.adoption = "adopted"; f.auth = authFake{valid: valid, renew: renew, inc: 7} })
	m := newTestManagerUnit(t, f, "", unit)
	n, err := m.Create(NodeOptions{Bluetooth: bluetooth})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, n, simclient.StateOnline)
	return m, n, f.cert.Load(), f
}

// waitSession waits until pred holds for the local session (nil when none).
func waitSession(t *testing.T, n *Node, what string, pred func(*simclient.LocalSession) bool) *simclient.LocalSession {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) {
		if ls := n.State().LocalSession; pred(ls) {
			return ls
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s: not reached; session %+v", what, n.State().LocalSession)
	return nil
}

func unmuted(ls *simclient.LocalSession) bool { return ls != nil && !ls.Muted }
func gone(ls *simclient.LocalSession) bool    { return ls == nil }

func sentWith(n *Node, op string) []simclient.JournalEntry {
	var out []simclient.JournalEntry
	for _, e := range n.State().SentCalls {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// loopEnded fails the test unless the node's authority loops end soon.
func loopEnded(t *testing.T, n *Node) {
	t.Helper()
	done := make(chan struct{})
	go func() { n.authWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the authority loop did not end")
	}
}

// Verifies: NFR-AUDIO-006, FR-AUDIO-008, D-067 (grant, pre-send anchor, incarnation, renewal)
func TestAuthorityGrantUnmutesAndRenews(t *testing.T) {
	n, key, f := authNode(t, false, 200*time.Millisecond, 3000, 400)
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output")); r.status != 200 {
		t.Fatalf("prepare: %s", r.raw)
	}
	ls := waitSession(t, n, "unmuted", unmuted)
	if ls.State != simclient.SessionPlaying || ls.Incarnation != 7 {
		t.Fatalf("session after grant: %+v", ls)
	}
	reqs := f.authReqs()
	if len(reqs) == 0 || reqs[0].session != sidA || reqs[0].runtime != rtA || reqs[0].bearer != "Bearer "+testCred {
		t.Fatalf("first renewal: %+v", reqs)
	}
	// The deadline hangs on the reading before sending, never beyond it plus validForMs.
	if first := reqs[0].answeredAt; ls.AuthorityDeadline.After(first.Add(3000 * time.Millisecond)) {
		t.Fatalf("deadline %s is later than the first answer plus validForMs", ls.AuthorityDeadline)
	}
	// Renewed again, each time within renewWithinMs of the answer.
	end := time.Now().Add(10 * time.Second)
	for len(f.authReqs()) < 4 && time.Now().Before(end) {
		time.Sleep(5 * time.Millisecond)
	}
	reqs = f.authReqs()
	if len(reqs) < 4 {
		t.Fatalf("only %d renewals", len(reqs))
	}
	for i := 1; i < len(reqs); i++ {
		if gap := reqs[i].answeredAt.Sub(reqs[i-1].answeredAt); gap > 400*time.Millisecond+time.Second {
			t.Fatalf("renewal %d came %s after the previous: later than renewWithinMs", i, gap)
		}
	}
	if sent := sentWith(n, "renewPlaybackAuthority"); len(sent) == 0 || sent[0].Status != 200 || sent[0].Session == nil || sent[0].Session.SessionID != sidA {
		t.Fatalf("journal: %+v", sent)
	}
	if got := n.State().LocalSession; got == nil || !got.AuthorityDeadline.After(time.Now()) {
		t.Fatalf("authority is not held: %+v", got)
	}
}

// Verifies: FR-AUDIO-008 (409 session_not_active, failures until the deadline, offline),
// FR-PLAY-011 (D-268: a node whose authority expired reports local_session_cleared)
func TestAuthorityEndsSession(t *testing.T) {
	cases := []struct {
		name    string
		reports bool // local_session_cleared, at the deadline
		after   func(t *testing.T, n *Node, f *fakeServer)
	}{
		{"409 session_not_active mutes and clears at once", false, func(_ *testing.T, _ *Node, f *fakeServer) {
			f.set(func() { f.auth.status = 409 })
		}},
		{"network or server failures retry until the deadline, then clear", true, func(t *testing.T, n *Node, f *fakeServer) {
			deadline := n.State().LocalSession.AuthorityDeadline
			before := len(f.authReqs())
			f.set(func() { f.auth.status = 500 })
			waitSession(t, n, "cleared", gone)
			if time.Now().Before(deadline) {
				t.Fatalf("cleared before the deadline %s", deadline)
			}
			if len(f.authReqs()) <= before {
				t.Fatal("no retry between the failure and the deadline")
			}
		}},
		{"no_renewal sends no renewal while the node stays online and the deadline expires", true, func(t *testing.T, n *Node, f *fakeServer) {
			deadline := n.State().LocalSession.AuthorityDeadline
			if err := n.SetFault("renewPlaybackAuthority", simclient.Fault{Kind: simclient.FaultNoRenewal}); err != nil {
				t.Fatal(err)
			}
			atFault := len(f.authReqs())
			beats := f.count("sendHeartbeat")
			waitSession(t, n, "cleared", gone)
			if time.Now().Before(deadline) {
				t.Fatalf("cleared before the deadline %s", deadline)
			}
			if got := len(f.authReqs()); got > atFault+1 { // one call may have been in flight
				t.Fatalf("%d renewals under no_renewal", got-atFault)
			}
			if f.count("sendHeartbeat") <= beats {
				t.Fatal("the node stopped its heartbeats")
			}
			if _, ok := n.Faults()["renewPlaybackAuthority"]; !ok {
				t.Fatal("the rule was consumed: it must stay until cleared")
			}
		}},
		{"going offline stops calls but the deadline still expires", true, func(t *testing.T, n *Node, f *fakeServer) {
			deadline := n.State().LocalSession.AuthorityDeadline
			if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOffline}, nil); err != nil {
				t.Fatal(err)
			}
			atOffline := len(f.authReqs())
			waitSession(t, n, "cleared", gone)
			if time.Now().Before(deadline) {
				t.Fatalf("cleared before the deadline %s", deadline)
			}
			if got := len(f.authReqs()); got > atOffline+1 { // one call may have been in flight
				t.Fatalf("%d calls after going offline", got-atOffline)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, key, f := authNode(t, false, 200*time.Millisecond, 1500, 300)
			apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "output"))
			waitSession(t, n, "unmuted", unmuted)
			c.after(t, n, f)
			waitSession(t, n, "cleared", gone)
			loopEnded(t, n)
			if !c.reports {
				if got := eventTypes(f); len(got) != 0 {
					t.Fatalf("events = %v, want none", got)
				}
				return
			}
			// A node that was offline delivers it once it is back.
			if err := n.Lifecycle(simclient.LifecycleRequest{Action: simclient.ActionOnline}, nil); err != nil {
				t.Fatal(err)
			}
			waitEvents(t, f, "local_session_cleared")
		})
	}
}

// Verifies: IR-PLAY-003, FR-AUDIO-016 (events carry a fresh eventId, the
// binding and detectedAgoMs), FR-PLAY-007 (bluetooth_track_changed carries the
// song, an empty track without one, and no journal entry keeps it, D-237),
// FR-AUDIO-024 (source_connected carries the phone the test names)
func TestEmitEvent(t *testing.T) {
	n, key, f := authNode(t, true, time.Second, 3000, 300)
	if _, err := n.EmitEvent(simclient.Event{Type: "source_connected"}); err == nil {
		t.Fatal("an event without a session was sent")
	}
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "capture"))
	waitSession(t, n, "unmuted", unmuted) // incarnation 7 from the grant

	a, err := n.EmitEvent(simclient.Event{Type: "source_disconnected", DetectedAgoMs: 1500})
	if err != nil || a.Status != 204 || a.EventID == "" {
		t.Fatalf("emit: %+v %v", a, err)
	}
	b, _ := n.EmitEvent(simclient.Event{Type: "source_connected"})
	if b.EventID == a.EventID {
		t.Fatal("two events share one eventId")
	}
	// A resend with the same eventId, for the server's deduplication tests.
	c, _ := n.EmitEvent(simclient.Event{Type: "source_disconnected", DetectedAgoMs: 1500, EventID: a.EventID})
	if c.EventID != a.EventID || c.Status != 204 {
		t.Fatalf("resend: %+v", c)
	}
	evs := f.eventsSeen()
	if len(evs) != 3 || evs[0]["type"] != "source_disconnected" || evs[0]["detectedAgoMs"] != float64(1500) ||
		evs[0]["eventId"] != a.EventID || evs[2]["eventId"] != a.EventID {
		t.Fatalf("events at the server: %+v", evs)
	}
	sess, _ := evs[0]["session"].(map[string]any)
	if sess["sessionId"] != sidA || sess["runtimeId"] != rtA || sess["incarnation"] != float64(7) {
		t.Fatalf("binding: %+v", sess)
	}
	if sent := sentWith(n, "reportSessionEvent"); len(sent) != 3 || sent[0].Status != 204 || sent[0].Session == nil || sent[0].Session.SessionID != sidA {
		t.Fatalf("journal: %+v", sent)
	}

	bad := []struct {
		name string
		ev   simclient.Event
	}{
		{"unknown type", simclient.Event{Type: "phone_exploded"}},
		{"detectedAgoMs too large", simclient.Event{Type: "source_connected", DetectedAgoMs: 600001}},
		{"eventId not a uuid", simclient.Event{Type: "source_connected", EventID: "x"}},
		{"code on another type", simclient.Event{Type: "source_connected", ComparisonCode: "123456"}},
		{"bad comparison code", simclient.Event{Type: "bluetooth_pairing_requested", ComparisonCode: "12ab"}},
		{"title on another type", simclient.Event{Type: "source_connected", Title: "Quiet"}},
		{"artist on another type", simclient.Event{Type: "bluetooth_pairing_requested", Artist: "Quiet"}},
		{"title too long", simclient.Event{Type: "bluetooth_track_changed", Title: strings.Repeat("ü", 201)}},
		{"phone on another type", simclient.Event{Type: "source_disconnected", Phone: &simclient.Phone{PhoneID: trackA}}},
		{"phone without a uuid", simclient.Event{Type: "source_connected", Phone: &simclient.Phone{PhoneID: "x"}}},
		{"phone name too long", simclient.Event{Type: "source_connected", Phone: &simclient.Phone{PhoneID: trackA, Name: strings.Repeat("ü", 101)}}},
		{"artist too long", simclient.Event{Type: "bluetooth_track_changed", Artist: strings.Repeat("ü", 201)}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			var ce *ControlError
			if _, err := n.EmitEvent(tc.ev); !errors.As(err, &ce) || ce.Status != 400 {
				t.Fatalf("err = %v", err)
			}
		})
	}
	if got := len(f.eventsSeen()); got != 3 {
		t.Fatalf("refused events reached the server: %d", got)
	}

	for i, tc := range []struct {
		ev   simclient.Event
		want map[string]any
	}{
		{simclient.Event{Title: "Quiet Title", Artist: "Quiet Artist"}, map[string]any{"title": "Quiet Title", "artist": "Quiet Artist"}},
		{simclient.Event{Artist: "Quiet Artist"}, map[string]any{"artist": "Quiet Artist"}},
		{simclient.Event{}, map[string]any{}},
	} {
		tc.ev.Type = "bluetooth_track_changed"
		if r, err := n.EmitEvent(tc.ev); err != nil || r.Status != 204 {
			t.Fatalf("track %d: %+v %v", i, r, err)
		}
		if evs := f.eventsSeen(); !reflect.DeepEqual(evs[len(evs)-1]["track"], any(tc.want)) {
			t.Errorf("track %d at the server: %v, want %v", i, evs[len(evs)-1]["track"], tc.want)
		}
	}
	for _, tc := range []struct {
		phone simclient.Phone
		want  map[string]any
	}{
		{simclient.Phone{PhoneID: trackA, Name: "Quiet phone"}, map[string]any{"phoneId": trackA, "name": "Quiet phone"}},
		{simclient.Phone{PhoneID: trackA}, map[string]any{"phoneId": trackA}},
	} {
		if r, err := n.EmitEvent(simclient.Event{Type: "source_connected", Phone: &tc.phone}); err != nil || r.Status != 204 {
			t.Fatalf("phone %+v: %+v %v", tc.phone, r, err)
		}
		if evs := f.eventsSeen(); !reflect.DeepEqual(evs[len(evs)-1]["phone"], any(tc.want)) {
			t.Errorf("phone at the server: %v, want %v", evs[len(evs)-1]["phone"], tc.want)
		}
	}
	if journal := fmt.Sprintf("%+v", sentWith(n, "reportSessionEvent")); !strings.Contains(journal, "bluetooth_track_changed") || strings.Contains(journal, "Quiet") {
		t.Errorf("journal = %s, want the event type without the song or phone", journal)
	}

	output, key, _ := authNode(t, false, time.Second, 3000, 300)
	apiCall(t, output, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output"))
	waitSession(t, output, "unmuted", unmuted)
	var ce *ControlError
	if _, err := output.EmitEvent(simclient.Event{Type: "bluetooth_track_changed"}); !errors.As(err, &ce) || ce.Status != 409 {
		t.Errorf("a track from an output session: %v, want 409", err)
	}
}

func answerBody(sid, rt string, inc int, accept string) string {
	return `{"session":` + bindJSON(sid, rt, inc) + `,"accept":` + accept + `}`
}

func pairingPath(sid, attempt string) string {
	return "/sessions/" + sid + "/bluetooth-pairing/" + attempt
}

// Verifies: FR-AUDIO-002 (pairing request event and the answer, accept and decline)
func TestAnswerBluetoothPairing(t *testing.T) {
	n, key, f := authNode(t, true, time.Second, 3000, 300)
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "capture"))
	waitSession(t, n, "unmuted", unmuted) // incarnation 7

	// No attempt yet.
	if r := apiCall(t, n, key, "POST", pairingPath(sidA, attemptA), answerBody(sidA, rtA, 7, "true")); r.status != 404 || r.errCode() != "not_found" {
		t.Fatalf("no attempt: %d %s", r.status, r.raw)
	}
	res, err := n.EmitEvent(simclient.Event{Type: "bluetooth_pairing_requested", AttemptID: attemptA, ComparisonCode: "042517"})
	if err != nil || res.Status != 204 || res.AttemptID != attemptA || res.ComparisonCode != "042517" {
		t.Fatalf("emit: %+v %v", res, err)
	}
	evs := f.eventsSeen()
	p, _ := evs[0]["pairing"].(map[string]any)
	if p["attemptId"] != attemptA || p["comparisonCode"] != "042517" {
		t.Fatalf("pairing member: %+v", evs[0])
	}
	if pa := n.State().LocalSession.PendingPairing; pa == nil || pa.AttemptID != attemptA || pa.ComparisonCode != "042517" || pa.Result != "" {
		t.Fatalf("pending attempt: %+v", pa)
	}

	cases := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"unknown attempt", pairingPath(sidA, attemptB), answerBody(sidA, rtA, 7, "true"), 404, "not_found"},
		{"unknown session", pairingPath(sidB, attemptA), answerBody(sidB, rtA, 7, "true"), 409, "session_not_active"},
		{"other runtime", pairingPath(sidA, attemptA), answerBody(sidA, rtB, 7, "true"), 409, "session_not_active"},
		{"stale incarnation", pairingPath(sidA, attemptA), answerBody(sidA, rtA, 6, "true"), 409, "stale_incarnation"},
		{"accept is not a boolean", pairingPath(sidA, attemptA), answerBody(sidA, rtA, 7, `"yes"`), 400, "validation_failed"},
		{"accept missing", pairingPath(sidA, attemptA), `{"session":` + bindJSON(sidA, rtA, 7) + `}`, 400, "validation_failed"},
		{"path and binding differ", pairingPath(sidB, attemptA), answerBody(sidA, rtA, 7, "true"), 409, "session_not_active"},
		{"attempt id not a uuid", pairingPath(sidA, "x"), answerBody(sidA, rtA, 7, "true"), 400, "invalid_request"},
		{"unknown member", pairingPath(sidA, attemptA), `{"session":` + bindJSON(sidA, rtA, 7) + `,"accept":true,"x":1}`, 400, "validation_failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			call := apiCall
			if c.status == 400 {
				call = apiCallBad // the request breaks node-api.yaml on purpose
			}
			r := call(t, n, key, "POST", c.path, c.body)
			if r.status != c.status || r.errCode() != c.code {
				t.Fatalf("%d %s", r.status, r.raw)
			}
			if pa := n.State().LocalSession.PendingPairing; pa == nil || pa.Result != "" {
				t.Fatalf("a refused answer changed the attempt: %+v", pa)
			}
		})
	}

	r := apiCall(t, n, key, "POST", pairingPath(sidA, attemptA), answerBody(sidA, rtA, 7, "true"))
	if r.status != 200 || r.body["result"] != "accepted" || r.body["attemptId"] != attemptA {
		t.Fatalf("accept: %d %s", r.status, r.raw)
	}
	if pa := n.State().LocalSession.PendingPairing; pa == nil || pa.Result != "accepted" {
		t.Fatalf("state after accept: %+v", pa)
	}
	if r := apiCall(t, n, key, "POST", pairingPath(sidA, attemptA), answerBody(sidA, rtA, 7, "false")); r.status != 409 || r.errCode() != "pairing_attempt_expired" {
		t.Fatalf("second answer: %d %s", r.status, r.raw)
	}

	if _, err := n.EmitEvent(simclient.Event{Type: "bluetooth_pairing_requested", AttemptID: attemptB}); err != nil {
		t.Fatal(err)
	}
	if r := apiCall(t, n, key, "POST", pairingPath(sidA, attemptB), answerBody(sidA, rtA, 7, "false")); r.status != 200 || r.body["result"] != "declined" {
		t.Fatalf("reject: %d %s", r.status, r.raw)
	}
	if rec := receivedWith(n, "answerBluetoothPairing"); len(rec) == 0 || rec[len(rec)-1].Session == nil || rec[len(rec)-1].Session.SessionID != sidA {
		t.Fatalf("received journal: %+v", rec)
	}
}

// Verifies: NFR-AUDIO-006 (D-268: a session with no grant by the hard bound
// is cleared and reported, as the agent does)
func TestAuthorityNeverGranted(t *testing.T) {
	n, key, f := authNode(t, false, 200*time.Millisecond, 1500, 300)
	f.set(func() { f.auth.status = 500 })
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "output"))
	n.mu.Lock()
	if left := time.Until(n.sess.grantBy); left < 34*time.Second || left > 35*time.Second {
		t.Errorf("a session without a grant is kept for %s, want 35 s", left)
	}
	n.sess.grantBy = time.Now()
	n.mu.Unlock()
	waitSession(t, n, "cleared", gone)
	waitEvents(t, f, "local_session_cleared")
}

// waitEvents waits until the server has seen exactly the events of these types.
func waitEvents(t *testing.T, f *fakeServer, types ...string) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for !slices.Equal(eventTypes(f), types) {
		if time.Now().After(end) {
			t.Fatalf("events = %v, want %v", eventTypes(f), types)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
