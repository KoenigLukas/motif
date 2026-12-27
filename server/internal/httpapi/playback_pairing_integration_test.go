//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// answerBluetoothPairing against real PostgreSQL through the real HTTP stack
// (requests and responses validated against app-api.yaml) with a TLS node fake
// that answers the Node API answerBluetoothPairing.

type pairingCall struct {
	Path    string
	Accept  bool
	Session struct {
		SessionID, RuntimeID string
		Incarnation          int
	}
}

type pairingNode struct {
	mu    sync.Mutex
	calls []pairingCall
	fault http.HandlerFunc
}

func (f *startFixture) withPairingNode(id pgtype.UUID) *pairingNode {
	pn := &pairingNode{}
	n := f.nodes[id]
	n.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || len(r.URL.Path) < 40 || r.URL.Path[:len("/node/v1/sessions/")] != "/node/v1/sessions/" ||
			!containsPairing(r.URL.Path) {
			n.serve(w, r)
			return
		}
		var c pairingCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			nodeAnswer(w, 400, `{"error":{"code":"validation_failed","message":"bad"}}`)
			return
		}
		c.Path = r.URL.Path
		pn.mu.Lock()
		fault := pn.fault
		pn.fault = nil
		pn.calls = append(pn.calls, c)
		pn.mu.Unlock()
		if fault != nil {
			fault(w, r)
			return
		}
		attempt := r.URL.Path[len(r.URL.Path)-36:]
		result := "declined"
		if c.Accept {
			result = "accepted"
		}
		nodeAnswer(w, 200, `{"attemptId":"`+attempt+`","result":"`+result+`"}`)
	})
	return pn
}

func containsPairing(p string) bool {
	const m = "/bluetooth-pairing/"
	for i := 0; i+len(m) <= len(p); i++ {
		if p[i:i+len(m)] == m {
			return true
		}
	}
	return false
}

// fail makes h answer the next pairing call (one-shot).
func (pn *pairingNode) fail(h http.HandlerFunc) { pn.mu.Lock(); pn.fault = h; pn.mu.Unlock() }

func (pn *pairingNode) take() []pairingCall {
	pn.mu.Lock()
	defer pn.mu.Unlock()
	c := pn.calls
	pn.calls = nil
	return c
}

func (f *startFixture) answerPairing(sessionID string, attempt uuid.UUID, incarnation int, accept bool, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/bluetooth-pairing/"+attempt.String(),
		`{"incarnation":`+strconv.Itoa(incarnation)+`,"accept":`+strconv.FormatBool(accept)+`}`, stateChanging(access(d.access)))
}

// Verifies: FR-AUDIO-002 (the starter confirms or rejects the pairing
// comparison; it is relayed to the capture node bound to the session and the
// attempt; anyone else, a wrong, expired or missing attempt and a session not
// waiting for its source are refused; a node failure is 502/504).
func TestAnswerBluetoothPairingWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	pn := f.withPairingNode(deck)
	s := decodeStarted(t, f.start("room", patio, f.bert))
	sid := uuid.MustParse(s.ID)
	var pgSid pgtype.UUID
	_ = pgSid.Scan(s.ID)
	var bertUser uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT started_by FROM playback_sessions WHERE id = $1`, s.ID).Scan(&bertUser); err != nil {
		t.Fatal(err)
	}
	var runtime string
	if err := f.pool.QueryRow(t.Context(), `SELECT runtime_id::text FROM playback_sessions WHERE id = $1`, s.ID).Scan(&runtime); err != nil {
		t.Fatal(err)
	}
	set := func(expires time.Duration) uuid.UUID {
		a := uuid.New()
		f.app.sessions.SetPairing(sid, playback.PairingAttempt{
			AttemptID: a, ComparisonCode: "123456", ExpiresAt: f.app.now().Add(expires), StarterUserID: bertUser,
		})
		return a
	}
	inc := f.incarnation(s.ID)
	attempt := set(time.Minute)
	received(f.adminSub)
	received(f.bertSub)

	// Refusals change and relay nothing.
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.erin), 404, errcode.NotFound)             // no Use
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.admin), 403, errcode.Forbidden)           // Use, not the starter
	checkAnswer(t, f.answerPairing(uuid.NewString(), attempt, inc, true, f.bert), 404, errcode.NotFound) // unknown session
	checkAnswer(t, f.answerPairing(s.ID, uuid.New(), inc, true, f.bert), 404, errcode.NotFound)          // other attempt ID
	if e := decodeEnvelope(t, f.answerPairing(s.ID, attempt, inc+5, true, f.bert)); e.Error.Code != string(errcode.StaleIncarnation) {
		t.Errorf("stale code = %q", e.Error.Code)
	}
	checkAnswer(t, do(t, f.loose, "POST", f.srv.URL+"/api/v1/playback/sessions/"+s.ID+"/bluetooth-pairing/"+attempt.String(), `{"incarnation":0,"accept":true}`, stateChanging("")), 401, errcode.Unauthenticated)
	if c := pn.take(); len(c) != 0 {
		t.Fatalf("a refused answer reached the node: %+v", c)
	}
	if _, ok := f.app.sessions.Pairing(sid, f.app.now()); !ok {
		t.Fatal("a refused answer cleared the attempt")
	}

	// A node failure: 502 / 504, the attempt stays.
	pn.fail(refuse(409, "session_not_active"))
	checkSpeakersError(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 502, errcode.NodeRefused, deck)
	pn.take()
	pn.fail(hang)
	checkSpeakersError(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 504, errcode.NodeTimeout, deck)
	pn.take()
	if _, ok := f.app.sessions.Pairing(sid, f.app.now()); !ok {
		t.Fatal("a node failure cleared the attempt")
	}
	expect(t, "anna", f.adminSub)
	expect(t, "bert", f.bertSub)

	// A session that is not active: 409, nothing relayed, no event.
	if _, err := f.pool.Exec(t.Context(), `UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`, s.ID); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.SessionNotActive)
	if _, err := f.pool.Exec(t.Context(), `UPDATE playback_sessions SET lifecycle = 'active' WHERE id = $1`, s.ID); err != nil {
		t.Fatal(err)
	}
	if c := pn.take(); len(c) != 0 {
		t.Fatalf("an answer for a stopping session reached the node: %+v", c)
	}
	expect(t, "anna", f.adminSub)
	expect(t, "bert", f.bertSub)

	// The node no longer knows the attempt (404): the attempt is cleared, the
	// answer is 404 and the viewers hear of the change.
	pn.fail(refuse(404, "not_found"))
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 404, errcode.NotFound)
	if c := pn.take(); len(c) != 1 {
		t.Fatalf("node calls for the unknown attempt = %+v, want 1", c)
	}
	if _, ok := f.app.sessions.Pairing(sid, f.app.now()); ok {
		t.Error("the attempt the node does not know is still recorded")
	}
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, pgSid))
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, pgSid))
	attempt = set(time.Minute)
	received(f.adminSub)
	received(f.bertSub)

	// The starter accepts: relayed with the binding, attempt cleared, event.
	resp := f.answerPairing(s.ID, attempt, inc, true, f.bert)
	checkAnswer(t, resp, 200, "")
	calls := pn.take()
	if len(calls) != 1 || !calls[0].Accept || calls[0].Session.SessionID != s.ID || calls[0].Session.RuntimeID != runtime ||
		calls[0].Session.Incarnation != inc || calls[0].Path != "/node/v1/sessions/"+s.ID+"/bluetooth-pairing/"+attempt.String() {
		t.Errorf("node call = %+v", calls)
	}
	if a, ok := f.app.sessions.Pairing(sid, f.app.now()); !ok || a.Status != playback.PairingAccepted {
		t.Errorf("the accepted attempt is %+v, %v, want it kept as accepted", a, ok)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, pgSid))
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, pgSid))
	// A second answer to the accepted attempt is over: 409, no call, no event.
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.PairingAttemptExpired)
	if c := pn.take(); len(c) != 0 {
		t.Fatalf("a second answer reached the node: %+v", c)
	}
	expect(t, "anna", f.adminSub)
	expect(t, "bert", f.bertSub)

	// The starter rejects a later attempt: it is shown failed; the earlier,
	// replaced one is over (409), one never reported stays 404.
	older := attempt
	attempt = set(time.Minute)
	received(f.adminSub)
	received(f.bertSub)
	checkAnswer(t, f.answerPairing(s.ID, older, inc, true, f.bert), 409, errcode.PairingAttemptExpired)
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, false, f.bert), 200, "")
	if calls := pn.take(); len(calls) != 1 || calls[0].Accept {
		t.Errorf("reject call = %+v", calls)
	}
	if a, ok := f.app.sessions.Pairing(sid, f.app.now()); !ok || a.Status != playback.PairingFailed {
		t.Errorf("the declined attempt is %+v, %v, want failed", a, ok)
	}
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.PairingAttemptExpired)

	// The node's own 409 pairing_attempt_expired is passed through and the
	// attempt is over.
	attempt = set(time.Minute)
	pn.fail(refuse(409, "pairing_attempt_expired"))
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.PairingAttemptExpired)
	pn.take()
	if _, ok := f.app.sessions.Pairing(sid, f.app.now()); ok {
		t.Error("an attempt the node reports expired is still recorded")
	}
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.PairingAttemptExpired)

	// An expired attempt is over: 409, not 404.
	attempt = set(-time.Second)
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.PairingAttemptExpired)

	// A session no longer waiting for its source: 409.
	attempt = set(time.Minute)
	if _, err := f.pool.Exec(t.Context(), `UPDATE playback_sessions SET source_status = 'connected' WHERE id = $1`, s.ID); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.answerPairing(s.ID, attempt, inc, true, f.bert), 409, errcode.SessionNotActive)
	if c := pn.take(); len(c) != 0 {
		t.Errorf("calls after refusals = %+v", c)
	}
}
