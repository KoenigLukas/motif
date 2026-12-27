//go:build integration

package httpapi

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// queueDetails attaches a QueueDetails that works only when the test says so.
func (f *startFixture) queueDetails() *QueueDetails {
	d := NewQueueDetails(QueueDetailsOptions{Pool: f.pool, Events: f.app.events, Library: f.app.library, Now: f.clock.Now, Logger: discard()})
	f.app.details = d
	return d
}

// runDue does the turns that are due now and returns their number.
func (d *QueueDetails) runDue(t *testing.T) (turns int) {
	t.Helper()
	for {
		w, _ := d.take()
		if w == nil {
			return turns
		}
		turns++
		d.turn(t.Context(), w)
	}
}

// storedTags are the titles and artists of the queue as "title|artist".
func (f *startFixture) storedTags(sessionID string) []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT coalesce(title, '') || '|' || coalesce(artist, '') FROM queue_items WHERE session_id = $1 ORDER BY position`, sessionID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// Verifies: FR-AUDIO-021 (every item of a long queue gets its cover, those a
// start or an append had no steps for afterwards), FR-APP-016 (the queue shows
// covers), IR-AUDIO-003 (a client's edit bound to the revision it read stays
// valid while covers come in), DR-AUDIO-003, event audiences
func TestCoversOfLongQueueComeAfterTheStart(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	d := f.queueDetails()
	patio := f.rdb.room("Patio")
	f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	dir := t.TempDir()
	// An album without a folder image takes two steps, so a start reaches 50.
	const albums = 70
	want := []string{}
	for i := range albums {
		rel := fmt.Sprintf("many/%02d/song.flac", i)
		write(t, filepath.Join(dir, rel), covFLAC("image/jpeg", covJPEG(90)))
		want = append(want, itemIDOf(rel))
	}
	lib := f.fileLibrary("Music", dir)
	f.drain()

	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("many")), f.bert), 201)
	sid := sessionUUID(t, s.ID)
	if got := f.coverRefs(s.ID); len(got) != albums || got[0] != want[0] || got[albums-1] != "" {
		t.Fatalf("covers after the start = %v", got)
	}
	// An edit moves an item that has no cover yet, an append
	// of the same albums leaves some open too.
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 0, moveEdit(albums-1, 1), f.bert), 200)
	appended := slices.Clone(want)
	want = slices.Insert(want[:albums-1:albums-1], 1, want[albums-1])
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 1, appendEdit(lib, "many"), f.bert), 200)
	want = append(want, appended...)
	if got := f.coverRefs(s.ID); got[2*albums-1] != "" {
		t.Fatalf("the append found every cover: %v", got)
	}
	f.drain()

	if turns := d.runDue(t); turns != 2 {
		t.Errorf("%d turns, want one each for the start and the append", turns)
	}
	if got := f.queueCovers(s.ID, f.bert); !slices.Equal(got, want) {
		t.Errorf("covers after the turn = %v, want %v", got, want)
	}
	for name, sub := range map[string]*events.Subscription{"anna": f.adminSub, "bert": f.bertSub} {
		// The start's turn fills the appended rows of the same files too, so
		// the append's has nothing new to tell.
		if got := received(sub); len(got) < 2 || got[0] != changed(events.ResourceQueue, sid) || got[1] != changed(events.ResourcePlaybackSession, sid) {
			t.Errorf("%s received %v", name, got)
		}
	}
	expect(t, "cara", f.caraSub)
	if rev := f.queueRevisionOf(s.ID); rev != 2 {
		t.Errorf("queue revision = %d, want 2 as after the last edit", rev)
	}
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 2, moveEdit(2, 3), f.bert), 200)
}

// Verifies: FR-APP-016 (titles and artists of the items the probe of a start
// did not reach come later; a value that is there stays), FR-AUDIO-014 (an
// item that was removed meanwhile does not come back), NFR-PERM-001 (nothing
// is told about a playback that is over)
func TestTitlesOfLongQueueComeAfterTheStart(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	d := f.queueDetails()
	patio := f.rdb.room("Patio")
	f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c", "d"} {
		write(t, filepath.Join(dir, "album", n+".flac"), taggedFLAC("Song "+n, "The Testers"))
	}
	write(t, filepath.Join(dir, "album", "e.wav"), minimalWAV())
	lib := f.fileLibrary("Music", dir)
	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("album")), f.bert), 201)
	sid := sessionUUID(t, s.ID)

	// As after a start whose probe reached only the first file.
	open := func() {
		f.rdb.exec(`UPDATE queue_items SET title = NULL, artist = NULL WHERE session_id = $1 AND position > 0`, s.ID)
		f.rdb.exec(`UPDATE queue_items SET title = 'Kept' WHERE session_id = $1 AND position = 1`, s.ID)
		l, err := f.app.queries.GetLibrary(t.Context(), libraryID(t, lib))
		if err != nil {
			t.Fatal(err)
		}
		items := []fileItem{}
		for _, n := range []string{"b.flac", "c.flac", "d.flac", "e.wav"} {
			items = append(items, fileItem{rel: "album/" + n, itemID: itemIDOf("album/" + n), name: n, covered: true})
		}
		d.add(sid, l, items)
	}
	open()
	decodeQueue(t, f.editQueue(s.ID, s.Incarnation, 0, removeEdit(2), f.bert), 200)
	f.drain()
	d.runDue(t)
	if got, want := f.storedTags(s.ID), []string{"Song a|The Testers", "Kept|The Testers", "Song d|The Testers", "|"}; !slices.Equal(got, want) {
		t.Errorf("tags = %q, want %q", got, want)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceQueue, sid), changed(events.ResourcePlaybackSession, sid))

	// Nothing open any more: no event. Over: the work ends without one.
	for _, over := range []bool{false, true} {
		open()
		if over {
			f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`, s.ID)
		} else {
			f.rdb.exec(`UPDATE queue_items SET title = 'x', artist = 'y', cover_ref = 'z' WHERE session_id = $1`, s.ID)
		}
		f.drain()
		d.runDue(t)
		expect(t, fmt.Sprintf("bert, over %v", over), f.bertSub)
	}
	if got := f.storedTags(s.ID); got[2] != "|" {
		t.Errorf("tags stored for a session that ends: %q", got)
	}
}

// Verifies: FR-APP-016 (a file the probe of a start did not reach is queued
// and its tags are still to be read), FR-AUDIO-014 (an unsupported one is left
// out and counted)
func TestQueueableItemsKeepWhatWasNotProbed(t *testing.T) {
	t.Parallel()
	files := []library.Entry{{Rel: "a"}, {Rel: "b"}, {Rel: "c"}}
	items, skipped := queueableItems(files, []library.FileProbe{{Done: true, Supported: true, Tags: library.Tags{Title: "A"}}, {Done: true}, {}})
	want := []fileItem{{rel: "a", tags: library.Tags{Title: "A"}, probed: true}, {rel: "c"}}
	if skipped != 1 || !slices.Equal(items, want) {
		t.Errorf("items %+v, skipped %d; want %+v, 1", items, skipped, want)
	}
}

// openQueue starts an album of n tagged files and gives d all of them but the
// first to look at, as after a start whose probe reached only that one.
func (f *startFixture) openQueue(d *QueueDetails, n int) (sessionID string) {
	f.t.Helper()
	room := f.rdb.room("Patio")
	f.speaker("Deck", room, true)
	dir := f.t.TempDir()
	items := []fileItem{}
	for i := range n {
		name := fmt.Sprintf("%03d.flac", i)
		write(f.t, filepath.Join(dir, name), taggedFLAC("Song "+name, "The Testers"))
		items = append(items, fileItem{rel: name, itemID: itemIDOf(name), name: name, covered: true})
	}
	lib := f.fileLibrary("Music", dir)
	resp := f.post(`{"target":{"kind":"room","id":"`+room.String()+`"},"source":{"kind":"file","libraryId":"`+lib+`"}}`, f.admin)
	s := decodeFileSession(f.t, resp, 201)
	d.runDue(f.t) // what the start itself left open: no covers here
	f.rdb.exec(`UPDATE queue_items SET title = NULL, artist = NULL WHERE session_id = $1 AND position > 0`, s.ID)
	l, err := f.app.queries.GetLibrary(f.t.Context(), libraryID(f.t, lib))
	if err != nil {
		f.t.Fatal(err)
	}
	d.add(sessionUUID(f.t, s.ID), l, items[1:])
	return s.ID
}

// runAll does turns, waiting where the work waits, until none is left.
func (f *startFixture) runAll(d *QueueDetails) (turns int) {
	f.t.Helper()
	for range 100 {
		turns += d.runDue(f.t)
		_, wait := d.take()
		if wait == 0 {
			return turns
		}
		f.clock.Advance(wait)
	}
	f.t.Fatal("the work does not end")
	return 0
}

// missing are the positions without a title.
func (f *startFixture) missing(sessionID string) []int {
	out := []int{}
	for i, tags := range f.storedTags(sessionID) {
		if tags == "|" {
			out = append(out, i)
		}
	}
	return out
}

// Verifies: FR-APP-016, FR-AUDIO-015 (files with a read error, which fail the
// whole call, keep only their own titles away; a share that never answers is
// left alone after a few tries)
func TestQueueDetailsWithUnreadableFiles(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	d := f.queueDetails()
	id := f.openQueue(d, 302)
	probe := d.probe
	bad := []string{"002.flac", "250.flac"}
	d.probe = func(ctx context.Context, root *library.Root, rels []string) ([]library.FileProbe, error) {
		for _, rel := range rels {
			if bad == nil || slices.Contains(bad, rel) {
				return nil, library.ErrUnavailable
			}
		}
		return probe(ctx, root, rels)
	}
	f.runAll(d)
	if got := f.missing(id); !slices.Equal(got, []int{2, 250}) {
		t.Errorf("titles missing at %v, want 2 and 250", got)
	}

	bad = nil // now every call fails
	w := &detailsWork{session: sessionUUID(t, id), library: db.AudioLibrary{Kind: "server_folder", RootPath: t.TempDir()}, items: []fileItem{{rel: "x"}}, size: 1}
	d.works = append(d.works, w)
	if turns := f.runAll(d); turns != detailsTries {
		t.Errorf("%d turns on a dead share, want %d", turns, detailsTries)
	}
}

// Verifies: FR-APP-016 (a store that fails while another change holds the
// session is repeated and loses nothing)
func TestQueueDetailsStoreAgainAfterAFailure(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	d := f.queueDetails()
	id := f.openQueue(d, 3)
	f.rdb.exec(`ALTER TABLE queue_items RENAME TO queue_items_away`)
	if turns := d.runDue(t); turns != 1 {
		t.Errorf("%d turns, want one and then a wait", turns)
	}
	f.rdb.exec(`ALTER TABLE queue_items_away RENAME TO queue_items`)
	f.runAll(d)
	if got := f.missing(id); len(got) != 0 {
		t.Errorf("titles missing at %v", got)
	}
}

// Verifies: FR-AUDIO-015 (no file is read for a playback that is over)
func TestQueueDetailsEndWithTheSession(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	d := f.queueDetails()
	id := f.openQueue(d, 3)
	d.probe = func(context.Context, *library.Root, []string) ([]library.FileProbe, error) {
		t.Error("a file was read")
		return nil, library.ErrUnavailable
	}
	f.rdb.exec(`UPDATE playback_sessions SET lifecycle = 'stopping' WHERE id = $1`, id)
	if turns := f.runAll(d); turns != 1 {
		t.Errorf("%d turns, want one", turns)
	}
}
