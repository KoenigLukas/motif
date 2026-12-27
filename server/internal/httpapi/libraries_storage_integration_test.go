//go:build integration

package httpapi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// Server-created libraries, writability and deletion with files against real
// PostgreSQL through the real HTTP stack (ADR 0063 points 2, 3 and 7,
// FEAT-021.5).

// dataRootFixture gives the fixture a temporary data root.
func dataRootFixture(t *testing.T, f *speakerFixture) *library.DataRoot {
	t.Helper()
	dr, err := library.NewDataRoot(filepath.Join(t.TempDir(), "library-data"))
	if err != nil {
		t.Fatal(err)
	}
	f.app.dataRoot = dr
	return dr
}

func libraryID(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	var u pgtype.UUID
	if err := u.Scan(id); err != nil {
		t.Fatal(err)
	}
	return u
}

// Verifies: FR-AUDIO-014 (a server_folder library without rootPath: the
// server makes <data root>/<id>, serverCreated, writable, canUpload for
// Manage only), FR-AUDIO-015 (nas_mount needs its root; a typed root in the
// data root is refused), FR-AUDIO-019 (a server-created root cannot be
// re-pointed; a failed folder keeps no row), DR-AUDIO-002, NFR-PERM-001
// (denials)
func TestCreateServerCreatedLibraryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	dr := dataRootFixture(t, f)
	f.rdb.roomGrant(f.bertID, f.rdb.room("Office"), false)
	f.drain()

	up := decodeLibrary(t, f.send("POST", "/libraries", `{"name":"Uploads","kind":"server_folder"}`, f.admin), 201)
	want := filepath.Join(dr.Path(), up.ID)
	if up.RootPath == nil || *up.RootPath != want || up.ServerCreated == nil || !*up.ServerCreated ||
		up.Writable == nil || !*up.Writable || !up.CanUpload || up.Published || up.Availability != "available" {
		t.Errorf("created = %+v", up)
	}
	if st, err := os.Stat(want); err != nil || !st.IsDir() {
		t.Errorf("folder %s: %v", want, err)
	}
	var created bool
	if err := f.pool.QueryRow(t.Context(), `SELECT server_created FROM audio_libraries WHERE id = $1`, libraryID(t, up.ID)).Scan(&created); err != nil || !created {
		t.Errorf("server_created = %v, %v", created, err)
	}

	// canUpload follows Manage: a Manage grant yes, a Use grant no; the
	// administrator-only members stay out of the reader projection.
	id := libraryID(t, up.ID)
	f.rdb.libraryGrant(f.bertID, id, true)
	f.rdb.libraryGrant(f.caraID, id, false)
	for _, tc := range []struct {
		name string
		d    device
		want bool
	}{{"manage holder", f.bert, true}, {"use holder", f.cara, false}} {
		items, raw := readLibraries(t, f.send("GET", "/libraries", "", tc.d))
		if len(items) != 1 || items[0].CanUpload != tc.want {
			t.Errorf("%s: items = %+v, want canUpload %v", tc.name, items, tc.want)
		}
		if _, ok := raw[0]["serverCreated"]; ok {
			t.Errorf("%s sees serverCreated", tc.name)
		}
		if _, ok := raw[0]["writable"]; ok {
			t.Errorf("%s sees writable", tc.name)
		}
	}
	items, _ := readLibraries(t, f.send("GET", "/libraries", "", f.admin))
	if len(items) != 1 || !items[0].CanUpload || items[0].ServerCreated == nil || !*items[0].ServerCreated {
		t.Errorf("admin list = %+v", items)
	}

	// nas_mount needs its root; a typed root in the data root is refused.
	checkFields(t, f.plain("POST", "/libraries", `{"name":"Share","kind":"nas_mount","expectedMountSource":"//nas/music"}`, f.admin),
		[]fieldJSON{{"/rootPath", ProblemRequired}})
	inside := filepath.Join(dr.Path(), "typed")
	if err := os.MkdirAll(inside, 0o750); err != nil {
		t.Fatal(err)
	}
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Inside", "server_folder", inside), f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Whole", "server_folder", dr.Path()), f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	// Verifies: NFR-SEC-001 (a typed root that contains the data root would
	// expose the other libraries' server-created folders: refused too)
	parent := filepath.Dir(dr.Path())
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Parent", "server_folder", parent), f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	checkFields(t, f.plain("POST", "/libraries", libraryBody("Everything", "server_folder", "/"), f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	if n := f.libraryCount(); n != 1 {
		t.Errorf("libraries = %d after refusals, want 1", n)
	}

	// A typed library is not server-created and is writable here.
	typed := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Typed", "server_folder", musicDir(t)), f.admin), 201)
	if typed.ServerCreated == nil || *typed.ServerCreated {
		t.Errorf("typed library serverCreated = %v", typed.ServerCreated)
	}

	// updateLibrary: the root of a server-created library cannot change, and
	// a typed one cannot move into the data root; a rename works.
	checkFields(t, f.plain("PATCH", "/libraries/"+up.ID, `{"rootPath":"`+musicDir(t)+`"}`, f.admin), []fieldJSON{{"/rootPath", ProblemNotChangeable}})
	checkFields(t, f.plain("PATCH", "/libraries/"+typed.ID, `{"rootPath":"`+inside+`"}`, f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	checkFields(t, f.plain("PATCH", "/libraries/"+typed.ID, `{"rootPath":"`+parent+`"}`, f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	checkFields(t, f.plain("PATCH", "/libraries/"+typed.ID, `{"rootPath":"/etc/ssl"}`, f.admin), []fieldJSON{{"/rootPath", ProblemInsideDataRoot}})
	renamed := decodeLibrary(t, f.send("PATCH", "/libraries/"+up.ID, `{"name":"Uploaded"}`, f.admin), 200)
	if renamed.RootPath == nil || *renamed.RootPath != want || renamed.ServerCreated == nil || !*renamed.ServerCreated {
		t.Errorf("renamed = %+v", renamed)
	}

	// A folder that cannot be created keeps no row: the data root lies below a file.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken, err := library.NewDataRoot(filepath.Join(blocker, "data"))
	if err != nil {
		t.Fatal(err)
	}
	f.app.dataRoot = broken
	before := f.libraryCount()
	checkAnswer(t, f.send("POST", "/libraries", `{"name":"Nowhere","kind":"server_folder"}`, f.admin), 500, errcode.InternalError)
	if n := f.libraryCount(); n != before {
		t.Errorf("libraries = %d after a failed folder, want %d", n, before)
	}

	checkAnswer(t, f.send("POST", "/libraries", `{"name":"Mine","kind":"server_folder"}`, f.bert), 403, errcode.Forbidden)
}

// Verifies: FR-AUDIO-019 (a server-created library is deleted with its
// files only with deleteFiles=true; without it nothing changes),
// FR-AUDIO-015 (a typed root keeps its files), D-176 (grant holders learn of
// the deletion), FR-AUDIO-012 (in use is refused first), NFR-PERM-001
func TestDeleteServerCreatedLibraryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	dr := dataRootFixture(t, f)
	up := decodeLibrary(t, f.send("POST", "/libraries", `{"name":"Uploads","kind":"server_folder"}`, f.admin), 201)
	file := filepath.Join(*up.RootPath, "song.flac")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := libraryID(t, up.ID)
	f.rdb.libraryGrant(f.bertID, id, true)
	f.drain()

	checkAnswer(t, f.send("DELETE", "/libraries/"+up.ID+"?deleteFiles=true", "", f.bert), 403, errcode.Forbidden)
	for _, q := range []string{"", "?deleteFiles=false"} {
		checkFields(t, f.plain("DELETE", "/libraries/"+up.ID+q, "", f.admin), []fieldJSON{{"deleteFiles", ProblemRequired}})
	}
	if _, err := os.Stat(file); err != nil || f.libraryCount() != 1 {
		t.Fatalf("a refused delete changed something: %v, %d libraries", err, f.libraryCount())
	}
	expect(t, "anna", f.adminSub)

	// In use: refused before the flag matters, files stay.
	session := f.rdb.id(`
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_room_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at, master_volume)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Office', 'active', 'connected', 'server', now(), 100)
		RETURNING id`, f.rdb.room("Office"))
	f.rdb.exec(`INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name, original_position) VALUES ($1, 0, $2, 'ref', 'song.flac', 0)`, session, id)
	checkAnswer(t, f.send("DELETE", "/libraries/"+up.ID+"?deleteFiles=true", "", f.admin), 409, errcode.LibraryInUse)
	if _, err := os.Stat(file); err != nil {
		t.Errorf("an in-use delete removed a file: %v", err)
	}
	f.rdb.exec(`DELETE FROM queue_items`)

	// A removal that fails after the commit is logged; the answer stays 204.
	f.app.dataRoot = func() *library.DataRoot {
		other, err := library.NewDataRoot(filepath.Join(t.TempDir(), "other"))
		if err != nil {
			t.Fatal(err)
		}
		return other
	}()
	other := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Typed", "server_folder", musicDir(t)), f.admin), 201)
	f.app.dataRoot = dr
	f.drain()

	checkAnswer(t, f.send("DELETE", "/libraries/"+up.ID+"?deleteFiles=true", "", f.admin), 204, "")
	if _, err := os.Stat(*up.RootPath); !os.IsNotExist(err) {
		t.Errorf("folder after delete: %v", err)
	}
	ev := change{events.TypeResourceDeleted, events.ResourceLibrary, mustUUID(t, up.ID)}
	expect(t, "anna", f.adminSub, ev)
	expect(t, "bert", f.bertSub, ev)
	expect(t, "cara", f.caraSub)

	// A typed root keeps its files, with or without the flag.
	typedDir := *other.RootPath
	checkAnswer(t, f.send("DELETE", "/libraries/"+other.ID+"?deleteFiles=true", "", f.admin), 204, "")
	if _, err := os.Stat(filepath.Join(typedDir, "track.flac")); err != nil {
		t.Errorf("deleting a typed library removed a file: %v", err)
	}
	if n := f.libraryCount(); n != 0 {
		t.Errorf("libraries = %d, want 0", n)
	}

	// A folder that cannot be removed: the library still goes, with 204.
	stuck := decodeLibrary(t, f.send("POST", "/libraries", `{"name":"Stuck","kind":"server_folder"}`, f.admin), 201)
	elsewhere, err := library.NewDataRoot(filepath.Join(t.TempDir(), "elsewhere"))
	if err != nil {
		t.Fatal(err)
	}
	f.app.dataRoot = elsewhere
	checkAnswer(t, f.send("DELETE", "/libraries/"+stuck.ID+"?deleteFiles=true", "", f.admin), 204, "")
	if _, err := os.Stat(*stuck.RootPath); err != nil {
		t.Errorf("a folder outside the data root was removed: %v", err)
	}
}
