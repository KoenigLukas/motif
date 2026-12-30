//go:build integration

package httpapi

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// startPlayback with a file source (A6.6) against real PostgreSQL and the
// fake nodes of playback_start_integration_test.go, every response
// validated against app-api.yaml.

type fileSessionJSON struct {
	sessionJSON
	File *struct {
		QueueRevision   int
		CurrentPosition int
		CurrentFileName string
		CurrentTitle    *string
		CurrentArtist   *string
		LibraryName     *string
		FolderNames     *[]string
		MediaPositionMs *int
		LastItemError   *struct{ Code string }
		Shuffle         bool
		Limited         *bool
	}
}

func fileStartBody(kind string, target pgtype.UUID, libraryID, itemID string) string {
	return `{"target":{"kind":"` + kind + `","id":"` + target.String() + `"},"source":{"kind":"file","libraryId":"` + libraryID + `","itemId":"` + itemID + `"}}`
}

func decodeFileSession(t *testing.T, resp *http.Response, status int) fileSessionJSON {
	t.Helper()
	checkAnswer(t, resp, status, "")
	var s fileSessionJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// queueOf reads the queue rows of a session as "position:file_name:item_ref".
func (f *startFixture) queueOf(sessionID string) []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT position, file_name, item_ref FROM queue_items WHERE session_id = $1 ORDER BY position`, sessionID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var pos int
		var name, ref string
		if err := rows.Scan(&pos, &name, &ref); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, strings.Join([]string{strconv.Itoa(pos), name, ref}, ":"))
	}
	return out
}

// fileLibrary creates a published library at dir and returns its ID.
func (f *startFixture) fileLibrary(name, dir string) string {
	f.t.Helper()
	lib := decodeLibrary(f.t, f.send("POST", "/libraries", libraryBody(name, "server_folder", dir), f.admin), 201)
	decodeLibrary(f.t, f.send("POST", "/libraries/"+lib.ID+"/publish", `{"audienceAcknowledged":true}`, f.admin), 200)
	return lib.ID
}

// Verifies: FR-AUDIO-013 (only a published, enabled, available library;
// items confined to the root; administrators too), FR-AUDIO-014 (one file,
// or the supported files of a folder and its subfolders in browse order; an
// empty or unsupported selection is refused before preparation; the library
// root with all its subfolders, D-224; the file limit, D-251), FR-AUDIO-020
// (the sort and the saved order also order the subfolders),
// FR-PLAY-009 (the file source is validated before any node call),
// DR-AUDIO-003 (queue revision, current item and position from the wall
// clock), FR-AUDIO-012 (a queued library cannot be changed or deleted),
// NFR-PERM-001 (no Use on the target is 404)
func TestStartPlaybackFileWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)

	dir := t.TempDir()
	write(t, filepath.Join(dir, "song.wav"), minimalWAV())
	write(t, filepath.Join(dir, "readme.txt"), []byte("not audio"))
	write(t, filepath.Join(dir, "broken.wav"), []byte("RIFF\x10\x00\x00\x00WAVEfmt "))
	write(t, filepath.Join(dir, "album", "b.wav"), minimalWAV())
	write(t, filepath.Join(dir, "album", "A.wav"), minimalWAV())
	write(t, filepath.Join(dir, "album", "notes.txt"), []byte("x"))
	write(t, filepath.Join(dir, "album", "d.flac"), taggedFLAC("Dawn Song", "The Testers"))
	write(t, filepath.Join(dir, "album", "nested", "c.wav"), minimalWAV())
	write(t, filepath.Join(dir, "empty", "x.txt"), []byte("x"))
	write(t, filepath.Join(dir, "empty", "nested", "y.txt"), []byte("y"))
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.wav"), minimalWAV())
	if err := os.Symlink(filepath.Join(outside, "secret.wav"), filepath.Join(dir, "leak.wav")); err != nil {
		t.Fatal(err)
	}
	lib := f.fileLibrary("Music", dir)
	hidden := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Hidden", "server_folder", dir), f.admin), 201).ID
	f.drain()

	start := func(item string, d device) *http.Response {
		t.Helper()
		return f.post(fileStartBody("speaker", deck, lib, item), d)
	}

	// Refusals before any node call and without a session.
	checkAnswer(t, start(itemIDOf("song.wav"), f.erin), 404, errcode.NotFound) // no Use on the target
	checkAnswer(t, start(itemIDOf("song.wav"), device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.post(fileStartBody("speaker", deck, hidden, itemIDOf("song.wav")), f.bert), 404, errcode.NotFound)
	// Administrators see the unpublished library, but do not play from it.
	checkAnswer(t, f.post(fileStartBody("speaker", deck, hidden, itemIDOf("song.wav")), f.admin), 409, errcode.LibraryUnavailable)
	checkAnswer(t, f.post(fileStartBody("speaker", deck, "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", itemIDOf("song.wav")), f.bert), 404, errcode.NotFound)
	for _, item := range []string{"A", itemIDOf("../x.wav"), itemIDOf("nope.wav"), itemIDOf("/etc/passwd"), itemIDOf("leak.wav")} {
		checkAnswer(t, start(item, f.bert), 404, errcode.NotFound)
	}
	checkAnswer(t, start(itemIDOf("readme.txt"), f.bert), 400, errcode.ItemUnsupported)
	checkAnswer(t, start(itemIDOf("broken.wav"), f.bert), 400, errcode.ItemUnsupported)
	checkAnswer(t, start(itemIDOf("empty"), f.bert), 400, errcode.ItemUnsupported)
	f.rdb.exec(`UPDATE audio_libraries SET enabled = false WHERE id = $1`, lib)
	checkAnswer(t, start(itemIDOf("song.wav"), f.bert), 404, errcode.NotFound)
	checkAnswer(t, start(itemIDOf("song.wav"), f.admin), 404, errcode.NotFound)
	f.rdb.exec(`UPDATE audio_libraries SET enabled = true WHERE id = $1`, lib)
	f.noNodeCalls(deck)
	if n := f.sessionCount(); n != 0 {
		t.Fatalf("sessions after refusals = %d", n)
	}
	received(f.adminSub)
	received(f.bertSub)

	// One file: connected at once, coordinated by the server, no deadline.
	before := f.clock.Now()
	s := decodeFileSession(t, start(itemIDOf("song.wav"), f.bert), 201)
	if s.Source.Kind != "file" || s.Lifecycle != "active" || s.SourceStatus != "connected" || s.SourceDeadlineAt != nil {
		t.Errorf("session = %+v", s.sessionJSON)
	}
	if s.File == nil || s.File.QueueRevision != 0 || s.File.CurrentPosition != 0 || s.File.CurrentFileName != "song.wav" ||
		s.File.MediaPositionMs == nil || *s.File.MediaPositionMs != 0 || s.File.LastItemError != nil ||
		s.File.CurrentTitle != nil || s.File.CurrentArtist != nil {
		t.Errorf("file = %+v", s.File)
	}
	p := f.nodes[deck].lastPrepare()
	if p["role"] != "output" || p["sourceKind"] != "file" {
		t.Errorf("prepare = %v", p)
	}
	var coordinator string
	var capture pgtype.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT coordinator, capture_speaker_id FROM playback_sessions WHERE id = $1`, s.ID).Scan(&coordinator, &capture); err != nil {
		t.Fatal(err)
	}
	if coordinator != "server" || capture.Valid {
		t.Errorf("coordinator = %s, capture = %v", coordinator, capture)
	}
	if got := f.queueOf(s.ID); !slices.Equal(got, []string{"0:song.wav:" + itemIDOf("song.wav")}) {
		t.Errorf("queue = %v", got)
	}
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, sid), changed(events.ResourceSpeaker, deck))
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid), changed(events.ResourceSpeaker, deck))

	// The position follows the wall clock while playing.
	f.clock.Advance(1500 * time.Millisecond)
	got := decodeFileSession(t, f.get("/playback/sessions/"+s.ID, f.bert), 200)
	if got.File == nil || got.File.MediaPositionMs == nil || *got.File.MediaPositionMs != int(f.clock.Now().Sub(before).Milliseconds()) {
		t.Errorf("file after 1.5 s = %+v", got.File)
	}

	// The queued library is locked against changes and deletion.
	checkAnswer(t, f.send("PATCH", "/libraries/"+lib, `{"enabled":false}`, f.admin), 409, errcode.LibraryInUse)
	checkAnswer(t, f.send("DELETE", "/libraries/"+lib, "", f.admin), 409, errcode.LibraryInUse)
	checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	if got := f.queueOf(s.ID); len(got) != 0 {
		t.Errorf("queue after stop = %v", got)
	}
	f.nodes[deck].takeCalls()

	// A folder: its supported files in browse order, then those of its
	// subfolder, each with the tags it has (FR-APP-016, ADR 0096).
	s = decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("album")), f.bert), 201)
	if got := f.queueOf(s.ID); !slices.Equal(got, []string{"0:A.wav:" + itemIDOf("album/A.wav"), "1:b.wav:" + itemIDOf("album/b.wav"),
		"2:d.flac:" + itemIDOf("album/d.flac"), "3:c.wav:" + itemIDOf("album/nested/c.wav")}) {
		t.Errorf("folder queue = %v", got)
	}
	if q := decodeQueue(t, f.getQueue(s.ID, f.bert), 200); q.Items[0].Title != nil || q.Items[0].Artist != nil ||
		str(q.Items[2].Title) != "Dawn Song" || str(q.Items[2].Artist) != "The Testers" {
		t.Errorf("folder queue tags = %v %v, %v %v", q.Items[0].Title, q.Items[0].Artist, q.Items[2].Title, q.Items[2].Artist)
	}
	if s.File == nil || s.File.CurrentFileName != "A.wav" || s.SourceStatus != "connected" {
		t.Errorf("folder session = %+v %+v", s.sessionJSON, s.File)
	}
	checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	f.nodes[deck].takeCalls()

	// The library root (D-224): the root's supported files, then each
	// subfolder depth first, its files before its subfolders; the escaping
	// link stays out. The display name never names the library: it is the
	// origin's, as for a folder start.
	rootStart := func(library string) *http.Response {
		t.Helper()
		return f.post(`{"target":{"kind":"room","id":"`+patio.String()+`"},"source":{"kind":"file","libraryId":"`+library+`"}}`, f.bert)
	}
	s = decodeFileSession(t, rootStart(lib), 201)
	want := []string{"0:song.wav:" + itemIDOf("song.wav"), "1:A.wav:" + itemIDOf("album/A.wav"), "2:b.wav:" + itemIDOf("album/b.wav"),
		"3:d.flac:" + itemIDOf("album/d.flac"), "4:c.wav:" + itemIDOf("album/nested/c.wav")}
	if got := f.queueOf(s.ID); !slices.Equal(got, want) {
		t.Errorf("root queue = %v", got)
	}
	if s.Source.DisplayName != "Patio" || s.File == nil || s.File.CurrentFileName != "song.wav" {
		t.Errorf("root session = %+v %+v", s.sessionJSON, s.File)
	}
	checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	f.nodes[deck].takeCalls()
	// An empty library answers as an empty folder does.
	checkAnswer(t, rootStart(f.fileLibrary("Empty", t.TempDir())), 400, errcode.ItemUnsupported)

	f.startsWithSubfolders(deck)

	// The root disappears: 409 library_unavailable, no node call.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, start(itemIDOf("song.wav"), f.bert), 409, errcode.LibraryUnavailable)
	f.noNodeCalls(deck)
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions = %d", n)
	}
}

// Verifies: FR-AUDIO-014 (no unpublished item enters an administrator's
// queue: a start and an append are 409, also when the library is unpublished
// while the nodes prepare), FR-AUDIO-013 and D-176 (a library grant opens
// the unpublished library to its holder)
func TestUnpublishedLibraryPlaysForGrantHoldersOnlyWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "song.wav"), minimalWAV())
	lib := f.fileLibrary("Drafts", dir)
	publish := func(on bool) { f.rdb.exec(`UPDATE audio_libraries SET published = $2 WHERE id = $1`, lib, on) }
	body := fileStartBody("speaker", deck, lib, itemIDOf("song.wav"))

	publish(false)
	checkAnswer(t, f.post(body, f.admin), 409, errcode.LibraryUnavailable)
	checkAnswer(t, f.post(body, f.bert), 404, errcode.NotFound)
	f.noNodeCalls(deck)

	// Unpublished between admission and activation: the start is undone.
	publish(true)
	f.nodes[deck].failPrepare(func(w http.ResponseWriter, r *http.Request) {
		publish(false)
		f.nodes[deck].prepare(w, r)
	})
	checkAnswer(t, f.post(body, f.admin), 409, errcode.LibraryUnavailable)
	if n, stopped := f.sessionCount(), f.stopCalled(deck); n != 0 || !stopped {
		t.Errorf("sessions = %d, node stopped = %t", n, stopped)
	}

	libID := pgtype.UUID{}
	_ = libID.Scan(lib)
	f.rdb.libraryGrant(f.bertID, libID, false)
	s := decodeFileSession(t, f.post(body, f.bert), 201)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, appendEdit(lib, "song.wav"), f.admin), 409, errcode.LibraryUnavailable)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, appendEdit(lib, "song.wav"), f.bert), 200, "")

	// Unpublished while the files of an append are looked up: refused too.
	publish(true)
	f.rdb.exec(`UPDATE audio_libraries SET kind = 'nas_mount', expected_mount_source = '//nas/music' WHERE id = $1`, lib)
	f.app.library.Mounts = shareAt(t, dir, func() error { publish(false); return nil })
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 1, appendEdit(lib, "song.wav"), f.admin), 409, errcode.LibraryUnavailable)
	if got := f.queueOf(s.ID); len(got) != 2 {
		t.Errorf("queue = %v", got)
	}
}

// startsWithSubfolders is the part of TestStartPlaybackFileWithPostgreSQL
// about folders that hold folders (D-251): their order in every sort, for a
// folder and for the root, the original order under shuffle, and the limit.
func (f *startFixture) startsWithSubfolders(speaker pgtype.UUID) {
	t := f.t
	t.Helper()
	dir := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	files := []string{"Artist/Alpha/1.wav", "Artist/Alpha/2.wav", "Artist/Beta/3.wav", "Zed/9.wav"}
	for _, n := range files {
		write(t, filepath.Join(dir, n), minimalWAV())
	}
	// Oldest first; the folders last, as writing into one changes its time.
	for i, n := range append(slices.Clone(files), "Artist/Alpha", "Artist/Beta", "Artist", "Zed") {
		touch(t, filepath.Join(dir, n), base.Add(time.Duration(i)*time.Hour))
	}
	lib := f.fileLibrary("Artists", dir)
	// play starts item ("" for the root) with more source members, and stops
	// it; it gives the answer, a later read, and the queued names in play
	// order and in the original order.
	play := func(item, more string) (started, read fileSessionJSON, order, original string) {
		t.Helper()
		if item != "" {
			more = `,"itemId":"` + itemIDOf(item) + `"` + more
		}
		started = decodeFileSession(t, f.post(`{"target":{"kind":"speaker","id":"`+speaker.String()+`"},"source":{"kind":"file","libraryId":"`+lib+`"`+more+`}}`, f.bert), 201)
		read = decodeFileSession(t, f.get("/playback/sessions/"+started.ID, f.bert), 200)
		if err := f.pool.QueryRow(t.Context(), `SELECT string_agg(left(file_name, 1), '' ORDER BY position), string_agg(left(file_name, 1), '' ORDER BY original_position)
			FROM queue_items WHERE session_id = $1`, started.ID).Scan(&order, &original); err != nil {
			t.Fatal(err)
		}
		checkAnswer(t, f.stop(started.ID, "", f.bert), 200, "")
		return started, read, order, original
	}
	orders := func(when string, want map[[2]string]string) {
		t.Helper()
		for start, w := range want {
			more := ""
			if start[1] != "" {
				more = `,"sort":"` + start[1] + `"`
			}
			if s, _, got, _ := play(start[0], more); got != w || s.File == nil || s.File.Limited != nil {
				t.Errorf("%s: start of %q sorted %q = %s, %+v; want %s", when, start[0], start[1], got, s.File, w)
			}
		}
	}
	orders("no saved order", map[[2]string]string{
		{"Artist", ""}: "123", {"Artist", "newest"}: "321", {"", ""}: "1239", {"", "newest"}: "9321",
	})
	for folder, ids := range map[string]string{
		"null": `"` + itemIDOf("Zed") + `","` + itemIDOf("Artist") + `"`, `"` + itemIDOf("Artist") + `"`: `"` + itemIDOf("Artist/Beta") + `"`,
	} {
		checkAnswer(t, f.send("PUT", "/libraries/"+lib+"/order", `{"folderId":`+folder+`,"itemIds":[`+ids+`]}`, f.admin), 200, "")
	}
	orders("saved order", map[[2]string]string{
		{"Artist", ""}: "312", {"Artist", "name"}: "123", {"", ""}: "9312", {"", "name"}: "1239",
	})

	// Shuffle permutes the walked files; the original order is the sorted one.
	keep := f.app.shuffle
	f.app.shuffle = func(n int, swap func(i, j int)) { swap(0, n-1) }
	if s, _, order, original := play("Artist", `,"sort":"name","shuffle":true`); order != "321" || original != "123" || !s.File.Shuffle {
		t.Errorf("shuffled start = %s, original %s, %+v", order, original, s.File)
	}
	f.app.shuffle = keep

	// Beyond the limit: only the answer to the start says so.
	f.app.queueLimit = 2
	for _, item := range []string{"Artist", ""} {
		s, read, order, _ := play(item, `,"sort":"name"`)
		if order != "12" || !orZero(s.File.Limited) || read.File.Limited != nil {
			t.Errorf("limited start of %q = %s, %+v, later %+v", item, order, s.File, read.File)
		}
	}
	f.app.queueLimit = 0
	f.nodes[speaker].takeCalls()
}

// Verifies: FR-AUDIO-014 (D-264: a file start with continueFolder queues the
// file and the files after it in its folder in the order of the sort, without
// subfolders or unsupported files, up to the file limit; an unsupported file
// is refused; shuffle off restores the order)
func TestStartPlaybackFileContinuesFolderWithPostgreSQL(t *testing.T) {
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	dir := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Oldest first, so newest is d, c, b, a.
	for i, n := range []string{"a.wav", "b.wav", "c.wav", "d.wav"} {
		write(t, filepath.Join(dir, "album", n), minimalWAV())
		touch(t, filepath.Join(dir, "album", n), base.Add(time.Duration(i)*time.Hour))
	}
	write(t, filepath.Join(dir, "album", "bad.wav"), []byte("RIFF\x10\x00\x00\x00WAVEfmt "))
	touch(t, filepath.Join(dir, "album", "bad.wav"), base.Add(90*time.Minute))
	write(t, filepath.Join(dir, "album", "bonus", "e.wav"), minimalWAV())
	lib := f.fileLibrary("Music", dir)

	// start presses item with more source members and gives the queued names
	// (first letters) and the answer; the session stays.
	start := func(item, more string) (fileSessionJSON, string) {
		t.Helper()
		body := `{"target":{"kind":"speaker","id":"` + deck.String() + `"},"source":{"kind":"file","libraryId":"` + lib + `","itemId":"` + itemIDOf(item) + `"` + more + `}}`
		s := decodeFileSession(t, f.post(body, f.bert), 201)
		return s, f.queuedNames(s.ID, "position")
	}
	for _, tc := range []struct {
		name, saved, item, more, want string
		limit                         int
		limited                       bool
	}{
		{name: "name order", item: "album/b.wav", more: `,"continueFolder":true`, want: "bcd"},
		{name: "newest order", item: "album/c.wav", more: `,"continueFolder":true,"sort":"newest"`, want: "cba"},
		{name: "saved order", saved: "d b a c", item: "album/b.wav", more: `,"continueFolder":true`, want: "bac"},
		{name: "sort by name ignores the saved order", saved: "d b a c", item: "album/b.wav", more: `,"continueFolder":true,"sort":"name"`, want: "bcd"},
		{name: "last file", item: "album/d.wav", more: `,"continueFolder":true`, want: "d"},
		{name: "limit includes the pressed file", item: "album/a.wav", more: `,"continueFolder":true`, want: "ab", limit: 2, limited: true},
		{name: "exactly the limit", item: "album/c.wav", more: `,"continueFolder":true`, want: "cd", limit: 2},
		{name: "shuffle ignored on a file", item: "album/b.wav", more: `,"continueFolder":true,"shuffle":true`, want: "bcd"},
		{name: "absent", item: "album/b.wav", want: "b"},
		{name: "false", item: "album/b.wav", more: `,"continueFolder":false`, want: "b"},
		{name: "ignored on a folder", item: "album", more: `,"continueFolder":true`, want: "abcde"},
	} {
		ids := []string{}
		for _, n := range strings.Fields(tc.saved) {
			ids = append(ids, `"`+itemIDOf("album/"+n+".wav")+`"`)
		}
		checkAnswer(t, f.send("PUT", "/libraries/"+lib+"/order", `{"folderId":"`+itemIDOf("album")+`","itemIds":[`+strings.Join(ids, ",")+`]}`, f.admin), 200, "")
		f.app.queueLimit = tc.limit
		s, got := start(tc.item, tc.more)
		if got != tc.want || s.File == nil || orZero(s.File.Limited) != tc.limited || s.File.Shuffle {
			t.Errorf("%s: queued %q, %+v; want %q, limited %t", tc.name, got, s.File, tc.want, tc.limited)
		}
		checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	}
	f.app.queueLimit = 0

	// The pressed file is refused as a file alone is.
	bad := `{"target":{"kind":"speaker","id":"` + deck.String() + `"},"source":{"kind":"file","libraryId":"` + lib + `","itemId":"` + itemIDOf("album/bad.wav") + `","continueFolder":true}}`
	checkAnswer(t, f.post(bad, f.bert), 400, errcode.ItemUnsupported)

	// Shuffle on, then off, restores the order of the folder.
	f.app.shuffle = func(n int, swap func(i, j int)) { swap(0, n-1) }
	s, _ := start("album/a.wav", `,"continueFolder":true`)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, `{"op":"shuffle","enabled":true}`, f.bert), 200, "")
	if got := f.queuedNames(s.ID, "position"); got == "abcd" {
		t.Errorf("shuffled queue = %q", got)
	}
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 1, `{"op":"shuffle","enabled":false}`, f.bert), 200, "")
	if got := f.queuedNames(s.ID, "position"); got != "abcd" {
		t.Errorf("queue after shuffle off = %q", got)
	}
}

// Verifies: FR-AUDIO-014 (a file whose name is no UTF-8, as old computers wrote
// it, plays and does not keep its folder or library from playing)
func TestStartPlaybackNameOfOldComputerWithPostgreSQL(t *testing.T) {
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	dir := t.TempDir()
	const rel = "J\xfcrgen/Gr\xfc\xdfe.wav"
	write(t, filepath.Join(dir, filepath.FromSlash(rel)), minimalWAV())
	lib := f.fileLibrary("Music", dir)
	for name, item := range map[string]string{
		"file": `,"itemId":"` + itemIDOf(rel) + `"`, "folder": `,"itemId":"` + itemIDOf("J\xfcrgen") + `"`, "library": "",
	} {
		body := `{"target":{"kind":"speaker","id":"` + deck.String() + `"},"source":{"kind":"file","libraryId":"` + lib + `"` + item + `}}`
		s := decodeFileSession(t, f.post(body, f.bert), 201)
		if s.File == nil || s.File.CurrentFileName != "Grüße.wav" || s.File.FolderNames == nil || !slices.Equal(*s.File.FolderNames, []string{"Jürgen"}) {
			t.Errorf("%s: %+v, want Grüße.wav in Jürgen", name, s.File)
		}
		checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	}
}

// Verifies: FR-AUDIO-014 (no error of listing or probing the files after the
// pressed one refuses its start), FR-AUDIO-011 (its duration is read before)
func TestStartPlaybackFileAfterFilesFailWithPostgreSQL(t *testing.T) {
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	dir := t.TempDir()
	for _, n := range []string{"b.wav", "c.wav"} {
		write(t, filepath.Join(dir, "album", n), minimalWAV())
	}
	write(t, filepath.Join(dir, "album", "bad.wav"), []byte("RIFF\x10\x00\x00\x00WAVEfmt "))
	lib := f.fileLibrary("Music", dir)
	body := `{"target":{"kind":"speaker","id":"` + deck.String() + `"},"source":{"kind":"file","libraryId":"` + lib + `","itemId":"` + itemIDOf("album/b.wav") + `","continueFolder":true}}`
	// seconds is minimalWAV with that much silence.
	seconds := func(n int) []byte {
		b := minimalWAV()
		binary.LittleEndian.PutUint32(b[len(b)-4:], uint32(n*44100*4)) //nolint:gosec // test builder
		return append(b, make([]byte, n*44100*4)...)
	}
	failed := fmt.Errorf("%w: input/output error", library.ErrUnavailable)

	for _, tc := range []struct {
		name, want string
		list       bool // the listing fails, else the probe
	}{
		{name: "listing fails", list: true, want: "b"},
		{name: "probe fails", want: "bbc"}, // bad.wav stays, unverified
	} {
		write(t, filepath.Join(dir, "album", "b.wav"), seconds(1))
		// The pressed file changes while the others are looked at, so a
		// duration read afterwards would be the new one.
		change := func() { write(t, filepath.Join(dir, "album", "b.wav"), seconds(2)) }
		f.app.listFolder, f.app.probeFollowing = nil, nil
		if tc.list {
			f.app.listFolder = func(context.Context, *library.Root, string) ([]library.Entry, error) {
				change()
				return nil, failed
			}
			f.app.probeFollowing = func(context.Context, *library.Root, []library.Entry) ([]library.FileProbe, error) {
				t.Errorf("%s: probed without a file to probe", tc.name)
				return nil, nil
			}
		} else {
			f.app.probeFollowing = func(context.Context, *library.Root, []library.Entry) ([]library.FileProbe, error) {
				change()
				return nil, failed
			}
		}
		s := decodeFileSession(t, f.post(body, f.bert), 201)
		if got := f.queuedNames(s.ID, "position"); got != tc.want {
			t.Errorf("%s: queued %q, want %q", tc.name, got, tc.want)
		}
		var ms int64
		if err := f.pool.QueryRow(t.Context(), `SELECT media_duration_ms FROM playback_sessions WHERE id = $1`, s.ID).Scan(&ms); err != nil || ms != 1000 {
			t.Errorf("%s: duration %d, %v; want 1000", tc.name, ms, err)
		}
		checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	}
}

// queuedNames is the first letters of a session's queued files in the order
// of column.
func (f *startFixture) queuedNames(sessionID, column string) string {
	f.t.Helper()
	var names string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT string_agg(left(file_name, 1), '' ORDER BY `+column+`) FROM queue_items WHERE session_id = $1`, sessionID).Scan(&names); err != nil {
		f.t.Fatal(err)
	}
	return names
}
