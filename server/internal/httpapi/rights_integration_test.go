//go:build integration

package httpapi

import (
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// Effective speaker and room rights against real PostgreSQL: every grant
// path of FR-PERM-003 and FR-PERM-007, administrators (FR-PERM-011), and the
// use:speaker and manage:speaker rules through the real HTTP stack. Grants
// are inserted with SQL; the grant operations follow with A4.

type rightsDB struct {
	t    *testing.T
	pool *pgxpool.Pool
	sdb  sessionDB
}

func newRightsDB(t *testing.T) *rightsDB {
	t.Helper()
	pool := storetest.MigratedPool(t)
	return &rightsDB{t: t, pool: pool, sdb: sessionDB{t: t, pool: pool, keyed: testKeyed(t)}}
}

func (d *rightsDB) id(sql string, args ...any) pgtype.UUID {
	d.t.Helper()
	var id pgtype.UUID
	if err := d.pool.QueryRow(d.t.Context(), sql, args...).Scan(&id); err != nil {
		d.t.Fatal(err)
	}
	return id
}

func (d *rightsDB) exec(sql string, args ...any) {
	d.t.Helper()
	if _, err := d.pool.Exec(d.t.Context(), sql, args...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *rightsDB) room(name string) pgtype.UUID {
	return d.id(`INSERT INTO rooms (id, name, created_at, updated_at) VALUES (uuidv7(), $1, now(), now()) RETURNING id`, name)
}

// speaker stores a speaker in the given adoption state, in room (when
// valid).
func (d *rightsDB) speaker(name, state string, room pgtype.UUID) pgtype.UUID {
	return d.id(`
		INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, room_id, adopted_at, updated_at)
		VALUES (uuidv7(), 'sha256:' || encode(sha256(convert_to($1, 'UTF8')), 'hex'), $2, '192.0.2.10', 7443, $1, $3,
		        CASE WHEN $2 = 'adopted' THEN now() END, now())
		RETURNING id`, name, state, room)
}

func (d *rightsDB) speakerGroup(name string, members ...pgtype.UUID) pgtype.UUID {
	g := d.id(`INSERT INTO speaker_groups (id, name, created_at, updated_at) VALUES (uuidv7(), $1, now(), now()) RETURNING id`, name)
	for _, m := range members {
		d.exec(`INSERT INTO speaker_group_members (group_id, speaker_id) VALUES ($1, $2)`, g, m)
	}
	return g
}

// userGroup stores a user group with its permission set and members.
func (d *rightsDB) userGroup(name string, members ...pgtype.UUID) pgtype.UUID {
	g := d.id(`
		WITH g AS (INSERT INTO user_groups (id, name) VALUES (uuidv7(), $1) RETURNING id),
		     p AS (INSERT INTO permission_sets (id, group_id) SELECT uuidv7(), id FROM g)
		SELECT id FROM g`, name)
	for _, m := range members {
		d.exec(`INSERT INTO user_group_members (group_id, user_id) VALUES ($1, $2)`, g, m)
	}
	return g
}

// grant gives the permission set of a user or user group (owner) Use, and
// with manage also Manage, on an item of the table's kind.
func (d *rightsDB) grant(table, column string, owner, item pgtype.UUID, manage bool) {
	d.exec(`INSERT INTO `+table+` (permission_set_id, `+column+`, can_manage)
		SELECT id, $2, $3 FROM permission_sets WHERE user_id = $1 OR group_id = $1`, owner, item, manage)
}

func (d *rightsDB) speakerGrant(owner, speaker pgtype.UUID, manage bool) {
	d.grant("speaker_grants", "speaker_id", owner, speaker, manage)
}

func (d *rightsDB) roomGrant(owner, room pgtype.UUID, manage bool) {
	d.grant("room_grants", "room_id", owner, room, manage)
}

func (d *rightsDB) speakerGroupGrant(owner, group pgtype.UUID, manage bool) {
	d.grant("speaker_group_grants", "speaker_group_id", owner, group, manage)
}

func (d *rightsDB) rights() Rights { return RightsOn(db.New(d.pool)) }

func (d *rightsDB) speakerRights(c Caller, speaker pgtype.UUID) ItemRights {
	d.t.Helper()
	ir, err := d.rights().Speaker(d.t.Context(), c, speaker)
	if err != nil {
		d.t.Fatal(err)
	}
	return ir
}

func (d *rightsDB) roomRights(c Caller, room pgtype.UUID) ItemRights {
	d.t.Helper()
	ir, err := d.rights().Room(d.t.Context(), c, room)
	if err != nil {
		d.t.Fatal(err)
	}
	return ir
}

func (d *rightsDB) visible(c Caller) []pgtype.UUID {
	d.t.Helper()
	ids, err := d.rights().VisibleSpeakerIDs(d.t.Context(), c)
	if err != nil {
		d.t.Fatal(err)
	}
	return ids
}

func sortedIDs(ids ...pgtype.UUID) []pgtype.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b pgtype.UUID) int { return slices.Compare(a.Bytes[:], b.Bytes[:]) })
	return out
}

// Verifies: FR-PERM-003 (union of own and group grants; a group adds Manage
// to a direct Use grant), FR-PERM-007 (room and speaker-group Use extends to
// member speakers, Manage stays scoped to the granted item), FR-PERM-011
// (direct administrator grant), D-014 (Manage implies Use)
func TestSpeakerRightsGrantPathsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := newRightsDB(t)
	livingRoom, kitchen := d.room("Living room"), d.room("Kitchen")
	inLiving := d.speaker("Sofa", "adopted", livingRoom)
	inKitchen := d.speaker("Counter", "adopted", kitchen)
	grouped := d.speaker("Hall", "adopted", pgtype.UUID{})
	loose := d.speaker("Garage", "adopted", pgtype.UUID{})
	pending := d.speaker("New node", "pending", pgtype.UUID{})
	hallGroup := d.speakerGroup("Hall group", grouped)

	user := func(name string) Caller { return Caller{UserID: d.sdb.user(name, false)} }
	direct, directManage := user("direct"), user("directmanage")
	roomUse, roomManage := user("roomuse"), user("roommanage")
	groupUse, groupManage := user("groupuse"), user("groupmanage")
	viaUserGroup, mixed, nobody := user("viausergroup"), user("mixed"), user("nobody")
	admin := Caller{UserID: d.sdb.user("admin", true), IsAdmin: true}

	d.speakerGrant(direct.UserID, loose, false)
	d.speakerGrant(directManage.UserID, loose, true)
	d.roomGrant(roomUse.UserID, livingRoom, false)
	d.roomGrant(roomManage.UserID, livingRoom, true)
	d.speakerGroupGrant(groupUse.UserID, hallGroup, false)
	d.speakerGroupGrant(groupManage.UserID, hallGroup, true)
	d.speakerGrant(d.userGroup("Kitchen staff", viaUserGroup.UserID), inKitchen, true)
	// FR-PERM-003 "A group can add Manage to a direct Use grant".
	d.speakerGrant(mixed.UserID, loose, false)
	d.roomGrant(mixed.UserID, kitchen, false)
	family := d.userGroup("Family", mixed.UserID)
	d.speakerGrant(family, loose, true)
	d.roomGrant(family, kitchen, true)
	// A grant on a pending speaker gives nothing (only adopted speakers count).
	d.speakerGrant(direct.UserID, pending, true)

	tests := []struct {
		name    string
		caller  Caller
		speaker pgtype.UUID
		want    ItemRights
	}{
		{"direct Use", direct, loose, useOnly},
		{"direct Use, other speaker", direct, inLiving, noRights},
		{"direct Manage", directManage, loose, useManage},
		{"room Use, member", roomUse, inLiving, useOnly},
		{"room Use, other room", roomUse, inKitchen, noRights},
		{"room Manage gives Use only on members", roomManage, inLiving, useOnly},
		{"speaker-group Use, member", groupUse, grouped, useOnly},
		{"speaker-group Use, non-member", groupUse, loose, noRights},
		{"speaker-group Manage gives Use only on members", groupManage, grouped, useOnly},
		{"user-group grant", viaUserGroup, inKitchen, useManage},
		{"user-group grant, other speaker", viaUserGroup, loose, noRights},
		{"direct Use plus group Manage", mixed, loose, useManage},
		{"no grant", nobody, loose, noRights},
		{"administrator, any speaker", admin, inKitchen, useManage},
		{"administrator, pending speaker", admin, pending, missing},
		{"grant on a pending speaker", direct, pending, missing},
		{"unknown speaker", admin, pgtype.UUID{Bytes: uuid.New(), Valid: true}, missing},
	}
	for _, tc := range tests {
		if got := d.speakerRights(tc.caller, tc.speaker); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}

	roomTests := []struct {
		name   string
		caller Caller
		room   pgtype.UUID
		want   ItemRights
	}{
		{"room Use", roomUse, livingRoom, useOnly},
		{"room Manage", roomManage, livingRoom, useManage},
		{"room, no grant", roomUse, kitchen, noRights},
		{"room, direct Use plus group Manage", mixed, kitchen, useManage},
		{"room, administrator", admin, kitchen, useManage},
		{"unknown room", admin, pgtype.UUID{Bytes: uuid.New(), Valid: true}, missing},
	}
	for _, tc := range roomTests {
		if got := d.roomRights(tc.caller, tc.room); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}

	if ok, err := d.rights().CanManageRoom(t.Context(), mixed, kitchen); err != nil || !ok {
		t.Errorf("CanManageRoom = %v, %v", ok, err)
	}
	if ok, err := d.rights().CanManageSpeaker(t.Context(), roomManage, inLiving); err != nil || ok {
		t.Errorf("CanManageSpeaker through room Manage = %v, %v", ok, err)
	}
	if ok, err := d.rights().CanUseSpeaker(t.Context(), groupManage, grouped); err != nil || !ok {
		t.Errorf("CanUseSpeaker through speaker-group Manage = %v, %v", ok, err)
	}

	// Listing (FR-PERM-004, FR-PERM-011): administrators see every adopted
	// speaker, never a pending one; others exactly their effective Use.
	if got, want := d.visible(admin), sortedIDs(inLiving, inKitchen, grouped, loose); !slices.Equal(got, want) {
		t.Errorf("administrator sees %v, want %v", got, want)
	}
	if got, want := d.visible(mixed), sortedIDs(inKitchen, loose); !slices.Equal(got, want) {
		t.Errorf("mixed sees %v, want %v", got, want)
	}
	if got := d.visible(nobody); len(got) != 0 {
		t.Errorf("nobody sees %v", got)
	}
}

// Verifies: FR-PERM-002 (Scenario "Revoking Manage preserves Use", "Revoking
// one grant"), FR-PERM-007 (Scenario "Removing one source of inherited Use
// preserves other grants")
func TestRightsFollowGrantAndMembershipChangesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := newRightsDB(t)
	room := d.room("Den")
	a := d.speaker("A", "adopted", room)
	b := d.speaker("B", "adopted", room)
	u := Caller{UserID: d.sdb.user("user", false)}
	d.roomGrant(u.UserID, room, false)
	d.speakerGrant(u.UserID, b, true)

	d.exec(`UPDATE speaker_grants SET can_manage = false WHERE speaker_id = $1`, b)
	if got := d.speakerRights(u, b); got != useOnly {
		t.Errorf("after revoking Manage: %+v, want Use only", got)
	}
	d.exec(`UPDATE speakers SET room_id = NULL WHERE id IN ($1, $2)`, a, b)
	if got := d.speakerRights(u, a); got != noRights {
		t.Errorf("A after leaving the room: %+v", got)
	}
	if got := d.speakerRights(u, b); got != useOnly {
		t.Errorf("B after leaving the room: %+v, want its direct Use", got)
	}
	d.exec(`DELETE FROM speaker_grants WHERE speaker_id = $1`, b)
	if got := d.visible(u); len(got) != 0 {
		t.Errorf("after revoking every grant: %v", got)
	}
}

func newID() pgtype.UUID { return pgtype.UUID{Bytes: uuid.New(), Valid: true} }

// The custom-rule helpers over a set of speakers, each in one query.
//
// Verifies: NFR-PERM-001 (a custom rule denies when any listed speaker
// lacks the right), FR-PERM-002 (Use without Manage is not Manage),
// FR-PERM-003 (user-group grants count), FR-PERM-007 (room Manage gives no
// speaker Manage), FR-PERM-011 (administrators)
func TestSpeakerSetRulesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := newRightsDB(t)
	managedRoom, usedRoom, otherRoom := d.room("Managed"), d.room("Used"), d.room("Other")
	direct := d.speaker("Direct", "adopted", managedRoom)     // direct Manage, room Manage
	viaGroup := d.speaker("Via group", "adopted", usedRoom)   // user-group Manage, room Use only
	useOnlySpk := d.speaker("Use only", "adopted", otherRoom) // Use only, no room grant
	inRoom := d.speaker("In room", "adopted", managedRoom)    // Use through room Manage only
	roomless := d.speaker("Roomless", "adopted", pgtype.UUID{})
	hidden := d.speaker("Hidden", "adopted", otherRoom)
	pending := d.speaker("Pending", "pending", pgtype.UUID{})
	unknown := newID()

	u := Caller{UserID: d.sdb.user("user", false)}
	admin := Caller{UserID: d.sdb.user("admin", true), IsAdmin: true}
	d.speakerGrant(u.UserID, direct, true)
	d.speakerGrant(d.userGroup("Crew", u.UserID), viaGroup, true)
	d.speakerGrant(u.UserID, useOnlySpk, false)
	d.speakerGrant(u.UserID, roomless, true)
	d.speakerGrant(u.UserID, pending, true)
	d.roomGrant(u.UserID, managedRoom, true)
	d.roomGrant(u.UserID, usedRoom, false)

	listed := []pgtype.UUID{direct, viaGroup, useOnlySpk, inRoom, roomless, hidden, pending, unknown, direct}
	got, err := d.rights().Speakers(t.Context(), u, listed)
	if err != nil {
		t.Fatal(err)
	}
	want := map[pgtype.UUID]ItemRights{
		direct: useManage, viaGroup: useManage, useOnlySpk: useOnly, inRoom: useOnly,
		roomless: useManage, hidden: noRights, pending: missing, unknown: missing,
	}
	if !maps.Equal(got, want) {
		t.Errorf("Speakers = %v, want %v", got, want)
	}

	// manage:speaker on every listed speaker: a mixed set names exactly the
	// ones lacking Manage, an all-managed set passes.
	notManaged, err := d.rights().SpeakersNotManaged(t.Context(), u, listed)
	if err != nil || !slices.Equal(notManaged, []pgtype.UUID{useOnlySpk, inRoom, hidden, pending, unknown}) {
		t.Errorf("SpeakersNotManaged = %v, %v", notManaged, err)
	}
	if none, err := d.rights().SpeakersNotManaged(t.Context(), u, []pgtype.UUID{direct, viaGroup, roomless}); err != nil || len(none) != 0 {
		t.Errorf("SpeakersNotManaged, all managed = %v, %v", none, err)
	}
	if adm, err := d.rights().SpeakersNotManaged(t.Context(), admin, listed); err != nil || !slices.Equal(adm, []pgtype.UUID{pending, unknown}) {
		t.Errorf("SpeakersNotManaged for an administrator = %v, %v", adm, err)
	}

	// manage:room on each speaker's current room: speakers without a room
	// pass, unknown and pending ones are not reported.
	inRooms, err := d.rights().SpeakersInUnmanageableRooms(t.Context(), u, listed)
	if err != nil || !slices.Equal(inRooms, sortedIDs(viaGroup, useOnlySpk, hidden)) {
		t.Errorf("SpeakersInUnmanageableRooms = %v, %v", inRooms, err)
	}
	if adm, err := d.rights().SpeakersInUnmanageableRooms(t.Context(), admin, listed); err != nil || len(adm) != 0 {
		t.Errorf("SpeakersInUnmanageableRooms for an administrator = %v, %v", adm, err)
	}
	// A room Manage grant through a user group counts.
	d.roomGrant(d.userGroup("Room keepers", u.UserID), otherRoom, true)
	if inRooms, err := d.rights().SpeakersInUnmanageableRooms(t.Context(), u, listed); err != nil || !slices.Equal(inRooms, []pgtype.UUID{viaGroup}) {
		t.Errorf("after a user-group room Manage grant: %v, %v", inRooms, err)
	}
}

var (
	noRights = ItemRights{Exists: true}
	missing  = ItemRights{}
)
