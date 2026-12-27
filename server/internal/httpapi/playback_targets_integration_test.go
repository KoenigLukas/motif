//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// removePlaybackTarget against real PostgreSQL through the real HTTP stack,
// with the TLS node fakes of playback_start_integration_test.go. Places are
// added with joinPlace, in the rows addPlaybackTarget writes.

// joinPlace makes the speakers members of the session that joined through
// the place minutes after its start.
func (f *startFixture) joinPlace(session, kind string, place pgtype.UUID, minutes int, speakers ...pgtype.UUID) {
	f.t.Helper()
	for _, sp := range speakers {
		f.rdb.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at)
			SELECT id, $2, 'playing', 40, $3, $4, started_at + make_interval(mins => $5) FROM playback_sessions WHERE id = $1`, session, sp, kind, place, minutes)
		f.rdb.exec(`UPDATE playback_sessions SET master_volume = COALESCE(master_volume, 100),
			transport = jsonb_set(transport, ARRAY['mediaClientIds', $2::text], to_jsonb($3::text)) WHERE id = $1`,
			session, sp.String(), strings.ReplaceAll(uuid.NewString(), "-", ""))
	}
}

func (f *startFixture) removeTarget(session, kind string, id pgtype.UUID, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "POST", f.srv.URL+"/api/v1/playback/sessions/"+session+"/targets/remove",
		`{"target":{"kind":"`+kind+`","id":"`+id.String()+`"}}`, stateChanging(access(d.access)))
}

type removeTargetJSON struct {
	Session *sessionJSON
	stopJSON
}

func decodeRemoveTarget(t *testing.T, resp *http.Response) removeTargetJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var r removeTargetJSON
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

// startFile starts song.wav of newMediaFixture's library.
func (f *startFixture) startFile(kind string, id pgtype.UUID, lib string) sessionJSON {
	f.t.Helper()
	return decodeStarted(f.t, f.post(fileStartBody(kind, id, lib, itemIDOf("song.wav")), f.admin))
}

// Verifies: FR-PLAY-013 ("The place it was started on is taken out" and the
// successor's exceptions), FR-PLAY-007 (the session follows the rights on its
// new origin), FR-PLAY-002 (the speakers that left are stopped with their
// saved volume), IR-PLAY-001
func TestRemovePlaybackTargetHandoverWithPostgreSQL(t *testing.T) {
	t.Parallel()
	type world struct {
		f                             *startFixture
		s                             sessionJSON
		patio, office, den            pgtype.UUID
		deck, lamp, desk, shelf, sofa pgtype.UUID
	}
	type target struct {
		kind string
		id   pgtype.UUID
	}
	for _, tc := range []struct {
		name string
		// alone starts on speaker Deck instead of room Patio (Deck, Lamp).
		alone bool
		// join adds places to the session.
		join func(w *world)
		take func(w *world) target
		// want is the origin afterwards and its name.
		want     func(w *world) target
		wantName string
		stays    func(w *world) []pgtype.UUID
		master   int
	}{
		{
			name:     "an added room",
			join:     func(w *world) { w.f.joinPlace(w.s.ID, "room", w.office, 1, w.desk) },
			take:     func(w *world) target { return target{"room", w.office} },
			want:     func(w *world) target { return target{"room", w.patio} },
			wantName: "Patio", master: 100,
			stays: func(w *world) []pgtype.UUID { return []pgtype.UUID{w.deck, w.lamp} },
		},
		{
			name: "the origin, to the longest-standing place",
			join: func(w *world) {
				w.f.joinPlace(w.s.ID, "room", w.office, 2, w.desk)
				w.f.joinPlace(w.s.ID, "speakerGroup", w.den, 1, w.sofa)
			},
			take:     func(w *world) target { return target{"room", w.patio} },
			want:     func(w *world) target { return target{"speakerGroup", w.den} },
			wantName: "Den", master: 100,
			stays: func(w *world) []pgtype.UUID { return []pgtype.UUID{w.desk, w.sofa} },
		},
		{
			name: "the origin, the next place is gone",
			join: func(w *world) {
				w.f.joinPlace(w.s.ID, "room", pgtype.UUID{Bytes: uuid.New(), Valid: true}, 1, w.desk)
			},
			take:     func(w *world) target { return target{"room", w.patio} },
			want:     func(w *world) target { return target{"speaker", w.desk} },
			wantName: "Desk", master: 100,
			stays: func(w *world) []pgtype.UUID { return []pgtype.UUID{w.desk} },
		},
		{
			name: "the origin, the next place plays something else",
			join: func(w *world) {
				w.f.rdb.exec(`UPDATE speakers SET room_id = NULL WHERE id = $1`, w.desk)
				decodeStarted(w.f.t, w.f.start("room", w.office, w.f.admin)) // on Shelf
				w.f.joinPlace(w.s.ID, "room", w.office, 1, w.desk)
			},
			take:     func(w *world) target { return target{"room", w.patio} },
			want:     func(w *world) target { return target{"speaker", w.desk} },
			wantName: "Desk", master: 100,
			stays: func(w *world) []pgtype.UUID { return []pgtype.UUID{w.desk} },
		},
		{
			name: "a speaker origin with a master volume", alone: true,
			join: func(w *world) {
				w.f.joinPlace(w.s.ID, "speaker", w.desk, 1, w.desk)
				w.f.rdb.exec(`UPDATE playback_sessions SET master_volume = 60 WHERE id = $1`, w.s.ID)
			},
			take:     func(w *world) target { return target{"speaker", w.deck} },
			want:     func(w *world) target { return target{"speaker", w.desk} },
			wantName: "Desk", master: 60,
			stays: func(w *world) []pgtype.UUID { return []pgtype.UUID{w.desk} },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, patio, deck, lamp, lib := newMediaFixture(t)
			w := &world{f: f, patio: patio, deck: deck, lamp: lamp, office: f.rdb.room("Office")}
			w.desk, w.shelf = f.speaker("Desk", w.office, true), f.speaker("Shelf", w.office, true)
			w.sofa = f.speaker("Sofa", pgtype.UUID{}, true)
			w.den = f.rdb.speakerGroup("Den", w.sofa)
			if tc.alone {
				w.s = f.startFile("speaker", deck, lib)
			} else {
				w.s = f.startFile("room", patio, lib)
			}
			tc.join(w)
			var gone []pgtype.UUID
			for id := range f.retainedMembers(w.s.ID) {
				if !slices.Contains(tc.stays(w), id) {
					gone = append(gone, id)
				}
			}
			for _, id := range gone {
				f.nodes[id].takeCalls()
			}
			f.media.takeCalls()
			before := f.incarnation(w.s.ID)

			take, want := tc.take(w), tc.want(w)
			r := decodeRemoveTarget(t, f.removeTarget(w.s.ID, take.kind, take.id, f.admin))
			results := map[pgtype.UUID]string{}
			for _, id := range gone {
				results[id] = "confirmed"
			}
			wantResults(t, r.stopJSON, results)
			if r.Session == nil {
				t.Fatal("session is null for an administrator")
			}
			got := *r.Session
			if got.Origin.Kind != want.kind || got.Origin.ID != want.id.String() || got.Source.DisplayName != tc.wantName || got.Lifecycle != "active" {
				t.Errorf("session = %+v, want origin %s %s (%s)", got, want.kind, want.id, tc.wantName)
			}
			if got.MasterVolume == nil || *got.MasterVolume != tc.master {
				t.Errorf("masterVolume = %v, want %d", got.MasterVolume, tc.master)
			}
			if got.Incarnation != before+1 {
				t.Errorf("incarnation = %d, want %d", got.Incarnation, before+1)
			}
			left := f.retainedMembers(w.s.ID)
			clients := f.mediaClients(w.s.ID)
			if len(left) != len(tc.stays(w)) || len(clients) != len(left) {
				t.Errorf("members = %v, media clients %d; want %v", left, len(clients), tc.stays(w))
			}
			for _, id := range tc.stays(w) {
				if left[id] == "" || clients[id.String()] == "" {
					t.Errorf("%s is no member with a media client any more", id)
				}
			}
			if !slices.Contains(mapValues(left), want.kind+" "+want.id.String()) {
				t.Errorf("no member joined through the origin: %v", left)
			}
			if c := f.media.takeCalls(); len(c) != 1 || !strings.HasPrefix(c[0], "remove-members "+w.s.ID) {
				t.Errorf("media calls = %q, want only the speakers taken off", c)
			}
			for _, id := range gone {
				if s := f.nodes[id].stops; len(s) != 1 || !strings.Contains(s[0], `"idleVolume":40`) {
					t.Errorf("stops of %s = %q, want one with its saved volume", id, s)
				}
				if m := f.app.sessions.Uncleared(uuid.MustParse(w.s.ID), store.UUIDOf(id)); m != 0 {
					t.Errorf("%s confirmed but is marked uncleared", id)
				}
			}
		})
	}
}

func mapValues(m map[pgtype.UUID]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// retainedMembers maps the members of a session to the place each joined
// through, as "kind id".
func (f *startFixture) retainedMembers(session string) map[pgtype.UUID]string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT speaker_id, joined_kind || ' ' || joined_id FROM session_members WHERE session_id = $1`, session)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[pgtype.UUID]string{}
	for rows.Next() {
		var id pgtype.UUID
		var joined string
		if err := rows.Scan(&id, &joined); err != nil {
			f.t.Fatal(err)
		}
		out[id] = joined
	}
	return out
}

// Verifies: FR-PLAY-013 (a caller with Use on the old origin only gets no
// session and loses it; "Use on an added room only"), FR-PLAY-007,
// NFR-PERM-001 (it is 404 afterwards);
// the users of both origins and the viewers of the speakers that left are told
func TestRemovePlaybackTargetMovesRightsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, patio, deck, lamp, lib := newMediaFixture(t)
	office := f.rdb.room("Office")
	desk := f.speaker("Desk", office, true)
	f.rdb.roomGrant(f.caraID, office, false)
	s := f.startFile("room", patio, lib)
	f.joinPlace(s.ID, "room", office, 1, desk)
	// Use on the added room only: cara sees it busy and can neither end nor
	// change the playback.
	busy := f.playbackOf("/rooms", f.cara, office)
	wantState(t, "the added room as cara", busy, "busy", "")
	if _, ok := busy["origin"]; ok {
		t.Errorf("the added room names the playback's origin: %v", busy)
	}
	before := f.incarnation(s.ID)
	for _, resp := range []*http.Response{
		f.sessionGet(s.ID, f.cara), f.stop(s.ID, "", f.cara), f.master(s.ID, before, 10, f.cara), f.transport("pause", s.ID, before, f.cara),
	} {
		checkAnswer(t, resp, 404, errcode.NotFound)
	}
	if lc, _ := f.retained(s.ID); lc != "active" || f.incarnation(s.ID) != before {
		t.Errorf("cara's requests changed the playback: %s, incarnation %d", lc, f.incarnation(s.ID))
	}
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)

	// The successor is held by another change: the removal waits for it with
	// no session lock held, then hands over to it.
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM rooms WHERE id = $1 FOR UPDATE`, office); err != nil {
		t.Fatal(err)
	}
	answer := make(chan *http.Response, 1)
	go func() { answer <- f.removeTarget(s.ID, "room", patio, f.bert) }()
	f.waitForLockWait()
	if _, err := f.pool.Exec(t.Context(), `SELECT 1 FROM playback_sessions WHERE id = $1 FOR UPDATE NOWAIT`, s.ID); err != nil {
		t.Errorf("the session is locked while the removal waits for the place: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := decodeRemoveTarget(t, <-answer)
	if r.Session != nil {
		t.Errorf("bert without Use on Office got the session %+v", r.Session)
	}
	wantResults(t, r.stopJSON, map[pgtype.UUID]string{deck: "confirmed", lamp: "confirmed"})

	sid := pgtype.UUID{Bytes: uuid.MustParse(s.ID), Valid: true}
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid), changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, lamp))
	expect(t, "cara", f.caraSub, changed(events.ResourcePlaybackSession, sid))
	expect(t, "erin", f.erinSub)
	checkAnswer(t, f.sessionGet(s.ID, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.stop(s.ID, "", f.bert), 404, errcode.NotFound)
	if got := readJSON(t, f.sessionGet(s.ID, f.cara)); got["originName"] != "Office" {
		t.Errorf("cara reads originName %v, want Office", got["originName"])
	}
}

// Verifies: FR-PLAY-013 ("The phone's speaker stays", "The last place", a
// place with no speaker in the session changes nothing), NFR-PERM-001
// (denials), IR-PLAY-001; the session names its capture speaker
func TestRemovePlaybackTargetRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio, office := f.rdb.room("Patio"), f.rdb.room("Office")
	deck := f.speaker("Deck", patio, true) // the first by ID, so the capture speaker
	lamp := f.speaker("Lamp", patio, true)
	dark := f.speaker("Dark", patio, false)
	desk := f.speaker("Desk", office, true)
	attic := f.speaker("Attic", pgtype.UUID{}, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.roomGrant(f.caraID, office, false)
	s := decodeStarted(t, f.start("room", patio, f.admin))
	if got := readJSON(t, f.sessionGet(s.ID, f.admin))["sourceSpeakerId"]; got != deck.String() {
		t.Errorf("sourceSpeakerId = %v, want Deck", got)
	}
	f.joinPlace(s.ID, "room", office, 1, desk)
	before := f.incarnation(s.ID)
	received(f.adminSub)
	for _, id := range []pgtype.UUID{deck, lamp, desk, attic} {
		f.nodes[id].takeCalls()
	}
	unknown := pgtype.UUID{Bytes: uuid.New(), Valid: true}

	for _, tc := range []struct {
		name, session, kind string
		id                  pgtype.UUID
		d                   device
		status              int
		code                errcode.Code
		speakers            []pgtype.UUID // of member_required
	}{
		{name: "no such session", session: unknown.String(), kind: "room", id: office, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "Use on the added room only", session: s.ID, kind: "room", id: office, d: f.cara, status: 404, code: errcode.NotFound},
		{name: "a hidden room", session: s.ID, kind: "room", id: office, d: f.bert, status: 404, code: errcode.NotFound},
		{name: "a missing room", session: s.ID, kind: "room", id: unknown, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "a missing group", session: s.ID, kind: "speakerGroup", id: unknown, d: f.admin, status: 404, code: errcode.NotFound},
		{name: "a hidden speaker that is no member", session: s.ID, kind: "speaker", id: attic, d: f.bert, status: 404, code: errcode.NotFound},
		{name: "the phone's speaker", session: s.ID, kind: "speaker", id: deck, d: f.bert, status: 409, code: errcode.MemberRequired, speakers: []pgtype.UUID{deck}},
		{name: "the phone's room", session: s.ID, kind: "room", id: patio, d: f.bert, status: 409, code: errcode.MemberRequired, speakers: []pgtype.UUID{deck}},
		{name: "a speaker that is no member", session: s.ID, kind: "speaker", id: attic, d: f.admin, status: 200},
		{name: "a skipped speaker", session: s.ID, kind: "speaker", id: dark, d: f.bert, status: 200},
	} {
		resp := f.removeTarget(tc.session, tc.kind, tc.id, tc.d)
		switch {
		case tc.speakers != nil:
			checkSpeakersError(t, resp, tc.status, tc.code, tc.speakers...)
		case tc.status != 200:
			wantError(t, resp, tc.status, tc.code)
		default:
			r := decodeRemoveTarget(t, resp)
			if len(r.Members) != 0 || r.Session == nil || r.Session.Incarnation != before || len(r.Session.SkippedSpeakerIDs) != 1 {
				t.Errorf("%s: answer = %+v, want the unchanged session", tc.name, r)
			}
		}
		if got := f.incarnation(s.ID); got != before {
			t.Fatalf("%s: incarnation = %d, want %d", tc.name, got, before)
		}
	}
	f.noNodeCalls(deck, lamp, desk, attic)
	expect(t, "anna", f.adminSub)

	// A member speaker needs no Use of its own: bert, with Use on the origin,
	// takes Desk out. Then only offline speakers would remain without Lamp.
	wantResults(t, decodeRemoveTarget(t, f.removeTarget(s.ID, "speaker", desk, f.bert)).stopJSON, map[pgtype.UUID]string{desk: "confirmed"})
	f.rdb.exec(`UPDATE playback_sessions SET capture_speaker_id = NULL, source = 'file', queue_revision = 1, queue_current_position = 0 WHERE id = $1`, s.ID)
	f.app.liveness.Forget(store.UUIDOf(deck))
	checkSpeakersError(t, f.removeTarget(s.ID, "speaker", lamp, f.admin), 409, errcode.MemberRequired, lamp)
	f.online(deck)
	checkSpeakersError(t, f.removeTarget(s.ID, "room", patio, f.admin), 409, errcode.MemberRequired, deck, lamp)
	for _, status := range []string{"connected", "source_error"} { // both end at the next deadline pass
		f.rdb.exec(`UPDATE playback_sessions SET source_status = $2, source_deadline_at = $3 WHERE id = $1`, s.ID, status, f.clock.Now())
		wantError(t, f.removeTarget(s.ID, "speaker", lamp, f.admin), 409, errcode.SessionNotActive)
	}
	f.rdb.exec(`UPDATE playback_sessions SET source_status = 'connected', source_deadline_at = NULL WHERE id = $1`, s.ID)
	for _, lifecycle := range []string{"starting", "stopping"} {
		f.rdb.exec(`UPDATE playback_sessions SET lifecycle = $2 WHERE id = $1`, s.ID, lifecycle)
		wantError(t, f.removeTarget(s.ID, "speaker", lamp, f.admin), 409, errcode.SessionNotActive)
	}
}

// Verifies: FR-PLAY-013 (a node that does not answer or refuses is reported
// and its speaker is free at once), FR-PLAY-002, NFR-PLAY-002 (bounded by the
// node-call limit); a skipped speaker of the place is no longer listed
func TestRemovePlaybackTargetUnconfirmedWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, patio, _, _, lib := newMediaFixture(t)
	office := f.rdb.room("Office")
	desk := f.speaker("Desk", office, true)
	dark := f.speaker("Dark", office, false)
	s := f.startFile("room", patio, lib)
	sid := uuid.MustParse(s.ID)
	for _, tc := range []struct {
		result string
		answer http.HandlerFunc
	}{
		{"unconfirmed", hang},
		{"refused", refuse(500, "cleanup_failed")},
	} {
		f.joinPlace(s.ID, "room", office, 1, desk)
		f.app.sessions.AddSkipped(sid, store.UUIDOf(dark))
		f.nodes[desk].failStop(tc.answer)
		began := time.Now()
		r := decodeRemoveTarget(t, f.removeTarget(s.ID, "room", office, f.admin))
		if d := time.Since(began); d > 3*startTimeout {
			t.Errorf("%s: the removal took %v", tc.result, d)
		}
		wantResults(t, r.stopJSON, map[pgtype.UUID]string{desk: tc.result})
		if r.Session == nil || len(r.Session.SkippedSpeakerIDs) != 0 {
			t.Errorf("%s: session = %+v, want Dark no longer skipped", tc.result, r.Session)
		}
		if f.app.sessions.Uncleared(sid, store.UUIDOf(desk)) == 0 {
			t.Errorf("%s: Desk is not marked uncleared", tc.result)
		}
		if lc, ms := f.retained(s.ID); lc != "active" || len(ms) != 2 {
			t.Errorf("%s: session = %s %v, want active with two members", tc.result, lc, ms)
		}
		decodeStop(t, f.stop(decodeStarted(t, f.start("speaker", desk, f.admin)).ID, "", f.admin))
	}
}

// Verifies: FR-PLAY-013 and FR-PLAY-012 (a speaker taken out while its node
// did not answer and added to the same session again is prepared with its new
// media client, however the node lets go of the old local session),
// NFR-AUDIO-006 (the old one gets no authority)
func TestRemovedSpeakerRejoinsSameSessionWithPostgreSQL(t *testing.T) {
	t.Parallel()
	// remove takes a receiver out with the node's stop answered by h.
	remove := func(f *rejoinFixture, h http.HandlerFunc, result string) pgtype.UUID {
		f.t.Helper()
		rec := f.receivers[0]
		f.nodes[rec].failStop(h)
		r := decodeRemoveTarget(f.t, f.removeTarget(f.s.ID, "speaker", rec, f.admin))
		wantResults(f.t, r.stopJSON, map[pgtype.UUID]string{rec: result})
		return rec
	}
	marked := func(f *rejoinFixture, id pgtype.UUID) bool {
		return f.app.sessions.Uncleared(f.sid, store.UUIDOf(id)) != 0
	}
	// prepared checks the rejoin's calls and that the next grant plays.
	prepared := func(f *rejoinFixture, id pgtype.UUID, client string, stops, prepares int) {
		f.t.Helper()
		_, ps, ss, _ := f.node.calls()
		if len(ps) != prepares || len(ss) != stops || ps[len(ps)-1].Transport.MediaClientId != client {
			f.t.Fatalf("prepares %+v, stops %+v; want %d and %d, the last with the new media client", ps, ss, prepares, stops)
		}
		if marked(f, id) {
			f.t.Error("the speaker is still marked uncleared")
		}
		f.granted(f.renew(id, f.s.ID, f.runtime()))
		if st := f.member(id); st != "playing" {
			f.t.Errorf("after its grant the member is %s", st)
		}
	}

	t.Run("the rejoin stops it", func(t *testing.T) {
		f := newRejoinFixture(t)
		rec := remove(f, hang, "unconfirmed")
		client := f.putMember(f.s.ID, rec)
		wantError(t, f.renew(rec, f.s.ID, f.runtime()), 409, errcode.SessionNotActive)
		wantError(t, f.event(rec, f.s.ID, f.incarnation(f.s.ID), "output_fault", uuid.NewString(), ""), 409, errcode.SessionNotActive)
		if st := f.member(rec); st != "starting" {
			t.Errorf("the old local session changed the new member to %s", st)
		}
		f.node.holds(rec, f.s.ID, 40)
		f.attempt(rec)
		prepared(f, rec, client, 1, 1)
	})

	t.Run("the node reports its clear", func(t *testing.T) {
		f := newRejoinFixture(t)
		rec := remove(f, refuse(500, "cleanup_failed"), "refused")
		client := f.putMember(f.s.ID, rec)
		id, inc := uuid.NewString(), f.incarnation(f.s.ID)
		// One from before the removal says nothing about the node now.
		checkAnswer(t, f.event(rec, f.s.ID, inc, "local_session_cleared", uuid.NewString(), `,"detectedAgoMs":5000`), 204, "")
		if !marked(f, rec) {
			t.Error("a clear from before the removal removed the mark")
		}
		for range 2 { // the repeat changes nothing
			checkAnswer(t, f.event(rec, f.s.ID, inc, "local_session_cleared", id, ""), 204, "")
		}
		if marked(f, rec) || f.member(rec) != "starting" || f.incarnation(f.s.ID) != inc {
			t.Errorf("after the clear: marked %v, member %s", marked(f, rec), f.member(rec))
		}
		if n := len(f.triggered); n != 2 {
			t.Errorf("rejoin triggers = %d, want one per clear", n)
		}
		f.attempt(rec)
		prepared(f, rec, client, 0, 1)
	})

	t.Run("the node clears before it is added again", func(t *testing.T) {
		f := newRejoinFixture(t)
		rec := remove(f, hang, "unconfirmed")
		wantError(t, f.event(rec, f.s.ID, f.incarnation(f.s.ID), "local_session_cleared", uuid.NewString(), ""), 409, errcode.SessionNotActive)
		if marked(f, rec) {
			t.Error("the speaker is still marked uncleared")
		}
	})

	t.Run("the stop arrives after the new prepare", func(t *testing.T) {
		f := newRejoinFixture(t)
		var again []uuid.UUID
		f.app.rejoin = func(id uuid.UUID) { again = append(again, id) }
		var client string
		rec := remove(f, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			client = f.putMember(f.s.ID, f.receivers[0])
			f.node.holds(f.receivers[0], f.s.ID, 40)
			f.attempt(f.receivers[0])
			nodeAnswer(w, 200, `{"sessionId":"`+f.s.ID+`","result":"cleared"}`)
		}, "confirmed")
		if len(again) != 1 || again[0] != store.UUIDOf(rec) {
			t.Fatalf("rejoins triggered = %v, want the speaker", again)
		}
		f.node.mu.Lock()
		f.node.status = map[uuid.UUID]nodeapi.NodeStatus{} // the late stop cleared it
		f.node.mu.Unlock()
		f.attempt(rec)
		prepared(f, rec, client, 1, 2)
	})
}

// Verifies: FR-PLAY-013 and IR-PLAY-001 (a removal whose every pass meets a
// place another change holds is refused as retryable and changes nothing)
func TestRemovePlaybackTargetPassesRunOutWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, patio, _, _, lib := newMediaFixture(t)
	s := f.startFile("room", patio, lib)
	type holder struct {
		place, speaker pgtype.UUID
		conn           *pgx.Conn
		tx             pgx.Tx
	}
	holders := make([]holder, targetAttempts)
	for i := range holders {
		h := &holders[i]
		h.place = f.rdb.room(fmt.Sprintf("Room %d", i))
		h.speaker = f.speaker(fmt.Sprintf("Speaker %d", i), h.place, true)
		f.joinPlace(s.ID, "room", h.place, i+1, h.speaker)
		var err error
		if h.conn, err = pgx.ConnectConfig(t.Context(), f.pool.Config().ConnConfig); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.conn.Close(context.WithoutCancel(t.Context())) })
		if h.tx, err = h.conn.Begin(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := h.tx.Exec(t.Context(), `SELECT 1 FROM rooms WHERE id = $1 FOR UPDATE`, h.place); err != nil {
			t.Fatal(err)
		}
	}
	before := f.incarnation(s.ID)
	answer := make(chan *http.Response, 1)
	go func() { answer <- f.removeTarget(s.ID, "room", patio, f.admin) }()
	// Each pass waits for the place the one before found held; by the time it
	// has it, the next place is the successor, and that one is held.
	for i, h := range holders[:targetAttempts-1] {
		waitFor(t, fmt.Sprintf("pass %d", i+2), func() bool {
			var waits bool
			if err := f.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY (pg_blocking_pids(pid)))`, int32(h.conn.PgConn().PID())).Scan(&waits); err != nil { //nolint:gosec // a process ID fits
				t.Fatal(err)
			}
			return waits
		})
		f.rdb.exec(`UPDATE session_members SET joined_at = joined_at + interval '1 day' WHERE speaker_id = $1`, h.speaker)
		if err := h.tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	wantError(t, <-answer, 503, errcode.DatabaseUnavailable)
	if n := len(f.retainedMembers(s.ID)); n != 2+targetAttempts || f.incarnation(s.ID) != before {
		t.Errorf("a refused removal changed the session: %d members, incarnation %d", n, f.incarnation(s.ID))
	}
}
