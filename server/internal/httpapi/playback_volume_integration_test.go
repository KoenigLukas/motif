//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// setMasterVolume and setSpeakerSessionVolume against real PostgreSQL through
// the real HTTP stack with every request and response validated against
// app-api.yaml, with TLS node fakes that also answer setNodeVolume.

// volumeCall is one setNodeVolume request a fake node received.
type volumeCall struct {
	Volume  int
	Session struct {
		SessionID, RuntimeID string
		Incarnation          int
	}
}

// volumeNodes records the setNodeVolume calls of the fixture's nodes; fault,
// when set for a speaker, answers its next call instead (one-shot).
type volumeNodes struct {
	mu     sync.Mutex
	calls  map[pgtype.UUID][]volumeCall
	faults map[pgtype.UUID]http.HandlerFunc
}

// withVolume makes the node of id answer POST /node/v1/volume (applying and
// reporting the level asked for) before the fixture's own handling.
func (f *startFixture) withVolume(v *volumeNodes, id pgtype.UUID) {
	n := f.nodes[id]
	n.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/node/v1/volume" {
			n.serve(w, r)
			return
		}
		var c volumeCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			nodeAnswer(w, 400, `{"error":{"code":"validation_failed","message":"bad"}}`)
			return
		}
		v.mu.Lock()
		fault := v.faults[id]
		delete(v.faults, id)
		v.calls[id] = append(v.calls[id], c)
		v.mu.Unlock()
		if fault != nil {
			fault(w, r)
			return
		}
		nodeAnswer(w, 200, `{"volume":`+strconv.Itoa(c.Volume)+`}`)
	})
}

func (f *startFixture) volumeNodes(ids ...pgtype.UUID) *volumeNodes {
	v := &volumeNodes{calls: map[pgtype.UUID][]volumeCall{}, faults: map[pgtype.UUID]http.HandlerFunc{}}
	for _, id := range ids {
		f.withVolume(v, id)
	}
	return v
}

func (v *volumeNodes) take(id pgtype.UUID) []volumeCall {
	v.mu.Lock()
	defer v.mu.Unlock()
	c := v.calls[id]
	delete(v.calls, id)
	return c
}

func (f *startFixture) putVolume(path, body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "PUT", f.srv.URL+path, body, stateChanging(access(d.access)))
}

func (f *startFixture) master(sessionID string, incarnation int, volume int, d device) *http.Response {
	f.t.Helper()
	return f.putVolume("/api/v1/playback/sessions/"+sessionID+"/master-volume",
		`{"incarnation":`+strconv.Itoa(incarnation)+`,"volume":`+strconv.Itoa(volume)+`}`, d)
}

func (f *startFixture) speakerVolume(speaker pgtype.UUID, volume int, d device) *http.Response {
	f.t.Helper()
	// Without response validation: roomAssignment matches two oneOf branches (see plain).
	return f.plain("PUT", "/speakers/"+speaker.String()+"/session-volume", `{"volume":`+strconv.Itoa(volume)+`}`, d)
}

func (f *startFixture) incarnation(sessionID string) int {
	f.t.Helper()
	var inc int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT incarnation FROM playback_sessions WHERE id = $1`, sessionID).Scan(&inc); err != nil {
		f.t.Fatal(err)
	}
	return inc
}

// storedLevels returns the master volume (-1: none) and the members' individual volumes.
func (f *startFixture) storedLevels(sessionID string) (int, map[string]int) {
	f.t.Helper()
	master := -1
	if err := f.pool.QueryRow(f.t.Context(), `SELECT coalesce(master_volume, -1) FROM playback_sessions WHERE id = $1`, sessionID).Scan(&master); err != nil {
		f.t.Fatal(err)
	}
	rows, err := f.pool.Query(f.t.Context(), `SELECT speaker_id::text, individual_volume FROM session_members WHERE session_id = $1`, sessionID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var v int
		if err := rows.Scan(&id, &v); err != nil {
			f.t.Fatal(err)
		}
		out[id] = v
	}
	return master, out
}

type speakerVolumeJSON struct {
	ID       string
	Playback struct {
		State         string
		SessionID     *string
		SessionVolume *struct{ IndividualVolume, OutputVolume int }
	}
	SavedVolume int
}

func wantCall(t *testing.T, name string, got []volumeCall, volume int, session string, incarnation int) {
	t.Helper()
	if len(got) != 1 || got[0].Volume != volume || got[0].Session.SessionID != session || got[0].Session.Incarnation != incarnation {
		t.Errorf("%s calls = %+v, want one of volume %d for session %s incarnation %d", name, got, volume, session, incarnation)
	}
}

// Verifies: FR-AUDIO-010 (master change: every member's output is individual
// x master, sent with the new incarnation; stored values stay),
// IR-AUDIO-001 (setNodeVolume bound to the session and runtime),
// FR-AUDIO-009 (an individual change sends only that member, the saved
// volume is not overwritten), NFR-PERM-001 (no Use on the origin: not
// found), FR-PLAY-007 (the speaker answer hides the session without Use on
// its origin)
func TestSetVolumesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	lamp := f.speaker("Lamp", patio, true)
	grill := f.speaker("Grill", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.caraID, deck, false)
	v := f.volumeNodes(deck, lamp, grill)
	s := decodeStarted(t, f.start("room", patio, f.bert))
	if s.MasterVolume == nil {
		t.Fatalf("room session has no master volume: %+v", s)
	}
	runtime := store.UUIDOf(f.app.runtimeID).String()
	f.rdb.exec(`UPDATE session_members SET individual_volume = 80 WHERE speaker_id = $1`, lamp)
	f.rdb.exec(`UPDATE session_members SET individual_volume = 50 WHERE speaker_id = $1`, grill)
	f.app.liveness.Forget(store.UUIDOf(grill)) // offline: skipped by a master change

	// Denials change nothing and call no node.
	inc := f.incarnation(s.ID)
	checkAnswer(t, f.master(s.ID, inc, 50, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.master(s.ID, inc, 50, f.cara), 404, errcode.NotFound) // Use on a member only
	checkAnswer(t, f.master(deck.String(), inc, 50, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.master(s.ID, inc-1, 50, f.bert), 409, errcode.StaleIncarnation)
	checkAnswer(t, do(t, f.loose, "PUT", f.srv.URL+"/api/v1/playback/sessions/"+s.ID+"/master-volume",
		`{"incarnation":`+strconv.Itoa(inc)+`,"volume":101}`, stateChanging(access(f.bert.access))), 400, errcode.ValidationFailed)
	for _, id := range []pgtype.UUID{deck, lamp, grill} {
		if c := v.take(id); len(c) != 0 {
			t.Errorf("a refused request called a node: %+v", c)
		}
	}
	if m, _ := f.storedLevels(s.ID); m != *s.MasterVolume || f.incarnation(s.ID) != inc {
		t.Errorf("a refused request changed the session: master %d, incarnation %d", m, f.incarnation(s.ID))
	}

	// Master change: Deck 40 and Lamp 80 times 50 percent reach the online
	// members; the offline Grill is not called and is reported as failed, 502
	// naming it and the session. The change is kept.
	if got := checkSpeakersError(t, f.master(s.ID, inc, 50, f.bert), 502, errcode.NodeRefused, grill); got != s.ID {
		t.Errorf("sessionId = %q, want %s", got, s.ID)
	}
	next := f.incarnation(s.ID)
	if next != inc+1 {
		t.Errorf("incarnation %d -> %d", inc, next)
	}
	deckCalls := v.take(deck)
	wantCall(t, "deck", deckCalls, 20, s.ID, next)
	if len(deckCalls) == 1 && deckCalls[0].Session.RuntimeID != runtime {
		t.Errorf("runtimeId = %s, want %s", deckCalls[0].Session.RuntimeID, runtime)
	}
	wantCall(t, "lamp", v.take(lamp), 40, s.ID, next)
	if c := v.take(grill); len(c) != 0 {
		t.Errorf("an offline member was called: %+v", c)
	}
	if m, ind := f.storedLevels(s.ID); m != 50 || ind[deck.String()] != 40 || ind[lamp.String()] != 80 || ind[grill.String()] != 50 {
		t.Errorf("stored master %d, individual %v", m, ind)
	}

	// The old incarnation is now stale.
	checkAnswer(t, f.master(s.ID, inc, 60, f.bert), 409, errcode.StaleIncarnation)

	// Individual change: only Lamp, 100 x 50 percent; the saved volume stays.
	resp := f.speakerVolume(lamp, 100, f.bert)
	checkAnswer(t, resp, 200, "")
	var sp speakerVolumeJSON
	if err := json.NewDecoder(resp.Body).Decode(&sp); err != nil {
		t.Fatal(err)
	}
	after := f.incarnation(s.ID)
	if after != next+1 || sp.ID != lamp.String() || sp.SavedVolume != 40 || sp.Playback.SessionID == nil || *sp.Playback.SessionID != s.ID ||
		sp.Playback.SessionVolume == nil || sp.Playback.SessionVolume.IndividualVolume != 100 || sp.Playback.SessionVolume.OutputVolume != 50 {
		t.Errorf("incarnation %d -> %d, answer %+v", next, after, sp)
	}
	wantCall(t, "lamp", v.take(lamp), 50, s.ID, after)
	if c := v.take(deck); len(c) != 0 {
		t.Errorf("another member was called: %+v", c)
	}
	if _, ind := f.storedLevels(s.ID); ind[lamp.String()] != 100 || ind[deck.String()] != 40 {
		t.Errorf("stored individual %v", ind)
	}

	// cara has Use on Deck only: she may adjust it, and the answer hides the session.
	resp = f.speakerVolume(deck, 10, f.cara)
	checkAnswer(t, resp, 200, "")
	sp = speakerVolumeJSON{}
	if err := json.NewDecoder(resp.Body).Decode(&sp); err != nil {
		t.Fatal(err)
	}
	if sp.Playback.State != "busy" || sp.Playback.SessionID != nil || sp.Playback.SessionVolume == nil ||
		sp.Playback.SessionVolume.IndividualVolume != 10 || sp.Playback.SessionVolume.OutputVolume != 5 {
		t.Errorf("cara's answer = %+v", sp)
	}
	wantCall(t, "deck", v.take(deck), 5, s.ID, f.incarnation(s.ID))

	// No Use on the speaker: not found; offline speaker; speaker in no session.
	checkAnswer(t, f.speakerVolume(deck, 10, f.erin), 404, errcode.NotFound)
	checkSpeakersError(t, f.speakerVolume(grill, 10, f.bert), 409, errcode.SpeakerOffline, grill)
	idle := f.speaker("Idle", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, idle, false)
	checkAnswer(t, f.speakerVolume(idle, 10, f.bert), 409, errcode.SessionNotActive)
	if c := v.take(grill); len(c) != 0 {
		t.Errorf("an offline speaker was called: %+v", c)
	}

	// A stopping session accepts no change.
	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`, s.ID)
	checkAnswer(t, f.master(s.ID, f.incarnation(s.ID), 60, f.bert), 409, errcode.SessionNotActive)
	checkAnswer(t, f.speakerVolume(deck, 10, f.bert), 409, errcode.SessionNotActive)
}

// Verifies: FR-AUDIO-010 (an individual speaker session has no master:
// 400 validation_failed), IR-AUDIO-001 (the output of a speaker session is
// its individual level)
func TestSetVolumeSpeakerSessionWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	v := f.volumeNodes(deck)
	s := decodeStarted(t, f.start("speaker", deck, f.bert))

	checkAnswer(t, f.master(s.ID, f.incarnation(s.ID), 50, f.bert), 400, errcode.ValidationFailed)
	// Out of range: 400 and nothing changes (the loose client skips request validation).
	before := f.incarnation(s.ID)
	for _, bad := range []string{"-1", "101"} {
		checkAnswer(t, f.plain("PUT", "/speakers/"+deck.String()+"/session-volume", `{"volume":`+bad+`}`, f.bert), 400, errcode.ValidationFailed)
	}
	if f.incarnation(s.ID) != before || len(v.take(deck)) != 0 {
		t.Error("an out-of-range volume changed something")
	}
	checkAnswer(t, f.speakerVolume(deck, 70, f.bert), 200, "")
	wantCall(t, "deck", v.take(deck), 70, s.ID, f.incarnation(s.ID))
	if m, ind := f.storedLevels(s.ID); m != -1 || ind[deck.String()] != 70 {
		t.Errorf("stored master %d, individual %v", m, ind)
	}
}

func (f *startFixture) saveVolume(speaker pgtype.UUID, body string, d device) *http.Response {
	f.t.Helper()
	return f.plain("PATCH", "/speakers/"+speaker.String(), body, d)
}

func (f *startFixture) savedVolume(speaker pgtype.UUID) int {
	f.t.Helper()
	var v int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT saved_volume FROM speakers WHERE id = $1`, speaker).Scan(&v); err != nil {
		f.t.Fatal(err)
	}
	return v
}

// Verifies: FR-AUDIO-005 (Save a value during room playback with a master;
// offline: refused, named and unchanged; D-157: a node that does not confirm
// leaves the stored value accepted), FR-AUDIO-009 (Session end restores the
// current saved volume), BUG-087
func TestSaveVolumeDuringPlaybackWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	lamp := f.speaker("Lamp", patio, true)
	f.rdb.speakerGrant(f.bertID, deck, true)
	v := f.volumeNodes(deck, lamp)
	s := decodeStarted(t, f.start("room", patio, f.admin))
	checkAnswer(t, f.master(s.ID, f.incarnation(s.ID), 50, f.admin), 200, "")
	checkAnswer(t, f.speakerVolume(deck, 80, f.admin), 200, "")
	v.take(deck)
	v.take(lamp)

	resp := f.saveVolume(deck, `{"savedVolume":60}`, f.bert)
	checkAnswer(t, resp, 200, "")
	var sp speakerVolumeJSON
	if err := json.NewDecoder(resp.Body).Decode(&sp); err != nil {
		t.Fatal(err)
	}
	if sp.SavedVolume != 60 || sp.Playback.SessionVolume == nil || sp.Playback.SessionVolume.IndividualVolume != 60 || sp.Playback.SessionVolume.OutputVolume != 30 {
		t.Errorf("answer = %+v", sp)
	}
	wantCall(t, "deck", v.take(deck), 30, s.ID, f.incarnation(s.ID))
	if c := v.take(lamp); len(c) != 0 {
		t.Errorf("another member was called: %+v", c)
	}
	if m, ind := f.storedLevels(s.ID); m != 50 || ind[deck.String()] != 60 || ind[lamp.String()] != 40 {
		t.Errorf("stored master %d, individual %v", m, ind)
	}

	// The node refuses the level: the saved value is stored and accepted.
	v.mu.Lock()
	v.faults[deck] = refuse(500, "internal_error")
	v.mu.Unlock()
	checkAnswer(t, f.saveVolume(deck, `{"savedVolume":70}`, f.bert), 200, "")
	if _, ind := f.storedLevels(s.ID); f.savedVolume(deck) != 70 || ind[deck.String()] != 70 {
		t.Errorf("after a node refusal: saved %d, individual %v", f.savedVolume(deck), ind)
	}
	v.take(deck)

	// Offline: the whole request is refused; other fields alone still change.
	f.app.liveness.Forget(store.UUIDOf(deck))
	checkSpeakersError(t, f.saveVolume(deck, `{"name":"Terrace","savedVolume":10}`, f.bert), 409, errcode.SpeakerOffline, deck)
	if _, ind := f.storedLevels(s.ID); f.savedVolume(deck) != 70 || ind[deck.String()] != 70 || len(v.take(deck)) != 0 {
		t.Errorf("an offline refusal changed something: saved %d, individual %v", f.savedVolume(deck), ind)
	}
	resp = f.saveVolume(deck, `{"name":"Terrace","savedVolume":70}`, f.bert)
	checkAnswer(t, resp, 200, "")
	f.online(deck)

	// The end gives each node its own current saved volume.
	decodeStop(t, f.stop(s.ID, "", f.admin))
	for id, want := range map[pgtype.UUID]string{deck: `{"idleVolume":70}`, lamp: `{"idleVolume":40}`} {
		n := f.nodes[id]
		n.mu.Lock()
		if len(n.stops) != 1 || strings.TrimSpace(n.stops[0]) != want {
			t.Errorf("stop bodies = %q, want %s", n.stops, want)
		}
		n.mu.Unlock()
	}

	// Idle: the node gets the level without a session binding.
	checkAnswer(t, f.saveVolume(deck, `{"savedVolume":25}`, f.bert), 200, "")
	wantCall(t, "idle deck", v.take(deck), 25, "", 0)
}

// Verifies: FR-AUDIO-005 (a value saved while the session starts is its
// individual level once it is active), BUG-087
func TestSaveVolumeDuringStartWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	v := f.volumeNodes(deck)
	n := f.nodes[deck]
	n.failPrepare(func(w http.ResponseWriter, r *http.Request) {
		// Admission read 40 before this save; the node is no longer idle.
		v.mu.Lock()
		v.faults[deck] = refuse(409, "speaker_not_idle")
		v.mu.Unlock()
		checkAnswer(t, f.saveVolume(deck, `{"savedVolume":15}`, f.admin), 200, "")
		n.prepare(w, r)
	})
	s := decodeStarted(t, f.start("speaker", deck, f.admin))
	if _, ind := f.storedLevels(s.ID); ind[deck.String()] != 15 {
		t.Errorf("individual levels = %v, want the saved 15", ind)
	}
	calls := v.take(deck)
	wantCall(t, "deck", calls[max(len(calls)-1, 0):], 15, s.ID, f.incarnation(s.ID))
}

// Verifies: FR-AUDIO-010 and FR-PLAY-013 (a member whose node does not hold
// the session yet fails no master change: its rejoin brings the stored level;
// the same answer of a playing member, and any other failure, is reported),
// FR-AUDIO-009 (D-268: the same holds for that member's own level, which is
// stored and answered; a playing member's undelivered change is reported)
func TestMasterVolumeWhileMemberJoinsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck, lamp := f.speaker("Deck", patio, true), f.speaker("Lamp", patio, true)
	v := f.volumeNodes(deck, lamp)
	s := decodeStarted(t, f.start("room", patio, f.admin))
	f.rdb.exec(`UPDATE session_members SET member_status = 'playing' WHERE speaker_id = $1`, deck)
	notActive := refuse(409, "session_not_active")
	for i, tc := range []struct {
		status string // of Lamp
		answer http.HandlerFunc
		failed bool
	}{
		{"starting", notActive, false},
		{"recovering", notActive, false},
		{"output_fault", notActive, false},
		{"playing", notActive, true},
		{"starting", refuse(500, "internal_error"), true},
	} {
		f.rdb.exec(`UPDATE session_members SET member_status = $2 WHERE speaker_id = $1`, lamp, tc.status)
		v.mu.Lock()
		v.faults[lamp] = tc.answer
		v.mu.Unlock()
		resp := f.master(s.ID, f.incarnation(s.ID), 50+i, f.admin)
		if tc.failed {
			checkSpeakersError(t, resp, 502, errcode.NodeRefused, lamp)
		} else {
			checkAnswer(t, resp, 200, "")
		}
		if m, _ := f.storedLevels(s.ID); m != 50+i {
			t.Errorf("case %d: stored master %d, want %d", i, m, 50+i)
		}
		if d, l := v.take(deck), v.take(lamp); len(d) != 1 || len(l) != 1 {
			t.Errorf("case %d: %d calls to Deck and %d to Lamp, want one each", i, len(d), len(l))
		}
	}
	v.mu.Lock()
	v.faults[lamp] = notActive
	v.mu.Unlock()
	f.rdb.exec(`UPDATE session_members SET member_status = 'starting' WHERE speaker_id = $1`, lamp)
	checkAnswer(t, f.speakerVolume(lamp, 30, f.admin), 200, "")
	if _, levels := f.storedLevels(s.ID); levels[lamp.String()] != 30 {
		t.Errorf("stored levels %v, want Lamp at 30", levels)
	}
	f.rdb.exec(`UPDATE session_members SET member_status = 'playing' WHERE speaker_id = $1`, lamp)
	v.mu.Lock()
	v.faults[lamp] = notActive
	v.mu.Unlock()
	checkSpeakersError(t, f.speakerVolume(lamp, 31, f.admin), 502, errcode.NodeRefused, lamp)
}
