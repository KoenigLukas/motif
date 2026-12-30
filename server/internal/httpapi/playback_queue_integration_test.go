//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// getQueue and editQueue (A6.8) against real PostgreSQL and the fake nodes
// of playback_start_integration_test.go, responses validated against
// app-api.yaml.

type queueJSON struct {
	SessionID       string
	Incarnation     int
	QueueRevision   int
	CurrentPosition int
	Shuffle         bool
	Items           []struct {
		Position          int
		LibraryID, ItemID string
		FileName          string
		Title, Artist     *string
		LibraryName       *string
		FolderNames       *[]string
		Error             *string
	}
	Added, Skipped *int
	Limited        *bool
}

// orZero is *p, the zero value for nil.
func orZero[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// placeOf is an item's library and folder names as "library/folder/…", "-"
// when the answer names no library.
func (q queueJSON) placeOf(i int) string {
	it := q.Items[i]
	if it.LibraryName == nil {
		if it.FolderNames != nil {
			return "folders without a library"
		}
		return "-"
	}
	if it.FolderNames == nil {
		return *it.LibraryName + " (no folderNames)"
	}
	return strings.Join(append([]string{*it.LibraryName}, *it.FolderNames...), "/")
}

func decodeQueue(t *testing.T, resp *http.Response, status int) queueJSON {
	t.Helper()
	checkAnswer(t, resp, status, "")
	var q queueJSON
	if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
		t.Fatal(err)
	}
	return q
}

func (q queueJSON) names() []string {
	out := make([]string, len(q.Items))
	for i, it := range q.Items {
		out[i] = it.FileName
		if it.Position != i {
			out[i] += " (bad position)"
		}
	}
	return out
}

func (f *startFixture) getQueue(sessionID string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.c, "GET", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/queue", "", cookie(access(d.access)))
}

// editQueue sends one edit; only the response is validated (the oneOf of
// the edit matches several branches, as for startPlayback).
func (f *startFixture) editQueue(sessionID string, incarnation, revision int, edit string, d device) *http.Response {
	f.t.Helper()
	body := `{"incarnation":` + strconv.Itoa(incarnation) + `,"queueRevision":` + strconv.Itoa(revision) + `,"edit":` + edit + `}`
	return do(f.t, f.loose, "POST", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/queue", body, stateChanging(access(d.access)))
}

func appendEdit(lib, rel string) string {
	return `{"op":"append","libraryId":"` + lib + `","itemId":"` + itemIDOf(rel) + `"}`
}

func moveEdit(from, to int) string {
	return `{"op":"move","fromPosition":` + strconv.Itoa(from) + `,"toPosition":` + strconv.Itoa(to) + `}`
}

func removeEdit(pos int) string { return `{"op":"remove","position":` + strconv.Itoa(pos) + `}` }

func (f *startFixture) queueRevisionOf(sessionID string) int {
	f.t.Helper()
	return f.count(`SELECT queue_revision FROM playback_sessions WHERE id = $1`, sessionID)
}

// Verifies: FR-AUDIO-014 (read; append of a file and of a folder's
// supported files, those of its subfolders included, in browse order, with
// the file limit of D-251; moving and removing pending items; the current
// item never changes), FR-APP-016, DR-AUDIO-003 (queue
// revision increments once per edit), IR-AUDIO-003 (stale incarnation and
// revision), FR-AUDIO-013 (append only from a published, enabled library;
// unsupported file 400; outside the root 404), FR-AUDIO-012 (a queued
// library is locked), NFR-PERM-001 (Use on the origin, 404 otherwise; 401
// without a session), event audiences, D-207 (library and folder names only
// with Use on the library; the counts only in an append's answer)
func TestQueueReadAndEditWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	hall := f.speaker("Hall", pgtype.UUID{}, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.bertID, hall, false)

	dir := t.TempDir()
	for _, n := range []string{"a.wav", "b.wav", "c.wav", "sub/x.wav", "sub/y.wav"} {
		write(t, filepath.Join(dir, n), minimalWAV())
	}
	write(t, filepath.Join(dir, "readme.txt"), []byte("not audio"))
	write(t, filepath.Join(dir, "broken.wav"), []byte("RIFF\x10\x00\x00\x00WAVEfmt "))
	write(t, filepath.Join(dir, "sub", "z.txt"), []byte("x"))
	write(t, filepath.Join(dir, "box", "one", "p.wav"), minimalWAV())
	write(t, filepath.Join(dir, "box", "one", "q.txt"), []byte("x"))
	write(t, filepath.Join(dir, "box", "two", "r.wav"), minimalWAV())
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "box", "one"), past, past); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.wav"), minimalWAV())
	if err := os.Symlink(filepath.Join(outside, "secret.wav"), filepath.Join(dir, "leak.wav")); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	write(t, filepath.Join(other, "o.flac"), taggedFLAC("Other Song", "The Others"))
	lib := f.fileLibrary("Music", dir)
	lib2 := f.fileLibrary("Other", other)
	hidden := decodeLibrary(t, f.send("POST", "/libraries", libraryBody("Hidden", "server_folder", dir), f.admin), 201).ID
	gone := t.TempDir()
	write(t, filepath.Join(gone, "g.wav"), minimalWAV())
	lib3 := f.fileLibrary("Gone", gone)
	f.drain()

	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("a.wav")), f.bert), 201)
	bt := decodeStarted(t, f.start("speaker", hall, f.bert))
	f.drain()
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)

	// Read: Use on the origin; no host path anywhere.
	q := decodeQueue(t, f.getQueue(s.ID, f.bert), 200)
	if !slices.Equal(q.names(), []string{"a.wav"}) || q.QueueRevision != 0 || q.CurrentPosition != 0 || q.Incarnation != s.Incarnation || q.SessionID != s.ID ||
		q.Items[0].LibraryID != lib || q.Items[0].ItemID != itemIDOf("a.wav") || q.placeOf(0) != "Music" || q.Added != nil || q.Skipped != nil {
		t.Errorf("queue = %+v", q)
	}
	decodeQueue(t, f.getQueue(s.ID, f.admin), 200)
	checkAnswer(t, f.getQueue(s.ID, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.getQueue(s.ID, device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.getQueue("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.getQueue(bt.ID, f.bert), 409, errcode.WrongSource)
	checkAnswer(t, f.editQueue(bt.ID, bt.Incarnation, 0, removeEdit(1), f.bert), 409, errcode.WrongSource)
	checkAnswer(t, f.editQueue(bt.ID, bt.Incarnation, 0, appendEdit(lib, "b.wav"), f.bert), 409, errcode.WrongSource)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, appendEdit(lib, "b.wav"), f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, appendEdit(lib, "b.wav"), device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.editQueue("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", 1, 0, removeEdit(1), f.bert), 404, errcode.NotFound)
	if rev := f.queueRevisionOf(s.ID); rev != 0 {
		t.Fatalf("revision after refusals = %d", rev)
	}
	received(f.adminSub)
	received(f.bertSub)

	// Append a file, then a folder (supported files only, in order),
	// then a file of another library: one revision per edit.
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 0, appendEdit(lib, "b.wav"), f.bert), 200)
	if !slices.Equal(q.names(), []string{"a.wav", "b.wav"}) || q.QueueRevision != 1 || q.CurrentPosition != 0 ||
		orZero(q.Added) != 1 || q.Skipped == nil || *q.Skipped != 0 {
		t.Errorf("after append file = %+v", q)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceQueue, sid), changed(events.ResourcePlaybackSession, sid))
	expect(t, "bert", f.bertSub, changed(events.ResourceQueue, sid), changed(events.ResourcePlaybackSession, sid))
	expect(t, "cara", f.caraSub)
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 1, appendEdit(lib, "sub"), f.bert), 200)
	// The counts of an append (D-207): z.txt is not supported.
	if !slices.Equal(q.names(), []string{"a.wav", "b.wav", "x.wav", "y.wav"}) || q.QueueRevision != 2 ||
		orZero(q.Added) != 2 || orZero(q.Skipped) != 1 || q.placeOf(2) != "Music/sub" || q.placeOf(1) != "Music" {
		t.Errorf("after append folder = %+v", q)
	}
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 2, appendEdit(lib2, "o.flac"), f.bert), 200)
	if !slices.Equal(q.names(), []string{"a.wav", "b.wav", "x.wav", "y.wav", "o.flac"}) || q.QueueRevision != 3 || q.Items[4].LibraryID != lib2 ||
		str(q.Items[4].Title) != "Other Song" || str(q.Items[4].Artist) != "The Others" || q.Items[0].Title != nil {
		t.Errorf("after append other library = %+v", q)
	}
	want := []string{"0:a.wav:" + itemIDOf("a.wav"), "1:b.wav:" + itemIDOf("b.wav"), "2:x.wav:" + itemIDOf("sub/x.wav"),
		"3:y.wav:" + itemIDOf("sub/y.wav"), "4:o.flac:" + itemIDOf("o.flac")}
	if got := f.queueOf(s.ID); !slices.Equal(got, want) {
		t.Errorf("stored queue = %v", got)
	}
	// The session view shows the revision.
	if got := decodeFileSession(t, f.get("/playback/sessions/"+s.ID, f.bert), 200); got.File == nil || got.File.QueueRevision != 3 {
		t.Errorf("session file = %+v", got.File)
	}

	// Stale bindings change nothing.
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 2, removeEdit(1), f.bert), 409, errcode.StaleQueueRevision)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 4, removeEdit(1), f.bert), 409, errcode.StaleQueueRevision)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation+1, 3, removeEdit(1), f.bert), 409, errcode.StaleIncarnation)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 2, appendEdit(lib, "c.wav"), f.bert), 409, errcode.StaleQueueRevision)
	if rev := f.queueRevisionOf(s.ID); rev != 3 {
		t.Fatalf("revision after stale edits = %d", rev)
	}
	received(f.adminSub)

	// Move and remove pending items.
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 3, moveEdit(4, 1), f.bert), 200)
	// A rewritten item keeps its tags (FR-APP-016).
	if !slices.Equal(q.names(), []string{"a.wav", "o.flac", "b.wav", "x.wav", "y.wav"}) || q.QueueRevision != 4 || q.Added != nil || q.Skipped != nil ||
		str(q.Items[1].Title) != "Other Song" || str(q.Items[1].Artist) != "The Others" {
		t.Errorf("after move = %+v", q)
	}
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 4, removeEdit(2), f.bert), 200)
	if !slices.Equal(q.names(), []string{"a.wav", "o.flac", "x.wav", "y.wav"}) || q.QueueRevision != 5 {
		t.Errorf("after remove = %+v", q)
	}
	want = []string{"0:a.wav:" + itemIDOf("a.wav"), "1:o.flac:" + itemIDOf("o.flac"), "2:x.wav:" + itemIDOf("sub/x.wav"), "3:y.wav:" + itemIDOf("sub/y.wav")}
	if got := f.queueOf(s.ID); !slices.Equal(got, want) {
		t.Errorf("stored queue = %v", got)
	}
	received(f.adminSub)
	received(f.bertSub)

	// The current and played items, and positions outside the queue, are
	// refused with a field problem and change nothing.
	f.rdb.exec(`UPDATE playback_sessions SET queue_current_position = 1 WHERE id = $1`, s.ID)
	// The session view names the current item's tags (FR-APP-016).
	if got := decodeFileSession(t, f.get("/playback/sessions/"+s.ID, f.bert), 200); got.File == nil ||
		str(got.File.CurrentTitle) != "Other Song" || str(got.File.CurrentArtist) != "The Others" || got.File.CurrentFileName != "o.flac" {
		t.Errorf("session file with o.flac current = %+v", got.File)
	}
	for _, edit := range []string{removeEdit(1), moveEdit(1, 2), moveEdit(2, 1), removeEdit(9), moveEdit(2, 9), removeEdit(0), moveEdit(0, 2)} {
		checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 5, edit, f.bert), 400, errcode.ValidationFailed)
	}
	if rev := f.queueRevisionOf(s.ID); rev != 5 {
		t.Fatalf("revision after refused edits = %d", rev)
	}
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 5, moveEdit(3, 2), f.bert), 200)
	if !slices.Equal(q.names(), []string{"a.wav", "o.flac", "y.wav", "x.wav"}) || q.CurrentPosition != 1 || q.QueueRevision != 6 {
		t.Errorf("after move behind the current item = %+v", q)
	}
	received(f.adminSub)
	received(f.bertSub)

	// Appends from a library that is not published, disabled, unavailable
	// or unknown, and items that cannot be queued.
	rev := 6
	refused := func(status int, code errcode.Code, library, rel string) {
		t.Helper()
		item := itemIDOf(rel)
		body := `{"op":"append","libraryId":"` + library + `","itemId":"` + item + `"}`
		checkAnswer(t, f.editQueue(s.ID, s.Incarnation, rev, body, f.bert), status, code)
	}
	refused(404, errcode.NotFound, hidden, "a.wav")
	refused(404, errcode.NotFound, "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", "a.wav")
	f.rdb.exec(`UPDATE audio_libraries SET enabled = false WHERE id = $1`, lib3)
	refused(404, errcode.NotFound, lib3, "g.wav")
	f.rdb.exec(`UPDATE audio_libraries SET enabled = true WHERE id = $1`, lib3)
	refused(400, errcode.ItemUnsupported, lib, "readme.txt")
	refused(400, errcode.ItemUnsupported, lib, "broken.wav")
	refused(404, errcode.NotFound, lib, "nope.wav")
	refused(404, errcode.NotFound, lib, "leak.wav")
	refused(404, errcode.NotFound, lib, "../x.wav")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	refused(409, errcode.LibraryUnavailable, lib3, "g.wav")
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, rev, `{"op":"append","libraryId":"`+lib+`","itemId":"A"}`, f.bert), 404, errcode.NotFound)
	if r := f.queueRevisionOf(s.ID); r != rev || len(f.queueOf(s.ID)) != 4 {
		t.Errorf("after refused appends: revision %d, queue %v", r, f.queueOf(s.ID))
	}
	f.nodes[deck].takeCalls()

	// Library and folder names only for a library the caller has Use on
	// (D-207, as the cover): bert loses Use on Other when it is unpublished;
	// the administrator keeps it. The library's current name is shown.
	f.rdb.exec(`UPDATE audio_libraries SET published = false WHERE id = $1`, lib2)
	f.rdb.exec(`UPDATE audio_libraries SET name = 'Records' WHERE id = $1`, lib)
	q = decodeQueue(t, f.getQueue(s.ID, f.bert), 200)
	if got := []string{q.placeOf(0), q.placeOf(1), q.placeOf(3)}; !slices.Equal(got, []string{"Records", "-", "Records/sub"}) {
		t.Errorf("places for bert = %v", got)
	}
	if q = decodeQueue(t, f.getQueue(s.ID, f.admin), 200); q.placeOf(1) != "Other" {
		t.Errorf("place of o.flac for the administrator = %q", q.placeOf(1))
	}
	f.rdb.exec(`UPDATE audio_libraries SET published = true WHERE id = $1`, lib2)

	// A folder that holds only folders (D-251): the files of both, counted
	// over the whole tree, with exactly as many files as the limit, and the
	// folders in the chosen sort (FR-AUDIO-020).
	f.app.queueLimit = 3
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, rev, strings.Replace(appendEdit(lib, "box"), "}", `,"sort":"newest"}`, 1), f.bert), 200)
	if !slices.Equal(q.names()[4:], []string{"r.wav", "p.wav"}) || orZero(q.Added) != 2 || orZero(q.Skipped) != 1 || q.Limited != nil ||
		q.placeOf(4) != "Records/box/two" || q.placeOf(5) != "Records/box/one" {
		t.Errorf("after append of folders = %+v", q)
	}
	// One file more than the limit: q.txt counts to it, r.wav is left out and
	// not skipped, in random order too; a later read does not say so.
	f.app.queueLimit = 2
	for i, edit := range []string{appendEdit(lib, "box"), strings.Replace(appendEdit(lib, "box"), "}", `,"shuffle":true}`, 1)} {
		q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, rev+1+i, edit, f.bert), 200)
		if !slices.Equal(q.names()[6+i:], []string{"p.wav"}) || orZero(q.Added) != 1 || orZero(q.Skipped) != 1 || !orZero(q.Limited) {
			t.Errorf("limited append %s = %+v", edit, q)
		}
	}
	f.app.queueLimit = 0
	if q = decodeQueue(t, f.getQueue(s.ID, f.bert), 200); q.Limited != nil {
		t.Errorf("read after a limited append = %+v", q)
	}

	// Queued libraries cannot be changed or deleted, the second one too.
	checkAnswer(t, f.send("PATCH", "/libraries/"+lib2, `{"enabled":false}`, f.admin), 409, errcode.LibraryInUse)
	checkAnswer(t, f.send("DELETE", "/libraries/"+lib2, "", f.admin), 409, errcode.LibraryInUse)
	checkAnswer(t, f.send("DELETE", "/libraries/"+lib, "", f.admin), 409, errcode.LibraryInUse)
}

// seedShuffle gives the fixture's server a seeded shuffle, so the random
// orders of a test are the same in every run.
func (f *startFixture) seedShuffle(seed uint64) {
	var mu sync.Mutex
	r := rand.New(rand.NewPCG(seed, seed)) //nolint:gosec // a reproducible play order
	f.app.shuffle = func(n int, swap func(i, j int)) {
		mu.Lock()
		defer mu.Unlock()
		r.Shuffle(n, swap)
	}
}

// storedItems is the stored queue as "item_ref|cover_ref" in position order.
func (f *startFixture) storedItems(sessionID string) []string {
	f.t.Helper()
	refs, covers := f.queueOf(sessionID), f.coverRefs(sessionID)
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = strings.SplitN(r, ":", 3)[2] + "|" + covers[i]
	}
	return out
}

func sortedCopy(s []string) []string { return slices.Sorted(slices.Values(s)) }

// Verifies: FR-AUDIO-014 (the shuffle edit: with no or one pending item it
// succeeds and only advances the revision; with two or more the pending items
// are the same set in a different order; the current item stays; each item
// keeps its cover), IR-AUDIO-003 (shuffle outcome: the new order and a later
// revision; an edit still bound to the old revision is stale; the refusals of
// every edit), DR-AUDIO-003, NFR-PERM-001 (Use on the origin), event audiences
func TestQueueShuffleWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	f.seedShuffle(7)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	hall := f.speaker("Hall", pgtype.UUID{}, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.bertID, hall, false)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "album", "cover.png"), covPNG(64))
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		write(t, filepath.Join(dir, "album", n+".wav"), minimalWAV())
	}
	write(t, filepath.Join(dir, "emb", "t.flac"), covFLAC("image/jpeg", covJPEG(90)))
	write(t, filepath.Join(dir, "plain", "p.wav"), minimalWAV())
	lib := f.fileLibrary("Music", dir)
	f.drain()
	albumCover := itemIDOf("album/cover.png")

	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("plain/p.wav")), f.bert), 201)
	bt := decodeStarted(t, f.start("speaker", hall, f.bert))
	f.nodes[deck].takeCalls()
	f.drain()
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)
	const shuffle = `{"op":"shuffle"}`

	// Refusals change nothing.
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, shuffle, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, shuffle, device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.editQueue("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b", 1, 0, shuffle, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.editQueue(bt.ID, bt.Incarnation, 0, shuffle, f.bert), 409, errcode.WrongSource)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 1, shuffle, f.bert), 409, errcode.StaleQueueRevision)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation+1, 0, shuffle, f.bert), 409, errcode.StaleIncarnation)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, 0, `{"op":"shuffle","position":1}`, f.bert), 400, errcode.ValidationFailed)
	if rev := f.queueRevisionOf(s.ID); rev != 0 {
		t.Fatalf("revision after refusals = %d", rev)
	}
	received(f.adminSub)
	received(f.bertSub)

	// No pending item: success, the revision advances, the events go out.
	q := decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 0, shuffle, f.bert), 200)
	if !slices.Equal(q.names(), []string{"p.wav"}) || q.QueueRevision != 1 || q.CurrentPosition != 0 || !q.Shuffle {
		t.Errorf("shuffle without pending items = %+v", q)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceQueue, sid), changed(events.ResourcePlaybackSession, sid))
	expect(t, "bert", f.bertSub, changed(events.ResourceQueue, sid), changed(events.ResourcePlaybackSession, sid))
	expect(t, "cara", f.caraSub)

	// One pending item: success, nothing moves.
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 1, appendEdit(lib, "emb/t.flac"), f.bert), 200)
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 2, shuffle, f.bert), 200)
	if !slices.Equal(q.names(), []string{"p.wav", "t.flac"}) || q.QueueRevision != 3 {
		t.Errorf("shuffle with one pending item = %+v", q)
	}

	// Two pending items: the only other order, covers with their items.
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 3, appendEdit(lib, "plain/p.wav"), f.bert), 200)
	received(f.adminSub)
	received(f.bertSub)
	q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 4, shuffle, f.bert), 200)
	if !slices.Equal(q.names(), []string{"p.wav", "p.wav", "t.flac"}) || q.QueueRevision != 5 {
		t.Errorf("shuffle with two pending items = %+v", q)
	}
	want := []string{itemIDOf("plain/p.wav") + "|", itemIDOf("plain/p.wav") + "|", itemIDOf("emb/t.flac") + "|" + itemIDOf("emb/t.flac")}
	if got := f.storedItems(s.ID); !slices.Equal(got, want) {
		t.Errorf("stored after two-item shuffle = %v, want %v", got, want)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceQueue, sid), changed(events.ResourcePlaybackSession, sid))

	// Many pending items, the current one moved on: the played and current
	// items stay; the pending ones are the same set (each with its cover) in a
	// different order.
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 5, appendEdit(lib, "album"), f.bert), 200)
	f.rdb.exec(`UPDATE playback_sessions SET queue_current_position = 1 WHERE id = $1`, s.ID)
	before := f.storedItems(s.ID)
	if len(before) != 9 || before[3] != itemIDOf("album/a.wav")+"|"+albumCover {
		t.Fatalf("queue before = %v", before)
	}
	rev := 6
	for range 5 {
		q = decodeQueue(t, f.editQueue(s.ID, s.Incarnation, rev, shuffle, f.bert), 200)
		rev++
		after := f.storedItems(s.ID)
		if q.QueueRevision != rev || q.CurrentPosition != 1 || len(q.Items) != 9 {
			t.Fatalf("shuffle answer = %+v", q)
		}
		if !slices.Equal(after[:2], before[:2]) {
			t.Errorf("played or current item changed: %v", after)
		}
		if slices.Equal(after[2:], before[2:]) {
			t.Errorf("pending order unchanged: %v", after)
		}
		if !slices.Equal(sortedCopy(after), sortedCopy(before)) {
			t.Errorf("set changed: %v", after)
		}
		for i, it := range q.Items {
			if it.ItemID != strings.Split(after[i], "|")[0] {
				t.Errorf("answer item %d = %s, stored %s", i, it.ItemID, after[i])
			}
		}
		before = after
	}
	if got, stored := f.queueCovers(s.ID, f.bert), f.coverRefs(s.ID); !slices.Equal(got, stored) {
		t.Errorf("queue read covers = %v, stored %v", got, stored)
	}

	// An edit still bound to the revision before the shuffle is stale.
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, rev-1, removeEdit(2), f.bert), 409, errcode.StaleQueueRevision)

	// Two shuffles at one revision: one wins, the other is stale.
	results := make(chan int, 2)
	for range 2 {
		go func() {
			resp := f.editQueue(s.ID, s.Incarnation, rev, shuffle, f.bert)
			results <- resp.StatusCode
			_ = resp.Body.Close()
		}()
	}
	got := []int{<-results, <-results}
	slices.Sort(got)
	if !slices.Equal(got, []int{200, 409}) || f.queueRevisionOf(s.ID) != rev+1 {
		t.Errorf("concurrent shuffles: statuses %v, revision %d", got, f.queueRevisionOf(s.ID))
	}
	rev++

	// An ending session takes no shuffle; Use revoked is 404.
	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`, s.ID)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, rev, shuffle, f.bert), 409, errcode.SessionNotActive)
	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'active' WHERE id = $1`, s.ID)
	f.rdb.exec(`DELETE FROM room_grants WHERE room_id = $1`, patio)
	checkAnswer(t, f.editQueue(s.ID, s.Incarnation, rev, shuffle, f.bert), 404, errcode.NotFound)
	if r := f.queueRevisionOf(s.ID); r != rev {
		t.Errorf("revision after refused shuffles = %d, want %d", r, rev)
	}
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, rev, shuffle, f.admin), 200)
}

// Verifies: FR-AUDIO-014, ADR 0169 (an edit writes the rows between the first
// and the last one it changes; the others stay as they are)
func TestQueueEditWritesWhatChanged(t *testing.T) {
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.wav"), minimalWAV())
	lib := f.fileLibrary("Music", dir)
	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("a.wav")), f.bert), 201)
	id := pgtype.UUID{}
	if err := id.Scan(s.ID); err != nil {
		t.Fatal(err)
	}
	queue := func(refs string) []queueRow {
		rows := make([]queueRow, len(refs))
		for i, c := range refs {
			rows[i] = queueRow{libraryID: libraryID(t, lib), itemRef: string(c), fileName: string(c) + ".wav"}
		}
		return rows
	}
	// The place of a row in the table changes when it is written.
	places := func() map[string]string {
		out := map[string]string{}
		rs, err := f.rdb.pool.Query(t.Context(), `SELECT position::text || item_ref, ctid::text || xmin::text FROM queue_items WHERE session_id = $1`, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		for rs.Next() {
			var row, place string
			if err := rs.Scan(&row, &place); err != nil {
				t.Fatal(err)
			}
			out[row] = place
		}
		return out
	}
	for _, tc := range []struct {
		name, from, to string
		written        int
	}{
		{"nothing", "abcdef", "abcdef", 0},
		{"two change places", "abcdef", "acbdef", 2},
		{"moved over four", "abcdef", "abdefc", 4},
		{"last removed", "abcdef", "abcde", 0},
		{"one removed", "abcdef", "abdef", 3},
		{"appended", "abc", "abcdef", 3},
		{"all new", "abc", "xyz", 3},
	} {
		f.rdb.exec(`DELETE FROM queue_items WHERE session_id = $1`, s.ID)
		if err := writeQueueRows(t.Context(), f.app.queries, id, 0, queue(tc.from)); err != nil {
			t.Fatal(err)
		}
		before := places()
		if err := rewriteQueueRows(t.Context(), f.app.queries, id, queue(tc.from), queue(tc.to)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		rows, err := loadQueueRows(t.Context(), f.app.queries, id)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(rows, queue(tc.to)) {
			t.Errorf("%s: queue = %+v", tc.name, rows)
		}
		written := 0
		for row, place := range places() {
			if before[row] != place {
				written++
			}
		}
		if written != tc.written {
			t.Errorf("%s: %d rows written, want %d", tc.name, written, tc.written)
		}
	}
}

// Verifies: FR-AUDIO-014 (an edit of a very long queue is stored within the
// time of one step, with every item at its place and none of its details
// lost), DR-AUDIO-003
func TestVeryLongQueueIsStoredInOneStep(t *testing.T) {
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.wav"), minimalWAV())
	lib := f.fileLibrary("Music", dir)
	libs := []pgtype.UUID{libraryID(t, lib), libraryID(t, f.fileLibrary("Other", t.TempDir()))}
	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("a.wav")), f.bert), 201)
	id := pgtype.UUID{}
	if err := id.Scan(s.ID); err != nil {
		t.Fatal(err)
	}

	// Every third item lacks a detail, each time another one.
	const n = 60_000
	rows := make([]queueRow, n)
	for i := range rows {
		no := strconv.Itoa(i)
		r := queueRow{libraryID: libs[i%2], itemRef: "item-" + no, fileName: no + " song.flac", title: "Title " + no, artist: "Artist " + no, coverRef: "cover-" + no, itemError: "corrupt", original: int32(n - i)}
		switch i % 12 {
		case 0:
			r.title = ""
		case 3:
			r.artist = ""
		case 6:
			r.coverRef = ""
		case 9:
			r.itemError = ""
		}
		rows[i] = r
	}
	steps := map[string]func(context.Context) error{
		"edit": func(ctx context.Context) error { return writeQueueRows(ctx, f.app.queries, id, 0, rows) },
		"start": func(ctx context.Context) error {
			p := db.InsertQueueItemsParams{SessionID: id, LibraryID: libs[0]}
			for i := range rows {
				r := &rows[i]
				r.libraryID, r.itemError = libs[0], "" // a start is one library, and nothing was skipped yet
				p.ItemRefs, p.FileNames = append(p.ItemRefs, r.itemRef), append(p.FileNames, r.fileName)
				p.Titles, p.Artists = append(p.Titles, r.title), append(p.Artists, r.artist)
				p.CoverRefs, p.OriginalPositions = append(p.CoverRefs, r.coverRef), append(p.OriginalPositions, r.original)
			}
			_, err := f.app.queries.InsertQueueItems(ctx, p)
			return err
		},
	}
	for _, name := range []string{"edit", "start"} {
		f.rdb.exec(`DELETE FROM queue_items WHERE session_id = $1`, s.ID)
		ctx, cancel := context.WithTimeout(t.Context(), store.QueryTimeout)
		err := steps[name](ctx)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := loadQueueRows(t.Context(), f.app.queries, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != n {
			t.Fatalf("%s: %d items, want %d", name, len(got), n)
		}
		for i := range got {
			if got[i] != rows[i] {
				t.Fatalf("%s: item %d = %+v, want %+v", name, i, got[i], rows[i])
			}
		}
	}
}
