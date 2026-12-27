//go:build integration

package httpapi

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The rights in listSpeakers and listSpeakerGroups, which are read for all
// listed items at once.

// countingDB counts the reads that go through it.
type countingDB struct {
	db.DBTX
	reads atomic.Int64
}

func (c *countingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.reads.Add(1)
	return c.DBTX.Query(ctx, sql, args...)
}

func (c *countingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	c.reads.Add(1)
	return c.DBTX.QueryRow(ctx, sql, args...)
}

// Verifies: FR-PERM-003 (own and user-group grants), FR-PERM-007 (Use
// inherited from a room or speaker group, Manage only from a grant on the
// item), FR-PERM-011 (administrators), FR-SPKR-001 (the room only with Use
// on it): a list gives each item the rights that reading it alone gives
func TestListedRightsEqualSingleReadsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	den, attic := d.room("Den"), d.room("Attic")
	direct := d.speaker("Direct", "adopted", attic) // direct Manage, room hidden
	d.speaker("In room", "adopted", den)            // Use through the room
	grouped := d.speaker("In group", "adopted", pgtype.UUID{})
	viaUsers := d.speaker("Via users", "adopted", den) // Manage through a user group
	d.speaker("Hidden", "adopted", attic)
	used, managed := d.speakerGroup("Used", grouped), d.speakerGroup("Managed")
	d.speakerGroup("Hidden group", direct)
	crew := d.userGroup("Crew", f.bertID)
	d.speakerGrant(f.bertID, direct, true)
	d.roomGrant(f.bertID, den, true)
	d.speakerGrant(crew, viaUsers, true)
	d.speakerGroupGrant(f.bertID, used, false)
	d.speakerGroupGrant(crew, managed, true)

	type view struct {
		manage bool
		room   string
	}
	for _, tc := range []struct {
		name     string
		d        device
		speakers map[string]view
		groups   map[string]bool // Manage
	}{
		{"bert", f.bert, map[string]view{
			"Direct": {true, "hidden"}, "In room": {false, "assigned"},
			"In group": {false, "none"}, "Via users": {true, "assigned"},
		}, map[string]bool{"Used": false, "Managed": true}},
		{"administrator", f.admin, map[string]view{
			"Direct": {true, "assigned"}, "In room": {true, "assigned"}, "In group": {true, "none"},
			"Via users": {true, "assigned"}, "Hidden": {true, "assigned"},
		}, map[string]bool{"Used": true, "Managed": true, "Hidden group": true}},
	} {
		speakers := f.list(tc.d)
		if len(speakers) != len(tc.speakers) {
			t.Errorf("%s lists %v", tc.name, names(speakers))
		}
		for _, s := range speakers {
			want, ok := tc.speakers[s.Name]
			if !ok || !s.Rights.Use || s.Rights.Manage != want.manage || s.RoomAssignment.State != want.room {
				t.Errorf("%s, %s: rights %+v, room %s; want %+v", tc.name, s.Name, s.Rights, s.RoomAssignment.State, want)
			}
			one := decodeSpeaker(t, f.plain("GET", "/speakers/"+s.ID, "", tc.d))
			if one.Rights != s.Rights || one.RoomAssignment.State != s.RoomAssignment.State {
				t.Errorf("%s, %s alone: rights %+v, room %s", tc.name, s.Name, one.Rights, one.RoomAssignment.State)
			}
		}
		groups := f.listGroups(tc.d)
		if len(groups) != len(tc.groups) {
			t.Errorf("%s lists groups %v", tc.name, groupNames(groups))
		}
		for _, g := range groups {
			manage, ok := tc.groups[g.Name]
			if !ok || !g.Rights.Use || g.Rights.Manage != manage {
				t.Errorf("%s, %s: rights %+v, want Manage %v", tc.name, g.Name, g.Rights, manage)
			}
			if one := decodeGroup(t, f.plain("GET", "/speaker-groups/"+g.ID, "", tc.d), 200); one.Rights != g.Rights {
				t.Errorf("%s, %s alone: rights %+v", tc.name, g.Name, one.Rights)
			}
		}
	}
}

// Verifies: FR-PERM-004 (the lists within the caller's rights cost the same
// number of queries however many speakers, rooms and groups they hold)
func TestListQueryCountIsIndependentOfItemsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	add := func(from, to int) {
		for i := from; i < to; i++ {
			room := d.room(fmt.Sprintf("Room %d", i))
			speaker := d.speaker(fmt.Sprintf("Speaker %d", i), "adopted", room)
			group := d.speakerGroup(fmt.Sprintf("Group %d", i), speaker)
			d.speakerGrant(f.bertID, speaker, false)
			d.roomGrant(f.bertID, room, false)
			d.speakerGroupGrant(f.bertID, group, false)
		}
	}
	// The router's own session and rights reads keep the queries they were
	// built with, so only the handlers' reads are counted.
	counter := &countingDB{DBTX: f.pool}
	f.app.queries = db.New(counter)

	lists := []struct {
		name string
		read func() int // returns the number of items
	}{
		{"listSpeakers, standard user", func() int { return len(f.list(f.bert)) }},
		{"listSpeakers, administrator", func() int { return len(f.list(f.admin)) }},
		{"listSpeakerGroups, standard user", func() int { return len(f.listGroups(f.bert)) }},
		{"listSpeakerGroups, administrator", func() int { return len(f.listGroups(f.admin)) }},
	}
	measure := func(items int) []int64 {
		t.Helper()
		out := make([]int64, len(lists))
		for i, l := range lists {
			before := counter.reads.Load()
			if n := l.read(); n != items {
				t.Fatalf("%s: %d items, want %d", l.name, n, items)
			}
			out[i] = counter.reads.Load() - before
		}
		return out
	}
	add(0, 1)
	one := measure(1)
	add(1, 5)
	five := measure(5)
	for i, l := range lists {
		if one[i] == 0 || five[i] != one[i] {
			t.Errorf("%s: %d queries for 1 item, %d for 5", l.name, one[i], five[i])
		}
	}
}
