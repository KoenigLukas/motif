//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// Room operations against real PostgreSQL through the real HTTP stack, with
// every request and response validated against app-api.yaml (f.send, f.get);
// f.plain skips the validation where a case sends what the contract refuses
// or the answer is an injected failure.

type roomJSON struct {
	ID          string
	Name        string
	Description *string
	Symbol      *string
	FloorID     *string
	Place       *placeJSON
	Members     []struct {
		ID, Name string
		Online   bool
	}
	HasPlan  bool
	Playback struct{ State string }
	Rights   struct{ Use, Manage bool }
}

func decodeRoom(t *testing.T, resp *http.Response, status int) roomJSON {
	t.Helper()
	checkAnswer(t, resp, status, "")
	var r roomJSON
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *speakerFixture) rooms(d device) []roomJSON {
	f.t.Helper()
	resp := f.get("/rooms", d)
	checkAnswer(f.t, resp, 200, "")
	var l struct{ Items []roomJSON }
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		f.t.Fatal(err)
	}
	return l.Items
}

func roomNames(l []roomJSON) []string {
	out := []string{}
	for _, r := range l {
		out = append(out, r.Name)
	}
	return out
}

func (f *speakerFixture) roomCount(name string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM rooms WHERE name = $1`, name).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// Verifies: FR-ROOM-001 (administrator creates a room, it appears in the
// list; a standard user with Manage on another room is refused), DR-ROOM-001
// (trimming, 1 to 100 characters, 1000-character description, unique names
// case-insensitively), IR-ROOM-001 (one representation, Location),
// IR-ROOM-002 (400, 401, 403, 409), NFR-PERM-001 (denials). DR-ROOM-001
// (an optional symbol from the fixed set; omitted or null stores none)
func TestCreateRoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	existing := d.room("Office")
	d.roomGrant(f.bertID, existing, true)
	received(f.adminSub)

	resp := f.send("POST", "/rooms", `{"name":"  Patio  ","description":"Terrace"}`, f.admin)
	if resp.StatusCode == 201 && !strings.HasPrefix(resp.Header.Get("Location"), "/api/v1/rooms/") {
		t.Errorf("Location = %q", resp.Header.Get("Location"))
	}
	patio := decodeRoom(t, resp, 201)
	if patio.Name != "Patio" || patio.Description == nil || *patio.Description != "Terrace" || len(patio.Members) != 0 ||
		patio.HasPlan || patio.Playback.State != "idle" || !patio.Rights.Use || !patio.Rights.Manage {
		t.Errorf("created = %+v", patio)
	}
	if got := roomNames(f.rooms(f.admin)); !slices.Equal(got, []string{"Office", "Patio"}) {
		t.Errorf("admin list = %v", got)
	}
	expect(t, "anna", f.adminSub, change{events.TypeResourceChanged, events.ResourceRoom, mustUUID(t, patio.ID)})
	expect(t, "bert", f.bertSub)

	// The symbol: stored when given, none when omitted (Patio) or null; a
	// value outside the set is refused and stores no room.
	if patio.Symbol != nil {
		t.Errorf("omitted symbol stored %q", *patio.Symbol)
	}
	if r := decodeRoom(t, f.send("POST", "/rooms", `{"name":"Kitchen","symbol":"cooking_pot"}`, f.admin), 201); r.Symbol == nil || *r.Symbol != "cooking_pot" {
		t.Errorf("created with a symbol = %+v", r)
	}
	if r := decodeRoom(t, f.send("POST", "/rooms", `{"name":"Attic","symbol":null}`, f.admin), 201); r.Symbol != nil {
		t.Errorf("null symbol stored %q", *r.Symbol)
	}
	checkFields(t, f.plain("POST", "/rooms", `{"name":"Garage","symbol":"rocket"}`, f.admin), []fieldJSON{{"/symbol", ProblemUnknownValue}})
	if f.roomCount("Garage") != 0 {
		t.Error("a refused symbol stored a room")
	}

	// Name limits.
	decodeRoom(t, f.send("POST", "/rooms", `{"name":"Den","description":"`+repeat("x", 1000)+`"}`, f.admin), 201)
	checkFields(t, f.plain("POST", "/rooms", `{"name":"`+repeat("n", 101)+`"}`, f.admin), []fieldJSON{{"/name", ProblemTooLong}})
	checkFields(t, f.plain("POST", "/rooms", `{"name":"    "}`, f.admin), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("POST", "/rooms", `{"name":"Hall","description":"`+repeat("x", 1001)+`"}`, f.admin), []fieldJSON{{"/description", ProblemTooLong}})
	checkAnswer(t, f.plain("POST", "/rooms", `{"name":"Hall","id":"x"}`, f.admin), 400, errcode.ValidationFailed)
	if f.roomCount("Hall") != 0 {
		t.Error("a refused creation stored a room")
	}
	// Duplicate names, case-insensitively.
	checkAnswer(t, f.send("POST", "/rooms", `{"name":"PATIO"}`, f.admin), 409, errcode.NameTaken)

	// Denials: a standard user with Manage on another room, and no session.
	checkAnswer(t, f.send("POST", "/rooms", `{"name":"Den2"}`, f.bert), 403, errcode.Forbidden)
	if f.roomCount("Den2") != 0 {
		t.Error("a forbidden creation stored a room")
	}
	checkAnswer(t, f.send("POST", "/rooms", `{"name":"Den3"}`, device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-PERM-004 (a list holds only rooms within Use, ordered by
// name; a hidden or unknown room is 404, the same as a missing one),
// FR-ROOM-004 (members with online state, other rooms' speakers absent),
// IR-ROOM-001, IR-ROOM-002 (400 on a malformed ID, 401), NFR-PERM-001
func TestListAndGetRoomsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	patio := d.room("Patio")
	office := d.room("office") // lower case: ordering ignores case
	hidden := d.room("Cellar")
	deck := d.speaker("Deck", "adopted", patio)
	grill := d.speaker("Grill", "adopted", patio)
	d.speaker("Hall", "adopted", office)
	d.speaker("Pending", "pending", pgtype.UUID{})
	d.roomGrant(f.bertID, patio, false)
	d.roomGrant(f.caraID, patio, true)
	d.roomGrant(f.caraID, office, false)
	d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 400, 300, now())`, patio)
	f.app.liveness.Beat(store.UUIDOf(deck), netip.MustParseAddr("192.0.2.10"), true)
	_ = grill

	if got := roomNames(f.rooms(f.admin)); !slices.Equal(got, []string{"Cellar", "office", "Patio"}) {
		t.Errorf("admin list = %v", got)
	}
	if got := roomNames(f.rooms(f.bert)); !slices.Equal(got, []string{"Patio"}) {
		t.Errorf("bert list = %v", got)
	}
	caraRooms := f.rooms(f.cara)
	if got := roomNames(caraRooms); !slices.Equal(got, []string{"office", "Patio"}) {
		t.Errorf("cara list = %v", got)
	}
	// BUG-005 (A4 minor): the list reads the rights of all rooms in one query,
	// with the same answer as getRoom: Use only on office, Manage on Patio.
	if len(caraRooms) == 2 && (caraRooms[0].Rights != struct{ Use, Manage bool }{true, false} || caraRooms[1].Rights != struct{ Use, Manage bool }{true, true}) {
		t.Errorf("cara list rights = %+v, %+v", caraRooms[0].Rights, caraRooms[1].Rights)
	}
	if l := f.rooms(f.admin); len(l) != 3 || !l[0].Rights.Manage || !l[2].Rights.Use {
		t.Errorf("admin list rights = %+v", l)
	}
	if got := f.rooms(f.erin); len(got) != 0 {
		t.Errorf("erin list = %v", got)
	}
	checkAnswer(t, f.get("/rooms", device{}), 401, errcode.Unauthenticated)

	// Verifies: FR-ROOM-004 (Use shows all members, online and Offline; not
	// another room's speakers).
	r := decodeRoom(t, f.get("/rooms/"+patio.String(), f.bert), 200)
	if r.Name != "Patio" || !r.HasPlan || r.Rights.Manage || !r.Rights.Use || len(r.Members) != 2 {
		t.Fatalf("bert reads %+v", r)
	}
	if r.Members[0].Name != "Deck" || !r.Members[0].Online || r.Members[1].Name != "Grill" || r.Members[1].Online {
		t.Errorf("members = %+v", r.Members)
	}
	if r := decodeRoom(t, f.get("/rooms/"+patio.String(), f.cara), 200); !r.Rights.Manage {
		t.Errorf("cara rights = %+v", r.Rights)
	}
	if r := decodeRoom(t, f.get("/rooms/"+office.String(), f.admin), 200); len(r.Members) != 1 || r.Members[0].Name != "Hall" {
		t.Errorf("office = %+v", r)
	}

	// Hidden, unknown and malformed.
	checkAnswer(t, f.get("/rooms/"+hidden.String(), f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.get("/rooms/"+office.String(), f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.get("/rooms/"+unknownUserID, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("GET", "/rooms/abc", "", f.admin), 400, errcode.InvalidRequest)
	checkAnswer(t, f.get("/rooms/"+patio.String(), device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-ROOM-002 (Manage changes a room, Use does not; a refused
// change leaves the room unchanged; name taken is 409), IR-ROOM-001 (omitted
// members unchanged, null or empty description clears it, the answer is the
// stored room), DR-ROOM-001, IR-ROOM-002 (404 before 403, 400, 401, 409),
// FR-PERM-004, NFR-PERM-001. FR-ROOM-002 and DR-ROOM-001 for the symbol (set,
// kept when omitted, cleared by null, an unknown value refused, Manage needed,
// a symbol-only change re-read like a rename)
func TestUpdateRoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	patio := d.room("Patio")
	office := d.room("Office")
	d.exec(`UPDATE rooms SET description = 'Upstairs' WHERE id = $1`, office)
	deck := d.speaker("Deck", "adopted", office)
	d.roomGrant(f.bertID, patio, false)
	d.roomGrant(f.bertID, office, true)
	d.roomGrant(f.caraID, office, false)
	hidden := d.room("Cellar")
	pp, op := "/rooms/"+patio.String(), "/rooms/"+office.String()
	stored := func(id pgtype.UUID) (name string, desc *string) {
		t.Helper()
		if err := f.pool.QueryRow(t.Context(), `SELECT name, description FROM rooms WHERE id = $1`, id).Scan(&name, &desc); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Use without Manage: 403, unchanged. No Use: 404 before 403.
	checkAnswer(t, f.send("PATCH", pp, `{"name":"Garden"}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("PATCH", op, `{"name":"Study"}`, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("PATCH", "/rooms/"+hidden.String(), `{"name":"X"}`, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("PATCH", "/rooms/"+unknownUserID, `{"name":"X"}`, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.send("PATCH", op, `{"name":"Study"}`, device{}), 401, errcode.Unauthenticated)
	if n, _ := stored(patio); n != "Patio" {
		t.Errorf("a forbidden rename changed the room to %q", n)
	}
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)

	// A Manage holder changes the description; the name stays.
	r := decodeRoom(t, f.send("PATCH", op, `{"description":"Top floor"}`, f.bert), 200)
	if r.Name != "Office" || r.Description == nil || *r.Description != "Top floor" || !r.Rights.Manage || len(r.Members) != 1 {
		t.Errorf("updated = %+v", r)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceRoom, office))
	expect(t, "bert", f.bertSub, changed(events.ResourceRoom, office))
	expect(t, "cara", f.caraSub, changed(events.ResourceRoom, office))
	expect(t, "erin", f.erinSub)

	// A rename keeps the description, the answer equals the list entry, and
	// the member speakers' audiences re-read the speaker (room name).
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	r = decodeRoom(t, f.send("PATCH", op, `{"name":"  Study "}`, f.admin), 200)
	if r.Name != "Study" || r.Description == nil || *r.Description != "Top floor" {
		t.Errorf("renamed = %+v", r)
	}
	var listed roomJSON
	for _, x := range f.rooms(f.admin) {
		if x.ID == r.ID {
			listed = x
		}
	}
	if a, b := mustJSON(t, listed), mustJSON(t, r); a != b {
		t.Errorf("list entry %s differs from update answer %s", a, b)
	}
	expectUnordered(t, "anna", f.adminSub, changed(events.ResourceRoom, office), changed(events.ResourceSpeaker, deck))
	expectUnordered(t, "bert", f.bertSub, changed(events.ResourceRoom, office), changed(events.ResourceSpeaker, deck))

	// The symbol. A symbol-only change gives the room's audience `room`
	// changed, as a rename does; the speaker reference shows no symbol, so no
	// speaker event.
	storedSymbol := func() (sym *string) {
		t.Helper()
		if err := f.pool.QueryRow(t.Context(), `SELECT symbol FROM rooms WHERE id = $1`, office).Scan(&sym); err != nil {
			t.Fatal(err)
		}
		return
	}
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)
	if r = decodeRoom(t, f.send("PATCH", op, `{"symbol":"desk"}`, f.bert), 200); r.Symbol == nil || *r.Symbol != "desk" || r.Name != "Study" {
		t.Errorf("symbol set = %+v", r)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceRoom, office))
	expect(t, "bert", f.bertSub, changed(events.ResourceRoom, office))
	expect(t, "cara", f.caraSub, changed(events.ResourceRoom, office))
	expect(t, "erin", f.erinSub)
	if r = decodeRoom(t, f.send("PATCH", op, `{"description":"Desks"}`, f.admin), 200); r.Symbol == nil || *r.Symbol != "desk" {
		t.Errorf("an omitted symbol changed: %+v", r)
	}
	checkFields(t, f.plain("PATCH", op, `{"symbol":"rocket"}`, f.admin), []fieldJSON{{"/symbol", ProblemUnknownValue}})
	checkAnswer(t, f.send("PATCH", op, `{"symbol":"bed"}`, f.cara), 403, errcode.Forbidden)
	if sym := storedSymbol(); sym == nil || *sym != "desk" {
		t.Errorf("refused symbol changes left %v", sym)
	}
	if r = decodeRoom(t, f.send("PATCH", op, `{"symbol":null}`, f.admin), 200); r.Symbol != nil || storedSymbol() != nil {
		t.Errorf("null kept the symbol: %+v", r)
	}

	// Null and empty clear the description.
	if r = decodeRoom(t, f.send("PATCH", op, `{"description":null}`, f.admin), 200); r.Description != nil {
		t.Errorf("null kept %v", *r.Description)
	}
	d.exec(`UPDATE rooms SET description = 'again' WHERE id = $1`, office)
	if r = decodeRoom(t, f.send("PATCH", op, `{"description":""}`, f.admin), 200); r.Description != nil {
		t.Errorf("empty kept %v", *r.Description)
	}

	// Refused changes leave the room as it was.
	received(f.adminSub)
	checkFields(t, f.plain("PATCH", op, `{"name":""}`, f.admin), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("PATCH", op, `{"name":"`+repeat("n", 101)+`"}`, f.admin), []fieldJSON{{"/name", ProblemTooLong}})
	checkFields(t, f.plain("PATCH", op, `{"description":"`+repeat("x", 1001)+`"}`, f.admin), []fieldJSON{{"/description", ProblemTooLong}})
	checkAnswer(t, f.send("PATCH", op, `{"name":"patio"}`, f.admin), 409, errcode.NameTaken)
	checkAnswer(t, f.plain("PATCH", op, `{"id":"x"}`, f.admin), 400, errcode.ValidationFailed)
	checkAnswer(t, f.plain("PATCH", op, `{}`, f.admin), 400, errcode.ValidationFailed)
	checkAnswer(t, f.plain("PATCH", "/rooms/abc", `{"name":"Q"}`, f.admin), 400, errcode.InvalidRequest)
	if n, desc := stored(office); n != "Study" || desc != nil {
		t.Errorf("refused requests changed the room: %q %v", n, desc)
	}
	expect(t, "anna", f.adminSub)
}

// Verifies: FR-ROOM-003 (deleting removes the room and its grants, clears
// its speakers' room, keeps them adopted with their group memberships and
// direct grants), FR-PERM-004 and FR-ROOM-002's rights split (404 hidden,
// 403 Use only), FR-ROOM-006 (the data a confirmation needs: members are in
// the room read), IR-ROOM-002, NFR-PERM-001. FR-ROOM-009 (stop the room's
// session first) waits for A5: no session can exist yet.
func TestDeleteRoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	patio := d.room("Patio")
	other := d.room("Other")
	deck := d.speaker("Deck", "adopted", patio)
	grill := d.speaker("Grill", "adopted", patio)
	d.speaker("Hall", "adopted", other)
	group := d.speakerGroup("Barbecue", grill)
	d.roomGrant(f.bertID, patio, true)  // Manage: may delete
	d.roomGrant(f.caraID, patio, false) // Use only
	d.speakerGrant(f.caraID, deck, false)
	d.roomGrant(f.erinID, other, false)
	d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 400, 300, now())`, patio)
	d.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y) VALUES ($1, $2, 10, 10)`, deck, patio)
	path := "/rooms/" + patio.String()

	// Denials leave everything in place.
	checkAnswer(t, f.send("DELETE", path, "", f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", path, "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", path, "", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("DELETE", "/rooms/"+unknownUserID, "", f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("DELETE", "/rooms/abc", "", f.admin), 400, errcode.InvalidRequest)
	if f.roomCount("Patio") != 1 || f.tableCount("room_grants") != 3 {
		t.Fatal("a refused deletion changed data")
	}
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)

	resp := f.send("DELETE", path, "", f.bert)
	checkAnswer(t, resp, 200, "")
	var res struct{ StoppedSession *json.RawMessage }
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil || res.StoppedSession != nil {
		t.Errorf("result = %+v, %v", res, err)
	}
	if f.roomCount("Patio") != 0 || f.tableCount("room_plans") != 0 || f.tableCount("speaker_positions") != 0 {
		t.Error("room, plan or positions remain")
	}
	if f.tableCount("room_grants") != 1 {
		t.Errorf("room grants left = %d, want the other room's one", f.tableCount("room_grants"))
	}
	for _, sp := range []pgtype.UUID{deck, grill} {
		var state string
		var room *string
		if err := f.pool.QueryRow(t.Context(), `SELECT adoption_state, room_id::text FROM speakers WHERE id = $1`, sp).Scan(&state, &room); err != nil {
			t.Fatal(err)
		}
		if state != "adopted" || room != nil {
			t.Errorf("speaker %s: %s, room %v", sp, state, room)
		}
	}
	var members int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM speaker_group_members WHERE group_id = $1`, group).Scan(&members); err != nil || members != 1 {
		t.Errorf("group members = %d, %v", members, err)
	}
	// Cara keeps Use on Deck through the direct grant only.
	if got := names(f.list(f.cara)); !slices.Equal(got, []string{"Deck"}) {
		t.Errorf("cara lists %v", got)
	}
	checkAnswer(t, f.get(path, f.admin), 404, errcode.NotFound)

	// Events: the room delete goes to the former holders and administrators;
	// the former members' speaker change to their former audiences.
	for name, sub := range map[string]*events.Subscription{"anna": f.adminSub, "bert": f.bertSub} {
		expectUnordered(t, name, sub, deleted(events.ResourceRoom, patio), changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, grill))
	}
	expectUnordered(t, "cara", f.caraSub, deleted(events.ResourceRoom, patio), changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, grill))
	expect(t, "erin (other room)", f.erinSub)
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
