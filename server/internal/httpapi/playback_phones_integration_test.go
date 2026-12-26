//go:build integration

package httpapi

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store"
)

// The remembered phones of a Bluetooth session (FR-AUDIO-024, ADR 0143): what
// a start names and what source_connected remembers, against real PostgreSQL
// through the HTTP stacks of both APIs.

// newPhonesFixture logs what both APIs log into logs.
func newPhonesFixture(t *testing.T) *authorityFixture {
	t.Helper()
	f := newAuthorityFixture(t)
	f.app.log = lockedTextLogger(&f.logMu, &f.logs)
	return f
}

// remember stores a phone of user on speaker, used after minutes.
func (f *authorityFixture) remember(user, speaker pgtype.UUID, minutes int) (phone pgtype.UUID) {
	f.t.Helper()
	phone = newID()
	name := "Quiet phone"
	if err := store.RememberPhone(f.t.Context(), f.app.queries, store.PhoneUse{
		UserID: user, SpeakerID: speaker, NodePhoneID: phone, Name: &name, At: f.clock.Now().Add(time.Duration(minutes) * time.Minute), Compared: true,
	}); err != nil {
		f.t.Fatal(err)
	}
	return phone
}

// rememberedPhone is a stored phone as the tests check it.
type rememberedPhone struct {
	user, speaker, phone pgtype.UUID
	name                 string // "" for none
}

func (f *authorityFixture) wantRemembered(what string, want ...rememberedPhone) {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT user_id, speaker_id, node_phone_id, COALESCE(name, '') FROM remembered_phones ORDER BY paired_at, id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var got []rememberedPhone
	for rows.Next() {
		var r rememberedPhone
		if err := rows.Scan(&r.user, &r.speaker, &r.phone, &r.name); err != nil {
			f.t.Fatal(err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil || !slices.Equal(got, want) {
		f.t.Errorf("%s: remembered %v (%v), want %v", what, got, err, want)
	}
}

// wantPhones checks the phones of the last prepare of speaker's node.
func (f *authorityFixture) wantPhones(what string, speaker pgtype.UUID, known, starter []pgtype.UUID) {
	f.t.Helper()
	capture, _ := f.nodes[speaker].lastPrepare()["capture"].(map[string]any)
	phones, _ := capture["phones"].(map[string]any)
	for member, want := range map[string][]pgtype.UUID{"known": known, "starter": starter} {
		list, isList := phones[member].([]any)
		same := isList && len(list) == len(want)
		for i := 0; same && i < len(want); i++ {
			same = list[i] == want[i].String()
		}
		if !same {
			f.t.Errorf("%s: %s = %v, want %v", what, member, phones[member], want)
		}
	}
}

// Verifies: FR-AUDIO-024 (a start names every phone of the speaker as known
// and only the starter's own as starter, empty lists without any; an older
// node starts without them), FR-PLAY-004 (a room start receives on the
// speaker that remembers the starter's last used phone, else the first)
func TestStartNamesRememberedPhonesWithPostgreSQL(t *testing.T) {
	f := newPhonesFixture(t)
	patio := f.rdb.room("Patio")
	speakers := []pgtype.UUID{f.speaker("Deck", patio), f.speaker("Lamp", patio), f.speaker("Shed", patio)}
	slices.SortFunc(speakers, func(a, b pgtype.UUID) int { return slices.Compare(a.Bytes[:], b.Bytes[:]) })
	first, middle, last := speakers[0], speakers[1], speakers[2]
	f.rdb.roomGrant(f.bertID, patio, false)

	start := func(what, kind string, id pgtype.UUID, d device, receiver pgtype.UUID, known, starter []pgtype.UUID) {
		t.Helper()
		for _, id := range speakers {
			f.nodes[id].mu.Lock()
			f.nodes[id].prepares = nil
			f.nodes[id].mu.Unlock()
		}
		s := decodeStarted(t, f.start(kind, id, d))
		if got := f.capture(s.ID); got != receiver {
			t.Errorf("%s: received by %s, want %s", what, got, receiver)
		}
		f.wantPhones(what, receiver, known, starter)
		for _, id := range speakers {
			if p := f.nodes[id].lastPrepare(); id != receiver && p["capture"] != nil {
				t.Errorf("%s: another member got capture settings %v", what, p["capture"])
			}
		}
		if resp := f.stop(s.ID, "", f.admin); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: stop = %d", what, resp.StatusCode)
		}
	}

	start("no phone yet", "room", patio, f.bert, first, nil, nil)

	annas := f.remember(f.adminID, last, 1)
	start("only another user's phone", "room", patio, f.bert, first, nil, nil)
	start("another user's speaker", "speaker", last, f.bert, last, []pgtype.UUID{annas}, nil)

	older := f.remember(f.bertID, middle, 2)
	berts := f.remember(f.bertID, last, 3)
	start("the last used phone's speaker", "room", patio, f.bert, last, []pgtype.UUID{berts, annas}, []pgtype.UUID{berts})
	start("the other user's own start", "room", patio, f.admin, last, []pgtype.UUID{berts, annas}, []pgtype.UUID{annas})
	f.app.liveness.Forget(store.UUIDOf(last))
	start("its speaker is offline", "room", patio, f.bert, middle, []pgtype.UUID{older}, []pgtype.UUID{older})

	f.nodes[middle].takeCalls()
	f.nodes[middle].failPrepare(func(w http.ResponseWriter, _ *http.Request) {
		nodeAnswer(w, 400, `{"error":{"code":"validation_failed","message":"The request is not valid.","details":{"fields":[{"field":"/capture/phones","problem":"unknown_member"}]}}}`)
	})
	s := decodeStarted(t, f.start("speaker", middle, f.bert))
	prepare := "POST /node/v1/sessions"
	if c := f.nodes[middle].takeCalls(); !slices.Equal(c, []string{"GET /node/v1/status", prepare, prepare}) {
		t.Errorf("calls of an older node = %v, want one more prepare", c)
	}
	capture, _ := f.nodes[middle].lastPrepare()["capture"].(map[string]any)
	if _, has := capture["phones"]; has || capture["deviceName"] == nil || s.SourceStatus != "waiting" {
		t.Errorf("an older node was prepared with %v, session %+v", capture, s)
	}
	f.wantNoPhoneName()
}

// wantNoPhoneName checks that neither API logged a phone's name.
func (f *authorityFixture) wantNoPhoneName() {
	f.t.Helper()
	f.logMu.Lock()
	defer f.logMu.Unlock()
	if out := f.logs.String(); strings.Contains(out, "Quiet") {
		f.t.Errorf("the log names a phone: %s", out)
	}
}

// Verifies: FR-AUDIO-024 (the phone that ends the initial wait is remembered
// for the starter, once per event; a phone forgotten during the playback does
// not return with a reconnect; another user's phone and a deleted starter
// change nothing and do not fail the event), IR-PLAY-003 (phone belongs to
// source_connected and keeps the contract's bounds), NFR-OPS-002 (no phone
// name in the log)
func TestSourceConnectedRemembersPhoneWithPostgreSQL(t *testing.T) {
	f := newPhonesFixture(t)
	party := f.rdb.speakerGroup("Party", f.speaker("Deck", pgtype.UUID{}), f.speaker("Grill", pgtype.UUID{}))
	f.rdb.speakerGroupGrant(f.bertID, party, false)
	f.rdb.speakerGroupGrant(f.caraID, party, false)
	const noName = ""
	var deck pgtype.UUID // the capture node
	phoneJSON := func(id pgtype.UUID, name string) string {
		if name == noName {
			return `,"phone":{"phoneId":"` + id.String() + `"}`
		}
		return `,"phone":{"phoneId":"` + id.String() + `","name":"` + name + `"}`
	}
	send := func(speaker pgtype.UUID, session, typ, eventID, extra string) {
		t.Helper()
		checkAnswer(t, f.event(speaker, session, 1, typ, eventID, extra), 204, "")
	}
	connected := func(session string) {
		t.Helper()
		if st := f.state(session); st.source != "connected" || st.deadline != nil {
			t.Errorf("source = %s until %v, want connected", st.source, st.deadline)
		}
	}
	compared := func(session string) {
		t.Helper()
		attempt := uuid.New()
		pairingRequest(f, deck, session, attempt, "0")
		pairingEnd(f, deck, session, attempt, "paired")
	}
	end := func(session string) {
		t.Helper()
		if resp := f.stop(session, "", f.admin); resp.StatusCode != http.StatusOK {
			t.Fatalf("stop = %d", resp.StatusCode)
		}
	}

	s := decodeStarted(t, f.start("speakerGroup", party, f.bert))
	deck = f.capture(s.ID)
	i := slices.IndexFunc(s.Members, func(m struct {
		Speaker                        struct{ ID, Name string }
		Status                         string
		IndividualVolume, OutputVolume int
	}) bool {
		return m.Speaker.ID != deck.String()
	})
	var receiver pgtype.UUID
	if err := receiver.Scan(s.Members[i].Speaker.ID); err != nil {
		t.Fatal(err)
	}
	phone := newID()

	// Refused as a whole: the event changes nothing.
	f.loose = true
	for _, tc := range []struct{ typ, extra, field, problem string }{
		{"source_disconnected", phoneJSON(phone, "Quiet"), "/phone", ProblemNotAllowed},
		{"source_failed", phoneJSON(phone, noName), "/phone", ProblemNotAllowed},
		{"source_connected", phoneJSON(phone, "Quiet"+strings.Repeat("ü", 96)), "/phone/name", ProblemTooLong},
		{"source_connected", `,"phone":{"phoneId":"` + phone.String() + `","name":""}`, "/phone/name", ProblemTooShort},
		{"source_connected", `,"phone":{"name":"Quiet"}`, "/phone/phoneId", ProblemRequired},
	} {
		resp := f.event(deck, s.ID, 1, tc.typ, uuid.NewString(), tc.extra)
		raw, err := io.ReadAll(resp.Body)
		if body := string(raw); err != nil || resp.StatusCode != 400 || !strings.Contains(body, `"`+tc.field+`"`) ||
			!strings.Contains(body, `"`+tc.problem+`"`) || strings.Contains(body, "Quiet") {
			t.Errorf("%s%.60s = %d %s (%v), want 400 %s %s", tc.typ, tc.extra, resp.StatusCode, body, err, tc.field, tc.problem)
		}
	}
	send(receiver, s.ID, "source_connected", uuid.NewString(), phoneJSON(phone, "Quiet"))
	if st := f.state(s.ID); st.source != "waiting" {
		t.Fatalf("source = %s after refused events and a receiver's", st.source)
	}
	f.wantRemembered("nothing connected yet")

	// The first connection after a comparison counts, its name cleaned; a
	// repeat does not.
	compared(s.ID)
	eventID := uuid.NewString()
	send(deck, s.ID, "source_connected", eventID, phoneJSON(phone, ` Quiet\u0007 phone\u202e `))
	connected(s.ID)
	mine := rememberedPhone{f.bertID, deck, phone, "Quiet phone"}
	f.wantRemembered("after the pairing", mine)
	f.loose = false
	send(deck, s.ID, "source_connected", eventID, phoneJSON(newID(), "Quiet other"))
	f.wantRemembered("after a repeated event", mine)

	// Forgotten during the playback: a reconnect does not bring it back.
	f.rdb.exec(`DELETE FROM remembered_phones`)
	send(deck, s.ID, "source_disconnected", uuid.NewString(), "")
	send(deck, s.ID, "source_connected", uuid.NewString(), phoneJSON(phone, "Quiet phone"))
	connected(s.ID)
	f.wantRemembered("after a reconnect within the grace")
	end(s.ID)

	// A node that sends no phone connects all the same.
	s = decodeStarted(t, f.start("speakerGroup", party, f.bert))
	send(deck, s.ID, "source_connected", uuid.NewString(), "")
	connected(s.ID)
	f.wantRemembered("a connection without a phone")
	end(s.ID)

	// The phone's user confirms after the 30 seconds an attempt is shown.
	f.withPairingNode(deck)
	s = decodeStarted(t, f.start("speakerGroup", party, f.bert))
	slow, attempt := newID(), uuid.New()
	pairingRequest(f, deck, s.ID, attempt, "0")
	checkAnswer(t, f.answerPairing(s.ID, attempt, f.incarnation(s.ID), true, f.bert), 200, "")
	f.clock.Advance(35 * time.Second)
	f.online(deck)
	pairingEnd(f, deck, s.ID, attempt, "paired")
	send(deck, s.ID, "source_connected", uuid.NewString(), phoneJSON(slow, "Quiet slow"))
	f.wantRemembered("a late confirmation", rememberedPhone{f.bertID, deck, slow, "Quiet slow"})
	end(s.ID)

	// An accepted comparison that failed later is none.
	f.rdb.exec(`DELETE FROM remembered_phones`)
	s = decodeStarted(t, f.start("speakerGroup", party, f.bert))
	attempt = uuid.New()
	pairingRequest(f, deck, s.ID, attempt, "0")
	checkAnswer(t, f.answerPairing(s.ID, attempt, f.incarnation(s.ID), true, f.bert), 200, "")
	f.clock.Advance(35 * time.Second)
	f.online(deck)
	pairingEnd(f, deck, s.ID, attempt, "failed")
	send(deck, s.ID, "source_connected", uuid.NewString(), phoneJSON(slow, "Quiet slow"))
	f.wantRemembered("a failed comparison")
	end(s.ID)

	// Removed while its next start still waits: it connects without a
	// comparison and is not remembered again.
	removed := f.remember(f.bertID, deck, 0)
	s = decodeStarted(t, f.start("speakerGroup", party, f.bert))
	f.rdb.exec(`DELETE FROM remembered_phones`)
	send(deck, s.ID, "source_connected", uuid.NewString(), phoneJSON(removed, "Quiet phone"))
	connected(s.ID)
	f.wantRemembered("a phone removed during the wait")
	end(s.ID)

	// Another user's phone stays theirs.
	annas := rememberedPhone{f.adminID, deck, f.remember(f.adminID, deck, 0), "Quiet phone"}
	s = decodeStarted(t, f.start("speakerGroup", party, f.bert))
	compared(s.ID)
	send(deck, s.ID, "source_connected", uuid.NewString(), phoneJSON(annas.phone, "Quiet stolen"))
	connected(s.ID)
	f.wantRemembered("another user's phone", annas)
	end(s.ID)

	// The starter's account is deleted while the session waits.
	s = decodeStarted(t, f.start("speakerGroup", party, f.cara))
	checkAnswer(t, f.send("DELETE", "/users/"+f.caraID.String(), "", f.admin), 204, "")
	send(deck, s.ID, "source_connected", uuid.NewString(), phoneJSON(newID(), "Quiet phone"))
	connected(s.ID)
	f.wantRemembered("a deleted starter", annas)

	f.logMu.Lock()
	skipped := strings.Count(f.logs.String(), "connected phone not remembered")
	f.logMu.Unlock()
	if skipped != 4 {
		t.Errorf("%d skipped phones logged, want 4", skipped)
	}
	f.wantNoPhoneName()
}
