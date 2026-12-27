//go:build integration

package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// addPlaybackTarget against real PostgreSQL through the real HTTP stack, with
// the node and media fakes of the start and rejoin tests.

func (f *startFixture) addTarget(session, kind string, id pgtype.UUID, takeOver bool, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+session+"/targets",
		`{"target":{"kind":"`+kind+`","id":"`+id.String()+`"},"takeOver":`+strconv.FormatBool(takeOver)+`}`, stateChanging(access(d.access)))
}

func decodeAdded(t *testing.T, resp *http.Response) sessionJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var s sessionJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// memberIn is the member's status and output level in an answer; "" when it is
// no member.
func memberIn(s sessionJSON, id pgtype.UUID) (string, int) {
	for _, m := range s.Members {
		if m.Speaker.ID == id.String() {
			return m.Status, m.OutputVolume
		}
	}
	return "", 0
}

// heldBy is the session the speaker is a member of; "" for none.
func (f *startFixture) heldBy(speaker pgtype.UUID) string {
	f.t.Helper()
	var id string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT coalesce((SELECT session_id::text FROM session_members WHERE speaker_id = $1), '')`, speaker).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *startFixture) sessionGone(id string) bool {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM playback_sessions WHERE id = $1`, id).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n == 0
}

// asFileSession turns a Bluetooth session into one without a capture speaker.
func (f *startFixture) asFileSession(id string) {
	f.t.Helper()
	f.rdb.exec(`UPDATE playback_sessions SET capture_speaker_id = NULL, source = 'file', queue_revision = 1, queue_current_position = 0 WHERE id = $1`, id)
}

func pgID(id string) pgtype.UUID { return pgtype.UUID{Bytes: uuid.MustParse(id), Valid: true} }

// Verifies: FR-PLAY-013 ("The song goes on in one more room"), FR-AUDIO-010
// (the added speaker's level is saved × master), FR-PLAY-012 (it plays with
// its first grant), FR-AUDIO-009 (D-268: a level set before that is kept),
// NFR-PLAY-001 (the answer waits for no node, and no other
// member gets a call)
func TestAddPlaybackTargetJoinsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRejoinFixture(t)
	var triggered []uuid.UUID
	f.app.rejoin = func(id uuid.UUID) { triggered = append(triggered, id) }
	office := f.rdb.room("Office")
	desk := f.speaker("Desk", office)
	f.rdb.exec(`UPDATE playback_sessions SET master_volume = 50 WHERE id = $1`, f.sessionPG)
	others := append(slices.Clone(f.receivers), f.capture)
	for _, id := range others {
		f.nodes[id].takeCalls()
	}
	f.media.takeCalls()
	before := f.incarnation(f.s.ID)

	s := decodeAdded(t, f.addTarget(f.s.ID, "room", office, false, f.admin))
	if st, level := memberIn(s, desk); st != "starting" || level != 20 || len(s.Members) != 4 || s.Incarnation != before+1 || s.Origin != f.s.Origin {
		t.Errorf("session = %+v, want Desk starting at 20 in incarnation %d", s, before+1)
	}
	if got := f.retainedMembers(f.s.ID)[desk]; got != "room "+office.String() {
		t.Errorf("Desk joined through %q, want the office", got)
	}
	client := f.mediaClientID(desk)
	f.wantMediaCalls("add", fmt.Sprintf("add-members %s %s=%s/20/false", f.s.ID, desk, client))
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, f.sessionPG), changed(events.ResourceSpeaker, desk))
	if len(triggered) != 1 || triggered[0] != store.UUIDOf(desk) {
		t.Errorf("rejoins triggered = %v, want Desk", triggered)
	}

	// A level set before Desk is prepared is stored, and Desk joins at it.
	v := f.volumeNodes(desk)
	v.faults[desk] = refuse(409, "session_not_active")
	checkAnswer(t, f.speakerVolume(desk, 60, f.admin), 200, "")
	f.attempt(desk)
	_, prepares, stops, _ := f.node.calls()
	if len(prepares) != 1 || len(stops) != 0 || prepares[0].Volume != 30 || prepares[0].Transport.MediaClientId != client || prepares[0].Session.Incarnation != before+2 { // the level change is one more
		t.Fatalf("prepares = %+v, stops = %v; want one at 30 with the issued media client", prepares, stops)
	}
	f.granted(f.renew(desk, f.s.ID, f.runtime()))
	if st := f.member(desk); st != "playing" {
		t.Errorf("after its grant Desk is %s", st)
	}
	f.noNodeCalls(others...)

	// The same place again: every speaker is in it, also once one is offline.
	f.app.liveness.Forget(store.UUIDOf(desk))
	before = f.incarnation(f.s.ID)
	received(f.adminSub)
	f.media.takeCalls()
	if s := decodeAdded(t, f.addTarget(f.s.ID, "speaker", desk, true, f.admin)); s.Incarnation != before || len(s.Members) != 4 {
		t.Errorf("adding a member again = %+v, want the session unchanged", s)
	}
	f.wantMediaCalls("again")
	expect(t, "anna", f.adminSub)
}

// Verifies: FR-PLAY-013 and FR-PLAY-006 (offline speakers of an added room are
// skipped, also ones of another session, and join only when the place is
// added again), FR-AUDIO-010 (a session on one speaker gets the master volume
// 100), FR-PLAY-005; a paused file stays paused at its position
func TestAddPlaybackTargetToPausedSpeakerSessionWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, _, deck, _, lib := newMediaFixture(t)
	office := f.rdb.room("Office")
	desk := f.speaker("Desk", office, true)
	dark := f.speaker("Dark", office, false)
	held := f.speaker("Held", office, true)
	other := decodeStarted(t, f.start("speaker", held, f.admin))
	f.app.liveness.Forget(store.UUIDOf(held))
	s := f.startFile("speaker", deck, lib)
	sid := uuid.MustParse(s.ID)
	f.clock.Advance(3 * time.Second)
	paused := decodeTransport(t, f.transport("pause", s.ID, f.incarnation(s.ID), f.admin))
	f.media.takeCalls()
	f.nodes[deck].takeCalls()
	f.clock.Advance(3 * time.Second)
	names := func(ids ...pgtype.UUID) []string {
		out := []string{}
		for _, id := range ids {
			out = append(out, id.String())
		}
		return out
	}

	got := decodeAdded(t, f.addTarget(s.ID, "room", office, false, f.admin))
	if st, level := memberIn(got, desk); st != "starting" || level != 40 || got.MasterVolume == nil || *got.MasterVolume != 100 || got.SourceStatus != "paused" {
		t.Errorf("session = %+v, want Desk starting at 40, master 100, still paused", got)
	}
	if !slices.Equal(got.SkippedSpeakerIDs, names(dark, held)) {
		t.Errorf("skipped = %v, want Dark and Held", got.SkippedSpeakerIDs)
	}
	if now := decodeFileSession(t, f.sessionGet(s.ID, f.admin), 200); *now.File.MediaPositionMs != *paused.File.MediaPositionMs {
		t.Errorf("position = %d, want %d", *now.File.MediaPositionMs, *paused.File.MediaPositionMs)
	}
	f.wantMediaCalls("add", fmt.Sprintf("add-members %s %s=%s/40/false", s.ID, desk, f.mediaClients(s.ID)[desk.String()]))
	f.noNodeCalls(deck, desk)
	if f.heldBy(held) != other.ID {
		t.Error("the offline speaker left its own playback")
	}

	// Dark is back: it joins when the place is added again.
	f.online(dark)
	got = decodeAdded(t, f.addTarget(s.ID, "room", office, false, f.admin))
	if st, _ := memberIn(got, dark); st != "starting" || !slices.Equal(got.SkippedSpeakerIDs, names(held)) {
		t.Errorf("session = %+v, want Dark in it and only Held skipped", got)
	}

	// Only an offline speaker is missing: the skipped list changes, once.
	late := f.speaker("Late", office, false)
	before := f.incarnation(s.ID)
	received(f.adminSub)
	f.media.takeCalls()
	for i := range 2 {
		got = decodeAdded(t, f.addTarget(s.ID, "room", office, false, f.admin))
		if !slices.Equal(got.SkippedSpeakerIDs, names(held, late)) || got.Incarnation != before+1 {
			t.Errorf("pass %d: skipped = %v in incarnation %d, want Held and Late in %d", i, got.SkippedSpeakerIDs, got.Incarnation, before+1)
		}
	}
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, pgID(s.ID)))
	f.wantMediaCalls("only skipped")

	// The session's media was released meanwhile (a stop that overtook the
	// call): the addition was committed, so it is no error.
	f.media.set(func(m *fakeMedia) { m.addErr = audio.ErrUnknownSession })
	attic := f.speaker("Attic", pgtype.UUID{}, true)
	if st, _ := memberIn(decodeAdded(t, f.addTarget(s.ID, "speaker", attic, false, f.admin)), attic); st != "starting" {
		t.Errorf("Attic is %q in the answer", st)
	}
	if n := len(f.app.sessions.Skipped(sid)); n != 2 {
		t.Errorf("skipped = %d speakers, want 2", n)
	}
}

// Verifies: FR-PLAY-013 ("No right on the added place", only an active session
// takes a place), FR-PLAY-006 (an offline speaker, a place without an online
// one, an empty group), IR-PLAY-001, CON-AUDIO-001 (an engine that is not
// ready), NFR-PERM-001 (denials); a refusal changes nothing
func TestAddPlaybackTargetRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio, office, cellar, hall := f.rdb.room("Patio"), f.rdb.room("Office"), f.rdb.room("Cellar"), f.rdb.room("Hall")
	deck, desk := f.speaker("Deck", patio, true), f.speaker("Desk", office, true)
	dark := f.speaker("Dark", cellar, true)
	attic := f.speaker("Attic", pgtype.UUID{}, true)
	nobody := f.rdb.speakerGroup("Nobody")
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.roomGrant(f.caraID, office, false)
	decodeStarted(t, f.start("speaker", dark, f.admin)) // goes offline while it plays
	f.app.liveness.Forget(store.UUIDOf(dark))
	s := decodeStarted(t, f.start("room", patio, f.admin))
	before := f.incarnation(s.ID)
	received(f.adminSub)
	for _, id := range []pgtype.UUID{deck, desk, dark, attic} {
		f.nodes[id].takeCalls()
	}
	f.media.takeCalls()
	unknown := pgtype.UUID{Bytes: uuid.New(), Valid: true}

	for _, tc := range []struct {
		name, session, kind string
		id                  pgtype.UUID
		d                   device
		status              int
		code                errcode.Code
		speakers            []pgtype.UUID
		lifecycle           string // of the session; "" is active
		notReady            bool
		ending              string // SQL that lets the session end at its next deadline pass, at $2
	}{
		{name: "no such session", session: unknown.String(), kind: "room", id: office, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "Use on the added room only", session: s.ID, kind: "room", id: office, d: f.cara, status: 404, code: errcode.NotFound},
		{name: "a hidden room", session: s.ID, kind: "room", id: office, d: f.bert, status: 404, code: errcode.NotFound},
		{name: "a hidden speaker", session: s.ID, kind: "speaker", id: attic, d: f.bert, status: 404, code: errcode.NotFound},
		{name: "a missing room", session: s.ID, kind: "room", id: unknown, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "a missing group", session: s.ID, kind: "speakerGroup", id: unknown, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "a missing speaker", session: s.ID, kind: "speaker", id: unknown, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "an empty group", session: s.ID, kind: "speakerGroup", id: nobody, d: f.admin, status: 409, code: errcode.GroupEmpty},
		{name: "an empty room", session: s.ID, kind: "room", id: hall, d: f.admin, status: 409, code: errcode.NoOnlineMember},
		{name: "an offline room", session: s.ID, kind: "room", id: cellar, d: f.admin, status: 409, code: errcode.NoOnlineMember},
		{name: "an offline speaker of another playback", session: s.ID, kind: "speaker", id: dark, d: f.admin, status: 409, code: errcode.SpeakerOffline, speakers: []pgtype.UUID{dark}},
		{name: "a starting session", session: s.ID, kind: "room", id: office, d: f.admin, status: 409, code: errcode.SessionNotActive, lifecycle: "starting"},
		{name: "a stopping session, before the empty group", session: s.ID, kind: "speakerGroup", id: nobody, d: f.admin, status: 409, code: errcode.SessionNotActive, lifecycle: "stopping"},
		{name: "its source failed", session: s.ID, kind: "room", id: office, d: f.admin, status: 409, code: errcode.SessionNotActive, ending: `source_status = 'source_error', source_deadline_at = $2`},
		{name: "its source deadline is reached", session: s.ID, kind: "room", id: office, d: f.admin, status: 409, code: errcode.SessionNotActive, ending: `source_deadline_at = $2`},
		{name: "the engine is not ready", session: s.ID, kind: "room", id: office, d: f.admin, status: 503, code: errcode.AudioEngineUnavailable, notReady: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.lifecycle != "" {
				f.rdb.exec(`UPDATE playback_sessions SET lifecycle = $2 WHERE id = $1`, s.ID, tc.lifecycle)
				defer f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'active' WHERE id = $1`, s.ID)
			}
			if tc.ending != "" {
				f.rdb.exec(`UPDATE playback_sessions SET `+tc.ending+` WHERE id = $1`, s.ID, f.clock.Now())
				defer f.rdb.exec(`UPDATE playback_sessions SET source_status = 'waiting', source_deadline_at = $2 WHERE id = $1`, s.ID, *s.SourceDeadlineAt)
			}
			if tc.notReady {
				f.media.set(func(m *fakeMedia) { m.readyErr = errors.New("snapserver 0.30.0, want 0.31.0") })
				defer f.media.set(func(m *fakeMedia) { m.readyErr = nil })
			}
			resp := f.addTarget(tc.session, tc.kind, tc.id, true, tc.d)
			if tc.speakers != nil {
				checkSpeakersError(t, resp, tc.status, tc.code, tc.speakers...)
			} else {
				wantError(t, resp, tc.status, tc.code)
			}
			if got := f.incarnation(s.ID); got != before {
				t.Errorf("incarnation = %d, want %d", got, before)
			}
			if n := len(f.app.sessions.Skipped(uuid.MustParse(s.ID))); n != 0 {
				t.Errorf("%d speakers are skipped after a refusal", n)
			}
		})
	}
	f.noNodeCalls(deck, desk, dark, attic)
	f.wantMediaCalls("refusals")
	expect(t, "anna", f.adminSub)
}

// Verifies: FR-PLAY-013 ("Takeover is confirmed", "No takeover without the
// right to stop"), FR-PLAY-005; a busy answer names the playbacks only to a
// caller who may take the speakers over, and never a hidden one
func TestAddPlaybackTargetBusyWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio, office := f.rdb.room("Patio"), f.rdb.room("Office")
	f.speaker("Deck", patio, true)
	desk, shelf := f.speaker("Desk", office, true), f.speaker("Shelf", office, true)
	free := f.speaker("Free", office, true)
	mine, hidden := f.rdb.speakerGroup("Mine", desk), f.rdb.speakerGroup("Hidden", shelf)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.roomGrant(f.bertID, office, false)
	f.rdb.speakerGroupGrant(f.bertID, mine, false)
	s := decodeStarted(t, f.start("room", patio, f.admin))
	onDesk := decodeStarted(t, f.start("speakerGroup", mine, f.admin))
	onShelf := decodeStarted(t, f.start("speakerGroup", hidden, f.admin))
	both := []string{onDesk.ID, onShelf.ID}
	slices.Sort(both)

	for _, tc := range []struct {
		name      string
		d         device
		takeOver  bool
		lifecycle string // of the playback on Desk
		speakers  []pgtype.UUID
		sessions  []string
	}{
		{name: "one is hidden", d: f.bert, speakers: []pgtype.UUID{shelf}},
		{name: "one is hidden, confirmed", d: f.bert, takeOver: true, speakers: []pgtype.UUID{shelf}},
		{name: "both may be taken", d: f.admin, speakers: []pgtype.UUID{desk, shelf}, sessions: both},
		{name: "one is starting", d: f.admin, takeOver: true, lifecycle: "starting", speakers: []pgtype.UUID{desk}},
		{name: "one is stopping", d: f.admin, lifecycle: "stopping", speakers: []pgtype.UUID{desk}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.lifecycle != "" {
				f.rdb.exec(`UPDATE playback_sessions SET lifecycle = $2 WHERE id = $1`, onDesk.ID, tc.lifecycle)
				defer f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'active' WHERE id = $1`, onDesk.ID)
			}
			resp := f.addTarget(s.ID, "room", office, tc.takeOver, tc.d)
			raw, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			var e struct {
				Error struct {
					Code    string
					Details map[string]any
				}
			}
			if err := json.Unmarshal(raw, &e); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"speakerIds": []any{}}
			for _, id := range tc.speakers {
				want["speakerIds"] = append(want["speakerIds"].([]any), id.String())
			}
			if tc.sessions != nil {
				want["sessionIds"] = []any{both[0], both[1]}
			}
			if resp.StatusCode != 409 || e.Error.Code != "speaker_busy" || fmt.Sprint(e.Error.Details) != fmt.Sprint(want) {
				t.Errorf("answer = %d %s, want speaker_busy with %v", resp.StatusCode, raw, want)
			}
			if f.heldBy(desk) != onDesk.ID || f.heldBy(shelf) != onShelf.ID || f.heldBy(free) != "" {
				t.Error("a refused addition moved a speaker")
			}
		})
	}

	// Use on this playback's origin, on the speaker and on the origin of the
	// playback it is taken from is all an ordinary user needs.
	if st, _ := memberIn(decodeAdded(t, f.addTarget(s.ID, "speaker", desk, true, f.bert)), desk); st != "starting" || f.heldBy(desk) != s.ID || !f.sessionGone(onDesk.ID) {
		t.Errorf("after bert's takeover Desk is %q in the answer and in session %s", st, f.heldBy(desk))
	}
	if f.heldBy(shelf) != onShelf.ID {
		t.Error("the takeover touched the hidden playback")
	}
}

// Verifies: FR-PLAY-013 ("Takeover of one speaker of a larger playback",
// "Takeover is confirmed": the other playback ends without an online speaker
// or without the one that receives its phone), FR-PLAY-002 (that end stops the
// speakers left and keeps one that refuses; a failure is retried), NFR-PLAY-002
// (it does not delay the answer)
func TestAddPlaybackTargetTakesOverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	const playsOn, ends, deletedAtOnce, refuses = "plays on", "ends", "deleted at once", "refuses"
	type world struct {
		f                 *startFixture
		s, lost           sessionJSON
		den, party        pgtype.UUID // the room and the group of Grill and Deck
		main, grill, deck pgtype.UUID
		taken, left       []pgtype.UUID
	}
	list := func(ids ...pgtype.UUID) []pgtype.UUID { return ids }
	for _, tc := range []struct {
		name  string
		setup func(w *world) (kind string, id pgtype.UUID)
		want  string
		// origin of the other playback when it plays on.
		origin func(w *world) string
	}{
		{
			name: "one speaker of two", want: playsOn,
			setup: func(w *world) (string, pgtype.UUID) {
				w.taken, w.left = list(w.deck), list(w.grill)
				return "speaker", w.deck
			},
			origin: func(w *world) string { return "speakerGroup " + w.party.String() },
		},
		{
			name: "its last online speaker", want: ends,
			setup: func(w *world) (string, pgtype.UUID) {
				w.f.app.liveness.Forget(store.UUIDOf(w.grill))
				w.taken, w.left = list(w.deck), list(w.grill)
				return "room", w.den
			},
		},
		{
			name: "the phone's speaker", want: ends,
			setup: func(w *world) (string, pgtype.UUID) {
				w.taken, w.left = list(w.grill), list(w.deck)
				return "speaker", w.grill
			},
		},
		{
			name: "the phone's speaker, the other refuses its stop", want: refuses,
			setup: func(w *world) (string, pgtype.UUID) {
				w.f.nodes[w.deck].failStop(refuse(500, "cleanup_failed"))
				w.taken, w.left = list(w.grill), list(w.deck)
				return "speaker", w.grill
			},
		},
		{
			name: "the phone's speaker, the end fails once", want: ends,
			setup: func(w *world) (string, pgtype.UUID) {
				w.f.failEndOnce()
				w.f.runEndRetries(w.f.endRetries())
				w.taken, w.left = list(w.grill), list(w.deck)
				return "speaker", w.grill
			},
		},
		{
			name: "all its speakers", want: deletedAtOnce,
			setup: func(w *world) (string, pgtype.UUID) { w.taken = list(w.grill, w.deck); return "room", w.den },
		},
		{
			name: "the speaker it was started on", want: playsOn,
			setup: func(w *world) (string, pgtype.UUID) {
				decodeStop(w.f.t, w.f.stop(w.lost.ID, "", w.f.admin))
				w.lost = decodeStarted(w.f.t, w.f.start("speaker", w.deck, w.f.admin))
				w.f.asFileSession(w.lost.ID)
				w.f.joinPlace(w.lost.ID, "speaker", w.grill, 1, w.grill)
				w.taken, w.left = list(w.deck), list(w.grill)
				return "speaker", w.deck
			},
			origin: func(w *world) string { return "speaker " + w.grill.String() },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStartFixture(t)
			w := &world{f: f, den: f.rdb.room("Den")}
			w.main = f.speaker("Main", pgtype.UUID{}, true)
			w.grill, w.deck = f.speaker("Grill", w.den, true), f.speaker("Deck", w.den, true) // Grill is the first by ID, the capture speaker
			w.party = f.rdb.speakerGroup("Party", w.grill, w.deck)
			w.s = decodeStarted(t, f.start("speaker", w.main, f.admin))
			f.asFileSession(w.s.ID) // so Main can leave it
			w.lost = decodeStarted(t, f.start("speakerGroup", w.party, f.admin))
			kind, id := tc.setup(w)
			old := f.mediaClients(w.lost.ID)
			before := f.incarnation(w.lost.ID)
			for _, sp := range []pgtype.UUID{w.main, w.grill, w.deck} {
				f.nodes[sp].takeCalls()
			}
			f.media.takeCalls()
			received(f.adminSub)

			got := decodeAdded(t, f.addTarget(w.s.ID, kind, id, true, f.admin))
			if tc.want == deletedAtOnce && !f.sessionGone(w.lost.ID) {
				t.Error("the playback without members is still there")
			}
			calls := f.media.takeCalls()
			if len(calls) < 2 || !strings.HasPrefix(calls[0], "remove-members "+w.lost.ID) || !strings.HasPrefix(calls[1], "add-members "+w.s.ID) {
				t.Fatalf("media calls = %q, want the speakers off the old stream, then on the new one", calls)
			}
			clients := f.mediaClients(w.s.ID)
			for _, sp := range w.taken {
				if st, _ := memberIn(got, sp); st != "starting" || f.heldBy(sp) != w.s.ID {
					t.Errorf("%s is %q in the answer and in session %s", sp, st, f.heldBy(sp))
				}
				if o, n := old[sp.String()], clients[sp.String()]; n == "" || o == n || !strings.Contains(calls[0], o) || !strings.Contains(calls[1], n) {
					t.Errorf("media client of %s: %q then %q in %q", sp, o, n, calls)
				}
			}
			evs := received(f.adminSub)
			first := []change{changed(events.ResourcePlaybackSession, pgID(w.s.ID)), changed(events.ResourcePlaybackSession, pgID(w.lost.ID))}
			if tc.want == deletedAtOnce {
				first[1] = deleted(events.ResourcePlaybackSession, pgID(w.lost.ID))
			}
			if len(evs) < 2 || !slices.Equal(evs[:2], first) {
				t.Errorf("events = %v, want first %v", evs, first)
			}
			for _, sp := range w.taken {
				if !slices.Contains(evs, changed(events.ResourceSpeaker, sp)) {
					t.Errorf("no event for %s: %v", sp, evs)
				}
			}

			switch tc.want {
			case playsOn:
				members := f.retainedMembers(w.lost.ID)
				if lc, _ := f.retained(w.lost.ID); lc != "active" || len(members) != len(w.left) || f.incarnation(w.lost.ID) != before+1 {
					t.Errorf("the other playback is %s with %v in incarnation %d", lc, members, f.incarnation(w.lost.ID))
				}
				var origin string
				if err := f.pool.QueryRow(t.Context(), `SELECT CASE WHEN origin_group_id IS NULL THEN 'speaker ' || origin_speaker_id ELSE 'speakerGroup ' || origin_group_id END
					FROM playback_sessions WHERE id = $1`, w.lost.ID).Scan(&origin); err != nil || origin != tc.origin(w) {
					t.Errorf("its origin = %s (%v), want %s", origin, err, tc.origin(w))
				}
				f.noNodeCalls(w.left...)
			case refuses:
				waitFor(t, "the refusal", func() bool {
					lc, ms := f.retained(w.lost.ID)
					return lc == "stopping" && len(ms) == 1 && ms[w.deck.String()] == "stop_unconfirmed"
				})
				var reason string
				if err := f.pool.QueryRow(t.Context(), `SELECT coalesce(end_reason, '') FROM playback_sessions WHERE id = $1`, w.lost.ID).Scan(&reason); err != nil || reason != "stopped" {
					t.Errorf("end reason = %q (%v), want stopped", reason, err)
				}
				// However long that end takes, the phone's speaker is free of it.
				wantState(t, "the taken speaker", f.playbackOf("/speakers", f.admin, w.grill), "starting", w.s.ID)
				wantResults(t, decodeRemoveTarget(t, f.removeTarget(w.s.ID, "speaker", w.grill, f.admin)).stopJSON, map[pgtype.UUID]string{w.grill: "confirmed"})
				wantState(t, "the speaker taken out", f.playbackOf("/speakers", f.admin, w.grill), "idle", "")
				decodeStop(t, f.stop(decodeStarted(t, f.start("speaker", w.grill, f.admin)).ID, "", f.admin))
				decodeAdded(t, f.addTarget(w.s.ID, "speaker", w.grill, false, f.admin))
				f.nodes[w.grill].takeCalls()
				decodeStop(t, f.stop(w.lost.ID, "", f.admin)) // the retry
				if !f.sessionGone(w.lost.ID) {
					t.Error("stopping it again did not end it")
				}
			default:
				waitFor(t, "the end of the other playback", func() bool { return f.sessionGone(w.lost.ID) })
				for _, sp := range w.left {
					if c := f.nodes[sp].takeCalls(); len(c) == 0 || !strings.HasSuffix(c[0], w.lost.ID+"/stop") {
						t.Errorf("calls to %s = %v, want its stop", sp, c)
					}
				}
			}
			// Only the rejoin calls the nodes that joined; the end never does.
			f.noNodeCalls(append(w.taken, w.main)...)
			for _, sp := range w.taken {
				if f.heldBy(sp) != w.s.ID {
					t.Errorf("%s left the playback it joined", sp)
				}
			}
			// The place that joined can take the playback over at once.
			r := decodeRemoveTarget(t, f.removeTarget(w.s.ID, "speaker", w.main, f.admin))
			if r.Session == nil || r.Session.Origin.ID != id.String() || r.Session.Origin.Kind != kind {
				t.Errorf("after Main left the session is %+v, want origin %s %s", r.Session, kind, id)
			}
		})
	}
}

// Verifies: FR-PLAY-013 (a speaker taken out and added again at once keeps its
// new media client, whichever media call comes last), NFR-AUDIO-006
func TestAddPlaybackTargetMediaOrderWithPostgreSQL(t *testing.T) {
	t.Parallel()
	for _, during := range []string{"remove-members", "add-members"} {
		t.Run(during, func(t *testing.T) {
			f, patio, _, _, lib := newMediaFixture(t)
			desk := f.speaker("Desk", pgtype.UUID{}, true)
			s := f.startFile("room", patio, lib)
			if during == "remove-members" {
				decodeAdded(t, f.addTarget(s.ID, "speaker", desk, false, f.admin))
			}
			// The first such call is held up while the speaker is taken out
			// (unless it just was) and added again.
			var held atomic.Bool
			f.media.set(func(m *fakeMedia) {
				m.onCall = func(call string) {
					if !strings.HasPrefix(call, during) || !held.CompareAndSwap(false, true) {
						return
					}
					if during == "add-members" {
						f.removeTarget(s.ID, "speaker", desk, f.admin)
					}
					f.addTarget(s.ID, "speaker", desk, false, f.admin)
				}
			})
			if during == "remove-members" {
				decodeRemoveTarget(t, f.removeTarget(s.ID, "speaker", desk, f.admin))
			} else {
				decodeAdded(t, f.addTarget(s.ID, "speaker", desk, false, f.admin))
			}
			f.media.mu.Lock()
			got := f.media.clients[uuid.MustParse(s.ID)][store.UUIDOf(desk)]
			f.media.mu.Unlock()
			if want := f.mediaClients(s.ID)[desk.String()]; got == "" || got != want {
				t.Errorf("registered media client = %q, stored %q", got, want)
			}
		})
	}
}

// Verifies: FR-PLAY-005 and FR-PLAY-013 (concurrent changes of the same
// speakers: no deadlock, no server error, each speaker in at most one
// playback), NFR-PLAY-002 (bounded)
func TestAddPlaybackTargetRacesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	east, west := f.rdb.room("East"), f.rdb.room("West")
	e1, e2 := f.speaker("E1", east, true), f.speaker("E2", east, true)
	w1, w2 := f.speaker("W1", west, true), f.speaker("W2", west, true)
	spare := f.speaker("Spare", pgtype.UUID{}, true)
	all := []pgtype.UUID{e1, e2, w1, w2, spare}
	// race runs the requests at once and returns their statuses.
	race := func(t *testing.T, requests ...func() *http.Response) []int {
		t.Helper()
		out := make([]int, len(requests))
		began := time.Now()
		var wg sync.WaitGroup
		for i, r := range requests {
			wg.Go(func() {
				resp := r()
				_, _ = io.Copy(io.Discard, resp.Body)
				out[i] = resp.StatusCode
			})
		}
		wg.Wait()
		if d := time.Since(began); d > 5*time.Second {
			t.Errorf("the requests took %v", d)
		}
		for _, st := range out {
			if st >= 500 {
				t.Errorf("statuses = %v", out)
			}
		}
		return out
	}
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, a, b sessionJSON)
	}{
		{"opposite takeovers of whole rooms", func(t *testing.T, a, b sessionJSON) {
			st := race(t,
				func() *http.Response { return f.addTarget(a.ID, "room", west, true, f.admin) },
				func() *http.Response { return f.addTarget(b.ID, "room", east, true, f.admin) })
			slices.Sort(st)
			if !slices.Equal(st, []int{200, 404}) {
				t.Errorf("statuses = %v, want one takeover and one session gone", st)
			}
			for _, sp := range all[:4] {
				if in := f.heldBy(sp); in == "" || in != f.heldBy(e1) {
					t.Errorf("%s is in %q, want all in one playback", sp, in)
				}
			}
		}},
		{"opposite takeovers of one speaker each", func(t *testing.T, a, b sessionJSON) {
			st := race(t,
				func() *http.Response { return f.addTarget(a.ID, "speaker", w2, true, f.admin) },
				func() *http.Response { return f.addTarget(b.ID, "speaker", e2, true, f.admin) })
			if !slices.Equal(st, []int{200, 200}) || f.heldBy(w2) != a.ID || f.heldBy(e2) != b.ID || f.heldBy(e1) != a.ID || f.heldBy(w1) != b.ID {
				t.Errorf("statuses = %v, E2 in %s, W2 in %s", st, f.heldBy(e2), f.heldBy(w2))
			}
		}},
		{"an addition and a stop", func(t *testing.T, a, _ sessionJSON) {
			st := race(t,
				func() *http.Response { return f.addTarget(a.ID, "speaker", spare, false, f.admin) },
				func() *http.Response { return f.stop(a.ID, "", f.admin) })
			if !slices.Contains([]int{200, 404, 409}, st[0]) || st[1] != 200 || !f.sessionGone(a.ID) || f.heldBy(spare) != "" {
				t.Errorf("statuses = %v, Spare in %q", st, f.heldBy(spare))
			}
		}},
		{"an addition and a start", func(t *testing.T, a, _ sessionJSON) {
			st := race(t,
				func() *http.Response { return f.addTarget(a.ID, "speaker", spare, true, f.admin) },
				func() *http.Response { return f.start("speaker", spare, f.admin) })
			// 200 and 201: the start was active before its speaker was taken.
			if !slices.Contains([]int{200, 409}, st[0]) || !slices.Contains([]int{201, 409}, st[1]) || st[0]+st[1] == 818 ||
				(st[0] == 200) != (f.heldBy(spare) == a.ID) || f.heldBy(spare) == "" {
				t.Errorf("statuses = %v, Spare in %q", st, f.heldBy(spare))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 5 {
				a := decodeStarted(t, f.start("room", east, f.admin))
				b := decodeStarted(t, f.start("room", west, f.admin))
				tc.run(t, a, b)
				// Each end that began finishes; then clear the round.
				waitFor(t, "the ends", func() bool {
					var n int
					if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM playback_sessions WHERE lifecycle <> 'active'`).Scan(&n); err != nil {
						t.Fatal(err)
					}
					return n == 0
				})
				for _, sp := range all {
					if id := f.heldBy(sp); id != "" {
						decodeStop(t, f.stop(id, "", f.admin))
					}
				}
			}
		})
	}
}

// Verifies: FR-PLAY-013 (D-268: a confirmed takeover takes speakers only from
// the playbacks it names; another one holding a speaker asks again with all of
// them, an ID that holds none is ignored, and the list needs takeOver)
func TestAddPlaybackTargetConfirmedTakeoverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio, office := f.rdb.room("Patio"), f.rdb.room("Office")
	f.speaker("Deck", patio, true)
	desk, shelf := f.speaker("Desk", office, true), f.speaker("Shelf", office, true)
	s := decodeStarted(t, f.start("room", patio, f.admin))
	onDesk := decodeStarted(t, f.start("speaker", desk, f.admin))
	onShelf := decodeStarted(t, f.start("speaker", shelf, f.admin))
	add := func(takeOver bool, ids ...string) *http.Response {
		t.Helper()
		list, err := json.Marshal(ids)
		if err != nil {
			t.Fatal(err)
		}
		return do(t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+s.ID+"/targets",
			`{"target":{"kind":"room","id":"`+office.String()+`"},"takeOver":`+strconv.FormatBool(takeOver)+`,"takeOverSessionIds":`+string(list)+`}`,
			stateChanging(access(f.admin.access)))
	}
	const unknown = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b"

	checkFields(t, add(false, onDesk.ID), []fieldJSON{{"/takeOverSessionIds", ProblemNotAllowed}})
	both := []string{onDesk.ID, onShelf.ID}
	slices.Sort(both)
	for _, confirmed := range [][]string{{onDesk.ID, unknown}, {}} {
		resp := add(true, confirmed...)
		var e struct {
			Error struct {
				Code    string
				Details struct{ SpeakerIDs, SessionIDs []string }
			}
		}
		if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 409 || e.Error.Code != "speaker_busy" || !slices.Equal(e.Error.Details.SessionIDs, both) || len(e.Error.Details.SpeakerIDs) != 2 {
			t.Errorf("confirmed %v: answer = %d %+v", confirmed, resp.StatusCode, e.Error)
		}
		if f.heldBy(desk) != onDesk.ID || f.heldBy(shelf) != onShelf.ID {
			t.Fatal("a refused takeover moved a speaker")
		}
	}
	decodeAdded(t, add(true, onShelf.ID, unknown, onDesk.ID))
	if f.heldBy(desk) != s.ID || f.heldBy(shelf) != s.ID {
		t.Error("the confirmed takeover left a speaker behind")
	}
}
