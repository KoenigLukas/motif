//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

const testControlFingerprint = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type adoptionFixture struct {
	*authFixture
	admin, user       device
	adminID, userID   pgtype.UUID
	adminSub, userSub *events.Subscription
}

func newAdoptionFixture(t *testing.T) *adoptionFixture {
	t.Helper()
	f := &adoptionFixture{authFixture: newAuthFixture(t, auth.HasherOptions{})}
	f.adminID = f.knownAccount("anna", "anna password", true)
	f.userID = f.knownAccount("bert", "bert password", false)
	f.admin, _ = f.signIn("anna", "anna password", "")
	f.user, _ = f.signIn("bert", "bert password", "")
	f.adminSub = f.watchDevice(f.adminID, f.admin, true)
	f.userSub = f.watchDevice(f.userID, f.user, false)
	return f
}

// pending seeds a pending speaker first seen at the given offset before the
// clock, with a code that expires after validity (no code when code is "").
func (f *adoptionFixture) pending(n int, seenAgo time.Duration, code string, validity time.Duration) pgtype.UUID {
	f.t.Helper()
	var hmac []byte
	var expires *time.Time
	if code != "" {
		hmac = pairingCodeHMAC(f.keyed, code)
		e := f.clock.Now().Add(validity)
		expires = &e
	}
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `
		INSERT INTO speakers (id, node_identity, address, node_api_port, name, first_seen_at, updated_at, pairing_code_hmac, pairing_code_expires_at)
		VALUES (uuidv7(), $1, '192.0.2.10', 8445, $2, $3, $3, $4, $5) RETURNING id`,
		fmt.Sprintf("sha256:%064x", n), fmt.Sprintf("New speaker %d", n), f.clock.Now().Add(-seenAgo), hmac, expires).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *adoptionFixture) room(name string) pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `INSERT INTO rooms (id, name, created_at, updated_at) VALUES (uuidv7(), $1, now(), now()) RETURNING id`, name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

type adoptRow struct {
	State, Name   string
	Room          *string
	HasCode       bool
	AdoptedAtSet  bool
	CodeExpiresAt *time.Time
}

func (f *adoptionFixture) row(id pgtype.UUID) adoptRow {
	f.t.Helper()
	var r adoptRow
	if err := f.pool.QueryRow(f.t.Context(), `
		SELECT adoption_state, name, room_id::text, pairing_code_hmac IS NOT NULL, adopted_at IS NOT NULL, pairing_code_expires_at
		FROM speakers WHERE id = $1`, id).Scan(&r.State, &r.Name, &r.Room, &r.HasCode, &r.AdoptedAtSet, &r.CodeExpiresAt); err != nil {
		f.t.Fatal(err)
	}
	return r
}

func adoptBody(code, name, room string) string {
	b := fmt.Sprintf(`{"pairingCode":%q,"name":%q`, code, name)
	if room != "" {
		b += fmt.Sprintf(`,"roomId":%q`, room)
	}
	return b + "}"
}

func (f *adoptionFixture) adopt(d device, id pgtype.UUID, body string) *http.Response {
	return f.send("POST", "/pending-speakers/"+id.String()+"/adopt", body, d)
}

// adoptPlain sends without contract validation: for requests that break the
// schema on purpose, and for answers with roomAssignment "none", which
// kin-openapi cannot tell from "hidden" (it does not enforce `const`, so both
// oneOf branches match).
func (f *adoptionFixture) adoptPlain(d device, id pgtype.UUID, body string) *http.Response {
	f.t.Helper()
	return do(f.t, newClient(f.t, f.srv, ""), "POST", f.srv.URL+"/api/v1/pending-speakers/"+id.String()+"/adopt", body, stateChanging(access(d.access)))
}

func (f *adoptionFixture) reject(d device, id pgtype.UUID) *http.Response {
	return f.send("POST", "/pending-speakers/"+id.String()+"/reject", "", d)
}

// Verifies: FR-DISC-001 (pending speakers are listed oldest first with
// placeholder name, node identity, address, first-seen time and code expiry
// that is null without a code or when expired), FR-APP-009, IR-DISC-001
// (server control fingerprint, added in 1.1.0), NFR-PERM-001 (standard
// user 403, no credential 401)
func TestListPendingSpeakersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAdoptionFixture(t)
	newest := f.pending(1, time.Minute, "", 0)
	oldest := f.pending(2, time.Hour, "7KQ2-M9XD", 5*time.Minute)
	expired := f.pending(3, 30*time.Minute, "ABCD-EFGH", -time.Minute)
	f.adopted(4)
	checkAnswer(t, f.get("/pending-speakers", f.user), 403, errcode.Forbidden)
	checkAnswer(t, f.get("/pending-speakers", device{}), 401, errcode.Unauthenticated)

	resp := f.get("/pending-speakers", f.admin)
	checkAnswer(t, resp, 200, "")
	var list appapi.ListPendingSpeakers200JSONResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if list.ServerControlFingerprint != testControlFingerprint {
		t.Errorf("serverControlFingerprint = %q", list.ServerControlFingerprint)
	}
	var got []string
	for _, it := range list.Items {
		got = append(got, it.Id.String())
	}
	want := []string{oldest.String(), expired.String(), newest.String()}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	first := list.Items[0]
	if first.PairingCodeExpiresAt == nil || first.PlaceholderName != "New speaker 2" || first.Address != "192.0.2.10" ||
		first.NodeIdentity != fmt.Sprintf("sha256:%064x", 2) {
		t.Errorf("first item = %+v", first)
	}
	if list.Items[1].PairingCodeExpiresAt != nil || list.Items[2].PairingCodeExpiresAt != nil {
		t.Errorf("expired or absent code should be null: %+v", list.Items[1:])
	}
}

// adopted seeds an adopted speaker named "Adopted n".
func (f *adoptionFixture) adopted(n int) pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `
		INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, adopted_at, updated_at)
		VALUES (uuidv7(), $1, 'adopted', '192.0.2.11', 8445, $2, now(), now()) RETURNING id`,
		fmt.Sprintf("sha256:%064x", 1000+n), fmt.Sprintf("Adopted %d", n)).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// Verifies: FR-DISC-002 (adoption with a code typed in lower case without
// the hyphen consumes the code, sets name, room, adopted state and time),
// DR-SPKR-001, IR-DISC-001, FR-APP-009 (events: pendingSpeaker deleted and
// speaker changed to administrators only), NFR-PERM-001 (denials)
func TestAdoptSpeakerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAdoptionFixture(t)
	id := f.pending(1, time.Minute, "7KQ2-M9XD", 5*time.Minute)
	room := f.room("Kitchen")
	expect(t, "anna", f.adminSub)

	path := "/pending-speakers/" + id.String() + "/adopt"
	body := adoptBody("7kq2m9xd", "  Counter  ", room.String())
	checkAnswer(t, f.send("POST", path, body, f.user), 403, errcode.Forbidden)
	checkAnswer(t, f.send("POST", path, body, device{}), 401, errcode.Unauthenticated)
	if r := f.row(id); r.State != "pending" || !r.HasCode {
		t.Fatalf("denied adoption changed the speaker: %+v", r)
	}

	resp := f.adopt(f.admin, id, body)
	checkAnswer(t, resp, 200, "")
	var sp appapi.Speaker
	if err := json.NewDecoder(resp.Body).Decode(&sp); err != nil {
		t.Fatal(err)
	}
	if sp.Id.String() != id.String() || sp.Name != "Counter" || sp.Online || !sp.Rights.Use || !sp.Rights.Manage || sp.SavedVolume != 100 {
		t.Errorf("speaker = %+v", sp)
	}
	if ra, err := sp.RoomAssignment.AsRoomAssignment0(); err != nil || ra.Room.Name != "Kitchen" || ra.Room.Id.String() != room.String() {
		t.Errorf("roomAssignment = %+v, %v", ra, err)
	}
	r := f.row(id)
	if r.State != "adopted" || r.Name != "Counter" || r.Room == nil || r.HasCode || r.CodeExpiresAt != nil || !r.AdoptedAtSet {
		t.Errorf("row = %+v", r)
	}
	expect(t, "anna", f.adminSub, deleted(events.ResourcePendingSpeaker, id), changed(events.ResourceSpeaker, id))
	expect(t, "bert", f.userSub)

	// The code is consumed and the speaker no longer pending.
	checkAnswer(t, f.adopt(f.admin, id, body), 409, errcode.SpeakerNotPending)
	checkAnswer(t, f.reject(f.admin, id), 409, errcode.SpeakerNotPending)
	var list appapi.ListPendingSpeakers200JSONResponse
	resp = f.get("/pending-speakers", f.admin)
	checkAnswer(t, resp, 200, "")
	_ = json.NewDecoder(resp.Body).Decode(&list)
	if len(list.Items) != 0 {
		t.Errorf("adopted speaker still listed: %+v", list.Items)
	}
	expect(t, "anna", f.adminSub)

	// Without a room.
	id2 := f.pending(2, time.Minute, "AAAA-BBBB", time.Minute)
	resp = f.adoptPlain(f.admin, id2, adoptBody("aaaa-bbbb", "Hall", ""))
	checkAnswer(t, resp, 200, "")
	if r := f.row(id2); r.State != "adopted" || r.Room != nil {
		t.Errorf("row = %+v", r)
	}
}

// Verifies: FR-DISC-002 (rejection: state rejected, code cleared, not
// listed; a repeat is 409 speaker_not_pending), FR-APP-009 (pendingSpeaker
// deleted to administrators), NFR-PERM-001 (denials)
func TestRejectSpeakerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAdoptionFixture(t)
	id := f.pending(1, time.Minute, "7KQ2-M9XD", 5*time.Minute)
	checkAnswer(t, f.reject(f.user, id), 403, errcode.Forbidden)
	checkAnswer(t, f.reject(device{}, id), 401, errcode.Unauthenticated)
	if r := f.row(id); r.State != "pending" {
		t.Fatalf("denied rejection changed the speaker: %+v", r)
	}
	resp := f.reject(f.admin, id)
	checkAnswer(t, resp, 204, "")
	if r := f.row(id); r.State != "rejected" || r.HasCode || r.CodeExpiresAt != nil {
		t.Errorf("row = %+v", r)
	}
	expect(t, "anna", f.adminSub, deleted(events.ResourcePendingSpeaker, id))
	expect(t, "bert", f.userSub)
	checkAnswer(t, f.reject(f.admin, id), 409, errcode.SpeakerNotPending)
	checkAnswer(t, f.adopt(f.admin, id, adoptBody("7KQ2-M9XD", "Kitchen", "")), 409, errcode.SpeakerNotPending)
	expect(t, "anna", f.adminSub)
}
