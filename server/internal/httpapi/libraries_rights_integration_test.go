//go:build integration

package httpapi

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// Library rights against real PostgreSQL (D-176, ADR 0063 point 9): Use from
// publication, from a direct or user-group grant, Manage from a grant,
// administrators; the use:library and manage:library rules, listLibraries
// visibility and Library.rights through the real HTTP stack; the file start
// and append gates; the `library` event audience.

// library stores a library row by SQL with the given state.
func (d *rightsDB) library(name string, published, enabled bool) pgtype.UUID {
	return d.id(`
		INSERT INTO audio_libraries (id, name, kind, root_path, enabled, published, availability, created_at, updated_at)
		VALUES (uuidv7(), $1, 'server_folder', '/srv/' || $1, $2, $3, 'available', now(), now())
		RETURNING id`, name, enabled, published)
}

func (d *rightsDB) libraryGrant(owner, library pgtype.UUID, manage bool) {
	d.grant("library_grants", "library_id", owner, library, manage)
}

func (d *rightsDB) libraryRights(c Caller, library pgtype.UUID) ItemRights {
	d.t.Helper()
	ir, err := d.rights().Library(d.t.Context(), c, library)
	if err != nil {
		d.t.Fatal(err)
	}
	return ir
}

// Verifies: FR-PERM-002 (Manage implies Use; Manage only from a grant with
// Manage), FR-PERM-003 (grants of the user's own set and of their user
// groups add up), FR-PERM-010, FR-AUDIO-013 (Use through publication needs a
// published, enabled library and Use on a playback target; a grant opens an
// unpublished one, not a disabled one, which also admits no listLibraries;
// FEAT-021), FR-PERM-011 (administrators), D-176
func TestLibraryRightsGrantPathsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	d := newRightsDB(t)
	room := d.room("Office")
	public := d.library("Public", true, true)
	private := d.library("Private", false, true)
	disabled := d.library("Disabled", true, false)

	user := func(name string) Caller { return Caller{UserID: d.sdb.user(name, false)} }
	reader, direct, viaGroup := user("reader"), user("direct"), user("viagroup")
	manager, mixed, nobody := user("manager"), user("mixed"), user("nobody")
	admin := Caller{UserID: d.sdb.user("admin", true), IsAdmin: true}
	d.roomGrant(reader.UserID, room, false)
	d.libraryGrant(direct.UserID, private, false)
	d.libraryGrant(d.userGroup("Family", viaGroup.UserID), private, false)
	d.libraryGrant(manager.UserID, private, true)
	d.libraryGrant(manager.UserID, disabled, false)
	disabledOnly, disabledViaGroup := user("disabledonly"), user("disabledviagroup")
	d.libraryGrant(disabledOnly.UserID, disabled, true)
	d.libraryGrant(d.userGroup("Archive", disabledViaGroup.UserID), disabled, false)
	// FR-PERM-003: a user group adds Manage to a direct Use grant.
	d.libraryGrant(mixed.UserID, private, false)
	d.libraryGrant(d.userGroup("Editors", mixed.UserID), private, true)

	for _, tc := range []struct {
		name    string
		c       Caller
		library pgtype.UUID
		want    ItemRights
	}{
		{"publication reader, published", reader, public, useOnly},
		{"publication reader, unpublished", reader, private, noRights},
		{"publication reader, disabled", reader, disabled, noRights},
		{"no target Use, published", nobody, public, noRights},
		{"direct grant, unpublished", direct, private, useOnly},
		{"direct grant elsewhere", direct, public, noRights},
		{"user-group grant", viaGroup, private, useOnly},
		{"manage grant", manager, private, useManage},
		{"grant on a disabled library", manager, disabled, noRights},
		{"administrator, disabled", admin, disabled, useManage},
		{"user group adds Manage", mixed, private, useManage},
		{"administrator, unpublished", admin, private, useManage},
		{"administrator, unknown", admin, newID(), missing},
		{"unknown library", direct, newID(), missing},
	} {
		if got := d.libraryRights(tc.c, tc.library); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}

	// library_browse: a library grant alone admits (D-176).
	for _, tc := range []struct {
		name string
		c    Caller
		want bool
	}{
		{"reader", reader, true}, {"grant only", direct, true}, {"via user group", viaGroup, true}, {"nobody", nobody, false}, {"admin", admin, true},
		{"grant only on a disabled library", disabledOnly, false}, {"group grant only on a disabled library", disabledViaGroup, false},
	} {
		got, err := d.rights().CanBrowseLibraries(t.Context(), tc.c)
		if err != nil || got != tc.want {
			t.Errorf("CanBrowseLibraries(%s) = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}

	// Rights follow grant changes on the next read.
	d.exec(`DELETE FROM library_grants WHERE library_id = $1`, private)
	if got := d.libraryRights(direct, private); got != noRights {
		t.Errorf("direct after revocation: %+v", got)
	}
}

type rightsLibraryJSON struct {
	Name   string
	Rights struct{ Use, Manage bool }
}

func (f *speakerFixture) libraryRightsList(dev device) []rightsLibraryJSON {
	f.t.Helper()
	resp := f.get("/libraries", dev)
	checkAnswer(f.t, resp, 200, "")
	var l struct{ Items []rightsLibraryJSON }
	if err := json.NewDecoder(resp.Body).Decode(&l); err != nil {
		f.t.Fatal(err)
	}
	return l.Items
}

// Verifies: FR-PERM-004 / FR-PERM-005 (no Use on a library answers 404,
// exactly as a missing one), FR-PERM-002 (Use without Manage on a
// manage:library operation is 403), FR-PERM-010, FR-AUDIO-013 (listLibraries
// shows a grant holder the granted libraries whatever their publication or
// availability, also without Use on a playback target; browsing an
// unavailable granted library is 409), FR-APP-014 (Library.rights is the
// caller's effective rights), NFR-PERM-001 (denials of every use:library
// and manage:library operation), D-176
func TestLibraryRulesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	d.roomGrant(f.bertID, d.room("Office"), false) // bert: Use on a playback target only
	f.drain()

	musicRoot, privateRoot := musicDir(t), musicDir(t)
	music := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Music", "server_folder", musicRoot), f.admin), 201)
	decodeLibrary(t, f.send("POST", "/libraries/"+music.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	private := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Private", "server_folder", privateRoot), f.admin), 201)
	privateID := pgtype.UUID{}
	_ = privateID.Scan(private.ID)
	d.libraryGrant(f.caraID, privateID, false)                        // cara: Use, no target grant
	d.libraryGrant(d.userGroup("Editors", f.doraID), privateID, true) // dora: Manage through a user group
	f.drain()

	// listLibraries: visibility and rights per caller.
	type row struct {
		name        string
		use, manage bool
	}
	rows := func(l []rightsLibraryJSON) []row {
		out := []row{}
		for _, x := range l {
			out = append(out, row{x.Name, x.Rights.Use, x.Rights.Manage})
		}
		return out
	}
	for _, tc := range []struct {
		name string
		dev  device
		want []row
	}{
		{"admin", f.admin, []row{{"Music", true, true}, {"Private", true, true}}},
		{"bert", f.bert, []row{{"Music", true, false}}},
		{"cara", f.cara, []row{{"Private", true, false}}},
		{"dora", f.dora, []row{{"Private", true, true}}},
	} {
		if got := rows(f.libraryRightsList(tc.dev)); !slices.Equal(got, tc.want) {
			t.Errorf("%s list = %v, want %v", tc.name, got, tc.want)
		}
	}
	checkAnswer(t, f.get("/libraries", f.erin), 403, errcode.Forbidden)

	// browseLibrary (use:library).
	f.browse(private.ID, "", f.cara)
	f.browse(private.ID, "", f.dora)
	f.browse(private.ID, "", f.admin)
	f.browse(music.ID, "", f.bert)
	checkAnswer(t, f.get("/libraries/"+private.ID+"/items", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.get("/libraries/"+music.ID+"/items", f.cara), 404, errcode.NotFound) // no target Use
	checkAnswer(t, f.get("/libraries/"+music.ID+"/items", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.get("/libraries/"+music.ID+"/items", device{}), 401, errcode.Unauthenticated)

	// The manage:library operations (their handlers exist since FEAT-021.9
	// and FEAT-021.10): authorization answers first. No Use is 404; Use
	// without Manage on manage:library is 403. A Manage caller is admitted
	// and gets the handler's own answer, whatever it is (the DELETE removes
	// the fixture's track.flac). Sent without contract validation: the
	// requests are deliberately incomplete; the cover of a file without
	// a picture is a 404 of its own (FEAT-021.18).
	item := itemIDOf("track.flac")
	manageOps := []struct{ method, path, body string }{
		{"POST", "/libraries/" + private.ID + "/files?name=a.flac", ""},
		{"POST", "/libraries/" + private.ID + "/folders", `{"name":"New"}`},
		{"DELETE", "/libraries/" + private.ID + "/items/" + item, ""},
		{"PUT", "/libraries/" + private.ID + "/order", `{"itemIds":[]}`},
	}
	message := func(method, path, body string, dev device) (int, string) {
		t.Helper()
		resp := f.plain(method, path, body, dev)
		var e envelope
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return resp.StatusCode, e.Error.Message
	}
	for _, op := range manageOps {
		if st, msg := message(op.method, op.path, op.body, f.bert); st != 404 || msg != "No such resource." {
			t.Errorf("%s %s as bert = %d %q, want 404", op.method, op.path, st, msg)
		}
		if st, msg := message(op.method, op.path, op.body, f.cara); st != 403 || msg != "This operation needs the Manage right on the library." {
			t.Errorf("%s %s as cara = %d %q, want 403 for Use only", op.method, op.path, st, msg)
		}
		if st, msg := message(op.method, op.path, op.body, f.dora); msg == "No such resource." || msg == "This operation needs the Manage right on the library." {
			t.Errorf("%s %s as dora (Manage) refused: %d %q", op.method, op.path, st, msg)
		}
	}
	cover := "/libraries/" + private.ID + "/covers/" + item
	if st, _ := message("GET", cover, "", f.bert); st != 404 {
		t.Errorf("getLibraryCover as bert = %d, want 404", st)
	}
	if st, msg := message("GET", cover, "", f.cara); msg == "No such resource." {
		t.Errorf("getLibraryCover as cara refused: %d %q", st, msg)
	}

	// A granted library stays listed while unavailable; browsing it is 409
	// (Use first, then availability).
	if err := os.RemoveAll(privateRoot); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.get("/libraries/"+private.ID+"/items", f.cara), 409, errcode.LibraryUnavailable)
	checkAnswer(t, f.get("/libraries/"+private.ID+"/items", f.bert), 404, errcode.NotFound)
	if got := rows(f.libraryRightsList(f.cara)); !slices.Equal(got, []row{{"Private", true, false}}) {
		t.Errorf("cara list while unavailable = %v", got)
	}
	f.drain()

	// The availability change reached the grant holder (library event
	// audience, D-176); erin holds nothing and bert only a target grant.
	if err := os.MkdirAll(privateRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	f.browse(private.ID, "", f.cara)
	ev := change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, private.ID)}
	expect(t, "anna", f.adminSub, ev)
	expect(t, "cara", f.caraSub, ev)
	expect(t, "bert", f.bertSub)
	expect(t, "erin", f.erinSub)

	// Revoking the grant hides the library on the next request.
	d.exec(`DELETE FROM library_grants WHERE permission_set_id IN (SELECT id FROM permission_sets WHERE user_id = $1)`, f.caraID)
	checkAnswer(t, f.get("/libraries/"+private.ID+"/items", f.cara), 404, errcode.NotFound)
	checkAnswer(t, f.get("/libraries", f.cara), 403, errcode.Forbidden)

	// A disabled library is invisible and unusable for everyone but an
	// administrator, grant or not (FEAT-021): not listed, 404 on browse and
	// on manage operations, and a grant on it alone no longer admits
	// listLibraries. The grant holders still get the event that disables it
	// and drop it on their next read; getUserRights still lists the grant.
	d.libraryGrant(f.caraID, privateID, false)
	d.libraryGrant(f.bertID, privateID, false)
	f.drain()
	if got := rows(f.libraryRightsList(f.bert)); !slices.Equal(got, []row{{"Music", true, false}, {"Private", true, false}}) {
		t.Errorf("bert list with a grant = %v", got)
	}
	decodeLibrary(t, f.send("PATCH", "/libraries/"+private.ID, `{"enabled":false}`, f.admin), 200)
	expect(t, "anna", f.adminSub, ev)
	expect(t, "bert (grant holder)", f.bertSub, ev)
	expect(t, "cara (grant holder)", f.caraSub, ev)
	expect(t, "erin", f.erinSub)
	if got := rows(f.libraryRightsList(f.bert)); !slices.Equal(got, []row{{"Music", true, false}}) {
		t.Errorf("bert list after the disable = %v, want Music only", got)
	}
	checkAnswer(t, f.get("/libraries", f.cara), 403, errcode.Forbidden) // her only grant is on the disabled library
	checkAnswer(t, f.get("/libraries", f.dora), 403, errcode.Forbidden)
	for _, dev := range []device{f.bert, f.cara, f.dora} {
		checkAnswer(t, f.get("/libraries/"+private.ID+"/items", dev), 404, errcode.NotFound)
	}
	for _, op := range manageOps {
		if st, msg := message(op.method, op.path, op.body, f.dora); st != 404 || msg != "No such resource." {
			t.Errorf("%s %s as dora (Manage) on a disabled library = %d %q, want 404", op.method, op.path, st, msg)
		}
	}
	if got := rows(f.libraryRightsList(f.admin)); !slices.Equal(got, []row{{"Music", true, true}, {"Private", true, true}}) {
		t.Errorf("admin list after the disable = %v", got)
	}
	f.browse(private.ID, "", f.admin)
	resp := f.get("/users/"+f.caraID.String()+"/rights", f.admin)
	checkAnswer(t, resp, 200, "")
	if e, ok := effectiveOf(decodeBody[appapi.UserRights](t, resp).Effective.Libraries, privateID); !ok || !e.Use {
		t.Errorf("cara's effective libraries lack the disabled library's grant: %+v, %v", e, ok)
	}
}
