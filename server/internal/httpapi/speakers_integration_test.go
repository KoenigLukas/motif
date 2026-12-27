//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// speakerFixture has an administrator and four standard users on one
// database; grants, rooms and groups are created by SQL (A4 adds their
// operations).
type speakerFixture struct {
	*authFixture
	rdb                                 *rightsDB
	admin, bert, cara, dora, erin       device
	bertID, caraID, doraID, erinID      pgtype.UUID
	adminID                             pgtype.UUID
	adminSub, bertSub, caraSub, erinSub *events.Subscription
}

func newSpeakerFixture(t *testing.T) *speakerFixture {
	t.Helper()
	f := &speakerFixture{authFixture: newAuthFixture(t, auth.HasherOptions{})}
	f.rdb = &rightsDB{t: t, pool: f.pool}
	f.adminID = f.knownAccount("anna", "anna password", true)
	f.bertID = f.knownAccount("bert", "bert password", false)
	f.caraID = f.knownAccount("cara", "cara password", false)
	f.doraID = f.knownAccount("dora", "dora password", false)
	f.erinID = f.knownAccount("erin", "erin password", false)
	f.admin, _ = f.signIn("anna", "anna password", "")
	f.bert, _ = f.signIn("bert", "bert password", "")
	f.cara, _ = f.signIn("cara", "cara password", "")
	f.dora, _ = f.signIn("dora", "dora password", "")
	f.erin, _ = f.signIn("erin", "erin password", "")
	f.adminSub = f.watchDevice(f.adminID, f.admin, true)
	f.bertSub = f.watchDevice(f.bertID, f.bert, false)
	f.caraSub = f.watchDevice(f.caraID, f.cara, false)
	f.erinSub = f.watchDevice(f.erinID, f.erin, false)
	return f
}

// plain sends without response validation: kin-openapi does not enforce
// `const`, so a roomAssignment "none" or "hidden" matches two oneOf
// branches (see adoptPlain).
func (f *speakerFixture) plain(method, path, body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, newClient(f.t, f.srv, ""), method, f.srv.URL+"/api/v1"+path, body, stateChanging(access(d.access)))
}

type speakerJSON struct {
	ID               string
	Name             string
	Description      *string
	Online           bool
	LastHeartbeatAt  *string
	IdentityConflict *struct {
		At      time.Time
		Address string
	}
	SavedVolume    int
	RoomAssignment struct {
		State string
		Room  *struct{ ID, Name string }
	}
	Playback struct{ State string }
	Rights   struct{ Use, Manage bool }
}

func decodeSpeaker(t *testing.T, resp *http.Response) speakerJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var s speakerJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *speakerFixture) list(d device) []speakerJSON {
	f.t.Helper()
	resp := f.plain("GET", "/speakers", "", d)
	checkAnswer(f.t, resp, 200, "")
	var l struct{ Items []speakerJSON }
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		f.t.Fatal(err)
	}
	return l.Items
}

func names(l []speakerJSON) []string {
	out := []string{}
	for _, s := range l {
		out = append(out, s.Name)
	}
	return out
}

// Verifies: FR-PERM-004 (a list holds only the speakers within Use, from
// direct, room, speaker-group and administrator paths, ordered by name),
// FR-DISC-005, FR-DISC-007 (online and Offline speakers are listed; online
// comes from the tracker, the heartbeat time only for administrators),
// FR-SPKR-001 (room as the caller may see it), IR-SPKR-001
func TestListAndGetSpeakersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	room := d.room("Ground floor")
	alpha := d.speaker("alpha", "adopted", room) // lower case: ordering ignores case
	beta := d.speaker("Beta", "adopted", room)
	gamma := d.speaker("Gamma", "adopted", pgtype.UUID{})
	d.speaker("Delta", "adopted", pgtype.UUID{})
	d.speaker("Pending one", "pending", pgtype.UUID{})
	d.speakerGrant(f.bertID, alpha, false)
	d.roomGrant(f.caraID, room, false)
	d.speakerGroupGrant(f.doraID, d.speakerGroup("Upstairs", gamma), false)
	d.exec(`UPDATE speakers SET last_heartbeat_at = '2030-01-02T03:04:05Z' WHERE id = $1`, alpha)

	f.app.liveness.Beat(store.UUIDOf(alpha), netip.MustParseAddr("192.0.2.10"), true)

	if got := names(f.list(f.admin)); !slices.Equal(got, []string{"alpha", "Beta", "Delta", "Gamma"}) {
		t.Errorf("admin list = %v", got)
	}
	if got := names(f.list(f.bert)); !slices.Equal(got, []string{"alpha"}) {
		t.Errorf("direct grant list = %v", got)
	}
	if got := names(f.list(f.cara)); !slices.Equal(got, []string{"alpha", "Beta"}) {
		t.Errorf("room grant list = %v", got)
	}
	if got := names(f.list(f.dora)); !slices.Equal(got, []string{"Gamma"}) {
		t.Errorf("group grant list = %v", got)
	}
	if got := f.list(f.erin); len(got) != 0 {
		t.Errorf("no grant list = %v", got)
	}
	checkAnswer(t, f.get("/speakers", device{}), 401, errcode.Unauthenticated)

	// Online state from the tracker; heartbeat time for administrators only.
	adm := f.list(f.admin)
	if !adm[0].Online || adm[1].Online || adm[0].LastHeartbeatAt == nil || *adm[0].LastHeartbeatAt != "2030-01-02T03:04:05Z" {
		t.Errorf("admin view = %+v", adm[:2])
	}
	if s := f.list(f.bert)[0]; !s.Online || s.LastHeartbeatAt != nil {
		t.Errorf("bert sees online=%v heartbeat=%v", s.Online, s.LastHeartbeatAt)
	}
	f.clock.Advance(2 * time.Minute)
	if s := f.list(f.bert)[0]; s.Online {
		t.Error("speaker still online after the timeout")
	}

	// The latest conflicting identity claim: for administrators only, while
	// younger than 7 days (FR-DISC-003, FR-SPKR-001, D-227).
	claim := f.clock.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	d.exec(`UPDATE speakers SET identity_conflict_at = $2, identity_conflict_address = '192.0.2.99' WHERE id = $1`, alpha, claim)
	d.exec(`UPDATE speakers SET identity_conflict_at = $2, identity_conflict_address = '192.0.2.98' WHERE id = $1`, beta, f.clock.Now().Add(-7*24*time.Hour))
	adm = f.list(f.admin)
	if c := adm[0].IdentityConflict; c == nil || !c.At.Equal(claim) || c.Address != "192.0.2.99" {
		t.Errorf("admin sees identity conflict %+v, want %s from 192.0.2.99", c, claim)
	}
	if c := adm[1].IdentityConflict; c != nil {
		t.Errorf("admin sees a 7-day-old identity conflict %+v", c)
	}
	if s := f.list(f.bert)[0]; s.IdentityConflict != nil {
		t.Errorf("a user with Use sees identity conflict %+v", s.IdentityConflict)
	}
	if s := decodeSpeaker(t, f.plain("GET", "/speakers/"+alpha.String(), "", f.admin)); s.IdentityConflict == nil {
		t.Error("getSpeaker hides the identity conflict from an administrator")
	}
	checkAnswer(t, f.get("/speakers/"+alpha.String(), f.admin), 200, "")

	// Room assignment: assigned with Use on the room, hidden without it,
	// none without a room; rights; playback idle.
	if s := f.list(f.cara)[0]; s.RoomAssignment.State != "assigned" || s.RoomAssignment.Room == nil ||
		s.RoomAssignment.Room.Name != "Ground floor" || !s.Rights.Use || s.Rights.Manage || s.Playback.State != "idle" {
		t.Errorf("cara sees %+v", s)
	}
	if s := f.list(f.bert)[0]; s.RoomAssignment.State != "hidden" || s.RoomAssignment.Room != nil {
		t.Errorf("bert sees room %+v", s.RoomAssignment)
	}
	if s := f.list(f.dora)[0]; s.RoomAssignment.State != "none" {
		t.Errorf("dora sees room %+v", s.RoomAssignment)
	}
	if s := f.list(f.admin)[0]; !s.Rights.Manage {
		t.Error("administrator lacks Manage")
	}

	// getSpeaker: the same representation; no Use is 404.
	if s := decodeSpeaker(t, f.plain("GET", "/speakers/"+beta.String(), "", f.cara)); s.Name != "Beta" {
		t.Errorf("get = %+v", s)
	}
	checkAnswer(t, f.plain("GET", "/speakers/"+beta.String(), "", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.plain("GET", "/speakers/"+beta.String(), "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("GET", "/speakers/0190a8c0-0000-7000-8000-000000000999", "", f.admin), 404, errcode.NotFound)
	pend := d.speaker("Pending two", "pending", pgtype.UUID{})
	checkAnswer(t, f.plain("GET", "/speakers/"+pend.String(), "", f.admin), 404, errcode.NotFound)
	// One answer is checked against the contract.
	checkAnswer(t, f.get("/speakers/"+alpha.String(), f.cara), 200, "")
}

// reachable makes a speaker online, which a saved volume needs (FR-AUDIO-005),
// at an address that refuses the server's node call at once.
func (f *speakerFixture) reachable(id pgtype.UUID) {
	f.t.Helper()
	f.rdb.exec(`UPDATE speakers SET address = '127.0.0.1', node_api_port = 1 WHERE id = $1`, id)
	f.app.liveness.Beat(store.UUIDOf(id), netip.MustParseAddr("127.0.0.1"), true)
}

// Verifies: FR-SPKR-002 (name, description), FR-AUDIO-005 (saved volume),
// IR-SPKR-001 (omitted unchanged, description null or "" clears), DR-SPKR-001
// (409 name_taken, case-insensitive), FR-PERM-004 (Use without Manage 403,
// no Use 404), IR-SPKR-001, IR-SPKR-002 (400 validation_failed, 401, 403,
// 404 and 409 rows), NFR-PERM-001 (a refused request changes nothing)
func TestUpdateSpeakerFieldsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	sp := d.speaker("Kitchen", "adopted", pgtype.UUID{})
	d.speaker("Hall", "adopted", pgtype.UUID{})
	d.speakerGrant(f.bertID, sp, true)  // Manage
	d.speakerGrant(f.caraID, sp, false) // Use only
	path := "/speakers/" + sp.String()
	f.reachable(sp)

	s := decodeSpeaker(t, f.plain("PATCH", path, `{"name":"  Kitchen 2  ","description":"Next to the door","savedVolume":40}`, f.bert))
	if s.Name != "Kitchen 2" || s.Description == nil || *s.Description != "Next to the door" || s.SavedVolume != 40 || !s.Rights.Manage {
		t.Errorf("updated = %+v", s)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeaker, sp))
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeaker, sp))
	expect(t, "cara", f.caraSub, changed(events.ResourceSpeaker, sp))
	expect(t, "erin", f.erinSub)

	// Omitted members stay.
	s = decodeSpeaker(t, f.plain("PATCH", path, `{"savedVolume":0}`, f.bert))
	if s.Name != "Kitchen 2" || s.Description == nil || s.SavedVolume != 0 {
		t.Errorf("after volume = %+v", s)
	}
	// Clearing: null, then "".
	for _, body := range []string{`{"description":null}`, `{"description":""}`} {
		decodeSpeaker(t, f.plain("PATCH", path, `{"description":"x"}`, f.bert))
		if s = decodeSpeaker(t, f.plain("PATCH", path, body, f.bert)); s.Description != nil {
			t.Errorf("%s left description %q", body, *s.Description)
		}
	}
	var stored *string
	if err := f.pool.QueryRow(t.Context(), `SELECT description FROM speakers WHERE id = $1`, sp).Scan(&stored); err != nil || stored != nil {
		t.Errorf("stored description = %v, %v", stored, err)
	}
	// Administrators change it too.
	decodeSpeaker(t, f.plain("PATCH", path, `{"name":"Kitchen"}`, f.admin))
	received(f.bertSub)
	received(f.caraSub)

	// Field rules and duplicates.
	checkFields(t, f.plain("PATCH", path, `{"savedVolume":101}`, f.bert), []fieldJSON{{"/savedVolume", ProblemOutOfRange}})
	checkFields(t, f.plain("PATCH", path, `{"name":"   "}`, f.bert), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("PATCH", path, `{"description":"`+repeat("x", 1001)+`"}`, f.bert), []fieldJSON{{"/description", ProblemTooLong}})
	checkAnswer(t, f.plain("PATCH", path, `{"name":"HALL","savedVolume":5}`, f.bert), 409, errcode.NameTaken)
	checkAnswer(t, f.plain("PATCH", path, `{}`, f.bert), 400, errcode.ValidationFailed)
	var name string
	var vol int
	if err := f.pool.QueryRow(t.Context(), `SELECT name, saved_volume FROM speakers WHERE id = $1`, sp).Scan(&name, &vol); err != nil || name != "Kitchen" || vol != 0 {
		t.Errorf("refused requests changed the row: %s %d %v", name, vol, err)
	}

	// Denials.
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Cara"}`, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Erin"}`, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Erin"}`, device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.plain("PATCH", "/speakers/0190a8c0-0000-7000-8000-000000000999", `{"name":"X"}`, f.admin), 404, errcode.NotFound)
	if err := f.pool.QueryRow(t.Context(), `SELECT name FROM speakers WHERE id = $1`, sp).Scan(&name); err != nil || name != "Kitchen" {
		t.Errorf("denied requests changed the name to %q", name)
	}
}

func repeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for range n {
		out = append(out, s...)
	}
	return string(out)
}

// Verifies: FR-SPKR-003 (a room change needs Manage on the speaker and on
// the old and the new room; null removes the room; an unknown room is 400
// validation_failed unknown_room, also for a room the caller cannot use), IR-SPKR-002, FR-PERM-004 (users who lose Use through
// the room change still get the event; users who gain it get it too)
func TestUpdateSpeakerRoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	old, next := d.room("Old"), d.room("New")
	sp := d.speaker("Kitchen", "adopted", old)
	d.speakerGrant(f.bertID, sp, true) // Manage on the speaker only
	d.roomGrant(f.caraID, old, false)  // Use via the old room
	d.roomGrant(f.erinID, next, false) // Use via the new room
	path := "/speakers/" + sp.String()
	body := `{"roomId":"` + next.String() + `"}`
	room := func() *string {
		var r *string
		if err := f.pool.QueryRow(t.Context(), `SELECT room_id::text FROM speakers WHERE id = $1`, sp).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	unchanged := func() {
		t.Helper()
		if r := room(); r == nil || *r != old.String() {
			t.Fatalf("refused request moved the speaker: %v", r)
		}
	}
	// A new room the caller cannot use answers like an unknown room.
	checkFields(t, f.plain("PATCH", path, body, f.bert), []fieldJSON{{"/roomId", ProblemUnknownRoom}})
	unchanged()
	// Use but not Manage on the new room, nothing on the old one.
	d.roomGrant(f.bertID, next, false)
	checkAnswer(t, f.plain("PATCH", path, body, f.bert), 403, errcode.Forbidden)
	// Manage on the new room, nothing on the old one.
	d.exec(`UPDATE room_grants SET can_manage = true WHERE room_id = $1`, next)
	checkAnswer(t, f.plain("PATCH", path, body, f.bert), 403, errcode.Forbidden)
	unchanged()
	// Manage on the old room, Use only on the new one.
	d.roomGrant(f.bertID, old, true)
	d.exec(`UPDATE room_grants SET can_manage = false WHERE room_id = $1 AND permission_set_id = (SELECT id FROM permission_sets WHERE user_id = $2)`, next, f.bertID)
	checkAnswer(t, f.plain("PATCH", path, body, f.bert), 403, errcode.Forbidden)
	unchanged()
	// Manage on both rooms, Use only on the speaker.
	d.speakerGrant(f.doraID, sp, false)
	d.roomGrant(f.doraID, old, true)
	d.roomGrant(f.doraID, next, true)
	checkAnswer(t, f.plain("PATCH", path, body, f.dora), 403, errcode.Forbidden)
	unchanged()
	d.exec(`UPDATE room_grants SET can_manage = true WHERE room_id = $1`, next)
	checkFields(t, f.plain("PATCH", path, `{"roomId":"0190a8c0-0000-7000-8000-000000000999"}`, f.admin), []fieldJSON{{"/roomId", ProblemUnknownRoom}})
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)

	s := decodeSpeaker(t, f.plain("PATCH", path, body, f.bert))
	if s.RoomAssignment.State != "assigned" || s.RoomAssignment.Room.Name != "New" || !s.Rights.Use || !s.Rights.Manage {
		t.Errorf("moved = %+v", s)
	}
	if r := room(); r == nil || *r != next.String() {
		t.Errorf("room = %v", r)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeaker, sp))
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeaker, sp))
	expect(t, "cara (lost Use)", f.caraSub, changed(events.ResourceSpeaker, sp))
	expect(t, "erin (gained Use)", f.erinSub, changed(events.ResourceSpeaker, sp))
	if got := f.list(f.cara); len(got) != 0 {
		t.Errorf("cara still lists %v", names(got))
	}
	checkAnswer(t, f.plain("GET", path, "", f.cara), 404, errcode.NotFound)

	// Removing the room: Manage on the old room only.
	s = decodeSpeaker(t, f.plain("PATCH", path, `{"roomId":null}`, f.bert)) // bert manages "New" and "Old"
	if s.RoomAssignment.State != "none" || room() != nil {
		t.Errorf("after null: %+v, room %v", s.RoomAssignment, room())
	}
	// The same room again changes no room and needs no room right.
	f.reachable(sp)
	decodeSpeaker(t, f.plain("PATCH", path, `{"roomId":null,"savedVolume":7}`, f.bert))
	d.exec(`DELETE FROM room_grants`)
	if s = decodeSpeaker(t, f.plain("PATCH", path, `{"roomId":null,"savedVolume":8}`, f.bert)); s.SavedVolume != 8 {
		t.Errorf("no-op room = %+v", s)
	}
}
