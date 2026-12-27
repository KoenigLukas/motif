//go:build integration

package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Grants and effective rights against real PostgreSQL, through the real
// HTTP stack with every request and response validated against
// app-api.yaml (eventsFixture). Items are inserted with SQL (rightsDB); the
// grants are set through the API.

type grantsFixture struct {
	*eventsFixture
	d *rightsDB
}

func newGrantsFixture(t *testing.T) *grantsFixture {
	t.Helper()
	f := newEventsFixture(t)
	return &grantsFixture{eventsFixture: f, d: &rightsDB{t: t, pool: f.pool}}
}

// grantBody is the GrantSet of the items; an item named in manage gets
// Manage too.
func grantBody(items []pgtype.UUID, manage ...pgtype.UUID) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		m := false
		for _, x := range manage {
			m = m || x == it
		}
		parts = append(parts, fmt.Sprintf(`{"itemId":"%s","manage":%t}`, it, m))
	}
	return `{"grants":[` + strings.Join(parts, ",") + `]}`
}

func (f *grantsFixture) putUserGrants(d device, user pgtype.UUID, kind string, body string) *http.Response {
	f.t.Helper()
	return f.send("PUT", "/users/"+user.String()+"/grants/"+kind, body, d)
}

func (f *grantsFixture) putGroupGrants(d device, group pgtype.UUID, kind string, body string) *http.Response {
	f.t.Helper()
	return f.send("PUT", "/user-groups/"+group.String()+"/grants/"+kind, body, d)
}

func (f *grantsFixture) rights(d device, user pgtype.UUID) appapi.UserRights {
	f.t.Helper()
	resp := f.get("/users/"+user.String()+"/rights", d)
	checkAnswer(f.t, resp, 200, "")
	return decodeBody[appapi.UserRights](f.t, resp)
}

// grantsString renders grants as "id:manage" sorted by ID.
func grantsString(gs []appapi.Grant) string {
	parts := make([]string, 0, len(gs))
	for _, g := range gs {
		parts = append(parts, fmt.Sprintf("%s:%t", g.ItemId, g.Manage))
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

func wantGrants(items map[pgtype.UUID]bool) string {
	gs := make([]appapi.Grant, 0, len(items))
	for id, m := range items {
		gs = append(gs, appapi.Grant{ItemId: id.Bytes, Manage: m})
	}
	return grantsString(gs)
}

// effectiveOf finds the effective right on item; ok is false without one.
func effectiveOf(list []appapi.EffectiveRight, item pgtype.UUID) (appapi.EffectiveRight, bool) {
	for _, e := range list {
		if e.ItemId == item.Bytes {
			return e, true
		}
	}
	return appapi.EffectiveRight{}, false
}

// viaString renders the sources of an effective right, e.g. "direct
// userGroup:<id>", sorted.
func viaString(e appapi.EffectiveRight) string {
	parts := make([]string, 0, len(e.Via))
	for _, v := range e.Via {
		s := string(v.Source)
		if v.Id != nil {
			s += ":" + v.Id.String()
		}
		parts = append(parts, s)
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

// viaRights is the rights each via source gives, sorted, for example
// "direct:use+manage room:use" (D-206).
func viaRights(e appapi.EffectiveRight) string {
	parts := make([]string, 0, len(e.Via))
	for _, v := range e.Via {
		s := string(v.Source) + ":"
		if v.Use {
			s += "use"
		}
		if v.Manage {
			s += "+manage"
		}
		parts = append(parts, s)
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

// plain sends without response validation, for speaker representations:
// kin-openapi does not enforce `const`, so a roomAssignment "none" matches
// two oneOf branches (as speakerFixture.plain).
func (f *grantsFixture) plain(method, path, body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, newClient(f.t, f.srv, ""), method, f.srv.URL+"/api/v1"+path, body, stateChanging(access(d.access)))
}

func (f *grantsFixture) listedSpeakers(d device) []pgtype.UUID {
	f.t.Helper()
	resp := f.plain("GET", "/speakers", "", d)
	checkAnswer(f.t, resp, 200, "")
	list := decodeBody[appapi.ListSpeakers200JSONResponse](f.t, resp)
	out := make([]pgtype.UUID, 0, len(list.Items))
	for _, s := range list.Items {
		out = append(out, pgtype.UUID{Bytes: s.Id, Valid: true})
	}
	return sortedIDs(out...)
}

// library stores an enabled, available server-folder library, published or
// not (D-075, D-176).
func (f *grantsFixture) library(name string, published bool) pgtype.UUID {
	f.t.Helper()
	return f.d.id(`INSERT INTO audio_libraries (id, name, kind, root_path, enabled, published, availability, created_at, updated_at)
		VALUES (uuidv7(), $1, 'server_folder', '/srv/' || $1::text, true, $2, 'available', now(), now()) RETURNING id`, name, published)
}

// Verifies: FR-PERM-002 (the stored grants of each item kind equal the
// submitted set: Bert's speaker grants 1, 2, 3 set to 1 and 3 are exactly 1
// and 3; an empty set clears; unknown or duplicate item IDs are 400 and
// change nothing; an unknown user is 404; libraries as a fourth kind, D-176),
// FR-PERM-001 (administrator only), FR-APP-014, D-014 (every item carries Use, manage adds Manage)
func TestReplaceUserGrantsEqualsSubmittedSetWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGrantsFixture(t)
	room := f.d.room("Hall")
	kinds := []struct {
		kind   string
		items  []pgtype.UUID
		direct func(appapi.GrantsByKind) []appapi.Grant
	}{
		{"speakers", []pgtype.UUID{f.d.speaker("One", "adopted", pgtype.UUID{}), f.d.speaker("Two", "adopted", room), f.d.speaker("Three", "adopted", pgtype.UUID{})},
			func(g appapi.GrantsByKind) []appapi.Grant { return g.Speakers }},
		{"rooms", []pgtype.UUID{room, f.d.room("Kitchen"), f.d.room("Patio")},
			func(g appapi.GrantsByKind) []appapi.Grant { return g.Rooms }},
		{"speaker-groups", []pgtype.UUID{f.d.speakerGroup("Down"), f.d.speakerGroup("Up"), f.d.speakerGroup("Out")},
			func(g appapi.GrantsByKind) []appapi.Grant { return g.SpeakerGroups }},
		{"libraries", []pgtype.UUID{f.library("Music", true), f.library("Talks", false), f.library("Kids", false)},
			func(g appapi.GrantsByKind) []appapi.Grant { return g.Libraries }},
	}
	pending := f.d.speaker("Pending", "pending", pgtype.UUID{})
	unknownID := pgtype.UUID{Bytes: uuid.MustParse(unknownUserID), Valid: true}
	for i, k := range kinds {
		one, two, three := k.items[0], k.items[1], k.items[2]

		resp := f.putUserGrants(f.anna, f.bertID, k.kind, grantBody(k.items, two))
		checkAnswer(t, resp, 200, "")
		if got, want := grantsString(decodeBody[appapi.GrantSet](t, resp).Grants), wantGrants(map[pgtype.UUID]bool{one: false, two: true, three: false}); got != want {
			t.Errorf("%s: stored set %s, want %s", k.kind, got, want)
		}

		resp = f.putUserGrants(f.anna, f.bertID, k.kind, grantBody([]pgtype.UUID{one, three}, one))
		checkAnswer(t, resp, 200, "")
		want := wantGrants(map[pgtype.UUID]bool{one: true, three: false})
		if got := grantsString(decodeBody[appapi.GrantSet](t, resp).Grants); got != want {
			t.Errorf("%s: stored set %s, want %s", k.kind, got, want)
		}
		if got := grantsString(k.direct(f.rights(f.anna, f.bertID).Direct)); got != want {
			t.Errorf("%s: direct grants read back %s, want %s", k.kind, got, want)
		}

		// Refused: an unknown item, a duplicate, an unknown user, a standard
		// caller, no session. Nothing changes.
		unknown := newID()
		checkFields(t, f.putUserGrants(f.anna, f.bertID, k.kind, grantBody([]pgtype.UUID{one, unknown})),
			[]fieldJSON{{"/grants/1/itemId", ProblemUnknownItem}})
		checkFields(t, f.putUserGrants(f.anna, f.bertID, k.kind, grantBody([]pgtype.UUID{one, one})),
			[]fieldJSON{{"/grants/1/itemId", ProblemDuplicate}})
		checkAnswer(t, f.putUserGrants(f.anna, unknownID, k.kind, grantBody([]pgtype.UUID{one})), 404, errcode.NotFound)
		checkAnswer(t, f.putUserGrants(f.bert, f.bertID, k.kind, grantBody(k.items, k.items...)), 403, errcode.Forbidden)
		checkAnswer(t, do(t, f.c, "PUT", f.srv.URL+"/api/v1/users/"+f.bertID.String()+"/grants/"+k.kind, grantBody(k.items), stateChanging("")), 401, errcode.Unauthenticated)
		if got := grantsString(k.direct(f.rights(f.anna, f.bertID).Direct)); got != want {
			t.Errorf("%s: direct grants after refused requests %s, want %s", k.kind, got, want)
		}

		// An item of another kind is unknown here.
		other := kinds[(i+1)%len(kinds)].items[0]
		if other != one {
			checkFields(t, f.putUserGrants(f.anna, f.bertID, k.kind, grantBody([]pgtype.UUID{other})),
				[]fieldJSON{{"/grants/0/itemId", ProblemUnknownItem}})
		}

		// The empty set clears this kind only.
		checkAnswer(t, f.putUserGrants(f.anna, f.bertID, k.kind, `{"grants":[]}`), 200, "")
		if got := k.direct(f.rights(f.anna, f.bertID).Direct); len(got) != 0 {
			t.Errorf("%s: grants after the empty set = %v", k.kind, got)
		}
	}
	// A speaker waiting for adoption cannot be granted.
	checkFields(t, f.putUserGrants(f.anna, f.bertID, "speakers", grantBody([]pgtype.UUID{pending})),
		[]fieldJSON{{"/grants/0/itemId", ProblemUnknownItem}})
}

// Verifies: FR-PERM-002 (a direct Use and Manage grant replaced with Use:
// the user still uses speaker 1 and is refused renaming it), FR-APP-014
// (Bert's direct Use on "Garage" revoked: his speaker list no longer shows
// it; Manage added on room "Kitchen": Bert has Manage on it)
func TestReplacedGrantsTakeEffectWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGrantsFixture(t)
	one := f.d.speaker("One", "adopted", pgtype.UUID{})
	garage := f.d.speaker("Garage", "adopted", pgtype.UUID{})
	kitchen := f.d.room("Kitchen")

	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "speakers", grantBody([]pgtype.UUID{one, garage}, one)), 200, "")
	checkAnswer(t, f.plain("PATCH", "/speakers/"+one.String(), `{"name":"First"}`, f.bert), 200, "")

	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "speakers", grantBody([]pgtype.UUID{one})), 200, "")
	checkAnswer(t, f.plain("GET", "/speakers/"+one.String(), "", f.bert), 200, "")
	checkAnswer(t, f.plain("PATCH", "/speakers/"+one.String(), `{"name":"Renamed"}`, f.bert), 403, errcode.Forbidden)
	if got := f.listedSpeakers(f.bert); fmt.Sprint(got) != fmt.Sprint(sortedIDs(one)) {
		t.Errorf("bert lists %v after Garage was revoked, want only speaker 1", got)
	}

	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "rooms", grantBody([]pgtype.UUID{kitchen})), 200, "")
	if e, ok := effectiveOf(f.rights(f.bert, f.bertID).Effective.Rooms, kitchen); !ok || !e.Use || e.Manage {
		t.Errorf("Kitchen with Use = %+v, %v", e, ok)
	}
	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "rooms", grantBody([]pgtype.UUID{kitchen}, kitchen)), 200, "")
	if e, ok := effectiveOf(f.rights(f.bert, f.bertID).Effective.Rooms, kitchen); !ok || !e.Use || !e.Manage || e.Name != "Kitchen" {
		t.Errorf("Kitchen with Manage = %+v, %v", e, ok)
	}
}

// Verifies: FR-PERM-003 (Bert without own grants, in group A granting
// speaker 1 and group B granting speaker 2, lists speakers 1 and 2 only;
// groups that both grant speaker 1 list it once; a direct Use and a group's
// Manage on a room combine), FR-PERM-010 (an administrator reading Bert's
// rights sees only the own grant in the direct set), FR-PERM-002 for
// replaceUserGroupGrants (equals the submitted set, 400 for unknown items,
// 404 for an unknown group, 403 and 401), FR-PERM-001
func TestUserGroupGrantsReachMembersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGrantsFixture(t)
	unknownID := pgtype.UUID{Bytes: uuid.MustParse(unknownUserID), Valid: true}
	s1 := f.d.speaker("One", "adopted", pgtype.UUID{})
	s2 := f.d.speaker("Two", "adopted", pgtype.UUID{})
	s3 := f.d.speaker("Three", "adopted", pgtype.UUID{})
	a := f.createGroup(f.anna, "A")
	b := f.createGroup(f.anna, "B")
	checkAnswer(t, f.setMembers(f.anna, a, f.bertID), 200, "")
	checkAnswer(t, f.setMembers(f.anna, b, f.bertID), 200, "")

	resp := f.putGroupGrants(f.anna, a, "speakers", grantBody([]pgtype.UUID{s1}))
	checkAnswer(t, resp, 200, "")
	if got, want := grantsString(decodeBody[appapi.GrantSet](t, resp).Grants), wantGrants(map[pgtype.UUID]bool{s1: false}); got != want {
		t.Errorf("group A stored set %s, want %s", got, want)
	}
	checkAnswer(t, f.putGroupGrants(f.anna, b, "speakers", grantBody([]pgtype.UUID{s2})), 200, "")
	if got := f.listedSpeakers(f.bert); fmt.Sprint(got) != fmt.Sprint(sortedIDs(s1, s2)) {
		t.Errorf("bert lists %v, want speakers 1 and 2", got)
	}
	if got := f.listedSpeakers(f.carl); len(got) != 0 {
		t.Errorf("carl (no member) lists %v", got)
	}

	// Both groups grant speaker 1: listed once, from both groups.
	checkAnswer(t, f.putGroupGrants(f.anna, b, "speakers", grantBody([]pgtype.UUID{s1, s2})), 200, "")
	if got := f.listedSpeakers(f.bert); fmt.Sprint(got) != fmt.Sprint(sortedIDs(s1, s2)) {
		t.Errorf("bert lists %v, want speakers 1 and 2 once each", got)
	}
	r := f.rights(f.bert, f.bertID)
	if e, ok := effectiveOf(r.Effective.Speakers, s1); !ok || viaString(e) != fmt.Sprintf("userGroup:%s userGroup:%s", minID(a, b), maxID(a, b)) {
		t.Errorf("speaker 1 = %+v, %v, want Use from groups A and B", e, ok)
	}

	// Own grant on speaker 3, group grants on 1 and 2: the direct set has 3
	// only (FR-PERM-010).
	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "speakers", grantBody([]pgtype.UUID{s3})), 200, "")
	r = f.rights(f.anna, f.bertID)
	if got, want := grantsString(r.Direct.Speakers), wantGrants(map[pgtype.UUID]bool{s3: false}); got != want {
		t.Errorf("bert's direct speakers %s, want %s", got, want)
	}
	if len(r.Effective.Speakers) != 3 || r.IsAdmin || r.UserId != f.bertID.Bytes {
		t.Errorf("bert's rights = %+v, want three effective speakers", r)
	}

	// A direct Use and a group's Use and Manage on a room combine to both.
	room := f.d.room("Kitchen")
	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "rooms", grantBody([]pgtype.UUID{room})), 200, "")
	checkAnswer(t, f.putGroupGrants(f.anna, a, "rooms", grantBody([]pgtype.UUID{room}, room)), 200, "")
	if e, ok := effectiveOf(f.rights(f.bert, f.bertID).Effective.Rooms, room); !ok || !e.Use || !e.Manage || viaString(e) != "direct userGroup:"+a.String() {
		t.Errorf("room = %+v, %v, want Use and Manage from direct and group A", e, ok)
	}
	if ok, err := f.d.rights().CanManageRoom(t.Context(), Caller{UserID: f.bertID}, room); err != nil || !ok {
		t.Errorf("CanManageRoom = %v, %v", ok, err)
	}

	// Refused group replacements change nothing.
	checkFields(t, f.putGroupGrants(f.anna, a, "speakers", grantBody([]pgtype.UUID{newID()})),
		[]fieldJSON{{"/grants/0/itemId", ProblemUnknownItem}})
	checkAnswer(t, f.putGroupGrants(f.anna, unknownID, "speakers", grantBody([]pgtype.UUID{s1})), 404, errcode.NotFound)
	checkAnswer(t, f.putGroupGrants(f.bert, a, "speakers", grantBody([]pgtype.UUID{s1, s2, s3})), 403, errcode.Forbidden)
	checkAnswer(t, do(t, f.c, "PUT", f.srv.URL+"/api/v1/user-groups/"+a.String()+"/grants/speakers", grantBody([]pgtype.UUID{s3}), stateChanging("")), 401, errcode.Unauthenticated)
	resp = f.get("/user-groups/"+a.String(), f.anna)
	checkAnswer(t, resp, 200, "")
	if got, want := grantsString(decodeBody[appapi.UserGroupDetail](t, resp).Grants.Speakers), wantGrants(map[pgtype.UUID]bool{s1: false}); got != want {
		t.Errorf("group A after refused requests %s, want %s", got, want)
	}
}

// Verifies: FR-PERM-010 and FR-APP-011 (a standard user with Use on room
// "Patio" containing speaker "Deck" reads their own rights: Use on Deck
// through Patio; another user's rights are 404; administrators read any
// user), FR-PERM-007 (Use on a room containing A and B plus a direct grant
// on B: removing both from the room keeps Use on B only, and Manage stays
// with the room), FR-PERM-011 (an administrator has both rights on every
// item), NFR-PERM-001 (401, 404)
func TestGetUserRightsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGrantsFixture(t)
	patio := f.d.room("Patio")
	deck := f.d.speaker("Deck", "adopted", patio)
	other := f.d.speaker("Other", "adopted", patio)
	sg := f.d.speakerGroup("Everywhere", other)
	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "rooms", grantBody([]pgtype.UUID{patio}, patio)), 200, "")
	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "speakers", grantBody([]pgtype.UUID{other})), 200, "")
	checkAnswer(t, f.putUserGrants(f.anna, f.bertID, "speaker-groups", grantBody([]pgtype.UUID{sg})), 200, "")
	// Manage on room Patio gives no Manage on its speaker Deck (FR-PERM-007).
	checkAnswer(t, f.plain("PATCH", "/speakers/"+deck.String(), `{"name":"Porch"}`, f.bert), 403, errcode.Forbidden)

	r := f.rights(f.bert, f.bertID)
	e, ok := effectiveOf(r.Effective.Speakers, deck)
	if !ok || !e.Use || e.Manage || e.Name != "Deck" || viaString(e) != "room:"+patio.String() || viaRights(e) != "room:use" {
		t.Errorf("Deck = %+v, %v, want Use through Patio only", e, ok)
	}
	if e, ok := effectiveOf(r.Effective.Speakers, other); !ok || viaString(e) != "direct room:"+patio.String()+" speakerGroup:"+sg.String() {
		t.Errorf("Other = %+v, %v, want Use direct, through Patio and the speaker group", e, ok)
	}
	// Each source names what it gives (D-206): the room grant with Manage.
	if e, ok := effectiveOf(r.Effective.Rooms, patio); !ok || !e.Manage || viaRights(e) != "direct:use+manage" {
		t.Errorf("Patio = %+v, %v, want Use and Manage direct", e, ok)
	}
	if e, ok := effectiveOf(r.Effective.SpeakerGroups, sg); !ok || !e.Use || e.Manage || viaString(e) != "direct" {
		t.Errorf("speaker group = %+v, %v", e, ok)
	}

	// Both speakers leave the room: Deck goes, Other stays (direct, group).
	f.d.exec(`UPDATE speakers SET room_id = NULL WHERE room_id = $1`, patio)
	r = f.rights(f.bert, f.bertID)
	if _, ok := effectiveOf(r.Effective.Speakers, deck); ok {
		t.Error("Deck is still usable after leaving the room")
	}
	if e, ok := effectiveOf(r.Effective.Speakers, other); !ok || e.Manage || viaString(e) != "direct speakerGroup:"+sg.String() {
		t.Errorf("Other after leaving the room = %+v, %v", e, ok)
	}

	// Administrators read any user's rights and hold every right themselves.
	if got := f.rights(f.anna, f.bertID); got.UserId != f.bertID.Bytes || len(got.Effective.Speakers) != 1 {
		t.Errorf("anna reading bert = %+v", got)
	}
	a := f.rights(f.anna, f.annaID)
	if !a.IsAdmin || len(a.Effective.Speakers) != 2 || len(a.Effective.Rooms) != 1 || len(a.Effective.SpeakerGroups) != 1 {
		t.Errorf("anna's own rights = %+v, want every item", a)
	}
	for _, e := range append(append(a.Effective.Speakers, a.Effective.Rooms...), a.Effective.SpeakerGroups...) {
		if !e.Use || !e.Manage || viaString(e) != "administrator" || viaRights(e) != "administrator:use+manage" {
			t.Errorf("anna on %s = %+v, want both rights as administrator", e.Name, e)
		}
	}

	// Denials.
	checkAnswer(t, f.get("/users/"+f.bertID.String()+"/rights", f.carl), 404, errcode.NotFound)
	checkAnswer(t, f.get("/users/"+unknownUserID+"/rights", f.anna), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/users/"+f.bertID.String()+"/rights", "", nil), 401, errcode.Unauthenticated)
	if c := f.rights(f.carl, f.carlID); len(c.Effective.Speakers)+len(c.Effective.Rooms)+len(c.Effective.SpeakerGroups) != 0 {
		t.Errorf("carl's rights = %+v, want none", c)
	}
}

func minID(a, b pgtype.UUID) pgtype.UUID { return sortedIDs(a, b)[0] }
func maxID(a, b pgtype.UUID) pgtype.UUID { return sortedIDs(a, b)[1] }
