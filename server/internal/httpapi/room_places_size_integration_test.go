//go:build integration

package httpapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
)

// New sizes through setRoomPlaces against real PostgreSQL, as in
// floors_integration_test.go.

func placeWithSize(room pgtype.UUID, place string, width, height int) string {
	return fmt.Sprintf(`{"roomId":"%s","place":%s,"size":{"width":%d,"height":%d}}`, room.String(), place, width, height)
}

func placesBody(places ...string) string {
	return `{"floorId":null,"places":[` + strings.Join(places, ",") + `]}`
}

// planOf is the stored plan of a room in short: "<width>x<height> <x>,<y>...",
// "-" without one.
func (f *speakerFixture) planOf(room pgtype.UUID) string {
	f.t.Helper()
	var out string
	if err := f.pool.QueryRow(f.t.Context(), `
		SELECT coalesce((SELECT p.width || 'x' || p.height || coalesce((SELECT string_agg(' ' || s.x || ',' || s.y, '' ORDER BY s.speaker_id)
			FROM speaker_positions s WHERE s.room_id = p.room_id), '')
		FROM room_plans p WHERE p.room_id = $1), '-')`, room).Scan(&out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// Verifies: FR-ROOM-012 (a dragged wall leaves the speakers where they stand in
// the house, else at the same distance from the middle, and one outside goes to
// the wall; a room that only moves takes them along; all or none; a skipped
// room keeps place and size), FR-ROOM-010 (a room without a plan gets one)
func TestSetRoomPlacesSizesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	upstairs := f.floor("Upstairs")
	kitchen, hall, bath := d.room("Kitchen"), d.room("Hall"), d.room("Bath")
	d.roomGrant(f.caraID, kitchen, false)
	speaker := d.speaker("Radio", "adopted", kitchen)
	d.exec(`UPDATE rooms SET place_x = 100, place_z = 50 WHERE id = $1`, kitchen)
	d.exec(`UPDATE rooms SET floor_id = $1 WHERE id = $2`, upstairs, bath)
	d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 400, 300, now())`, kitchen)
	d.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y) VALUES ($1, $2, 100, 60)`, speaker, kitchen)

	arrange := func(places ...string) {
		t.Helper()
		f.drain()
		checkAnswer(t, f.send("PATCH", "/house/places", placesBody(places...), f.admin), 200, "")
	}
	room, plan := changed(events.ResourceRoom, kitchen), changed(events.ResourceRoomPlan, kitchen)
	for _, tc := range []struct {
		name, place   string
		width, height int
		want          string
		planChanged   bool
	}{
		{"the right wall is dragged", `{"x":150,"z":50}`, 500, 300, "500x300 100,60", true},
		{"the left wall is dragged", `{"x":100,"z":50}`, 600, 300, "600x300 200,60", true},
		{"the back wall is dragged", `{"x":100,"z":0}`, 600, 400, "600x400 200,60", true},
		{"the room only moves", `{"x":900,"z":900}`, 600, 400, "600x400 200,60", false},
		{"the walls pass the speaker", `{"x":1000,"z":1070}`, 100, 40, "100x40 0,40", true},
		{"the place is given back", `null`, 301, 141, "301x141 101,91", true},
		{"a place is given again", `{"x":7,"z":8}`, 401, 241, "401x241 151,141", true},
	} {
		arrange(placeWithSize(kitchen, tc.place, tc.width, tc.height))
		if got := f.planOf(kitchen); got != tc.want {
			t.Errorf("%s: plan = %s, want %s", tc.name, got, tc.want)
		}
		want := []change{room}
		if tc.planChanged {
			want = append(want, plan)
		}
		t.Run(tc.name, func(t *testing.T) { expectUnordered(t, "cara", f.caraSub, want...) })
	}

	// A new plan, and a skipped room that keeps what it has.
	arrange(placeWithSize(hall, `{"x":0,"z":0}`, 200, 100), placeWithSize(bath, `{"x":1,"z":1}`, 200, 100))
	expectUnordered(t, "anna", f.adminSub, changed(events.ResourceRoom, hall), changed(events.ResourceRoomPlan, hall))
	if f.planOf(hall) != "200x100" || f.planOf(bath) != "-" || on(f.readRoom(bath)) != upstairs+" -" {
		t.Errorf("hall %s, bath %s %s", f.planOf(hall), f.planOf(bath), on(f.readRoom(bath)))
	}

	// All or none.
	f.drain()
	move := placeWithSize(kitchen, `{"x":1,"z":1}`, 200, 200)
	checkFields(t, f.plain("PATCH", "/house/places", placesBody(move, placeWithSize(hall, `null`, 0, 10001)), f.admin),
		[]fieldJSON{{"/places/1/size/width", ProblemOutOfRange}, {"/places/1/size/height", ProblemOutOfRange}})
	nobody := pgtype.UUID{Bytes: mustUUID(t, unknownUserID), Valid: true}
	checkFields(t, f.send("PATCH", "/house/places", placesBody(move, placeWithSize(nobody, `null`, 2, 2)), f.admin),
		[]fieldJSON{{"/places/1/roomId", ProblemUnknownRoom}})
	if got := f.planOf(kitchen); got != "401x241 151,141" || on(f.readRoom(kitchen)) != "- 7,8" {
		t.Errorf("after refused changes: plan %s, room %s", got, on(f.readRoom(kitchen)))
	}
	expect(t, "anna", f.adminSub)
	expect(t, "cara", f.caraSub)
}

// Verifies: FR-ROOM-012 and FR-ROOM-010 (rooms are resized while speakers are
// placed, plans are saved and a speaker leaves, without a server error, and no
// position ends up outside its plan)
func TestSetRoomPlacesSizeRacesPlansWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	one, two := d.room("One"), d.room("Two")
	a, b := d.speaker("A", "adopted", one), d.speaker("B", "adopted", two)
	client := newClient(t, f.srv, "")
	position := func(room, speaker pgtype.UUID) [3]string {
		return [3]string{"PUT", "/rooms/" + room.String() + "/plan/positions/" + speaker.String(), `{"x":90,"y":90}`}
	}
	for round := range 20 {
		d.exec(`UPDATE speakers SET room_id = $1 WHERE id = $2`, one, a)
		for _, p := range [][2]pgtype.UUID{{one, a}, {two, b}} {
			checkAnswer(t, f.send("PUT", "/rooms/"+p[0].String()+"/plan", `{"width":100,"height":100}`, f.admin), 200, "")
			checkAnswer(t, f.send("PUT", "/rooms/"+p[0].String()+"/plan/positions/"+p[1].String(), `{"x":90,"y":90}`, f.admin), 200, "")
		}
		status := f.racing(client, [][3]string{
			{"PATCH", "/house/places", placesBody(placeWithSize(two, `null`, 80, 80), placeWithSize(one, `null`, 60, 60))},
			position(one, a),
			position(two, b),
			{"PUT", "/rooms/" + two.String() + "/plan", `{"width":70,"height":70}`},
			{"PATCH", "/speakers/" + a.String(), `{"roomId":null}`},
		})
		if status[0] != 200 || status[3] != 200 || status[4] != 200 {
			t.Fatalf("round %d: answers = %v", round, status)
		}
		var outside int
		if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM speaker_positions s JOIN room_plans p USING (room_id)
			WHERE s.x > p.width OR s.y > p.height OR s.speaker_id = $1`, a).Scan(&outside); err != nil {
			t.Fatal(err)
		}
		if outside != 0 {
			t.Errorf("round %d: %d positions outside their plan or of the speaker that left", round, outside)
		}
	}
}
