//go:build integration

package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/decoder"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// The media of file sessions (FEAT-040, ADR 0073) against real PostgreSQL
// and the fake nodes of playback_start_integration_test.go, with the fake
// media pipeline of playback_media_fake_test.go.

// mediaClients reads the media client IDs a session's transport stores, by
// speaker ID.
func (f *startFixture) mediaClients(sessionID string) map[string]string {
	f.t.Helper()
	var raw []byte
	if err := f.pool.QueryRow(f.t.Context(), `SELECT transport FROM playback_sessions WHERE id = $1`, sessionID).Scan(&raw); err != nil {
		f.t.Fatal(err)
	}
	var tr playback.SessionTransport
	if err := json.Unmarshal(raw, &tr); err != nil {
		f.t.Fatal(err)
	}
	return tr.MediaClientIDs
}

// wantMediaCalls checks the media calls since the last take, in order.
func (f *startFixture) wantMediaCalls(what string, want ...string) {
	f.t.Helper()
	got := f.media.takeCalls()
	if !slices.Equal(got, want) {
		f.t.Errorf("%s: media calls = %q, want %q", what, got, want)
	}
}

// mediaFixture: Patio with Deck and Lamp online, bert with Use on it, and a
// published library holding song.wav and the folder album.
func newMediaFixture(t *testing.T) (f *startFixture, patio, deck, lamp pgtype.UUID, lib string) {
	t.Helper()
	f = newStartFixture(t)
	patio = f.rdb.room("Patio")
	deck = f.speaker("Deck", patio, true)
	lamp = f.speaker("Lamp", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "song.wav"), minimalWAV())
	write(t, filepath.Join(dir, "album", "b.wav"), minimalWAV())
	write(t, filepath.Join(dir, "album", "a.wav"), minimalWAV())
	lib = f.fileLibrary("Music", dir)
	f.drain()
	return f, patio, deck, lamp, lib
}

// Verifies: FR-AUDIO-011 (the decoder is the decisive check: a refused
// file is an actionable 400 item_unsupported before any preparation and
// creates no reservation), CON-AUDIO-001 (a snapserver that is not ready,
// for example of another version, starts no file session), FR-PLAY-009
// (refused before any node call), NFR-PERM-001 (no Use on the target is
// refused before the decoder)
func TestFileStartMediaRefusalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, patio, deck, lamp, lib := newMediaFixture(t)

	// Not ready: 503 audio_engine_unavailable with Retry-After (D-202),
	// nothing opened, prepared or recorded.
	f.media.set(func(m *fakeMedia) { m.readyErr = errors.New("snapserver 0.30.0, want 0.31.0") })
	resp := f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert)
	checkAnswer(t, resp, 503, errcode.AudioEngineUnavailable)
	if got := resp.Header.Get("Retry-After"); got != "5" {
		t.Errorf("not ready: Retry-After = %q, want 5", got)
	}
	f.wantMediaCalls("not ready")
	f.media.set(func(m *fakeMedia) { m.readyErr = nil })

	// No Use on the target: 404 before the decoder.
	checkAnswer(t, f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.erin), 404, errcode.NotFound)
	f.wantMediaCalls("no use")

	// Each decoder refusal kind is 400 item_unsupported; a decoder that
	// cannot be reached is 500 internal_error.
	for _, kind := range []decoder.FailureKind{decoder.KindUnsupported, decoder.KindCorrupt, decoder.KindUnreadable} {
		f.media.set(func(m *fakeMedia) { m.openErr = &decoder.Error{Kind: kind, Reason: "test"} })
		checkAnswer(t, f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert), 400, errcode.ItemUnsupported)
		f.wantMediaCalls(string(kind), "open song.wav at=0")
	}
	f.media.set(func(m *fakeMedia) { m.openErr = decoder.ErrBusy }) // capacity, never a file error
	resp = f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert)
	checkAnswer(t, resp, 503, errcode.AudioEngineUnavailable)
	if got := resp.Header.Get("Retry-After"); got != "2" {
		t.Errorf("decoder busy: Retry-After = %q, want 2", got)
	}
	f.wantMediaCalls("decoder busy", "open song.wav at=0")
	// BUG-086: no audio in time says nothing about the file: a slow host.
	f.media.set(func(m *fakeMedia) { m.openErr = &decoder.Error{Kind: decoder.KindUnreadable, Timeout: true} })
	resp = f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert)
	checkAnswer(t, resp, 503, errcode.AudioEngineUnavailable)
	if got := resp.Header.Get("Retry-After"); got != "2" {
		t.Errorf("no audio in time: Retry-After = %q, want 2", got)
	}
	f.wantMediaCalls("no audio in time", "open song.wav at=0")
	f.media.set(func(m *fakeMedia) { m.openErr = errors.New("decoder: connect: no such file") })
	checkAnswer(t, f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert), 500, errcode.InternalError)
	f.wantMediaCalls("decoder unreachable", "open song.wav at=0")
	f.media.set(func(m *fakeMedia) { m.openErr = nil })

	// A folder's decisive check opens its first file in browse order.
	f.media.set(func(m *fakeMedia) { m.openErr = &decoder.Error{Kind: decoder.KindCorrupt} })
	checkAnswer(t, f.post(fileStartBody("room", patio, lib, itemIDOf("album")), f.bert), 400, errcode.ItemUnsupported)
	f.wantMediaCalls("folder", "open a.wav at=0")
	f.media.set(func(m *fakeMedia) { m.openErr = nil })

	f.noNodeCalls(deck, lamp)
	if n := f.sessionCount(); n != 0 {
		t.Fatalf("sessions after refusals = %d", n)
	}
}

func sortedStrings(s ...string) []string {
	slices.Sort(s)
	return s
}

// Verifies: FR-AUDIO-003 (a file session plays: its media is registered and
// its first item plays at activation), IR-PLAY-003 and NFR-PLAY-002 (the
// answer comes once activated, without waiting for audio), NFR-AUDIO-005
// (each member's media client carries its output volume before audio),
// FR-PLAY-002 (stop releases the media, the feed first, then snapserver),
// FR-PLAY-004 (a Bluetooth session registers and releases its media as a
// file session does, and plays nothing until its capture upload)
func TestFileSessionMediaLifecycleWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, patio, deck, lamp, lib := newMediaFixture(t)
	s := decodeStarted(t, f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert))
	clients := f.mediaClients(s.ID)
	if len(clients) != 2 {
		t.Fatalf("transport = %v", clients)
	}
	// Saved volume 40 at master 100.
	add := "add " + s.ID + " " + strings.Join(sortedStrings(
		deck.String()+"="+clients[deck.String()]+"/40/false",
		lamp.String()+"="+clients[lamp.String()]+"/40/false",
	), " ")
	f.wantMediaCalls("start", "open song.wav at=0", add, "play "+s.ID+" inc="+strconv.Itoa(s.Incarnation)+" at=0 stream=true")
	if n := f.media.openStreams(); n != 1 {
		t.Errorf("open streams = %d, want the one the engine plays", n)
	}

	resp := f.stop(s.ID, "", f.bert)
	checkAnswer(t, resp, 200, "")
	f.wantMediaCalls("stop", "stop "+s.ID, "remove "+s.ID)
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions after stop = %d", n)
	}

	// A speaker session: no master, the individual level is the output.
	f.rdb.exec(`UPDATE speakers SET saved_volume = 25 WHERE id = $1`, deck)
	s = decodeStarted(t, f.post(fileStartBody("speaker", deck, lib, itemIDOf("album")), f.bert))
	clients = f.mediaClients(s.ID)
	f.wantMediaCalls("speaker start", "open a.wav at=0",
		"add "+s.ID+" "+deck.String()+"="+clients[deck.String()]+"/25/false",
		"play "+s.ID+" inc="+strconv.Itoa(s.Incarnation)+" at=0 stream=true")
	// A media release error never fails the end.
	f.media.set(func(m *fakeMedia) { m.removeErr = errors.New("snapserver down") })
	checkAnswer(t, f.stop(s.ID, "", f.bert), 200, "")
	f.wantMediaCalls("stop with a release error", "stop "+s.ID, "remove "+s.ID)
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions after a stop with a release error = %d", n)
	}
	f.media.set(func(m *fakeMedia) { m.removeErr = nil })

	// Bluetooth (FEAT-044.6, ADR 0077 point 6): its stream and media clients
	// are registered at start, at the output volumes, with nothing played
	// (the capture upload plays), and released at stop as for a file.
	b := decodeStarted(t, f.start("room", patio, f.bert))
	clients = f.mediaClients(b.ID)
	f.wantMediaCalls("bluetooth start", "add "+b.ID+" "+strings.Join(sortedStrings(
		deck.String()+"="+clients[deck.String()]+"/25/false",
		lamp.String()+"="+clients[lamp.String()]+"/40/false",
	), " "))
	checkAnswer(t, f.stop(b.ID, "", f.bert), 200, "")
	f.wantMediaCalls("bluetooth stop", "stop "+b.ID, "remove "+b.ID)
}

// Verifies: NFR-PLAY-001 and FR-PLAY-002 (a failed prepare or activation is
// compensated: the decoded item is closed, and media registered at
// activation is released, the feed first, before the nodes stop),
// FR-AUDIO-011 (detection after preparation compensates)
func TestFileStartMediaCompensationWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f, patio, deck, lamp, lib := newMediaFixture(t)

	// A failed prepare: the decoded item is closed, no media registered.
	f.nodes[lamp].failPrepare(refuse(409, "output_unavailable"))
	checkSpeakersError(t, f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert), 502, errcode.NodeRefused, lamp)
	f.wantMediaCalls("failed prepare", "open song.wav at=0")
	if n := f.media.openStreams(); n != 0 {
		t.Errorf("open streams after a failed prepare = %d", n)
	}

	// The media pipeline refuses the session at activation: 500, the
	// session is released in order and the nodes are stopped.
	f.nodes[deck].takeCalls()
	f.nodes[lamp].takeCalls()
	f.media.set(func(m *fakeMedia) { m.addErr = errors.New("snapserver unreachable") })
	checkAnswer(t, f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert), 500, errcode.InternalError)
	calls := f.media.takeCalls()
	if len(calls) != 4 || calls[0] != "open song.wav at=0" || !strings.HasPrefix(calls[1], "add ") ||
		!strings.HasPrefix(calls[2], "stop ") || !strings.HasPrefix(calls[3], "remove ") || calls[2][5:] != calls[3][7:] {
		t.Errorf("media calls = %q, want open, add, stop, remove of one session", calls)
	}
	if n := f.media.openStreams(); n != 0 {
		t.Errorf("open streams after a failed activation = %d", n)
	}
	for _, id := range []pgtype.UUID{deck, lamp} {
		if c := f.nodes[id].takeCalls(); !slices.ContainsFunc(c, func(s string) bool { return strings.HasSuffix(s, "/stop") }) {
			t.Errorf("node %s calls = %v, want a compensating stop", id, c)
		}
	}
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions after a failed activation = %d", n)
	}

	// The engine became not ready after the check before admission (a
	// reconcile found another snapserver version; AddSession reads it under
	// its operation lock, D-3 of the FEAT-052 review): 503
	// audio_engine_unavailable as for a start refused before admission, and
	// compensated the same way.
	f.media.set(func(m *fakeMedia) { m.addErr = fmt.Errorf("%w: snapserver version \"0.30.0\"", audio.ErrNotReady) })
	rec := f.post(fileStartBody("room", patio, lib, itemIDOf("song.wav")), f.bert)
	checkAnswer(t, rec, 503, errcode.AudioEngineUnavailable)
	if got := rec.Header.Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions after an activation the engine refused = %d", n)
	}
}
