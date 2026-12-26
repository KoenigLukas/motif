//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// Room plans and speaker positions against real PostgreSQL through the real
// HTTP stack, every request and response validated against app-api.yaml.

type planTestJSON struct {
	RoomID    string
	Width     int
	Height    int
	Positions []struct {
		SpeakerID string
		X, Y      int
	}
}

func planTestDecode(t *testing.T, resp *http.Response) planTestJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var p planTestJSON
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func planTestPos(x, y int) string { return fmt.Sprintf(`{"x":%d,"y":%d}`, x, y) }

func planTestRows(f *speakerFixture, table string) int { return f.tableCount(table) }

// Verifies: FR-ROOM-010 (a saved plan is visible to room users; Use alone
// cannot save), D-105 (rectangle in centimetres), FR-SPKR-009 (position
// persists, clearing keeps the member), D-206 (positions under the room,
// speaker_not_in_room), NFR-PERM-001
func TestRoomPlanWithPostgreSQL(t *testing.T) {
	f := newSpeakerFixture(t)
	d := f.rdb
	patio := d.room("Patio")
	deck := d.speaker("Deck", "adopted", patio)
	grill := d.speaker("Grill", "adopted", patio)
	d.roomGrant(f.bertID, patio, true)
	d.speakerGrant(f.bertID, deck, true)
	d.speakerGrant(f.bertID, grill, true)
	d.roomGrant(f.caraID, patio, false)
	// Use on a room includes Use on its speakers (FR-PERM-007).
	path := "/rooms/" + patio.String() + "/plan"
	f.drain()

	// No plan yet: 404 for readers, hasPlan false.
	checkAnswer(t, f.send("GET", path, "", f.cara), 404, errcode.NotFound)
	if f.rooms(f.bert)[0].HasPlan {
		t.Error("hasPlan before a plan exists")
	}

	// Denials (NFR-PERM-001): signed out, hidden room, Use only.
	checkAnswer(t, f.send("PUT", path, `{"width":400,"height":300}`, device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("PUT", path, `{"width":400,"height":300}`, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("GET", path, "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("GET", path, "", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("PUT", path, `{"width":400,"height":300}`, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", path, "", f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", path, "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", "/rooms/"+unknownUserID+"/plan", `{"width":400,"height":300}`, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("PUT", path, `{"width":0,"height":300}`, f.bert), 400, errcode.ValidationFailed)
	checkAnswer(t, f.plain("PUT", path, `{"width":10001,"height":300}`, f.bert), 400, errcode.ValidationFailed)
	if planTestRows(f, "room_plans") != 0 {
		t.Fatal("a refused request created a plan")
	}
	expect(t, "bert", f.bertSub)

	// The manager creates the plan; the Use-only user sees it.
	if p := planTestDecode(t, f.send("PUT", path, `{"width":400,"height":300}`, f.bert)); p.Width != 400 || p.Height != 300 || p.RoomID != patio.String() || len(p.Positions) != 0 {
		t.Errorf("plan = %+v", p)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceRoomPlan, patio))
	expect(t, "cara", f.caraSub, changed(events.ResourceRoomPlan, patio))
	expect(t, "erin", f.erinSub)
	if p := planTestDecode(t, f.send("GET", path, "", f.cara)); p.Width != 400 {
		t.Errorf("plan = %+v", p)
	}
	if !f.rooms(f.bert)[0].HasPlan {
		t.Error("hasPlan after the plan was saved")
	}

	// Placement (FR-SPKR-009).
	spath := func(s pgtype.UUID) string { return "/speakers/" + s.String() + "/position" }
	f.drain()
	checkAnswer(t, f.send("PUT", spath(deck), planTestPos(400, 0), f.bert), 200, "")
	expect(t, "cara", f.caraSub, changed(events.ResourceRoomPlan, patio))
	checkAnswer(t, f.send("PUT", spath(deck), planTestPos(120, 90), f.bert), 200, "") // a move
	checkAnswer(t, f.send("PUT", spath(grill), planTestPos(10, 20), f.bert), 200, "")
	if p := planTestDecode(t, f.send("GET", path, "", f.bert)); len(p.Positions) != 2 {
		t.Errorf("manager sees %+v", p.Positions)
	}
	// Cara has Use on the room and so on its speakers: she sees both markers.
	if p := planTestDecode(t, f.send("GET", path, "", f.cara)); len(p.Positions) != 2 {
		t.Errorf("cara sees %+v", p.Positions)
	}

	// Out of the plan: 400 and the position is kept.
	checkFields(t, f.send("PUT", spath(deck), planTestPos(401, 5), f.bert), []fieldJSON{{"/x", ProblemOutOfRange}})
	checkFields(t, f.send("PUT", spath(deck), planTestPos(401, 301), f.bert), []fieldJSON{{"/x", ProblemOutOfRange}, {"/y", ProblemOutOfRange}})
	checkAnswer(t, f.plain("PUT", spath(deck), `{"x":-1,"y":0}`, f.bert), 400, errcode.ValidationFailed)

	// Shrinking drops the positions outside: Deck (120,90) and Grill (10,20) go.
	f.drain()
	if p := planTestDecode(t, f.send("PUT", path, `{"width":100,"height":15}`, f.bert)); len(p.Positions) != 0 {
		t.Errorf("after shrinking: %+v", p.Positions)
	}
	if planTestRows(f, "speaker_positions") != 0 {
		t.Error("positions remain outside the shrunken plan")
	}
	expect(t, "cara", f.caraSub, changed(events.ResourceRoomPlan, patio))
	checkAnswer(t, f.send("PUT", spath(deck), planTestPos(100, 15), f.bert), 200, "")
	checkAnswer(t, f.send("PUT", path, `{"width":100,"height":20}`, f.bert), 200, "")
	if planTestRows(f, "speaker_positions") != 1 {
		t.Error("a position inside the resized plan was dropped")
	}

	// Clearing keeps the room membership and is idempotent.
	f.drain()
	checkAnswer(t, f.send("DELETE", spath(deck), "", f.bert), 204, "")
	expect(t, "cara", f.caraSub, changed(events.ResourceRoomPlan, patio))
	checkAnswer(t, f.send("DELETE", spath(deck), "", f.bert), 204, "")
	expect(t, "cara", f.caraSub)
	if got := f.roomOf(deck); got == nil || *got != patio.String() {
		t.Error("clearing the position changed the room membership")
	}
	if planTestRows(f, "speaker_positions") != 0 {
		t.Error("position remains after clearing")
	}

	// Under the room (D-206): set and clear; a speaker of another room or of
	// none is 409, a room without a plan 404; Use only 403, no Use 404.
	rpath := func(s pgtype.UUID) string { return path + "/positions/" + s.String() }
	den := d.room("Den")
	lamp := d.speaker("Lamp", "adopted", den)
	loose := d.speaker("Loose", "adopted", pgtype.UUID{})
	d.roomGrant(f.bertID, den, true)
	d.speakerGrant(f.bertID, lamp, true)
	d.speakerGrant(f.bertID, loose, true)
	f.drain()
	checkAnswer(t, f.send("PUT", rpath(deck), planTestPos(50, 10), f.bert), 200, "")
	expect(t, "cara", f.caraSub, changed(events.ResourceRoomPlan, patio))
	checkFields(t, f.send("PUT", rpath(deck), planTestPos(101, 5), f.bert), []fieldJSON{{"/x", ProblemOutOfRange}})
	checkAnswer(t, f.send("PUT", rpath(lamp), planTestPos(1, 1), f.bert), 409, errcode.SpeakerNotInRoom)
	checkAnswer(t, f.send("DELETE", rpath(loose), "", f.bert), 409, errcode.SpeakerNotInRoom)
	checkAnswer(t, f.send("PUT", rpath(deck), planTestPos(1, 1), f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", rpath(deck), "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", "/rooms/"+den.String()+"/plan/positions/"+lamp.String(), planTestPos(1, 1), f.bert), 404, errcode.NotFound)
	if p := planTestDecode(t, f.send("GET", path, "", f.bert)); len(p.Positions) != 1 || p.Positions[0].X != 50 || p.Positions[0].Y != 10 {
		t.Errorf("after placing under the room: %+v", p.Positions)
	}
	checkAnswer(t, f.send("DELETE", rpath(deck), "", f.bert), 204, "")
	expect(t, "cara", f.caraSub, changed(events.ResourceRoomPlan, patio))
	expect(t, "erin", f.erinSub)

	// Delete removes the plan and its positions; repeating answers 204.
	checkAnswer(t, f.send("PUT", spath(grill), planTestPos(1, 1), f.bert), 200, "")
	f.drain()
	checkAnswer(t, f.send("DELETE", path, "", f.bert), 204, "")
	expect(t, "cara", f.caraSub, deleted(events.ResourceRoomPlan, patio))
	if planTestRows(f, "room_plans") != 0 || planTestRows(f, "speaker_positions") != 0 {
		t.Error("plan or positions remain after deleting the plan")
	}
	checkAnswer(t, f.send("GET", path, "", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", path, "", f.bert), 204, "")
	expect(t, "cara", f.caraSub)
	checkAnswer(t, f.send("PUT", rpath(grill), planTestPos(1, 1), f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", rpath(grill), "", f.bert), 404, errcode.NotFound)
}
