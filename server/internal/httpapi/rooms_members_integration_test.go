//go:build integration

package httpapi

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
)

// changeRoomMembers against real PostgreSQL through the real HTTP stack,
// every request and response validated against app-api.yaml.

func (f *speakerFixture) roomOf(speaker pgtype.UUID) (room *string) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), `SELECT room_id::text FROM speakers WHERE id = $1`, speaker).Scan(&room); err != nil {
		f.t.Fatal(err)
	}
	return room
}

func idList(ids ...pgtype.UUID) string {
	b, _ := json.Marshal(func() []string {
		out := []string{}
		for _, id := range ids {
			out = append(out, uuidString(id))
		}
		return out
	}())
	return string(b)
}

func memberBody(add, remove []pgtype.UUID) string {
	s := "{"
	if add != nil {
		s += `"addSpeakerIds":` + idList(add...)
	}
	if remove != nil {
		if add != nil {
			s += ","
		}
		s += `"removeSpeakerIds":` + idList(remove...)
	}
	return s + "}"
}

// Verifies: FR-ROOM-008 (add, move from another room, remove from the room
// view; the updated room is answered), FR-SPKR-003, FR-ROOM-010 (a moved
// speaker loses its plan position), FR-PERM-007 (events to the audiences)
func TestChangeRoomMembersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	patio := d.room("Patio")
	hall := d.room("Hall")
	deck := d.speaker("Deck", "adopted", hall)
	grill := d.speaker("Grill", "adopted", pgtype.UUID{})
	d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 400, 300, now())`, hall)
	d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 400, 300, now())`, patio)
	d.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y) VALUES ($1, $2, 10, 10)`, deck, hall)
	d.roomGrant(f.bertID, patio, false) // Use only: bert sees Deck after the move
	path := "/rooms/" + patio.String() + "/members"
	f.drain()

	r := decodeRoom(t, f.send("POST", path, memberBody([]pgtype.UUID{deck, grill}, nil), f.admin), 200)
	if got := []string{r.Members[0].Name, r.Members[1].Name}; len(r.Members) != 2 || !slices.Equal(got, []string{"Deck", "Grill"}) {
		t.Errorf("members = %v", r.Members)
	}
	if *f.roomOf(deck) != uuidString(patio) || *f.roomOf(grill) != uuidString(patio) {
		t.Error("speakers not in Patio")
	}
	if f.tableCount("speaker_positions") != 0 {
		t.Error("the moved speaker kept its position")
	}
	expectUnordered(t, "anna", f.adminSub,
		changed(events.ResourceRoom, patio), changed(events.ResourceRoom, hall), changed(events.ResourceSpeaker, deck),
		changed(events.ResourceSpeaker, grill), changed(events.ResourceRoomPlan, hall))
	expectUnordered(t, "bert", f.bertSub, changed(events.ResourceRoom, patio), changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, grill))

	// Adding a member again and removing a non-member change nothing.
	f.drain()
	other := d.speaker("Other", "adopted", hall)
	r = decodeRoom(t, f.send("POST", path, memberBody([]pgtype.UUID{deck}, []pgtype.UUID{other}), f.admin), 200)
	if len(r.Members) != 2 || *f.roomOf(other) != uuidString(hall) {
		t.Errorf("no-op changed %v", r.Members)
	}
	expect(t, "anna", f.adminSub)

	// Remove: the speaker has no room afterwards; position cleared again.
	d.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y) VALUES ($1, $2, 5, 5)`, grill, patio)
	r = decodeRoom(t, f.send("POST", path, memberBody(nil, []pgtype.UUID{grill}), f.admin), 200)
	if len(r.Members) != 1 || f.roomOf(grill) != nil || f.tableCount("speaker_positions") != 0 {
		t.Errorf("after removal: %v, room %v", r.Members, f.roomOf(grill))
	}
	expectUnordered(t, "anna", f.adminSub, changed(events.ResourceRoom, patio), changed(events.ResourceSpeaker, grill), changed(events.ResourceRoomPlan, patio))
}
