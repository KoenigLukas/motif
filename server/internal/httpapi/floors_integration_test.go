//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// Floors and the places of rooms against real PostgreSQL, as in
// rooms_integration_test.go. TestDenialsByOperation holds the denials.

type placeJSON struct{ X, Z int }

type floorJSON struct{ ID, Name string }

func (f *speakerFixture) floor(name string) string {
	f.t.Helper()
	resp := f.send("POST", "/floors", `{"name":"`+name+`"}`, f.admin)
	checkAnswer(f.t, resp, 201, "")
	var fl floorJSON
	if err := json.NewDecoder(resp.Body).Decode(&fl); err != nil {
		f.t.Fatal(err)
	}
	if want := "/api/v1/floors/" + fl.ID; resp.Header.Get("Location") != want {
		f.t.Errorf("Location = %q, want %q", resp.Header.Get("Location"), want)
	}
	return fl.ID
}

func (f *speakerFixture) floorNames(d device) string {
	f.t.Helper()
	resp := f.get("/floors", d)
	checkAnswer(f.t, resp, 200, "")
	var l struct{ Items []floorJSON }
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		f.t.Fatal(err)
	}
	out := make([]string, len(l.Items))
	for i, x := range l.Items {
		out[i] = x.Name
	}
	return strings.Join(out, ",")
}

func (f *speakerFixture) readRoom(id pgtype.UUID) roomJSON {
	f.t.Helper()
	return decodeRoom(f.t, f.get("/rooms/"+id.String(), f.admin), 200)
}

func floorOrder(ids ...string) string {
	b, _ := json.Marshal(map[string][]string{"floorIds": ids})
	return string(b)
}

// on is floor and place of a room in short: "<floor> <x>,<z>", "-" for none.
func on(r roomJSON) string {
	floor, place := "-", "-"
	if r.FloorID != nil {
		floor = *r.FloorID
	}
	if r.Place != nil {
		place = fmt.Sprintf("%d,%d", r.Place.X, r.Place.Z)
	}
	return floor + " " + place
}

// Verifies: FR-ROOM-011 (create on top, rename, order and delete; every
// signed-in user reads the floors; a name conflict and a wrong order change
// nothing), DR-ROOM-002 (trimmed names of 1 to 100 characters, unique
// regardless of case)
func TestFloorsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	if got := f.floorNames(f.bert); got != "" {
		t.Errorf("floors at first = %q", got)
	}
	checkAnswer(t, f.send("PUT", "/floors", `{"floorIds":[]}`, f.admin), 200, "")
	received(f.adminSub)
	received(f.bertSub)

	ground := f.floor("  Ground ")
	floorEvent := func(id string) change {
		return change{events.TypeResourceChanged, events.ResourceFloor, mustUUID(t, id)}
	}
	expect(t, "anna", f.adminSub, floorEvent(ground))
	expect(t, "bert", f.bertSub, floorEvent(ground))
	upstairs, attic := f.floor("Upstairs"), f.floor("Attic")
	received(f.bertSub)

	// Refused names and orders tell no one and change nothing.
	unknown := unknownUserID
	checkAnswer(t, f.send("POST", "/floors", `{"name":" UPSTAIRS "}`, f.admin), 409, errcode.NameTaken)
	checkAnswer(t, f.send("PATCH", "/floors/"+ground, `{"name":"attic"}`, f.admin), 409, errcode.NameTaken)
	checkAnswer(t, f.send("PATCH", "/floors/"+unknown, `{"name":"Cellar"}`, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", "/floors/"+unknown, "", f.admin), 404, errcode.NotFound)
	for _, tc := range []struct {
		method, path, body string
		want               []fieldJSON
	}{
		{"POST", "/floors", `{"name":"   "}`, []fieldJSON{{"/name", ProblemTooShort}}},
		{"PATCH", "/floors/" + ground, `{"name":"` + repeat("n", 101) + `"}`, []fieldJSON{{"/name", ProblemTooLong}}},
		{"PUT", "/floors", floorOrder(attic, ground), []fieldJSON{{"/floorIds", ProblemRequired}}},
		{"PUT", "/floors", floorOrder(attic, ground, upstairs, ground), []fieldJSON{{"/floorIds/3", ProblemDuplicate}}},
		{"PUT", "/floors", floorOrder(attic, ground, upstairs, unknown), []fieldJSON{{"/floorIds/3", ProblemUnknownItem}}},
		{"PUT", "/floors", floorOrder(attic, unknown, upstairs), []fieldJSON{{"/floorIds/1", ProblemUnknownItem}, {"/floorIds", ProblemRequired}}},
	} {
		checkFields(t, f.plain(tc.method, tc.path, tc.body, f.admin), tc.want)
	}
	if got := f.floorNames(f.bert); got != "Ground,Upstairs,Attic" {
		t.Errorf("floors = %s", got)
	}
	expect(t, "bert", f.bertSub)

	// Only the floors that moved are told.
	checkAnswer(t, f.send("PUT", "/floors", floorOrder(upstairs, ground, attic), f.admin), 200, "")
	expectUnordered(t, "bert", f.bertSub, floorEvent(ground), floorEvent(upstairs))
	checkAnswer(t, f.send("PATCH", "/floors/"+ground, `{"name":" GROUND "}`, f.admin), 200, "")
	expect(t, "bert", f.bertSub, floorEvent(ground))
	if got := f.floorNames(f.admin); got != "Upstairs,GROUND,Attic" {
		t.Errorf("floors after the changes = %s", got)
	}

	// A gap after a deletion: the next floor is still on top.
	checkAnswer(t, f.send("DELETE", "/floors/"+ground, "", f.admin), 204, "")
	expect(t, "bert", f.bertSub, change{events.TypeResourceDeleted, events.ResourceFloor, mustUUID(t, ground)})
	f.floor("Tower")
	if got := f.floorNames(f.erin); got != "Upstairs,Attic,Tower" {
		t.Errorf("floors after a deletion = %s", got)
	}
}

// Verifies: FR-ROOM-002 (Manage sets, changes and clears the floor, Use does
// not), FR-ROOM-011 (an unknown floor is refused; deleting a floor keeps its
// rooms), FR-ROOM-012 and DR-ROOM-002 (a room that changes its floor loses its
// place, one that is put on the same floor keeps it)
func TestFloorOfRoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	ground, upstairs := f.floor("Ground"), f.floor("Upstairs")
	bath := decodeRoom(t, f.send("POST", "/rooms", `{"name":"Bath","floorId":"`+upstairs+`"}`, f.admin), 201)
	if on(bath) != upstairs+" -" {
		t.Errorf("created on %s", on(bath))
	}
	unknown := []fieldJSON{{"/floorId", ProblemUnknownItem}}
	checkFields(t, f.send("POST", "/rooms", `{"name":"Hall","floorId":"`+unknownUserID+`"}`, f.admin), unknown)
	if f.roomCount("Hall") != 0 {
		t.Error("an unknown floor stored a room")
	}

	var id pgtype.UUID
	if err := id.Scan(bath.ID); err != nil {
		t.Fatal(err)
	}
	d.roomGrant(f.bertID, id, true)
	d.roomGrant(f.caraID, id, false)
	path := "/rooms/" + bath.ID
	patch := func(body string) string {
		t.Helper()
		return on(decodeRoom(t, f.send("PATCH", path, body, f.bert), 200))
	}
	place := func() { d.exec(`UPDATE rooms SET place_x = 120, place_z = -40 WHERE id = $1`, id) }

	place()
	checkAnswer(t, f.send("PATCH", path, `{"floorId":null}`, f.cara), 403, errcode.Forbidden)
	checkFields(t, f.send("PATCH", path, `{"floorId":"`+unknownUserID+`"}`, f.bert), unknown)
	if got := patch(`{"name":"Bathroom","floorId":"` + upstairs + `"}`); got != upstairs+" 120,-40" {
		t.Errorf("on the same floor again = %s", got)
	}
	if got := patch(`{"description":"Tiles"}`); got != upstairs+" 120,-40" {
		t.Errorf("without floorId = %s", got)
	}
	received(f.caraSub)
	if got := patch(`{"floorId":"` + ground + `"}`); got != ground+" -" {
		t.Errorf("on another floor = %s", got)
	}
	expect(t, "cara", f.caraSub, changed(events.ResourceRoom, id))
	place()
	if got := patch(`{"floorId":null}`); got != "- -" {
		t.Errorf("off its floor = %s", got)
	}
	place()
	if got := patch(`{"floorId":"` + upstairs + `"}`); got != upstairs+" -" {
		t.Errorf("back on a floor = %s", got)
	}

	// The floor goes, the room stays; its audience learns of both.
	place()
	received(f.adminSub)
	received(f.caraSub)
	received(f.erinSub)
	checkAnswer(t, f.send("DELETE", "/floors/"+upstairs, "", f.admin), 204, "")
	if got := on(f.readRoom(id)); got != "- -" {
		t.Errorf("after the deletion of its floor = %s", got)
	}
	gone := change{events.TypeResourceDeleted, events.ResourceFloor, mustUUID(t, upstairs)}
	expect(t, "anna", f.adminSub, gone, changed(events.ResourceRoom, id))
	expect(t, "cara", f.caraSub, gone, changed(events.ResourceRoom, id))
	expect(t, "erin", f.erinSub, gone)
}

// Verifies: FR-ROOM-012 (an administrator arranges the rooms of a floor and
// those without one, everyone sees it, a room that has left the floor is
// skipped and the rooms not named keep their places), DR-ROOM-002 (the range)
func TestSetRoomPlacesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	ground, upstairs := f.floor("Ground"), f.floor("Upstairs")
	kitchen, hall, bath, shed := d.room("kitchen"), d.room("Hall"), d.room("Bath"), d.room("Shed")
	d.exec(`UPDATE rooms SET floor_id = $1 WHERE id = ANY($2)`, ground, []pgtype.UUID{kitchen, hall})
	d.exec(`UPDATE rooms SET floor_id = $1 WHERE id = $2`, upstairs, bath)
	d.exec(`UPDATE rooms SET place_x = 7, place_z = 8 WHERE id = $1`, bath) // on its own: a change of the floor clears it
	d.roomGrant(f.bertID, kitchen, false)
	at := func(room pgtype.UUID, place string) string {
		return `{"roomId":"` + room.String() + `","place":` + place + `}`
	}
	body := func(floor string, places ...string) string {
		return `{"floorId":` + floor + `,"places":[` + strings.Join(places, ",") + `]}`
	}
	arrange := func(floor string, places ...string) []string {
		t.Helper()
		resp := f.send("PATCH", "/house/places", body(floor, places...), f.admin)
		checkAnswer(t, resp, 200, "")
		var l struct{ Items []roomJSON }
		if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, r := range l.Items {
			_, place, _ := strings.Cut(on(r), " ")
			out = append(out, r.Name+" "+place)
		}
		return out
	}
	onGround := `"` + ground + `"`
	received(f.adminSub)
	received(f.bertSub)

	// Bath stands upstairs: skipped, and its audience hears nothing. Hall and
	// the kitchen may overlap.
	if got := arrange(onGround, at(kitchen, `{"x":-10000,"z":10000}`), at(bath, `{"x":1,"z":1}`), at(hall, `{"x":-10000,"z":10000}`)); !slices.Equal(got, []string{"Hall -10000,10000", "kitchen -10000,10000"}) {
		t.Errorf("arranged = %v", got)
	}
	expectUnordered(t, "anna", f.adminSub, changed(events.ResourceRoom, kitchen), changed(events.ResourceRoom, hall))
	expect(t, "bert", f.bertSub, changed(events.ResourceRoom, kitchen))
	if got := on(f.readRoom(bath)); got != upstairs+" 7,8" {
		t.Errorf("skipped room = %s", got)
	}
	if got := f.rooms(f.bert); len(got) != 1 || on(got[0]) != ground+" -10000,10000" {
		t.Errorf("bert sees %+v", got)
	}

	// Null gives one room back; the other keeps its place.
	if got := arrange(onGround, at(hall, `null`)); !slices.Equal(got, []string{"Hall -", "kitchen -10000,10000"}) {
		t.Errorf("given back = %v", got)
	}
	if got := arrange(`null`, at(shed, `{"x":0,"z":0}`), at(hall, `{"x":5,"z":5}`)); !slices.Equal(got, []string{"Shed 0,0"}) {
		t.Errorf("without a floor = %v", got)
	}
	received(f.adminSub)
	if got := arrange(onGround, at(bath, `null`)); !slices.Equal(got, []string{"Hall -", "kitchen -10000,10000"}) {
		t.Errorf("only a skipped room = %v", got)
	}

	// All or none.
	nobody := pgtype.UUID{Bytes: mustUUID(t, unknownUserID), Valid: true}
	ok := at(kitchen, `{"x":1,"z":1}`)
	for _, tc := range []struct {
		body string
		want []fieldJSON
	}{
		{body(`"`+unknownUserID+`"`, ok), []fieldJSON{{"/floorId", ProblemUnknownItem}}},
		{body(onGround, ok, at(nobody, `null`)), []fieldJSON{{"/places/1/roomId", ProblemUnknownRoom}}},
		{body(onGround, ok, at(hall, `null`), ok), []fieldJSON{{"/places/2/roomId", ProblemDuplicate}}},
		{body(onGround, ok, at(hall, `{"x":10001,"z":-10001}`)), []fieldJSON{{"/places/1/place/x", ProblemOutOfRange}, {"/places/1/place/z", ProblemOutOfRange}}},
		{body(onGround), []fieldJSON{{"/places", ProblemTooShort}}},
		{body(onGround, `{"roomId":"`+hall.String()+`"}`), []fieldJSON{{"/places/0/place", ProblemRequired}}},
	} {
		checkFields(t, f.plain("PATCH", "/house/places", tc.body, f.admin), tc.want)
	}
	if got := on(f.readRoom(kitchen)); got != ground+" -10000,10000" {
		t.Errorf("refused changes moved the kitchen to %s", got)
	}
	expect(t, "anna", f.adminSub)
}

// racing sends the requests at once and returns the status of each; a server
// error fails the test.
func (f *speakerFixture) racing(client *http.Client, calls [][3]string) []int {
	f.t.Helper()
	start := make(chan struct{})
	status := make([]int, len(calls))
	var wg sync.WaitGroup
	for i, c := range calls {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(f.t.Context(), c[0], f.srv.URL+"/api/v1"+c[1], strings.NewReader(c[2]))
			if err != nil {
				f.t.Error(err)
				return
			}
			for k, v := range stateChanging(access(f.admin.access)) {
				req.Header.Set(k, v)
			}
			<-start
			resp, err := client.Do(req)
			if err != nil {
				f.t.Error(err)
				return
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if status[i] = resp.StatusCode; status[i] >= 500 {
				f.t.Errorf("%s %s = %d %s", c[0], c[1], status[i], b)
			}
		})
	}
	close(start)
	wg.Wait()
	return status
}

// Verifies: FR-ROOM-011 (an order names every floor or changes nothing, also
// while floors are added and renamed), DR-ROOM-002 (no two floors on one
// position or name)
func TestFloorCreationsRaceAnOrderWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	client := newClient(t, f.srv, "")
	for round := range 10 {
		f.rdb.exec(`DELETE FROM floors`)
		a, b := f.floor("A"), f.floor("B")
		status := f.racing(client, [][3]string{
			{"POST", "/floors", `{"name":"C"}`},
			{"PUT", "/floors", floorOrder(b, a)},
			{"POST", "/floors", `{"name":"D"}`},
			{"PATCH", "/floors/" + a, `{"name":"b"}`},
		})
		if status[0] != 201 || status[2] != 201 || status[3] != 409 {
			t.Fatalf("round %d: answers = %v", round, status)
		}
		want := "A,B," // the order came too late
		if status[1] == 200 {
			want = "B,A,"
		}
		if got := f.floorNames(f.admin); got != want+"C,D" && got != want+"D,C" {
			t.Errorf("round %d: order %d, floors = %s", round, status[1], got)
		}
	}
}

// Verifies: FR-ROOM-011 and FR-ROOM-012 (a floor deleted while rooms join,
// leave and are arranged on it leaves no room on it and answers no server
// error)
func TestFloorDeletionRacesItsRoomsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	client := newClient(t, f.srv, "")
	one, two := f.rdb.room("One"), f.rdb.room("Two")
	stays := f.floor("Stays")
	for round := range 20 {
		goes := f.floor("Goes")
		f.rdb.exec(`UPDATE rooms SET floor_id = CASE WHEN id = $1 THEN $2::uuid ELSE $3::uuid END`, one, goes, stays)
		status := f.racing(client, [][3]string{
			{"DELETE", "/floors/" + goes, ""},
			{"PATCH", "/rooms/" + one.String(), `{"floorId":"` + stays + `"}`},
			{"PATCH", "/rooms/" + two.String(), `{"floorId":"` + goes + `"}`},
			{"PATCH", "/house/places", `{"floorId":"` + goes + `","places":[{"roomId":"` + two.String() + `","place":{"x":1,"z":1}},{"roomId":"` + one.String() + `","place":{"x":2,"z":2}}]}`},
		})
		if status[0] != 204 || status[1] != 200 {
			t.Errorf("round %d: answers = %v", round, status)
		}
		if got := on(f.readRoom(one)); got != stays+" -" {
			t.Errorf("round %d: room one = %s", round, got)
		}
		want := stays + " -" // the floor was gone already
		if status[2] == 200 {
			want = "- -"
		}
		if got := on(f.readRoom(two)); got != want {
			t.Errorf("round %d: room two = %s, want %s", round, got, want)
		}
	}
}
