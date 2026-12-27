//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// What a PlaybackSession says about the one reading it.

// rightsOf is canControl and every member's canSetVolume of a session, by
// member name.
func rightsOf(s sessionJSON) string {
	out := map[string]bool{}
	for _, m := range s.Members {
		out[m.Speaker.Name] = m.CanSetVolume != nil && *m.CanSetVolume
	}
	return fmt.Sprint(s.CanControl != nil && *s.CanControl, out)
}

// Verifies: FR-PERM-007 (D-268: canControl is Use on the origin, canSetVolume
// effective Use on the speaker, direct or through its room, by the caller's
// rights at read time, in every answer of a session)
func TestSessionRightsFollowTheCallerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck, lamp := f.speaker("Deck", pgtype.UUID{}, true), f.speaker("Lamp", patio, true)
	f.rdb.speakerGrant(f.bertID, deck, false)
	s := decodeStarted(t, f.start("speaker", deck, f.bert))
	if got := rightsOf(s); got != "true map[Deck:true]" {
		t.Errorf("start answer = %s", got)
	}
	added := decodeAdded(t, f.addTarget(s.ID, "speaker", lamp, false, f.admin))
	if got := rightsOf(added); got != "true map[Deck:true Lamp:true]" {
		t.Errorf("administrator = %s", got)
	}
	read := func() sessionJSON {
		return decodeFileSession(t, f.get("/playback/sessions/"+s.ID, f.bert), 200).sessionJSON
	}
	if got := rightsOf(read()); got != "true map[Deck:true Lamp:false]" {
		t.Errorf("without Use on Lamp = %s", got)
	}
	f.rdb.roomGrant(f.bertID, patio, false)
	var list struct{ Items []sessionJSON }
	resp := f.get("/playback/sessions", f.bert)
	checkAnswer(t, resp, 200, "")
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || rightsOf(list.Items[0]) != "true map[Deck:true Lamp:true]" {
		t.Errorf("list with Use on Lamp's room = %+v", list.Items)
	}
}

// Verifies: FR-PLAY-007 (D-270: the session names the library and the folders
// of the current file to a caller with Use on the library, and to no other)
func TestSessionNamesTheFolderOfTheSongWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	f.speaker("Deck", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "box", "one", "p.wav"), minimalWAV())
	lib := f.fileLibrary("Music", dir)
	s := decodeFileSession(t, f.post(fileStartBody("room", patio, lib, itemIDOf("box/one/p.wav")), f.bert), 201)
	place := func(s fileSessionJSON) string {
		if s.File == nil || s.File.LibraryName == nil || s.File.FolderNames == nil {
			if s.File != nil && s.File.LibraryName == nil && s.File.FolderNames == nil {
				return "hidden"
			}
			return "incomplete"
		}
		return fmt.Sprintf("%s %q", *s.File.LibraryName, *s.File.FolderNames)
	}
	if got := place(s); got != `Music ["box" "one"]` {
		t.Errorf("start answer = %s", got)
	}
	f.rdb.exec(`UPDATE audio_libraries SET published = false`)
	for _, tc := range []struct {
		d    device
		want string
	}{{f.bert, "hidden"}, {f.admin, `Music ["box" "one"]`}} {
		if got := place(decodeFileSession(t, f.get("/playback/sessions/"+s.ID, tc.d), 200)); got != tc.want {
			t.Errorf("read = %s, want %s", got, tc.want)
		}
	}
}
