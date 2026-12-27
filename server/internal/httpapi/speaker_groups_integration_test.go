//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// newGroupFixture is the fixture of the speaker tests: an administrator and
// four standard users, with the router's own admission of the group rules.
func newGroupFixture(t *testing.T) *speakerFixture { return newSpeakerFixture(t) }

type groupJSON struct {
	ID          string
	Name        string
	Description *string
	Symbol      *string
	Members     []struct {
		ID, Name string
		Online   bool
	}
	Playback struct{ State string }
	Rights   struct{ Use, Manage bool }
}

func groupUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		t.Fatal(err)
	}
	return u
}

func (g groupJSON) memberNames() []string {
	out := []string{}
	for _, m := range g.Members {
		out = append(out, m.Name)
	}
	return out
}

func decodeGroup(t *testing.T, resp *http.Response, status int) groupJSON {
	t.Helper()
	checkAnswer(t, resp, status, "")
	var g groupJSON
	if err := json.NewDecoder(resp.Body).Decode(&g); err != nil {
		t.Fatal(err)
	}
	return g
}

func (f *speakerFixture) listGroups(d device) []groupJSON {
	f.t.Helper()
	resp := f.plain("GET", "/speaker-groups", "", d)
	checkAnswer(f.t, resp, 200, "")
	var l struct{ Items []groupJSON }
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		f.t.Fatal(err)
	}
	return l.Items
}

func groupNames(l []groupJSON) []string {
	out := []string{}
	for _, g := range l {
		out = append(out, g.Name)
	}
	return out
}

func (f *speakerFixture) countGroups() (n int) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM speaker_groups`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *speakerFixture) members(group pgtype.UUID) []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT s.name FROM speaker_group_members m JOIN speakers s ON s.id = m.speaker_id WHERE m.group_id = $1 ORDER BY s.name`, group)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func (f *speakerFixture) drain() {
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)
}

// Verifies: FR-GRP-006 (list and read only with Use on the group, complete
// member list ordered by name, caller's rights), FR-PERM-004 (list holds
// only the groups within Use; hidden and missing groups are 404),
// IR-GRP-002 (400 for a malformed ID, 401 without a session)
func TestListAndGetSpeakerGroupsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGroupFixture(t)
	d := f.rdb
	deck := d.speaker("Deck", "adopted", pgtype.UUID{})
	grill := d.speaker("grill", "adopted", pgtype.UUID{})
	d.speaker("Pending", "pending", pgtype.UUID{})
	party := d.speakerGroup("Party", grill, deck)
	office := d.speakerGroup("Office")
	d.speakerGroup("Basement")
	d.speakerGroupGrant(f.bertID, party, false)
	d.speakerGroupGrant(f.caraID, office, true)
	ug := d.userGroup("Crew", f.doraID)
	d.speakerGroupGrant(ug, party, false)

	if got := groupNames(f.listGroups(f.admin)); !slices.Equal(got, []string{"Basement", "Office", "Party"}) {
		t.Errorf("admin list = %v", got)
	}
	bl := f.listGroups(f.bert)
	if len(bl) != 1 || bl[0].Name != "Party" || !slices.Equal(bl[0].memberNames(), []string{"Deck", "grill"}) ||
		!bl[0].Rights.Use || bl[0].Rights.Manage || bl[0].Playback.State != "idle" {
		t.Errorf("bert list = %+v", bl)
	}
	if got := groupNames(f.listGroups(f.cara)); !slices.Equal(got, []string{"Office"}) {
		t.Errorf("cara list = %v", got)
	}
	if got := groupNames(f.listGroups(f.dora)); !slices.Equal(got, []string{"Party"}) {
		t.Errorf("user group grant list = %v", got)
	}
	if got := f.listGroups(f.erin); len(got) != 0 {
		t.Errorf("no grant list = %v", got)
	}
	checkAnswer(t, f.get("/speaker-groups", device{}), 401, errcode.Unauthenticated)

	if g := decodeGroup(t, f.get("/speaker-groups/"+party.String(), f.bert), 200); g.Name != "Party" || len(g.Members) != 2 || !g.Rights.Use {
		t.Errorf("get = %+v", g)
	}
	if g := decodeGroup(t, f.plain("GET", "/speaker-groups/"+office.String(), "", f.cara), 200); !g.Rights.Manage || len(g.Members) != 0 {
		t.Errorf("get empty = %+v", g)
	}
	checkAnswer(t, f.plain("GET", "/speaker-groups/"+office.String(), "", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.plain("GET", "/speaker-groups/"+party.String(), "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("GET", "/speaker-groups/0190a8c0-0000-7000-8000-000000000999", "", f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("GET", "/speaker-groups/abc", "", f.admin), 400, errcode.InvalidRequest)
	checkAnswer(t, f.get("/speaker-groups/"+party.String(), device{}), 401, errcode.Unauthenticated)
}

// Verifies: FR-GRP-001 (administrator with and without members; standard
// user with Manage on every member gets direct Use and Manage; no members,
// or one unmanaged member, is 403 and creates neither group nor grant),
// FR-GRP-005 (unknown speaker rejected), DR-GRP-001 (trimmed name 1 to 100,
// description at most 1000, unique case-insensitively: 409 name_taken),
// IR-GRP-001 (stored group in the response, Location), IR-GRP-002,
// NFR-GRP-001 (a refused request changes nothing), FR-PERM-004 (a speaker
// without Use answers like an unknown one), NFR-PERM-001 (denial case),
// DR-GRP-001 (an optional symbol from the fixed set; omitted or null stores
// none)
func TestCreateSpeakerGroupWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGroupFixture(t)
	d := f.rdb
	deck := d.speaker("Deck", "adopted", pgtype.UUID{})
	grill := d.speaker("Grill", "adopted", pgtype.UUID{})
	porch := d.speaker("Porch", "adopted", pgtype.UUID{})
	hidden := d.speaker("Hidden", "adopted", pgtype.UUID{})
	d.speakerGrant(f.bertID, deck, true)
	d.speakerGrant(f.bertID, grill, true)
	d.speakerGrant(f.bertID, porch, false) // Use only
	f.drain()

	// Administrator: with members (validated against the contract), then empty.
	resp := do(t, f.c, "POST", f.srv.URL+"/api/v1/speaker-groups",
		`{"name":"  Party  ","description":"Outdoors","speakerIds":["`+deck.String()+`","`+grill.String()+`"]}`, stateChanging(access(f.admin.access)))
	g := decodeGroup(t, resp, 201)
	if g.Name != "Party" || g.Description == nil || *g.Description != "Outdoors" || !slices.Equal(g.memberNames(), []string{"Deck", "Grill"}) ||
		!g.Rights.Manage || resp.Header.Get("Location") != "/api/v1/speaker-groups/"+g.ID {
		t.Errorf("created = %+v, Location %q", g, resp.Header.Get("Location"))
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeakerGroup, groupUUID(t, g.ID)))
	expect(t, "bert", f.bertSub)
	g = decodeGroup(t, f.plain("POST", "/speaker-groups", `{"name":"Later"}`, f.admin), 201)
	if len(g.Members) != 0 || g.Symbol != nil {
		t.Errorf("empty group = %+v", g)
	}
	if g = decodeGroup(t, f.send("POST", "/speaker-groups", `{"name":"Disco","symbol":"music"}`, f.admin), 201); g.Symbol == nil || *g.Symbol != "music" {
		t.Errorf("created with a symbol = %+v", g)
	}
	if g = decodeGroup(t, f.send("POST", "/speaker-groups", `{"name":"Quiet","symbol":null}`, f.admin), 201); g.Symbol != nil {
		t.Errorf("null symbol stored %q", *g.Symbol)
	}
	var grants int
	count := func() {
		if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM speaker_group_grants`).Scan(&grants); err != nil {
			t.Fatal(err)
		}
	}
	count()
	if grants != 0 {
		t.Errorf("administrator creation made %d grants", grants)
	}
	f.drain()

	// Standard user: Manage on every member; creator gets Use and Manage.
	g = decodeGroup(t, f.plain("POST", "/speaker-groups", `{"name":"Mine","speakerIds":["`+deck.String()+`"]}`, f.bert), 201)
	if !g.Rights.Use || !g.Rights.Manage || !slices.Equal(g.memberNames(), []string{"Deck"}) {
		t.Errorf("bert created = %+v", g)
	}
	if got := groupNames(f.listGroups(f.bert)); !slices.Equal(got, []string{"Mine"}) {
		t.Errorf("bert list = %v", got)
	}
	count()
	if grants != 1 {
		t.Errorf("grants = %d, want 1", grants)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeakerGroup, groupUUID(t, g.ID)))
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeakerGroup, groupUUID(t, g.ID)))
	expect(t, "cara", f.caraSub)
	before := f.countGroups()

	// Refusals create nothing.
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"Empty"}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"Empty","speakerIds":[]}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"Two","speakerIds":["`+deck.String()+`","`+porch.String()+`"]}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"Two","speakerIds":["`+deck.String()+`"]}`, f.cara), 400, errcode.ValidationFailed)
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"Hid","speakerIds":["`+hidden.String()+`"]}`, f.bert), 400, errcode.ValidationFailed)
	checkFields(t, f.plain("POST", "/speaker-groups", `{"name":"Ghost","speakerIds":["0190a8c0-0000-7000-8000-000000000999"]}`, f.admin),
		[]fieldJSON{{"/speakerIds/0", ProblemUnknownSpeaker}})
	pending := d.speaker("Pending", "pending", pgtype.UUID{})
	checkFields(t, f.plain("POST", "/speaker-groups", `{"name":"Ghost","speakerIds":["`+pending.String()+`"]}`, f.admin),
		[]fieldJSON{{"/speakerIds/0", ProblemUnknownSpeaker}})
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"Ghost"}`, device{}), 401, errcode.Unauthenticated)
	// Field rules and duplicate names.
	checkFields(t, f.plain("POST", "/speaker-groups", `{"name":"   "}`, f.admin), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("POST", "/speaker-groups", `{"name":"`+repeat("x", 101)+`"}`, f.admin), []fieldJSON{{"/name", ProblemTooLong}})
	checkFields(t, f.plain("POST", "/speaker-groups", `{"name":"Ok","description":"`+repeat("x", 1001)+`"}`, f.admin), []fieldJSON{{"/description", ProblemTooLong}})
	checkFields(t, f.plain("POST", "/speaker-groups", `{"name":"Ok","symbol":"rocket"}`, f.admin), []fieldJSON{{"/symbol", ProblemUnknownValue}})
	checkAnswer(t, f.plain("POST", "/speaker-groups", `{"name":"  party  "}`, f.admin), 409, errcode.NameTaken)
	if f.countGroups() != before {
		t.Errorf("a refused request created a group")
	}
	count()
	if grants != 1 {
		t.Errorf("refused requests left %d grants, want 1", grants)
	}
	expect(t, "anna", f.adminSub)
}

// Verifies: FR-GRP-002 (Manage holder renames, clears the description, omitted
// members stay), IR-GRP-001 (response lists the stored group; mismatched or
// unknown body id rejected), FR-GRP-005 (add and remove lists, shared speakers
// keep their other memberships, a group persists when empty, Manage needed on
// every affected speaker, unknown speaker rejected), NFR-GRP-001 (the whole
// request applies or none of it), IR-GRP-001 (a speaker in both lists),
// FR-PERM-004 (Use without Manage 403, no Use 404), IR-GRP-002, FR-GRP-004
// (409 target_playing naming the session, no change), NFR-PERM-001.
// FR-GRP-002 and DR-GRP-001 for the symbol (set, kept when omitted, cleared
// by null, an unknown value refused, Manage needed, a symbol-only change
// re-read like a rename)
func TestUpdateSpeakerGroupWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGroupFixture(t)
	d := f.rdb
	deck := d.speaker("Deck", "adopted", pgtype.UUID{})
	grill := d.speaker("Grill", "adopted", pgtype.UUID{})
	porch := d.speaker("Porch", "adopted", pgtype.UUID{})
	party := d.speakerGroup("Party", deck, grill)
	patio := d.speakerGroup("Patio", deck)
	d.speakerGroup("Taken")
	d.speakerGroupGrant(f.bertID, party, true)
	d.speakerGrant(f.bertID, deck, true)
	d.speakerGrant(f.bertID, grill, true)
	d.speakerGroupGrant(f.caraID, party, false) // Use only
	path := "/speaker-groups/" + party.String()
	f.drain()

	// Rename keeps the description and the members; clearing the description.
	decodeGroup(t, f.plain("PATCH", path, `{"description":"Outdoors"}`, f.bert), 200)
	g := decodeGroup(t, f.plain("PATCH", path, `{"name":"  Barbecue "}`, f.bert), 200)
	if g.Name != "Barbecue" || g.Description == nil || *g.Description != "Outdoors" || !slices.Equal(g.memberNames(), []string{"Deck", "Grill"}) {
		t.Errorf("renamed = %+v", g)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeakerGroup, party), changed(events.ResourceSpeakerGroup, party))
	expect(t, "cara", f.caraSub, changed(events.ResourceSpeakerGroup, party), changed(events.ResourceSpeakerGroup, party))
	expect(t, "erin", f.erinSub)
	for _, body := range []string{`{"description":null}`, `{"description":""}`} {
		decodeGroup(t, f.plain("PATCH", path, `{"description":"x"}`, f.bert), 200)
		if g = decodeGroup(t, f.plain("PATCH", path, body, f.bert), 200); g.Description != nil || g.Name != "Barbecue" || len(g.Members) != 2 {
			t.Errorf("%s gave %+v", body, g)
		}
	}
	f.drain()

	// The symbol; a symbol-only change gives the group's users speakerGroup
	// changed, as a rename does.
	storedSymbol := func() (sym *string) {
		t.Helper()
		if err := f.pool.QueryRow(t.Context(), `SELECT symbol FROM speaker_groups WHERE id = $1`, party).Scan(&sym); err != nil {
			t.Fatal(err)
		}
		return
	}
	if g = decodeGroup(t, f.send("PATCH", path, `{"symbol":"flame"}`, f.bert), 200); g.Symbol == nil || *g.Symbol != "flame" || g.Name != "Barbecue" {
		t.Errorf("symbol set = %+v", g)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeakerGroup, party))
	expect(t, "cara", f.caraSub, changed(events.ResourceSpeakerGroup, party))
	expect(t, "erin", f.erinSub)
	if g = decodeGroup(t, f.send("PATCH", path, `{"description":"Grill night"}`, f.bert), 200); g.Symbol == nil || *g.Symbol != "flame" {
		t.Errorf("an omitted symbol changed: %+v", g)
	}
	checkFields(t, f.plain("PATCH", path, `{"symbol":"rocket"}`, f.bert), []fieldJSON{{"/symbol", ProblemUnknownValue}})
	checkAnswer(t, f.send("PATCH", path, `{"symbol":"bed"}`, f.cara), 403, errcode.Forbidden)
	if sym := storedSymbol(); sym == nil || *sym != "flame" {
		t.Errorf("refused symbol changes left %v", sym)
	}
	if g = decodeGroup(t, f.send("PATCH", path, `{"symbol":null}`, f.bert), 200); g.Symbol != nil || storedSymbol() != nil {
		t.Errorf("null kept the symbol: %+v", g)
	}
	f.drain()

	// Add and remove lists change exactly the named speakers; the users of the
	// group gain and lose Use on them (speaker events), a validated answer.
	d.speakerGrant(f.bertID, porch, true)
	resp := do(t, f.c, "PATCH", f.srv.URL+"/api/v1"+path, `{"addSpeakerIds":["`+porch.String()+`"],"removeSpeakerIds":["`+grill.String()+`"]}`, stateChanging(access(f.bert.access)))
	if g = decodeGroup(t, resp, 200); !slices.Equal(g.memberNames(), []string{"Deck", "Porch"}) {
		t.Errorf("members = %v", g.memberNames())
	}
	expect(t, "cara", f.caraSub, changed(events.ResourceSpeakerGroup, party), changed(events.ResourceSpeaker, porch), changed(events.ResourceSpeaker, grill))
	expect(t, "erin", f.erinSub)
	f.drain()
	// A shared speaker keeps its other membership; the group persists empty.
	decodeGroup(t, f.plain("PATCH", "/speaker-groups/"+patio.String(), `{"removeSpeakerIds":["`+deck.String()+`"]}`, f.admin), 200)
	if got := f.members(patio); len(got) != 0 {
		t.Errorf("patio members = %v", got)
	}
	if got := f.members(party); !slices.Equal(got, []string{"Deck", "Porch"}) {
		t.Errorf("party members after patio edit = %v", got)
	}

	// Refusals change nothing.
	decodeGroup(t, f.plain("PATCH", path, `{"description":"keep"}`, f.bert), 200)
	state := func() string {
		var s string
		if err := f.pool.QueryRow(t.Context(), `SELECT g.name || '/' || coalesce(g.description, '-') || '/' ||
			(SELECT coalesce(string_agg(s.name, ',' ORDER BY s.name), '') FROM speaker_group_members m JOIN speakers s ON s.id = m.speaker_id WHERE m.group_id = g.id)
			FROM speaker_groups g WHERE g.id = $1`, party).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := state()
	unmanaged := d.speaker("Unmanaged", "adopted", pgtype.UUID{})
	d.speakerGrant(f.bertID, unmanaged, false)
	hidden := d.speaker("Hidden", "adopted", pgtype.UUID{})
	f.drain()
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Renamed","addSpeakerIds":["`+grill.String()+`","`+unmanaged.String()+`"]}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("PATCH", path, `{"removeSpeakerIds":["`+deck.String()+`"]}`, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Renamed"}`, f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Renamed"}`, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("PATCH", "/speaker-groups/0190a8c0-0000-7000-8000-000000000999", `{"name":"Ghost"}`, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Renamed"}`, device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.plain("PATCH", path, `{"name":"Renamed","addSpeakerIds":["`+hidden.String()+`"]}`, f.bert), 400, errcode.ValidationFailed)
	checkFields(t, f.plain("PATCH", path, `{"name":"Renamed","addSpeakerIds":["0190a8c0-0000-7000-8000-000000000999"]}`, f.admin),
		[]fieldJSON{{"/addSpeakerIds/0", ProblemUnknownSpeaker}})
	checkFields(t, f.plain("PATCH", path, `{"addSpeakerIds":["`+grill.String()+`"],"removeSpeakerIds":["`+grill.String()+`"]}`, f.admin),
		[]fieldJSON{{"/removeSpeakerIds/0", ProblemInBothLists}})
	checkFields(t, f.plain("PATCH", path, `{"id":"`+patio.String()+`","name":"Renamed"}`, f.admin), []fieldJSON{{"/id", "unknown_member"}})
	checkFields(t, f.plain("PATCH", path, `{"name":"  "}`, f.admin), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("PATCH", path, `{"description":"`+repeat("x", 1001)+`"}`, f.admin), []fieldJSON{{"/description", ProblemTooLong}})
	checkAnswer(t, f.plain("PATCH", path, `{"name":"TAKEN","addSpeakerIds":["`+grill.String()+`"]}`, f.admin), 409, errcode.NameTaken)
	checkAnswer(t, f.plain("PATCH", path, `{}`, f.admin), 400, errcode.ValidationFailed)
	if got := state(); got != want {
		t.Errorf("a refused request changed the group: %q, was %q", got, want)
	}
	expect(t, "anna", f.adminSub)
	expect(t, "bert", f.bertSub)

	// A playing group's membership cannot change; metadata can.
	var session pgtype.UUID
	d.exec(`INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_group_id, source, display_name, lifecycle, source_status, coordinator, master_volume, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'x', 'active', 'playing', 'server', 50, now())`, party)
	if err := f.pool.QueryRow(t.Context(), `SELECT id FROM playback_sessions WHERE origin_group_id = $1`, party).Scan(&session); err != nil {
		t.Fatal(err)
	}
	resp = f.plain("PATCH", path, `{"addSpeakerIds":["`+grill.String()+`"]}`, f.admin)
	if resp.StatusCode != 409 {
		t.Fatalf("playing group answered %d", resp.StatusCode)
	}
	var e struct {
		Error struct {
			Code    string
			Details struct{ SessionID string }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error.Code != string(errcode.TargetPlaying) || e.Error.Details.SessionID != uuidString(session) {
		t.Errorf("answer = %+v, %v", e, err)
	}
	checkAnswer(t, f.plain("PATCH", path, `{"removeSpeakerIds":["`+deck.String()+`"]}`, f.admin), 409, errcode.TargetPlaying)
	decodeGroup(t, f.plain("PATCH", path, `{"name":"While playing"}`, f.admin), 200)
	d.exec(`DELETE FROM playback_sessions`)
	if g = decodeGroup(t, f.plain("PATCH", path, `{"addSpeakerIds":["`+grill.String()+`"]}`, f.admin), 200); len(g.Members) != 3 {
		t.Errorf("after playback: %v", g.memberNames())
	}
}

// Verifies: FR-GRP-003 (a Manage holder deletes; members stay adopted;
// grants and inherited Use go; Use alone is 403), FR-PERM-004 (hidden or
// missing group 404), IR-GRP-002, NFR-PERM-001, FR-PERM-007 (inherited Use
// ends: speaker events reach the former users)
func TestDeleteSpeakerGroupWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newGroupFixture(t)
	d := f.rdb
	deck := d.speaker("Deck", "adopted", pgtype.UUID{})
	grill := d.speaker("Grill", "adopted", pgtype.UUID{})
	party := d.speakerGroup("Party", deck, grill)
	other := d.speakerGroup("Other", deck)
	d.speakerGroupGrant(f.bertID, party, true)
	d.speakerGroupGrant(f.caraID, party, false) // Use only; her only access to Deck
	d.speakerGroupGrant(f.doraID, other, true)
	path := "/speaker-groups/" + party.String()
	if len(f.list(f.cara)) != 2 {
		t.Fatalf("cara sees %v before", names(f.list(f.cara)))
	}
	f.drain()

	// Refusals first: Use only is 403, no Use is 404.
	checkAnswer(t, f.plain("DELETE", path, "", f.cara), 403, errcode.Forbidden)
	checkAnswer(t, f.plain("DELETE", path, "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("DELETE", path, "", f.dora), 404, errcode.NotFound)
	checkAnswer(t, f.plain("DELETE", path, "", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.plain("DELETE", "/speaker-groups/0190a8c0-0000-7000-8000-000000000999", "", f.admin), 404, errcode.NotFound)
	if f.countGroups() != 2 {
		t.Fatal("a refused delete removed a group")
	}
	expect(t, "cara", f.caraSub)

	resp := do(t, f.c, "DELETE", f.srv.URL+"/api/v1"+path, "", stateChanging(access(f.bert.access)))
	checkAnswer(t, resp, 200, "")
	if f.countGroups() != 1 {
		t.Error("group not deleted")
	}
	var members, grants, speakers int
	for sql, p := range map[string]*int{
		`SELECT count(*) FROM speaker_group_members WHERE group_id = $1`:        &members,
		`SELECT count(*) FROM speaker_group_grants WHERE speaker_group_id = $1`: &grants,
	} {
		if err := f.pool.QueryRow(t.Context(), sql, party).Scan(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM speakers WHERE adoption_state = 'adopted'`).Scan(&speakers); err != nil {
		t.Fatal(err)
	}
	if members != 0 || grants != 0 || speakers != 2 {
		t.Errorf("members %d grants %d speakers %d", members, grants, speakers)
	}
	if got := f.list(f.cara); len(got) != 0 {
		t.Errorf("cara still sees %v", names(got))
	}
	expect(t, "cara", f.caraSub, deleted(events.ResourceSpeakerGroup, party), changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, grill))
	expect(t, "anna", f.adminSub, deleted(events.ResourceSpeakerGroup, party), changed(events.ResourceSpeaker, deck), changed(events.ResourceSpeaker, grill))
	expect(t, "erin", f.erinSub)
	checkAnswer(t, f.plain("GET", path, "", f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.plain("DELETE", path, "", f.admin), 404, errcode.NotFound)
}
