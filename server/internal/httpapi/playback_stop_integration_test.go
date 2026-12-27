//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// stopPlayback, the shared end routine and the removals that end a session
// first, against real PostgreSQL through the real HTTP stack with every
// request and response validated against app-api.yaml (except the
// undeclared 502 of a refused removal, see plain), with the TLS node fakes
// of playback_start_integration_test.go.

func (f *startFixture) stop(sessionID, body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/stop", body, stateChanging(access(d.access)))
}

type stopJSON struct {
	SessionID string
	Members   []struct{ SpeakerID, Result string }
}

func decodeStop(t *testing.T, resp *http.Response) stopJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var s stopJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// results maps speaker ID to result.
func (s stopJSON) results() map[string]string {
	out := map[string]string{}
	for _, m := range s.Members {
		out[m.SpeakerID] = m.Result
	}
	return out
}

func wantResults(t *testing.T, s stopJSON, want map[pgtype.UUID]string) {
	t.Helper()
	got := s.results()
	if len(got) != len(want) {
		t.Errorf("results = %v, want %v", got, want)
	}
	for id, r := range want {
		if got[id.String()] != r {
			t.Errorf("result of %s = %q, want %q (all: %v)", id, got[id.String()], r, got)
		}
	}
}

// removal decodes a RemovalResult's stoppedSession; nil for null.
func decodeRemoval(t *testing.T, resp *http.Response) *stopJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var r struct{ StoppedSession *stopJSON }
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	return r.StoppedSession
}

func (f *startFixture) stopCalled(id pgtype.UUID) bool {
	return slices.ContainsFunc(f.nodes[id].takeCalls(), func(c string) bool { return strings.HasSuffix(c, "/stop") })
}

// retained returns the lifecycle and the member statuses of a live session.
func (f *startFixture) retained(sessionID string) (string, map[string]string) {
	f.t.Helper()
	var lifecycle string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT lifecycle FROM playback_sessions WHERE id = $1`, sessionID).Scan(&lifecycle); err != nil {
		f.t.Fatal(err)
	}
	rows, err := f.pool.Query(f.t.Context(), `SELECT speaker_id::text, member_status FROM session_members WHERE session_id = $1`, sessionID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	ms := map[string]string{}
	for rows.Next() {
		var id, st string
		if err := rows.Scan(&id, &st); err != nil {
			f.t.Fatal(err)
		}
		ms[id] = st
	}
	return lifecycle, ms
}

// Verifies: FR-PLAY-002 ("Shared authorized stop": a user with Use on the
// origin stops a session someone else started; "Member-only grant": not
// found and no stop), D-036, IR-PLAY-001 (a stop on an unpermitted or
// unknown session is 404), IR-AUDIO-003 (stale incarnation),
// NFR-PERM-001 (denial)
func TestStopPlaybackWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	grill := f.speaker("Grill", pgtype.UUID{}, true)
	party := f.rdb.speakerGroup("Party", deck, grill)
	f.rdb.speakerGroupGrant(f.bertID, party, false)
	f.rdb.speakerGrant(f.caraID, deck, false)

	s := decodeStarted(t, f.start("speakerGroup", party, f.admin))
	f.nodes[deck].takeCalls()
	f.nodes[grill].takeCalls()
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)

	// Denials: no Use on the origin (cara has Use on the member Deck only),
	// unknown session, stale incarnation. Nothing is stopped.
	checkAnswer(t, f.stop(s.ID, "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.stop(s.ID, "", f.cara), 404, errcode.NotFound)
	checkAnswer(t, f.stop(deck.String(), "", f.admin), 404, errcode.NotFound)
	resp := f.stop(s.ID, `{"incarnation":0}`, f.bert)
	if e := decodeEnvelope(t, resp); resp.StatusCode != 409 || e.Error.Code != string(errcode.StaleIncarnation) {
		t.Errorf("stale stop = %d %+v", resp.StatusCode, e)
	}
	if f.stopCalled(deck) || f.stopCalled(grill) || f.sessionCount() != 1 {
		t.Fatal("a refused stop changed something")
	}
	if lc, _ := f.retained(s.ID); lc != "active" {
		t.Errorf("lifecycle after refusals = %s", lc)
	}

	// bert stops anna's session, with its current incarnation: every
	// member confirms, the session is gone.
	var inc int
	if err := f.pool.QueryRow(t.Context(), `SELECT incarnation FROM playback_sessions WHERE id = $1`, s.ID).Scan(&inc); err != nil {
		t.Fatal(err)
	}
	r := decodeStop(t, f.stop(s.ID, `{"incarnation":`+strconv.Itoa(inc)+`}`, f.bert))
	if r.SessionID != s.ID {
		t.Errorf("sessionId = %s", r.SessionID)
	}
	wantResults(t, r, map[pgtype.UUID]string{deck: "confirmed", grill: "confirmed"})
	if !f.stopCalled(deck) || !f.stopCalled(grill) {
		t.Error("a member was not asked to stop")
	}
	if n := f.sessionCount(); n != 0 || f.app.sessions.Len() != 0 {
		t.Errorf("sessions = %d, registry = %d", n, f.app.sessions.Len())
	}
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)
	freedDeck, freedGrill := changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, grill)
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, sid), deleted(events.ResourcePlaybackSession, sid), freedDeck, freedGrill)
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid), deleted(events.ResourcePlaybackSession, sid), freedDeck, freedGrill)
	expect(t, "cara", f.caraSub, freedDeck)

	// The session is gone: a second stop is not found; Grill is free.
	checkAnswer(t, f.stop(s.ID, "", f.bert), 404, errcode.NotFound)
	decodeStarted(t, f.start("speaker", grill, f.admin))
}

// Verifies: FR-PLAY-002 ("Unreachable output": released and reported
// unconfirmed, as is a node answering 403; "Explicit refusal is terminal": the session and the refusing
// member's reservation remain stopping, a later stop completes the end),
// D-048, NFR-PLAY-002 (the stop answers within the node-call limit)
func TestStopPlaybackUnreachableAndRefusedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	grill := f.speaker("Grill", patio, true)

	// Grill does not answer: released, unconfirmed.
	s := decodeStarted(t, f.start("room", patio, f.admin))
	f.nodes[grill].failStop(hang)
	began := time.Now()
	r := decodeStop(t, f.stop(s.ID, "", f.admin))
	if d := time.Since(began); d > 3*startTimeout {
		t.Errorf("stop took %v", d)
	}
	wantResults(t, r, map[pgtype.UUID]string{deck: "confirmed", grill: "unconfirmed"})
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions = %d", n)
	}

	// Grill answers 403 with the envelope (it no longer accepts this
	// controller): not an explicit cleanup refusal, so unconfirmed and
	// released, the session deleted (D-048, review round 1 D-1).
	s = decodeStarted(t, f.start("room", patio, f.admin))
	f.nodes[grill].failStop(refuse(403, "forbidden"))
	r = decodeStop(t, f.stop(s.ID, "", f.admin))
	wantResults(t, r, map[pgtype.UUID]string{deck: "confirmed", grill: "unconfirmed"})
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions after a 403 = %d", n)
	}

	// Deck refuses cleanup: the session stays stopping with Deck
	// stop_unconfirmed and reserved; Grill is released.
	s = decodeStarted(t, f.start("room", patio, f.admin))
	f.nodes[deck].failStop(refuse(500, "cleanup_failed"))
	r = decodeStop(t, f.stop(s.ID, "", f.admin))
	wantResults(t, r, map[pgtype.UUID]string{deck: "refused", grill: "confirmed"})
	lc, ms := f.retained(s.ID)
	if lc != "stopping" || len(ms) != 1 || ms[deck.String()] != "stop_unconfirmed" {
		t.Errorf("retained session = %s %v", lc, ms)
	}
	checkSpeakersError(t, f.start("speaker", deck, f.admin), 409, errcode.SpeakerBusy, deck)
	decodeStarted(t, f.start("speaker", grill, f.admin)) // Grill is free
	f.rdb.exec(`DELETE FROM playback_sessions WHERE origin_speaker_id = $1`, grill)
	// The stopping session reads endReason stopped (D-207).
	if got := readJSON(t, f.sessionGet(s.ID, f.admin)); got["lifecycle"] != "stopping" || got["endReason"] != "stopped" {
		t.Errorf("stopping session = %v %v", got["lifecycle"], got["endReason"])
	}
	// The first reason is kept: as if an automatic end had begun it, a
	// retry Deck refuses again leaves the stored reason as it is.
	f.rdb.exec(`UPDATE playback_sessions SET end_reason = 'source_error' WHERE id = $1`, s.ID)
	f.nodes[deck].failStop(refuse(500, "cleanup_failed"))
	wantResults(t, decodeStop(t, f.stop(s.ID, "", f.admin)), map[pgtype.UUID]string{deck: "refused"})
	if got := readJSON(t, f.sessionGet(s.ID, f.admin))["endReason"]; got != "source_error" {
		t.Errorf("endReason after a retry = %v, want the first one kept", got)
	}

	// The retry reaches only Deck, which now confirms: the end completes.
	f.nodes[grill].takeCalls()
	r = decodeStop(t, f.stop(s.ID, "", f.admin))
	wantResults(t, r, map[pgtype.UUID]string{deck: "confirmed"})
	if f.stopCalled(grill) {
		t.Error("the retry stopped a released member")
	}
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions = %d", n)
	}
}

// Verifies: NFR-PLAY-001 (an activation that fails on the store after every
// node prepared undoes the start: nodes stopped, no session or reservation
// left; A5.5 review D-1)
func TestStartActivationFailureCompensatesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.exec(`CREATE FUNCTION refuse_active() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.lifecycle = 'active' THEN RAISE EXCEPTION 'activation refused by the test'; END IF; RETURN NEW; END $$`)
	f.rdb.exec(`CREATE TRIGGER refuse_active BEFORE UPDATE ON playback_sessions FOR EACH ROW EXECUTE FUNCTION refuse_active()`)
	checkAnswer(t, f.start("speaker", deck, f.admin), 500, errcode.InternalError)
	if !f.stopCalled(deck) {
		t.Error("the prepared node was not stopped")
	}
	if n := f.sessionCount(); n != 0 || f.app.sessions.Len() != 0 {
		t.Errorf("sessions = %d, registry = %d", n, f.app.sessions.Len())
	}
	f.rdb.exec(`DROP TRIGGER refuse_active ON playback_sessions`)
	decodeStarted(t, f.start("speaker", deck, f.admin))
}

// Verifies: FR-SPKR-005 ("Authorized removal ends the session first",
// "Missing original-target Use", "Explicit cleanup refusal"), FR-PLAY-003
// ("Removing a member ends the group session", "Session cannot be ended"),
// D-036, D-048, NFR-PERM-001 (denial)
func TestRemoveSpeakerEndsSessionWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	grill := f.speaker("Grill", pgtype.UUID{}, true)
	party := f.rdb.speakerGroup("Party", deck, grill)
	f.rdb.speakerGrant(f.bertID, deck, true)
	f.rdb.speakerGrant(f.caraID, deck, true)
	f.rdb.speakerGroupGrant(f.caraID, party, false)
	adopted := func(id pgtype.UUID) bool {
		var n int
		if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM speakers WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	s := decodeStarted(t, f.start("speakerGroup", party, f.admin))
	// Manage on Deck without Use on Party: forbidden, nothing stopped.
	checkAnswer(t, f.plain("DELETE", "/speakers/"+deck.String(), "", f.bert), 403, errcode.Forbidden)
	if f.stopCalled(deck) || f.sessionCount() != 1 || !adopted(deck) {
		t.Fatal("a forbidden removal changed something")
	}

	// Grill refuses cleanup: the removal is refused, Deck stays adopted and
	// the session stays stopping with Grill.
	f.nodes[grill].failStop(refuse(500, "cleanup_failed"))
	resp := f.plain("DELETE", "/speakers/"+deck.String(), "", f.cara)
	if got := checkSpeakersError(t, resp, 502, errcode.NodeRefused, grill); got != s.ID {
		t.Errorf("sessionId = %q", got)
	}
	if !adopted(deck) {
		t.Error("Deck was removed despite the refusal")
	}
	if lc, ms := f.retained(s.ID); lc != "stopping" || len(ms) != 1 || ms[grill.String()] != "stop_unconfirmed" {
		t.Errorf("retained session = %s %v", lc, ms)
	}

	// A later stop ends the retained session. A new group session where
	// Grill does not answer: Deck is removed after the end, the result
	// names Grill unconfirmed.
	decodeStop(t, f.stop(s.ID, "", f.admin))
	s = decodeStarted(t, f.start("speakerGroup", party, f.admin))
	f.nodes[grill].failStop(hang)
	stopped := decodeRemoval(t, do(t, f.loose, "DELETE", f.srv.URL+"/api/v1/speakers/"+deck.String(), "", stateChanging(access(f.cara.access))))
	if stopped == nil || stopped.SessionID != s.ID {
		t.Fatalf("stoppedSession = %+v, want %s", stopped, s.ID)
	}
	wantResults(t, *stopped, map[pgtype.UUID]string{deck: "confirmed", grill: "unconfirmed"})
	if adopted(deck) || f.sessionCount() != 0 {
		t.Error("Deck or the session remains")
	}
	// Grill is idle again.
	decodeStarted(t, f.start("speaker", grill, f.admin))
}

// Verifies: FR-PLAY-003 and FR-PLAY-013 (a removal ends a playback only while
// it still belongs to what is removed, and only for a caller with Use on its
// present origin, when a change of places comes between finding and ending
// it), NFR-PERM-001 (denial)
func TestRemovalAfterHandoverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	const handOver = `UPDATE playback_sessions SET origin_room_id = $2 WHERE id = $1`
	for _, tc := range []struct {
		name string
		// speaker removes speaker Deck, else room Patio is deleted.
		speaker bool
		// gone leaves the place that is removed without a part in the session.
		gone    bool
		status  int
		code    errcode.Code
		removed bool
	}{
		{name: "a room whose playback was handed over", gone: true, status: 200, removed: true},
		{name: "a speaker that was taken out", speaker: true, gone: true, status: 200, removed: true},
		{name: "a speaker of a playback handed over", speaker: true, status: 403, code: errcode.Forbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, patio, deck, lamp, lib := newMediaFixture(t)
			office := f.rdb.room("Office")
			desk := f.speaker("Desk", office, true)
			f.rdb.roomGrant(f.caraID, patio, true)
			f.rdb.speakerGrant(f.caraID, deck, true)
			s := f.startFile("room", patio, lib)
			f.joinPlace(s.ID, "room", office, 1, desk)
			for _, id := range []pgtype.UUID{deck, lamp, desk} {
				f.nodes[id].takeCalls()
			}

			// The change of places holds the session: the removal found it and
			// waits to end it.
			tx, err := f.pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := tx.Exec(t.Context(), sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`SELECT 1 FROM playback_sessions WHERE id = $1 FOR UPDATE`, s.ID)
			path := "/rooms/" + patio.String()
			if tc.speaker {
				path = "/speakers/" + deck.String()
			}
			answer := make(chan *http.Response, 1)
			go func() { answer <- f.plain("DELETE", path, "", f.cara) }()
			f.waitForLockWait()
			if tc.gone {
				exec(`DELETE FROM session_members WHERE session_id = $1 AND speaker_id = $2`, s.ID, deck)
			}
			exec(handOver, s.ID, office)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}

			resp := <-answer
			if tc.removed {
				if stopped := decodeRemoval(t, resp); stopped != nil {
					t.Errorf("stoppedSession = %+v, want none", stopped)
				}
			} else {
				checkAnswer(t, resp, tc.status, tc.code)
			}
			if lc, ms := f.retained(s.ID); lc != "active" || ms[desk.String()] != "playing" {
				t.Errorf("the playback is %s with %v, want it to play on", lc, ms)
			}
			f.noNodeCalls(deck, lamp, desk)
			var left int
			if err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM rooms WHERE id = $1) + (SELECT count(*) FROM speakers WHERE id = $2)`, patio, deck).Scan(&left); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]int{true: 1, false: 2}[tc.removed]; left != want {
				t.Errorf("Patio and Deck: %d left, want %d", left, want)
			}
		})
	}
}

// Verifies: FR-PLAY-002, FR-PLAY-013 (the end of a playback in two rooms
// tells a user with Use on the added room alone that its speaker is free,
// BUG-112; a refused stop frees the confirmed speaker that received the
// phone, BUG-097)
func TestStopTellsAndFreesReleasedSpeakersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio, office := f.rdb.room("Patio"), f.rdb.room("Office")
	deck := f.speaker("Deck", patio, true)
	grill := f.speaker("Grill", patio, true)
	desk := f.speaker("Desk", office, true)
	f.rdb.roomGrant(f.bertID, office, false)

	for _, refusing := range []bool{false, true} {
		s := decodeStarted(t, f.start("room", patio, f.admin))
		checkAnswer(t, f.addTarget(s.ID, "room", office, false, f.admin), 200, "")
		var capture pgtype.UUID
		if err := f.pool.QueryRow(t.Context(), `SELECT capture_speaker_id FROM playback_sessions WHERE id = $1`, s.ID).Scan(&capture); err != nil {
			t.Fatal(err)
		}
		other := grill
		if capture == grill {
			other = deck
		}
		if refusing {
			f.nodes[other].failStop(refuse(500, "cleanup_failed"))
		}
		received(f.bertSub)
		decodeStop(t, f.stop(s.ID, "", f.admin))
		expect(t, "bert", f.bertSub, changed(events.ResourceSpeaker, desk))
		if refusing {
			decodeStarted(t, f.start("speaker", capture, f.admin))
			checkSpeakersError(t, f.start("speaker", other, f.admin), 409, errcode.SpeakerBusy, other)
		}
	}
}
