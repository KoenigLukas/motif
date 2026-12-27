//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// libraryManageFixture has a published "Music" and an unpublished "Books"
// library, bert eligible as a reader (Use on a room) and the queue of a
// session ready to reference a library.
type libraryManageFixture struct {
	*speakerFixture
	music, books libraryJSON
	musicDir     string
	session      pgtype.UUID
}

func newLibraryManageFixture(t *testing.T) *libraryManageFixture {
	t.Helper()
	f := &libraryManageFixture{speakerFixture: newSpeakerFixture(t)}
	room := f.rdb.room("Office")
	f.rdb.roomGrant(f.bertID, room, false)
	f.musicDir = musicDir(t)
	f.music = decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Music", "server_folder", f.musicDir), f.admin), 201)
	f.books = decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Books", "server_folder", musicDir(t)), f.admin), 201)
	decodeLibrary(t, f.send("POST", "/libraries/"+f.music.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	f.session = f.rdb.id(`
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_room_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at, master_volume)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Office', 'active', 'connected', 'server', now(), 100)
		RETURNING id`, room)
	f.drain()
	return f
}

func (f *libraryManageFixture) queue(library string) {
	f.t.Helper()
	f.rdb.exec(`INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name, original_position) VALUES ($1, 0, $2, 'ref', 'track.flac', 0)`, f.session, library)
}

// checkInUse expects 409 library_in_use naming the fixture's session in
// details.sessionId (FR-AUDIO-012 "name the affected sessions") and exactly
// the given sessions, in ID order, in details.sessionIds (D-207); none given
// means no sessionIds (deleteLibraryItem).
func (f *libraryManageFixture) checkInUse(resp *http.Response, all ...pgtype.UUID) {
	f.t.Helper()
	body, _ := io.ReadAll(resp.Body)
	var e struct {
		Error struct {
			Code    string
			Details struct {
				SessionID  string   `json:"sessionId"`
				SessionIDs []string `json:"sessionIds"`
			}
		}
	}
	if err := json.Unmarshal(body, &e); err != nil {
		f.t.Fatalf("answer %s: %v", body, err)
	}
	want := make([]string, len(all))
	for i, s := range all {
		want[i] = uuid.UUID(s.Bytes).String()
	}
	if resp.StatusCode != 409 || e.Error.Code != string(errcode.LibraryInUse) || e.Error.Details.SessionID != uuid.UUID(f.session.Bytes).String() ||
		strings.Join(e.Error.Details.SessionIDs, " ") != strings.Join(want, " ") {
		f.t.Errorf("answered %d %s, want 409 library_in_use with sessionId %s and sessionIds %v", resp.StatusCode, body, uuid.UUID(f.session.Bytes), want)
	}
}

// Verifies: FR-AUDIO-012 (Renaming keeps identity; Naming: trimmed,
// case-insensitive unique; a library in use cannot be re-pointed),
// FR-AUDIO-013 (unpublish and disable hide a library from readers),
// FR-AUDIO-015 (a new root must be a readable directory; availability
// recorded), NFR-PERM-001 (denials)
func TestUpdateLibraryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newLibraryManageFixture(t)
	musicEv := change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, f.music.ID)}
	booksEv := change{events.TypeResourceChanged, events.ResourceLibrary, mustUUID(t, f.books.ID)}

	// Denials: a standard user and no session; nothing changed.
	checkAnswer(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"name":"Mine"}`, f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"name":"Mine"}`, device{}), 401, errcode.Unauthenticated)
	expect(t, "anna", f.adminSub)

	// Rename keeps the identity; a published library's change reaches readers.
	l := decodeLibrary(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"name":"  My music "}`, f.admin), 200)
	if l.ID != f.music.ID || l.Name != "My music" || !l.Published || l.RootPath == nil || *l.RootPath != f.musicDir {
		t.Errorf("renamed = %+v", l)
	}
	expect(t, "anna", f.adminSub, musicEv)
	expect(t, "bert", f.bertSub, musicEv)

	// Case-insensitive uniqueness; renaming to itself in another case is fine.
	checkAnswer(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"name":"BOOKS"}`, f.admin), 409, errcode.NameTaken)
	if l := decodeLibrary(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"name":"MY MUSIC"}`, f.admin), 200); l.Name != "MY MUSIC" {
		t.Errorf("case rename = %+v", l)
	}
	f.drain()
	checkFields(t, f.plain("PATCH", "/libraries/"+f.music.ID, `{"name":"   "}`, f.admin), []fieldJSON{{"/name", ProblemTooShort}})
	checkFields(t, f.plain("PATCH", "/libraries/"+f.music.ID, `{"published":true}`, f.admin), []fieldJSON{{"/published", ProblemUnknownValue}})
	checkFields(t, f.plain("PATCH", "/libraries/"+f.music.ID, `{"rootPath":"//u:p@nas/x"}`, f.admin), []fieldJSON{{"/rootPath", ProblemCredentialsNotAllowed}})
	checkAnswer(t, f.send("PATCH", "/libraries/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", `{"name":"X"}`, f.admin), 404, errcode.NotFound)

	// Re-pointing to a missing directory is refused and stores nothing.
	gone := f.musicDir + "/missing"
	resp := f.plain("PATCH", "/libraries/"+f.books.ID, `{"rootPath":"`+gone+`"}`, f.admin)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 400 || !strings.Contains(string(body), `"problem":"unavailable"`) || strings.Contains(string(body), gone) {
		t.Errorf("missing root answered %d %s", resp.StatusCode, body)
	}
	if n := f.count(`SELECT count(*) FROM audio_libraries WHERE root_path = $1`, gone); n != 0 {
		t.Errorf("stored the refused root")
	}

	// Re-pointing to a readable directory records its availability.
	f.rdb.exec(`UPDATE audio_libraries SET availability = 'unavailable', availability_checked_at = now() - interval '1 day' WHERE id = $1`, mustUUID(t, f.books.ID))
	other := musicDir(t)
	l = decodeLibrary(t, f.send("PATCH", "/libraries/"+f.books.ID, `{"rootPath":"`+other+`/"}`, f.admin), 200)
	if l.RootPath == nil || *l.RootPath != other || l.Availability != "available" || l.AvailabilityCheckedAt == nil {
		t.Errorf("re-pointed = %+v", l)
	} else if at, err := time.Parse(time.RFC3339, *l.AvailabilityCheckedAt); err != nil || !at.Equal(f.app.now()) {
		t.Errorf("availabilityCheckedAt = %s, %v, want %s", *l.AvailabilityCheckedAt, err, f.app.now())
	}
	// An unpublished library concerns administrators only.
	expect(t, "anna", f.adminSub, booksEv)
	expect(t, "bert", f.bertSub)

	// In use: rootPath, expectedMountSource, enabled and unpublishing are
	// refused naming the session, a rename is not.
	f.queue(f.music.ID)
	for _, body := range []string{`{"rootPath":"` + other + `"}`, `{"enabled":false}`, `{"expectedMountSource":"//nas/x"}`, `{"published":false}`} {
		f.checkInUse(f.send("PATCH", "/libraries/"+f.music.ID, body, f.admin), f.session)
	}
	if n := f.count(`SELECT count(*) FROM audio_libraries WHERE id = $1 AND root_path = $2 AND enabled`, mustUUID(t, f.music.ID), f.musicDir); n != 1 {
		t.Errorf("a refused change was stored")
	}
	f.drain()
	decodeLibrary(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"name":"Tunes"}`, f.admin), 200)
	f.drain()

	// Once no queue references it, unpublishing reaches readers and hides
	// the library from them.
	f.rdb.exec(`DELETE FROM queue_items`)
	if items, _ := readLibraries(t, f.get("/libraries", f.bert)); len(items) != 1 {
		t.Fatalf("bert sees %v before unpublishing", libraryNames(items))
	}
	if l := decodeLibrary(t, f.send("PATCH", "/libraries/"+f.music.ID, `{"published":false}`, f.admin), 200); l.Published {
		t.Errorf("still published: %+v", l)
	}
	expect(t, "anna", f.adminSub, musicEv)
	expect(t, "bert", f.bertSub, musicEv)
	if items, _ := readLibraries(t, f.get("/libraries", f.bert)); len(items) != 0 {
		t.Errorf("bert sees %v after unpublishing", libraryNames(items))
	}

	// Disabling an unqueued published library hides it too.
	decodeLibrary(t, f.send("POST", "/libraries/"+f.books.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	f.drain()
	if l := decodeLibrary(t, f.send("PATCH", "/libraries/"+f.books.ID, `{"enabled":false}`, f.admin), 200); l.Enabled == nil || *l.Enabled {
		t.Errorf("not disabled: %+v", l)
	}
	expect(t, "bert", f.bertSub, booksEv)
	if items, _ := readLibraries(t, f.get("/libraries", f.bert)); len(items) != 0 {
		t.Errorf("bert sees %v after disabling", libraryNames(items))
	}
}

// Verifies: FR-AUDIO-012 (a library in use cannot be deleted), D-207 (the
// refusal names every blocking session), FR-AUDIO-015 (deleting never
// touches the files), NFR-PERM-001 (denials)
func TestDeleteLibraryWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newLibraryManageFixture(t)
	f.queue(f.music.ID)
	// A second session queues Music twice; it is named once.
	second := f.rdb.id(`
		INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_room_id, source, display_name, lifecycle,
		                               source_status, coordinator, started_at, master_volume)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Den', 'active', 'connected', 'server', now(), 100)
		RETURNING id`, f.rdb.room("Den"))
	f.rdb.exec(`INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name, original_position)
		VALUES ($1, 0, $2, 'a', 'a.flac', 0), ($1, 1, $2, 'b', 'b.flac', 1)`, second, f.music.ID)

	checkAnswer(t, f.send("DELETE", "/libraries/"+f.books.ID, "", f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.books.ID, "", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("DELETE", "/libraries/0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", "", f.admin), 404, errcode.NotFound)
	f.checkInUse(f.send("DELETE", "/libraries/"+f.music.ID, "", f.admin), f.session, second)
	if n := f.libraryCount(); n != 2 {
		t.Errorf("libraries = %d, want 2", n)
	}
	expect(t, "anna", f.adminSub)

	// The unqueued library goes; its files stay. Unpublished: administrators only.
	books := f.rdb.id(`SELECT id FROM audio_libraries WHERE name = 'Books'`)
	var root string
	if err := f.pool.QueryRow(t.Context(), `SELECT root_path FROM audio_libraries WHERE id = $1`, books).Scan(&root); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.books.ID, "", f.admin), 204, "")
	if _, err := os.Stat(root + "/track.flac"); err != nil {
		t.Errorf("deleting removed a file: %v", err)
	}
	expect(t, "anna", f.adminSub, change{events.TypeResourceDeleted, events.ResourceLibrary, mustUUID(t, f.books.ID)})
	expect(t, "bert", f.bertSub)
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.books.ID, "", f.admin), 404, errcode.NotFound)

	// Once the queue is gone, the published library can be deleted and readers learn of it.
	f.rdb.exec(`DELETE FROM queue_items`)
	checkAnswer(t, f.send("DELETE", "/libraries/"+f.music.ID, "", f.admin), 204, "")
	ev := change{events.TypeResourceDeleted, events.ResourceLibrary, mustUUID(t, f.music.ID)}
	expect(t, "anna", f.adminSub, ev)
	expect(t, "bert", f.bertSub, ev)
	if n := f.libraryCount(); n != 0 {
		t.Errorf("libraries = %d, want 0", n)
	}
}

// Verifies: DR-AUDIO-002 (D-269: an administrator chooses a library's symbol
// from the set, readers see it, null clears it and leaving it out keeps it)
func TestLibrarySymbolWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newLibraryManageFixture(t)
	created := decodeLibrary(t, f.plain("POST", "/libraries",
		`{"name":"Vinyl","kind":"server_folder","rootPath":"`+musicDir(t)+`","symbol":"music"}`, f.admin), 201)
	if created.Symbol == nil || *created.Symbol != "music" {
		t.Errorf("created = %+v", created)
	}
	path := "/libraries/" + f.music.ID
	symbolOf := func(l libraryJSON) string { return storedText(l.Symbol) }
	for _, tc := range []struct{ body, want string }{
		{`{"symbol":"sofa"}`, "sofa"},
		{`{"name":"Tunes"}`, "sofa"},
		{`{"symbol":null}`, ""},
		{`{"symbol":"tv"}`, "tv"},
	} {
		if got := symbolOf(decodeLibrary(t, f.plain("PATCH", path, tc.body, f.admin), 200)); got != tc.want {
			t.Errorf("after %s the symbol is %q, want %q", tc.body, got, tc.want)
		}
	}
	checkFields(t, f.plain("PATCH", path, `{"symbol":"castle"}`, f.admin), []fieldJSON{{"/symbol", ProblemUnknownValue}})
	checkAnswer(t, f.plain("PATCH", path, `{"symbol":"bed"}`, f.bert), 403, errcode.Forbidden)
	items, _ := readLibraries(t, f.get("/libraries", f.bert))
	if len(items) != 1 || symbolOf(items[0]) != "tv" {
		t.Errorf("a reader sees %+v", items)
	}
}
