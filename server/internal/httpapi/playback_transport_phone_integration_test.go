//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// The controls of a Bluetooth session against real PostgreSQL through the real
// HTTP stacks, with a TLS node fake that answers controlBluetoothPlayback.

type controlCall struct {
	Path    string
	Action  string
	Session struct {
		SessionID, RuntimeID string
		Incarnation          int
	}
}

type controlNode struct {
	mu    sync.Mutex
	calls []controlCall
	// answer replaces the 200 of the next call (one-shot).
	answer http.HandlerFunc
}

func (cn *controlNode) next(h http.HandlerFunc) { cn.mu.Lock(); cn.answer = h; cn.mu.Unlock() }

func (cn *controlNode) take() []controlCall {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	c := cn.calls
	cn.calls = nil
	return c
}

type phoneFixture struct {
	*coverFixture
	node *controlNode
}

// newPhoneFixture is a Bluetooth session that bert started on the Patio's one
// speaker, with a connected phone that takes all four controls.
func newPhoneFixture(t *testing.T) *phoneFixture {
	t.Helper()
	f := &phoneFixture{coverFixture: &coverFixture{captureFixture: newCaptureFixture(t)}, node: &controlNode{}}
	patio := f.rdb.room("Patio")
	f.capture = f.speaker("Deck", patio)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.session = decodeStarted(t, f.start("room", patio, f.bert)).ID
	f.inc = f.granted(f.renew(f.capture, f.session, f.runtime())).Incarnation
	n := f.nodes[f.capture]
	n.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/bluetooth-control") {
			n.serve(w, r)
			return
		}
		var c controlCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			nodeAnswer(w, 400, `{"error":{"code":"validation_failed","message":"bad"}}`)
			return
		}
		c.Path = r.URL.Path
		f.node.mu.Lock()
		answer := f.node.answer
		f.node.answer = nil
		f.node.calls = append(f.node.calls, c)
		f.node.mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		nodeAnswer(w, 200, `{"action":"`+c.Action+`"}`)
	})
	return f
}

// connect reports the connected phone playing with the given controls.
func (f *phoneFixture) connect(controls ...string) {
	f.t.Helper()
	f.report("source_connected", "")
	f.phone("playing", controls...)
}

// press is a control of d bound to the present incarnation.
func (f *phoneFixture) press(op string, d device) *http.Response {
	f.t.Helper()
	return f.transport(op, f.session, f.incarnation(f.session), d)
}

// holdAnswer makes the next call wait for release, then answer with status and
// body; arrived is closed once the node has the call.
func (cn *controlNode) holdAnswer(status int, body string) (arrived, release chan struct{}) {
	arrived, release = make(chan struct{}), make(chan struct{})
	cn.next(func(w http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-release
		nodeAnswer(w, status, body)
	})
	return arrived, release
}

var phoneOps = []struct{ op, action string }{
	{"pause", "pause"}, {"resume", "resume"}, {"next", "next"}, {"previous", "previous"},
}

// Verifies: FR-AUDIO-023 (each of the four controls goes to the capture node
// with the session's binding; the answer is the session, which the node's
// answer does not change), IR-AUDIO-003 (Use on the origin suffices, whoever
// started the session; without it 404 and no node call), NFR-PERM-001
func TestPhoneControlsReachTheCaptureNodeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newPhoneFixture(t)
	f.connect("pause", "resume", "next", "previous")
	before := f.state(f.session)
	for _, tc := range phoneOps {
		for _, d := range []device{f.bert, f.admin} { // the starter, another user with Use
			resp := f.press(tc.op, d)
			checkAnswer(t, resp, 200, "")
			var s sessionJSON
			if err := json.NewDecoder(resp.Body).Decode(&s); err != nil || s.ID != f.session || s.SourceStatus != "connected" || s.Incarnation != before.incarnation {
				t.Errorf("%s answer = %+v %v", tc.op, s, err)
			}
			calls := f.node.take()
			if len(calls) != 1 || calls[0].Action != tc.action || calls[0].Path != "/node/v1/sessions/"+f.session+"/bluetooth-control" ||
				calls[0].Session.SessionID != f.session || calls[0].Session.RuntimeID != f.runtime() || calls[0].Session.Incarnation != before.incarnation {
				t.Errorf("%s node calls = %+v", tc.op, calls)
			}
		}
		checkAnswer(t, f.press(tc.op, f.erin), 404, errcode.NotFound)
		checkAnswer(t, f.transport(tc.op, f.session, before.incarnation, device{}), 401, errcode.Unauthenticated)
		checkAnswer(t, f.transport(tc.op, uuid.NewString(), before.incarnation, f.bert), 404, errcode.NotFound)
	}
	if c := f.node.take(); len(c) != 0 {
		t.Errorf("refused controls reached the node: %+v", c)
	}
	if after := f.state(f.session); after.incarnation != before.incarnation || after.source != "connected" {
		t.Errorf("the controls changed the session: %+v", after)
	}
}

// Verifies: FR-AUDIO-023 (control_unavailable without a node call while the
// phone is not connected or does not take the control), FR-AUDIO-017 (the
// order of the refusals; queueRevision, seek, chosen item and repeat do not
// apply to a phone; a Spotify session that names no controls takes none)
func TestPhoneControlRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newPhoneFixture(t)
	all := func(what string, d device, status int, code errcode.Code) {
		t.Helper()
		for _, tc := range phoneOps {
			t.Log(what, tc.op)
			checkAnswer(t, f.press(tc.op, d), status, code)
		}
	}
	withRevision := func(incarnation int, d device) *http.Response {
		return do(t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+f.session+"/next",
			`{"incarnation":`+strconv.Itoa(incarnation)+`,"queueRevision":1}`, stateChanging(access(d.access)))
	}

	all("waiting", f.bert, 409, errcode.ControlUnavailable)
	f.connect("pause", "resume", "next") // no previous
	checkAnswer(t, f.press("previous", f.bert), 409, errcode.ControlUnavailable)

	resp := withRevision(f.incarnation(f.session), f.bert)
	var refused struct {
		Error struct {
			Code    string
			Details struct{ Fields []FieldProblem }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&refused); err != nil || resp.StatusCode != 400 ||
		refused.Error.Code != string(errcode.ValidationFailed) ||
		!slices.Equal(refused.Error.Details.Fields, []FieldProblem{{Field: "/queueRevision", Problem: ProblemNotAllowed}}) {
		t.Errorf("next with queueRevision = %d %+v %v", resp.StatusCode, refused, err)
	}
	checkAnswer(t, withRevision(f.incarnation(f.session), f.erin), 404, errcode.NotFound)

	for _, tc := range phoneOps {
		checkAnswer(t, f.transport(tc.op, f.session, f.incarnation(f.session)-1, f.bert), 409, errcode.StaleIncarnation)
	}
	for path, body := range map[string]string{
		"seek": `"positionMs":0`, "play-item": `"position":0,"queueRevision":1`, "repeat": `"mode":"all"`,
	} {
		method := "POST"
		if path == "repeat" {
			method = "PUT"
		}
		checkAnswer(t, do(t, f.c, method, f.srv.URL+"/api/v1/playback/sessions/"+f.session+"/"+path,
			`{"incarnation":`+strconv.Itoa(f.incarnation(f.session))+`,`+body+`}`, stateChanging(access(f.bert.access))), 409, errcode.WrongSource)
	}

	f.report("source_disconnected", "")
	all("reconnecting", f.bert, 409, errcode.ControlUnavailable)

	sql := func(q string) {
		t.Helper()
		if _, err := f.pool.Exec(t.Context(), q, f.session); err != nil {
			t.Fatal(err)
		}
	}
	sql(`UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`)
	all("stopping", f.bert, 409, errcode.SessionNotActive)
	all("stopping, no Use", f.erin, 404, errcode.NotFound)
	sql(`UPDATE playback_sessions SET lifecycle = 'active', source = 'spotify' WHERE id = $1`)
	all("spotify", f.bert, 409, errcode.ControlUnavailable)
	all("spotify, no Use", f.erin, 404, errcode.NotFound)
	if c := f.node.take(); len(c) != 0 {
		t.Errorf("refused controls reached the node: %+v", c)
	}
}

// Verifies: FR-AUDIO-023 (the answer for each node outcome: unavailable, a
// silent phone, a cleared session, a node agent without the operation),
// IR-AUDIO-003 (a stale incarnation at the node names the server's present one,
// so the user can retry), NFR-PLAY-002 (a node that does not answer is 504)
func TestPhoneControlNodeFailuresWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newPhoneFixture(t)
	f.connect("pause", "resume", "next", "previous")
	inc := f.incarnation(f.session)
	for _, tc := range []struct {
		name   string
		node   http.HandlerFunc
		status int
		code   errcode.Code
	}{
		{"unavailable", refuse(409, "control_unavailable"), 409, errcode.ControlUnavailable},
		{"silent phone", refuse(504, "phone_no_response"), 504, errcode.PhoneNoResponse},
		{"cleared on the node", refuse(409, "session_not_active"), 409, errcode.SessionNotActive},
		{"old agent", refuse(404, "not_found"), 409, errcode.ControlUnavailable},
		{"old agent, plain 404", http.NotFound, 409, errcode.ControlUnavailable},
		{"stale at the node", refuse(409, "stale_incarnation"), 409, errcode.StaleIncarnation},
		{"node error", refuse(500, "internal_error"), 502, errcode.NodeRefused},
		{"other action", func(w http.ResponseWriter, _ *http.Request) { nodeAnswer(w, 200, `{"action":"resume"}`) }, 502, errcode.NodeRefused},
		{"timeout", hang, 504, errcode.NodeTimeout},
	} {
		t.Log(tc.name)
		f.node.next(tc.node)
		resp := f.press("pause", f.bert)
		switch tc.code {
		case errcode.NodeRefused, errcode.NodeTimeout:
			checkSpeakersError(t, resp, tc.status, tc.code, f.capture)
		case errcode.StaleIncarnation:
			var e struct {
				Error struct {
					Code    string
					Details struct{ CurrentIncarnation int }
				}
			}
			if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || resp.StatusCode != tc.status ||
				e.Error.Code != string(tc.code) || e.Error.Details.CurrentIncarnation != inc {
				t.Errorf("%s = %d %+v %v", tc.name, resp.StatusCode, e, err)
			}
		default:
			checkAnswer(t, resp, tc.status, tc.code)
		}
		if c := f.node.take(); len(c) != 1 {
			t.Errorf("%s: node calls = %+v", tc.name, c)
		}
	}
	if st := f.state(f.session); st.incarnation != inc || st.source != "connected" {
		t.Errorf("a failed control changed the session: %+v", st)
	}
}

// Verifies: FR-AUDIO-017 (a resume after a pause made on the phone is bound to
// the new incarnation and sends it), FR-AUDIO-023 (the answer shows what the
// phone reported while the node waited)
func TestPhoneResumeAfterAPauseOnThePhoneWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newPhoneFixture(t)
	f.connect("pause", "resume")
	old := f.incarnation(f.session)

	arrived, release := f.node.holdAnswer(200, `{"action":"pause"}`)
	answer := make(chan *http.Response, 1)
	go func() { answer <- f.transport("pause", f.session, old, f.bert) }()
	<-arrived
	f.phone("paused", "resume")
	close(release)
	resp := <-answer
	checkAnswer(t, resp, 200, "")
	var s sessionJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil || s.SourceStatus != "paused" || s.Incarnation != old+1 {
		t.Errorf("pause answer = %+v %v", s, err)
	}
	f.node.take()

	checkAnswer(t, f.transport("resume", f.session, old, f.bert), 409, errcode.StaleIncarnation)
	checkAnswer(t, f.press("resume", f.bert), 200, "")
	if c := f.node.take(); len(c) != 1 || c[0].Action != "resume" || c[0].Session.Incarnation != old+1 {
		t.Errorf("node calls = %+v", c)
	}
}

// Verifies: NFR-PERM-001 (Use revoked while the node is asked: 404 for a
// success and for every failure, which would name the incarnation or speaker)
func TestPhoneControlUseRevokedDuringTheCallWithPostgreSQL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, node string
		status     int
	}{
		{"confirmed", `{"action":"next"}`, 200},
		{"stale at the node", `{"error":{"code":"stale_incarnation","message":"old"}}`, 409},
		{"silent phone", `{"error":{"code":"phone_no_response","message":"silent"}}`, 504},
		{"node error", `{"error":{"code":"internal_error","message":"broken"}}`, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPhoneFixture(t)
			f.connect("next")
			arrived, release := f.node.holdAnswer(tc.status, tc.node)
			inc := f.incarnation(f.session)
			answer := make(chan *http.Response, 1)
			go func() { answer <- f.transport("next", f.session, inc, f.bert) }()
			<-arrived
			f.rdb.exec(`DELETE FROM room_grants`)
			close(release)
			checkAnswer(t, <-answer, 404, errcode.NotFound)
		})
	}
}

// Verifies: FR-PLAY-007 (a phone that connects while the session still starts
// stays connected: the activation does not set it back to waiting)
func TestPhoneConnectedWhileStartingWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := &coverFixture{captureFixture: newCaptureFixture(t)}
	patio := f.rdb.room("Patio")
	f.capture = f.speaker("Deck", patio)
	n := f.nodes[f.capture]
	arrived, release := make(chan struct{}), make(chan struct{})
	n.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/node/v1/sessions" {
			close(arrived)
			<-release
		}
		n.serve(w, r)
	})
	answer := make(chan *http.Response, 1)
	go func() { answer <- f.start("room", patio, f.admin) }()
	<-arrived
	f.session = store.UUIDOf(f.rdb.id(`SELECT id FROM playback_sessions`)).String()
	f.inc = 1
	f.report("source_connected", "")
	close(release)
	decodeStarted(t, <-answer)
	if st := f.state(f.session); st.lifecycle != "active" || st.source != "connected" || st.deadline != nil {
		t.Errorf("after the activation: %+v", st)
	}
}

// Verifies: FR-AUDIO-023 (five quick next with one incarnation all reach the
// phone; no control waits for another one's phone)
func TestPhoneQuickSkipsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newPhoneFixture(t)
	f.connect("next")
	inc := f.incarnation(f.session)
	const presses = 5
	var arrived sync.WaitGroup
	arrived.Add(presses)
	all := make(chan struct{})
	go func() { arrived.Wait(); close(all) }()
	// Every call waits for all five: a control that held a lock while the node
	// answers would let none of the others in.
	f.nodes[f.capture].srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		arrived.Done()
		select {
		case <-all:
			nodeAnswer(w, 200, `{"action":"next"}`)
		case <-time.After(startTimeout / 2):
			nodeAnswer(w, 500, `{"error":{"code":"internal_error","message":"alone"}}`)
		}
	})
	answers := make(chan *http.Response, presses)
	for range presses {
		go func() { answers <- f.transport("next", f.session, inc, f.bert) }()
	}
	for range presses {
		checkAnswer(t, <-answers, 200, "")
	}
	if got := f.incarnation(f.session); got != inc {
		t.Errorf("incarnation = %d, want %d", got, inc)
	}
}

// Verifies: FR-AUDIO-023, FR-AUDIO-017 (a stop during a control works at once;
// the control then answers that the session is over)
func TestPhoneControlDuringAStopWithPostgreSQL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, node string
		nodeStatus int
		status     int
		code       errcode.Code
	}{
		{"the node had cleared it", `{"error":{"code":"session_not_active","message":"gone"}}`, 409, 409, errcode.SessionNotActive},
		{"the phone had confirmed", `{"action":"next"}`, 200, 404, errcode.NotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPhoneFixture(t)
			f.connect("next")
			arrived, release := f.node.holdAnswer(tc.nodeStatus, tc.node)
			inc := f.incarnation(f.session)
			answer := make(chan *http.Response, 1)
			go func() { answer <- f.transport("next", f.session, inc, f.bert) }()
			<-arrived
			stopped := decodeStop(t, f.stop(f.session, "", f.admin))
			if len(answer) != 0 || !slices.ContainsFunc(stopped.Members, func(m struct{ SpeakerID, Result string }) bool { return m.Result != "" }) {
				t.Errorf("stop during the control = %+v", stopped)
			}
			close(release)
			checkAnswer(t, <-answer, tc.status, tc.code)
		})
	}
}
