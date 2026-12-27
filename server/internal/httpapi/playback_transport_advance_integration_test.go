//go:build integration

package httpapi

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
)

// previousQueueItem, setRepeatMode, next under repeat and the stored duration
// (FEAT-025.5) against real PostgreSQL.

// wavOf is a 44.1 kHz 16-bit mono PCM WAV of the given length.
func wavOf(d time.Duration) []byte {
	le32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	le16 := func(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
	data := make([]byte, d.Milliseconds()*88200/1000)
	fmtChunk := slices.Concat([]byte("fmt "), le32(16), le16(1), le16(1), le32(44100), le32(88200), le16(2), le16(16))
	return slices.Concat([]byte("RIFF"), le32(uint32(12+len(fmtChunk)+len(data))), []byte("WAVE"), fmtChunk, []byte("data"), le32(uint32(len(data))), data) //nolint:gosec // test builder
}

// repeat sends setRepeatMode; the response is validated, the request is not.
func (f *startFixture) repeat(sessionID string, incarnation int, mode string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.loose, "PUT", f.srv.URL+"/api/v1/playback/sessions/"+sessionID+"/repeat",
		`{"incarnation":`+strconv.Itoa(incarnation)+`,"mode":"`+mode+`"}`, stateChanging(access(d.access)))
}

func sessionUUID(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	var u pgtype.UUID
	if err := u.Scan(id); err != nil {
		t.Fatal(err)
	}
	return u
}

// step sends previous or next as bert with the current incarnation and checks
// that the incarnation went up by one and the queue revision stayed.
func (f *startFixture) step(op, sessionID string) transportJSON {
	f.t.Helper()
	inc := f.incarnation(sessionID)
	s := decodeTransport(f.t, f.transport(op, sessionID, inc, f.bert))
	if s.Incarnation != inc+1 || s.File.QueueRevision != 0 || s.Lifecycle != "active" {
		f.t.Errorf("%s: incarnation %d (was %d), revision %d, %s", op, s.Incarnation, inc, s.File.QueueRevision, s.Lifecycle)
	}
	return s
}

func wantDuration(t *testing.T, name string, s transportJSON, ms int) {
	t.Helper()
	got := -1
	if s.File.MediaDurationMs != nil {
		got = *s.File.MediaDurationMs
	}
	if got != ms {
		t.Errorf("%s: duration = %d ms, want %d", name, got, ms)
	}
}

// Verifies: FR-AUDIO-017 (back within three seconds, later in the file, at
// the first item, over an unreadable file, keeps paused), IR-AUDIO-003
// (previous outcomes: queue revision unchanged, safe item error; the skipped
// item keeps its error in the queue until it plays, D-207),
// FR-AUDIO-022 (the duration of an item that becomes current), FR-AUDIO-014
// (the items passed are pending again)
func TestPreviousQueueItemWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, deck, _, dir := f.fileRoomSession("a.wav", "b.wav", "c.wav", "d.wav")
	write(t, filepath.Join(dir, "album", "a.wav"), wavOf(5*time.Second))
	write(t, filepath.Join(dir, "album", "c.wav"), wavOf(4*time.Second))
	received(f.bertSub)

	// The first item at 1 s restarts.
	f.clock.Advance(time.Second)
	p := f.step("previous", s.ID)
	wantPosition(t, "previous at the first item", p, "connected", 0, "a.wav", 0)
	wantDuration(t, "a.wav", p, 5000)
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sessionUUID(t, s.ID)))

	// Second item at 2 s: the first is current, the second pending again.
	n := f.step("next", s.ID)
	wantDuration(t, "b.wav", n, -1)
	f.clock.Advance(2 * time.Second)
	p = f.step("previous", s.ID)
	wantPosition(t, "previous within 3 s", p, "connected", 0, "a.wav", 0)
	wantPosition(t, "next after previous", f.step("next", s.ID), "connected", 1, "b.wav", 0)

	// At exactly 3 s it goes back, above 3 s the same item restarts.
	f.clock.Advance(3 * time.Second)
	wantPosition(t, "previous at 3 s", f.step("previous", s.ID), "connected", 0, "a.wav", 0)
	f.step("next", s.ID)
	f.clock.Advance(10 * time.Second)
	p = f.step("previous", s.ID)
	wantPosition(t, "previous at 10 s", p, "connected", 1, "b.wav", 0)
	f.clock.Advance(700 * time.Millisecond)
	wantPosition(t, "restarted", decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert)), "connected", 1, "b.wav", 700)

	// Third item at 1 s, the second unreadable: the first is current.
	n = f.step("next", s.ID)
	wantDuration(t, "c.wav", n, 4000)
	if err := os.Remove(filepath.Join(dir, "album", "b.wav")); err != nil {
		t.Fatal(err)
	}
	f.rdb.exec(`UPDATE queue_items SET title = 'Bee' WHERE session_id = $1 AND position = 1`, s.ID)
	f.clock.Advance(time.Second)
	p = f.step("previous", s.ID)
	wantPosition(t, "previous over an unreadable item", p, "connected", 0, "a.wav", 0)
	if e := p.File.LastItemError; e == nil || e.Position != 1 || e.FileName != "b.wav" || str(e.Title) != "Bee" || e.Code != "unreadable" {
		t.Errorf("lastItemError = %+v", e)
	}
	if p = f.step("previous", s.ID); p.File.LastItemError != nil {
		t.Errorf("lastItemError after a clean previous = %+v", p.File.LastItemError)
	}
	// The skipped item stays in the queue with its error (D-207) until it plays.
	itemErrors := func() []string {
		t.Helper()
		var out []string
		for _, it := range decodeQueue(t, f.getQueue(s.ID, f.bert), 200).Items {
			out = append(out, it.FileName+"="+orZero(it.Error))
		}
		return out
	}
	if got := itemErrors(); !slices.Equal(got, []string{"a.wav=", "b.wav=unreadable", "c.wav=", "d.wav="}) {
		t.Errorf("queue item errors = %v", got)
	}

	// Paused at 4 s (past 3 s, retained): previous restarts and stays paused,
	// then goes back and stays paused.
	write(t, filepath.Join(dir, "album", "b.wav"), minimalWAV())
	f.step("next", s.ID)
	if got := itemErrors(); !slices.Equal(got, []string{"a.wav=", "b.wav=", "c.wav=", "d.wav="}) {
		t.Errorf("queue item errors once b.wav plays = %v", got)
	}
	f.clock.Advance(4 * time.Second)
	decodeTransport(t, f.transport("pause", s.ID, f.incarnation(s.ID), f.bert))
	f.clock.Advance(time.Minute)
	wantPosition(t, "paused restart", f.step("previous", s.ID), "paused", 1, "b.wav", 0)
	wantPosition(t, "paused back", f.step("previous", s.ID), "paused", 0, "a.wav", 0)
	f.clock.Advance(time.Minute)
	wantPosition(t, "still paused", decodeTransport(t, f.get("/playback/sessions/"+s.ID, f.bert)), "paused", 0, "a.wav", 0)

	// Neither an earlier item nor the current one opens: a later one.
	f.step("next", s.ID)
	for _, n := range []string{"a.wav", "b.wav"} {
		if err := os.Remove(filepath.Join(dir, "album", n)); err != nil {
			t.Fatal(err)
		}
	}
	wantPosition(t, "forward", f.step("previous", s.ID), "paused", 2, "c.wav", 0)

	// Nothing opens: normal ending. The queue rows are kept as they are
	// deleted, to read their item errors afterwards.
	f.rdb.exec(`CREATE TABLE ended_queue (position integer, item_error text)`)
	f.rdb.exec(`CREATE FUNCTION keep_queue_row() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO ended_queue VALUES (OLD.position, OLD.item_error); RETURN OLD; END $$`)
	f.rdb.exec(`CREATE TRIGGER keep_queue_row BEFORE DELETE ON queue_items FOR EACH ROW EXECUTE FUNCTION keep_queue_row()`)
	for _, n := range []string{"c.wav", "d.wav"} {
		if err := os.Remove(filepath.Join(dir, "album", n)); err != nil {
			t.Fatal(err)
		}
	}
	end := decodeTransport(t, f.transport("previous", s.ID, f.incarnation(s.ID), f.bert))
	if end.Lifecycle != "stopping" || f.sessionCount() != 0 || !f.stopCalled(deck) {
		t.Errorf("previous with nothing readable: %s, %d sessions", end.Lifecycle, f.sessionCount())
	}
	if e := end.File.LastItemError; e == nil || e.Position != 3 {
		t.Errorf("lastItemError at the end = %+v", e)
	}
	// The end stored the skips of that advance before the queue went with the
	// session (D-207): c.wav and d.wav were skipped only by it.
	var gone []string
	rows, err := f.pool.Query(t.Context(), `SELECT position || '=' || coalesce(item_error, '') FROM ended_queue ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		gone = append(gone, s)
	}
	rows.Close()
	if want := []string{"0=unreadable", "1=unreadable", "2=unreadable", "3=unreadable"}; !slices.Equal(gone, want) {
		t.Errorf("item errors of the ended queue = %v, want %v", gone, want)
	}
}

// Verifies: FR-AUDIO-017 (repeat all and one: next at the final item
// continues from the first, next under one moves on; a lap with nothing
// readable ends normally), IR-AUDIO-003, DR-AUDIO-003 (repeat mode outcomes:
// incarnation, unchanged revision, event, no change for the same mode)
func TestRepeatModeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	s, deck, den, dir := f.fileRoomSession("a.wav", "b.wav")
	sid := sessionUUID(t, s.ID)
	received(f.bertSub)
	received(f.adminSub)
	f.clock.Advance(2 * time.Second)

	set := func(mode string) transportJSON {
		t.Helper()
		r := decodeTransport(t, f.repeat(s.ID, f.incarnation(s.ID), mode, f.bert))
		if r.File.RepeatMode != mode || r.File.QueueRevision != 0 {
			t.Errorf("repeat %s answered %q, revision %d", mode, r.File.RepeatMode, r.File.QueueRevision)
		}
		return r
	}
	inc := f.incarnation(s.ID)
	if r := set("off"); r.Incarnation != inc {
		t.Errorf("the same mode changed the incarnation to %d", r.Incarnation)
	}
	expect(t, "bert", f.bertSub)
	r := set("all")
	if r.Incarnation != inc+1 {
		t.Errorf("repeat all: incarnation %d, want %d", r.Incarnation, inc+1)
	}
	wantPosition(t, "repeat all", r, "connected", 0, "a.wav", 2000)
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid))
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, sid))
	if r = set("all"); r.Incarnation != inc+1 {
		t.Errorf("repeat all again: incarnation %d", r.Incarnation)
	}
	expect(t, "bert", f.bertSub)

	for _, mode := range []string{"all", "one"} {
		set(mode)
		n := f.step("next", s.ID)
		wantPosition(t, mode+": next", n, "connected", 1, "b.wav", 0)
		n = f.step("next", s.ID)
		wantPosition(t, mode+": next at the end", n, "connected", 0, "a.wav", 0)
		if n.File.RepeatMode != mode {
			t.Errorf("repeat mode after next = %s, want %s", n.File.RepeatMode, mode)
		}
	}
	// One readable item under all: the lap comes back to the current one.
	set("all")
	if err := os.Remove(filepath.Join(dir, "album", "b.wav")); err != nil {
		t.Fatal(err)
	}
	n := f.step("next", s.ID)
	wantPosition(t, "one readable item", n, "connected", 0, "a.wav", 0)
	if e := n.File.LastItemError; e == nil || e.Position != 1 {
		t.Errorf("lastItemError = %+v", e)
	}
	f.noNodeCalls(deck, den)

	if err := os.Remove(filepath.Join(dir, "album", "a.wav")); err != nil {
		t.Fatal(err)
	}
	end := decodeTransport(t, f.transport("next", s.ID, f.incarnation(s.ID), f.bert))
	if end.Lifecycle != "stopping" || f.sessionCount() != 0 {
		t.Errorf("a lap with nothing readable: %s, %d sessions", end.Lifecycle, f.sessionCount())
	}
	if e := end.File.LastItemError; e == nil || e.Position != 0 {
		t.Errorf("lastItemError at the end = %+v, want the lap to end at the current item", e)
	}
}

func decodeTransportStarted(t *testing.T, resp *http.Response) transportJSON {
	t.Helper()
	checkAnswer(t, resp, 201, "")
	var s transportJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil || s.File == nil {
		t.Fatalf("started session: %v %+v", err, s.File)
	}
	return s
}
