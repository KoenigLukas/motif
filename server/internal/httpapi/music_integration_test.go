//go:build integration

package httpapi

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/lyrics"
	"github.com/KoenigLukas/motif/server/internal/music"
)

// The music index (ADR 0182) against real PostgreSQL and real files, every
// answer validated against app-api.yaml.

// songFLAC is taggedFLAC with any tags, written as "KEY=value".
func songFLAC(tags ...string) []byte {
	le32 := func(v int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) } //nolint:gosec // test builder
	head := taggedFLAC("", "")[:42]                                                        // "fLaC" and STREAMINFO
	vc := slices.Concat(le32(4), []byte("test"), le32(len(tags)))
	for _, t := range tags {
		vc = slices.Concat(vc, le32(len(t)), []byte(t))
	}
	n := len(vc)
	return slices.Concat(head, []byte{0x84, byte(n >> 16), byte(n >> 8), byte(n)}, vc, []byte{0xFF, 0xF8, 0, 0}) //nolint:gosec // test builder
}

type musicFixture struct {
	*startFixture
	index *MusicIndex
	dir   string
	lib   string
}

func newMusicFixture(t *testing.T) *musicFixture {
	t.Helper()
	f := &musicFixture{startFixture: newStartFixture(t), dir: t.TempDir()}
	f.index = NewMusicIndex(MusicIndexOptions{Pool: f.pool, Events: f.app.events, Library: f.app.library})
	song := func(rel string, tags ...string) { write(t, filepath.Join(f.dir, rel), songFLAC(tags...)) }
	song("Ada/Orbit/1.flac", "TITLE=Moon", "ARTIST=Ada", "ALBUM=Orbit", "TRACKNUMBER=1", "DATE=1998", "GENRE=Pop")
	song("Ada/Orbit/2.flac", "TITLE=Mars", "ARTIST=Ada feat. Bo", "ALBUM=Orbit", "TRACKNUMBER=2", "DATE=1998", "GENRE=Pop")
	song("Bo/1.flac", "TITLE=Áct", "ARTIST=Bo", "ALBUM=Zoo", "TRACKNUMBER=1", "DATE=2003", "GENRE=Jazz")
	song("loose.flac")
	write(t, filepath.Join(f.dir, "notes.txt"), []byte("no song"))
	f.lib = f.fileLibrary("Music", f.dir)
	f.rdb.roomGrant(f.bertID, f.rdb.room("Patio"), false)
	return f
}

// look brings the index up to date, as MusicIndex.Run does.
func (f *musicFixture) look() (read int) {
	f.t.Helper()
	read, _, err := f.index.lookAt(f.t.Context(), uuid.MustParse(f.lib))
	if err != nil {
		f.t.Fatal(err)
	}
	return read
}

func (f *musicFixture) ref(rel string) string {
	return `{"libraryId":"` + f.lib + `","itemId":"` + itemIDOf(rel) + `"}`
}

func (f *musicFixture) refs(rels ...string) string {
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = f.ref(r)
	}
	return "[" + strings.Join(out, ",") + "]"
}

// these is the selection of exactly these songs.
func (f *musicFixture) these(rels ...string) string {
	return `{"view":"songs","songs":` + f.refs(rels...) + `}`
}

func (f *startFixture) read(path string, d device, into any) {
	f.t.Helper()
	resp := f.send("GET", path, "", d)
	checkAnswer(f.t, resp, 200, "")
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		f.t.Fatal(err)
	}
}

// titles are the songs of a view as d sees them.
func (f *musicFixture) titles(d device, view, key string) string {
	f.t.Helper()
	var page struct{ Items []struct{ Title string } }
	f.read("/music/songs?"+url.Values{"view": {view}, "key": {key}}.Encode(), d, &page)
	out := []string{}
	for _, s := range page.Items {
		out = append(out, s.Title)
	}
	return strings.Join(out, " ")
}

func (f *musicFixture) want(what, got, want string) {
	f.t.Helper()
	if got != want {
		f.t.Errorf("%s = %q, want %q", what, got, want)
	}
}

// Verifies: FR-AUDIO-003 (songs by album, artist, genre and decade, found
// without accents), FR-AUDIO-013 (only songs of libraries the caller can play
// from; nothing tells of the others)
func TestMusicViewsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	if n := f.look(); n != 4 {
		t.Errorf("first look read %d songs, want 4", n)
	}
	if n := f.look(); n != 0 {
		t.Errorf("second look read %d songs, want none", n)
	}

	var albums struct {
		Total int
		Items []struct {
			ID, Title, Artist, ArtistID string
			Songs, Year                 int
		}
	}
	f.read("/music/albums", f.bert, &albums)
	if albums.Total != 2 || albums.Items[0].Title != "Orbit" || albums.Items[0].Songs != 2 || albums.Items[0].Artist != "Ada" || albums.Items[0].Year != 1998 {
		t.Fatalf("albums = %+v", albums)
	}
	f.want("all songs", f.titles(f.bert, "allSongs", ""), "Áct loose Mars Moon")
	f.want("album", f.titles(f.bert, "album", albums.Items[0].ID), "Moon Mars")
	f.want("artist", f.titles(f.bert, "artist", albums.Items[1].ArtistID), "Áct")
	f.want("genre", f.titles(f.bert, "genre", "pop"), "Moon Mars")
	f.want("decade", f.titles(f.bert, "decade", "2000"), "Áct")
	checkAnswer(t, f.send("GET", "/music/songs?view=album", "", f.bert), 400, errcode.ValidationFailed)
	checkAnswer(t, do(t, f.loose, "GET", f.srv.URL+"/api/v1/music/songs?view=unknown", "", stateChanging(access(f.bert.access))), 400, errcode.ValidationFailed)
	checkAnswer(t, do(t, f.loose, "GET", f.srv.URL+"/api/v1/music/songs?sort=unknown", "", stateChanging(access(f.bert.access))), 400, errcode.ValidationFailed)

	var found struct{ Songs, Albums []struct{ Title string } }
	f.read("/music/search?q=ACT", f.bert, &found)
	if len(found.Songs) != 1 || found.Songs[0].Title != "Áct" || len(found.Albums) != 0 {
		t.Errorf("search = %+v", found)
	}

	var letters struct {
		Items []struct {
			Letter string
			At     int
		}
	}
	f.read("/music/letters?list=songs", f.bert, &letters)
	f.want("letters of the songs", fmt.Sprint(letters.Items), "[{A 0} {L 1} {M 2}]")
	f.read("/music/letters?list=albums&sort=title", f.bert, &letters)
	f.want("letters of the albums", fmt.Sprint(letters.Items), "[{O 0} {Z 1}]")
	f.read("/music/letters?list=artists", f.bert, &letters)
	f.want("letters of the artists", fmt.Sprint(letters.Items), "[{A 0} {B 1}]")

	var meant struct {
		Searched string
		Songs    []struct{ Title string }
	}
	f.read("/music/search?q=losse", f.bert, &meant)
	if meant.Searched != "loose" || len(meant.Songs) != 1 {
		t.Errorf("a search with a mistake = %+v", meant)
	}

	// An album without a cover names the folder a picture for it belongs in.
	var tidy struct {
		Coverless []struct{ Title, FolderID string }
	}
	f.read("/music/tidy", f.admin, &tidy)
	if len(tidy.Coverless) != 2 || tidy.Coverless[0].FolderID != itemIDOf("Ada/Orbit") || tidy.Coverless[1].FolderID != itemIDOf("Bo") {
		t.Errorf("coverless = %+v", tidy.Coverless)
	}

	// Erin may use no speaker, so there is no music for her; an unpublished
	// library is for nobody.
	f.want("without a speaker", f.titles(f.erin, "allSongs", ""), "")
	f.rdb.exec(`UPDATE audio_libraries SET published = false WHERE id = $1`, f.lib)
	f.want("unpublished", f.titles(f.bert, "allSongs", ""), "")
	f.want("unpublished, administrator", f.titles(f.admin, "allSongs", ""), "")
}

// Verifies: FR-AUDIO-003 (favourites, playlists and corrections follow a file
// that moves, and wait for one that is away)
func TestMusicFollowsFilesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	f.look()
	checkAnswer(t, f.send("PUT", "/music/favourites", `{"favourite":true,"songs":`+f.refs("Ada/Orbit/1.flac", "Bo/1.flac")+`}`, f.bert), 204, "")
	checkAnswer(t, f.send("PUT", "/music/tags", `{"title":"Luna","songs":`+f.refs("Ada/Orbit/1.flac")+`}`, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", "/music/tags", `{"title":"Luna","songs":`+f.refs("Ada/Orbit/1.flac")+`}`, f.admin), 204, "")

	// Corrections are stored together with what the lists show, or not at all.
	broken := "a\x00b"
	mars := music.Correction{LibraryID: pgtype.UUID{Bytes: uuid.MustParse(f.lib), Valid: true}, Edit: music.Edit{Artist: &f.lib}, Track: music.Track{ItemID: itemIDOf("Ada/Orbit/2.flac"), Title: broken}}
	if err := music.Correct(t.Context(), f.pool, f.adminID, []music.Correction{mars}, time.Now()); err == nil {
		t.Fatal("a song that cannot be stored was corrected")
	}
	if edits, err := music.Edits(t.Context(), f.pool, mars.LibraryID); err != nil || len(edits) != 1 {
		t.Fatalf("corrections after one that failed = %v, %v, want the one before", edits, err)
	}

	if err := os.Rename(filepath.Join(f.dir, "Ada"), filepath.Join(f.dir, "Eve")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.dir, "Bo/1.flac")); err != nil {
		t.Fatal(err)
	}
	f.look()
	f.want("favourites", f.titles(f.bert, "favourites", ""), "Luna")
	f.want("favourites of another", f.titles(f.cara, "favourites", ""), "")
	f.want("all songs", f.titles(f.bert, "allSongs", ""), "loose Luna Mars")

	// A drive that is away takes its songs from the lists and brings them back.
	var list struct{ ID string }
	checkFields(t, f.plain("POST", "/music/playlists", `{"name":"`+strings.Repeat("x", 101)+`"}`, f.bert), []fieldJSON{{"/name", ProblemTooLong}})
	resp := f.send("POST", "/music/playlists", `{"name":"Mine","selection":`+f.these("Eve/Orbit/2.flac", "loose.flac", "Eve/Orbit/1.flac")+`}`, f.bert)
	checkAnswer(t, resp, 201, "")
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	away := filepath.Join(t.TempDir(), "away")
	if err := os.Rename(filepath.Join(f.dir, "Eve"), away); err != nil {
		t.Fatal(err)
	}
	f.look()
	f.look()
	f.want("favourites without the drive", f.titles(f.bert, "favourites", ""), "")
	f.want("playlist without the drive", f.titles(f.bert, "playlist", list.ID), "loose")
	type tidy struct{ UnplayableTotal, MissingTotal int }
	var got tidy
	if f.read("/music/tidy", f.admin, &got); got != (tidy{0, 3}) {
		t.Errorf("without the drive %+v, want 2 songs of it and the deleted one missing", got)
	}
	checkAnswer(t, f.send("PUT", "/music/playlists/"+list.ID+"/songs", `{"order":[0]}`, f.bert), 200, "")
	if err := os.Rename(away, filepath.Join(f.dir, "Eve")); err != nil {
		t.Fatal(err)
	}
	f.look()
	f.want("favourites with the drive", f.titles(f.bert, "favourites", ""), "Luna")
	f.want("playlist with the drive", f.titles(f.bert, "playlist", list.ID), "loose Mars Luna")
	if n := f.look(); n != 0 {
		t.Errorf("%d songs were read again without a change", n)
	}
	checkAnswer(t, f.send("DELETE", "/music/missing", "", f.bert), 204, "")
	if f.read("/music/tidy", f.admin, &got); got != (tidy{0, 1}) {
		t.Errorf("after someone without the right forgot them %+v, want the deleted one missing", got)
	}
	checkAnswer(t, f.send("DELETE", "/music/missing", "", f.admin), 204, "")
	if f.read("/music/tidy", f.admin, &got); got != (tidy{}) {
		t.Errorf("after they were forgotten %+v", got)
	}
}

// Verifies: FR-AUDIO-003 (a hidden copy hands its favourites and playlist
// entries to the kept song, stays hidden at the next look, and is back when
// the kept song is gone or a manager asks)
func TestMusicCopiesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	song, err := os.ReadFile(filepath.Join(f.dir, "Ada/Orbit/1.flac"))
	if err != nil {
		t.Fatal(err)
	}
	song[23] = 0x0A // 15 s: only songs of a known length can be copies
	write(t, filepath.Join(f.dir, "Ada/Orbit/1.flac"), song)
	write(t, filepath.Join(f.dir, "Copy/1.flac"), append(song, 0))
	f.look()
	checkAnswer(t, f.send("PUT", "/music/favourites", `{"favourite":true,"songs":`+f.refs("Copy/1.flac")+`}`, f.bert), 204, "")
	var list struct{ ID string }
	resp := f.send("POST", "/music/playlists", `{"name":"Mine","selection":`+f.these("Copy/1.flac", "loose.flac")+`}`, f.bert)
	checkAnswer(t, resp, 201, "")
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	var both struct{ ID string }
	resp = f.send("POST", "/music/playlists", `{"name":"Both","selection":`+f.these("Copy/1.flac", "loose.flac", "Ada/Orbit/1.flac")+`}`, f.bert)
	checkAnswer(t, resp, 201, "")
	if err := json.NewDecoder(resp.Body).Decode(&both); err != nil {
		t.Fatal(err)
	}
	type tidy struct{ DuplicatesTotal, CopiesTotal, UnplayableTotal, MissingTotal int }
	is := func(when string, want tidy) {
		t.Helper()
		var got tidy
		if f.read("/music/tidy", f.admin, &got); got != want {
			t.Errorf("%s %+v, want %+v", when, got, want)
		}
	}
	is("before", tidy{DuplicatesTotal: 1})
	hide := `{"groups":[{"libraryId":"` + f.lib + `","keep":"` + itemIDOf("Ada/Orbit/1.flac") + `","copies":["` + itemIDOf("Copy/1.flac") + `"]}]}`
	checkAnswer(t, f.send("PUT", "/music/copies", hide, f.bert), 204, "")
	is("after someone without the right", tidy{DuplicatesTotal: 1})
	checkAnswer(t, f.send("PUT", "/music/copies", hide, f.admin), 204, "")
	is("hidden", tidy{CopiesTotal: 1})
	f.want("favourites", f.titles(f.bert, "favourites", ""), "Moon")
	f.want("playlist", f.titles(f.bert, "playlist", list.ID), "Moon loose")
	f.want("playlist with both", f.titles(f.bert, "playlist", both.ID), "loose Moon")
	checkAnswer(t, f.send("PUT", "/music/playlists/"+both.ID+"/songs", `{"order":[1,0]}`, f.bert), 200, "")
	f.want("playlist with both, moved", f.titles(f.bert, "playlist", both.ID), "Moon loose")
	write(t, filepath.Join(f.dir, "Copy/1.flac"), append(song, 0, 0))
	f.look()
	is("after the copy changed", tidy{CopiesTotal: 1})
	checkAnswer(t, f.send("DELETE", "/music/copies", "", f.admin), 204, "")
	is("shown again", tidy{DuplicatesTotal: 1})
	checkAnswer(t, f.send("PUT", "/music/copies", hide, f.admin), 204, "")
	if err := os.Remove(filepath.Join(f.dir, "Ada/Orbit/1.flac")); err != nil {
		t.Fatal(err)
	}
	f.look()
	is("without the kept song", tidy{MissingTotal: 1})
	f.want("all songs without the kept one", f.titles(f.bert, "allSongs", ""), "Áct loose Mars Moon")
}

// Verifies: FR-AUDIO-003 (a song without details is listed with what its name
// says, and stays as corrected after the next look)
func TestMusicProposalsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	write(t, filepath.Join(f.dir, "Cy/Dusk (2001)/02 - Rain.flac"), songFLAC())
	f.look()
	type proposal struct {
		Title, Artist, Album string
		Year, TrackNumber    int
	}
	var tidy struct {
		Untagged []struct{ Proposal *proposal }
	}
	f.read("/music/tidy", f.admin, &tidy)
	if len(tidy.Untagged) != 2 || tidy.Untagged[0].Proposal != nil || tidy.Untagged[1].Proposal == nil || *tidy.Untagged[1].Proposal != (proposal{"Rain", "Cy", "Dusk", 2001, 2}) {
		t.Fatalf("songs without details = %+v", tidy.Untagged)
	}
	changes := `{"changes":[{"title":"Rain","artist":"Cy","album":"Dusk","songs":` + f.refs("Cy/Dusk (2001)/02 - Rain.flac") + `},{"title":"Free","songs":` + f.refs("loose.flac") + `}]}`
	checkAnswer(t, f.send("PUT", "/music/tags/each", changes, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", "/music/tags/each", changes, f.admin), 204, "")
	f.look()
	f.want("all songs", f.titles(f.bert, "allSongs", ""), "Áct Free Mars Moon Rain")
	tidy.Untagged = nil
	f.read("/music/tidy", f.admin, &tidy)
	if len(tidy.Untagged) != 1 {
		t.Errorf("songs without details afterwards = %+v", tidy.Untagged)
	}
}

// Verifies: FR-AUDIO-003 (an artist written in two ways becomes one, in every
// song and after the next look), FR-AUDIO-014 (by who manages the library)
func TestMusicSpellingsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	write(t, filepath.Join(f.dir, "The Ada/1.flac"), songFLAC("TITLE=Venus", "ARTIST=The Ada feat. Bo", "ALBUMARTIST=The Ada", "ALBUM=Later", "GENRE=pop!"))
	f.look()
	var tidy struct {
		Spellings []struct {
			Kind  string
			Names []struct {
				Name  string
				Songs int
			}
		}
	}
	f.read("/music/tidy", f.admin, &tidy)
	f.want("spellings", fmt.Sprint(tidy.Spellings), "[{artist [{Ada 2} {The Ada 1}]} {genre [{Pop 2} {pop! 1}]}]")
	merge := `{"kind":"artist","names":["The Ada"],"name":"Ada"}`
	checkAnswer(t, f.send("PUT", "/music/names", merge, f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", "/music/names", merge, f.admin), 200, "")
	checkAnswer(t, f.send("PUT", "/music/names", merge, f.admin), 404, errcode.NotFound)
	var list struct{ ID string }
	resp := f.send("POST", "/music/playlists", `{"name":"Pop","rules":{"genres":["Jazz","Pop"],"order":"artist","most":100}}`, f.bert)
	checkAnswer(t, resp, 201, "")
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	before := f.titles(f.bert, "playlist", list.ID)
	checkAnswer(t, f.send("PUT", "/music/names", `{"kind":"genre","names":["POP","pop!"],"name":"Dance"}`, f.admin), 200, "")
	checkAnswer(t, f.send("POST", "/music/tags/undo", "", f.bert), 404, errcode.NotFound)
	checkAnswer(t, f.send("POST", "/music/tags/undo", "", f.admin), 204, "")
	checkAnswer(t, f.send("POST", "/music/tags/undo", "", f.admin), 404, errcode.NotFound)
	f.want("songs of the genre taken back", f.titles(f.bert, "genre", "pop!"), "Venus")
	f.want("a playlist by genre taken back", f.titles(f.bert, "playlist", list.ID), before)
	checkAnswer(t, f.send("PUT", "/music/tags", `{"title":"Saturn","artist":"Cy","songs":`+f.refs("The Ada/1.flac")+`}`, f.admin), 204, "")
	f.want("songs of the corrected artist", f.titles(f.bert, "artist", music.ArtistIDOf("Cy")), "Saturn")
	checkAnswer(t, f.send("POST", "/music/tags/undo", "", f.admin), 204, "")
	checkAnswer(t, f.send("PUT", "/music/names", `{"kind":"genre","names":["POP","pop!"],"name":"Dance"}`, f.admin), 200, "")
	f.want("a playlist by genre", f.titles(f.bert, "playlist", list.ID), "Venus Moon Mars Áct")
	for _, when := range []string{"at once", "after a changed file"} {
		var found struct {
			Songs []struct{ Title, Artist, ArtistID, AlbumID, Genre string }
		}
		f.read("/music/search?q=venus", f.bert, &found)
		if len(found.Songs) != 1 || found.Songs[0].Artist != "Ada feat. Bo" || found.Songs[0].Genre != "Dance" {
			t.Errorf("%s: %+v", when, found.Songs)
		}
		f.want("songs of the artist "+when, f.titles(f.bert, "artist", music.ArtistIDOf("Ada")), "Moon Mars Venus")
		f.want("songs of the genre "+when, f.titles(f.bert, "genre", "Dance"), "Venus Moon Mars")
		write(t, filepath.Join(f.dir, "The Ada/1.flac"), songFLAC("TITLE=Venus", "ARTIST=The Ada feat. Bo", "ALBUMARTIST=The Ada", "ALBUM=Later", "GENRE=pop!", "COMMENT=changed"))
		f.look()
	}
	tidy.Spellings = nil
	f.read("/music/tidy", f.admin, &tidy)
	f.want("spellings afterwards", fmt.Sprint(tidy.Spellings), "[]")
}

// Verifies: FR-AUDIO-013 (the words of a song are read by who may play it)
func TestMusicLyricsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	write(t, filepath.Join(f.dir, "Bo/1.lrc"), []byte("[00:01.50]One\n[00:03.00]\n"))
	path := func(rel string) string {
		return "/music/lyrics?" + url.Values{"libraryId": {f.lib}, "itemId": {itemIDOf(rel)}}.Encode()
	}
	var words struct {
		Timed bool
		Lines []struct {
			AtMs int
			Text string
		}
	}
	f.read(path("Bo/1.flac"), f.bert, &words)
	if !words.Timed || len(words.Lines) != 2 || words.Lines[0].AtMs != 1500 || words.Lines[0].Text != "One" {
		t.Errorf("words = %+v", words)
	}
	f.read(path("loose.flac"), f.bert, &words)
	if words.Timed || len(words.Lines) != 0 {
		t.Errorf("a song without words = %+v", words)
	}
	checkAnswer(t, f.send("GET", path("Bo/1.flac"), "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("GET", path("Bo/2.flac"), "", f.bert), 404, errcode.NotFound)
}

// Verifies: FR-APP-016 (LRCLIB is asked only once an administrator switched it
// on, only for a song without words, and not for a library one cannot see)
func TestOnlineLyricsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	write(t, filepath.Join(f.dir, "Bo/1.lrc"), []byte("Own\n"))
	f.look()
	if _, err := f.pool.Exec(t.Context(), `UPDATE music_tracks SET duration_ms = 200000`); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if q := r.URL.Query().Encode(); q != "artist_name=Ada&duration=200&track_name=Moon" {
			t.Errorf("asked %q", q)
		}
		_, _ = w.Write([]byte(`{"syncedLyrics":"[00:01.50] One"}`))
	}))
	t.Cleanup(service.Close)
	f.app.lyrics = lyrics.NewFinder(service.URL, nil)
	path := func(rel string) string {
		return "/music/lyrics?" + url.Values{"libraryId": {f.lib}, "itemId": {itemIDOf(rel)}}.Encode()
	}
	check := func(rel, text, source string, requests int32) {
		t.Helper()
		var got struct {
			Source string
			Lines  []struct{ Text string }
		}
		f.read(path(rel), f.bert, &got)
		first := ""
		if len(got.Lines) > 0 {
			first = got.Lines[0].Text
		}
		if first != text || got.Source != source || asked.Load() != requests {
			t.Errorf("%s = %+v after %d requests, want %q from %q after %d", rel, got, asked.Load(), text, source, requests)
		}
	}
	const song = "Ada/Orbit/1.flac"
	check(song, "", "", 0)
	checkAnswer(t, f.send("PUT", "/music/settings", `{"onlineLyrics":true}`, f.admin), 204, "")
	var set struct{ OnlineLyrics bool }
	if f.read("/music/settings", f.admin, &set); !set.OnlineLyrics {
		t.Errorf("settings = %+v", set)
	}
	check(song, "One", "lrclib", 1)
	check(song, "One", "lrclib", 1)
	check("Bo/1.flac", "Own", "", 1)
	checkAnswer(t, f.send("GET", path(song), "", f.erin), 404, errcode.NotFound)
	check(song, "One", "lrclib", 1)
	checkAnswer(t, f.send("PUT", "/music/settings", `{"onlineLyrics":false}`, f.admin), 204, "")
	check(song, "", "", 1)
}

// Verifies: FR-AUDIO-013 (the playing song says whether it is a favourite and
// where its album and artist are)
func TestMusicSongWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	f.look()
	path := func(rel string) string {
		return "/music/song?" + url.Values{"libraryId": {f.lib}, "itemId": {itemIDOf(rel)}}.Encode()
	}
	checkAnswer(t, f.send("PUT", "/music/favourites", `{"favourite":true,"songs":[`+f.ref("Ada/Orbit/2.flac")+`]}`, f.bert), 204, "")
	var song struct {
		Title, AlbumID, ArtistID string
		Favourite                bool
		FolderNames              []string
		SizeBytes                int
	}
	f.read(path("Ada/Orbit/2.flac"), f.bert, &song)
	if song.Title != "Mars" || !song.Favourite || song.AlbumID == "" || song.ArtistID == "" ||
		!slices.Equal(song.FolderNames, []string{"Ada", "Orbit", "2.flac"}) || song.SizeBytes == 0 {
		t.Errorf("song = %+v", song)
	}
	checkAnswer(t, f.send("GET", path("Ada/Orbit/2.flac"), "", f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("GET", path("Ada/Orbit/9.flac"), "", f.bert), 404, errcode.NotFound)
}

// Verifies: FR-AUDIO-013 (a playlist belongs to its owner; others see a
// shared one and change none)
func TestPlaylistsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	f.rdb.roomGrant(f.caraID, f.rdb.room("Loft"), false)
	f.look()
	resp := f.send("POST", "/music/playlists", `{"name":"Mix","selection":`+f.these("Bo/1.flac", "loose.flac")+`}`, f.bert)
	checkAnswer(t, resp, 201, "")
	var list struct {
		ID    string
		Songs int
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	path := "/music/playlists/" + list.ID
	// A song is in a playlist once.
	checkAnswer(t, f.send("POST", path+"/songs", `{"selection":`+f.these("loose.flac", "Ada/Orbit/2.flac")+`}`, f.bert), 200, "")
	f.want("songs", f.titles(f.bert, "playlist", list.ID), "Áct loose Mars")
	checkAnswer(t, f.send("PUT", path+"/songs", `{"order":[2,0]}`, f.bert), 200, "")
	f.want("new order", f.titles(f.bert, "playlist", list.ID), "Mars Áct")

	checkAnswer(t, f.send("GET", "/music/songs?view=playlist&key="+list.ID, "", f.cara), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", path, `{"name":"Ours","shared":true}`, f.bert), 200, "")
	f.want("shared", f.titles(f.cara, "playlist", list.ID), "Mars Áct")
	checkAnswer(t, f.send("PUT", path, `{"name":"Mine","shared":true}`, f.cara), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", path, "", f.cara), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", path, "", f.bert), 204, "")
}

// Verifies: FR-AUDIO-013 (a playlist leaves as a file for other players, and
// their files come in; songs that are not in the libraries are named)
func TestPlaylistFilesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	f.look()
	answer := func(method, path, body string, v any) {
		t.Helper()
		resp := f.send(method, path, body, f.bert)
		checkAnswer(t, resp, 200, "")
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatal(err)
		}
	}
	var in struct {
		Playlist     *struct{ ID string }
		Missing      []string
		MissingTotal int
	}
	answer("POST", "/music/playlists/file", `{"name":"Trip","text":"#EXTM3U\n#EXTINF:1,Ada feat. Bo - Mars\nC:\\old\\track7.mp3\nM:\\Bo\\1.mp3\n#EXTINF:1,Cy - Gone\ngone.mp3\n"}`, &in)
	if in.Playlist == nil || in.MissingTotal != 1 || len(in.Missing) != 1 || in.Missing[0] != "Cy - Gone" {
		t.Fatalf("import = %+v, want a playlist without Cy - Gone", in)
	}
	f.want("imported", f.titles(f.bert, "playlist", in.Playlist.ID), "Mars Áct")
	var out struct{ Name, Text string }
	answer("GET", "/music/playlists/"+in.Playlist.ID+"/file", "", &out)
	lines := strings.Split(out.Text, "\n")
	if out.Name != "Trip" || len(lines) != 6 || lines[0] != "#EXTM3U" || lines[2] != "Ada/Orbit/2.flac" || !strings.HasSuffix(lines[3], ",Bo - Áct") {
		t.Errorf("file = %q %q", out.Name, lines)
	}
	in.Playlist = nil
	answer("POST", "/music/playlists/file", `{"name":"None","text":"gone.mp3"}`, &in)
	if in.Playlist != nil {
		t.Error("a file without known songs made a playlist")
	}
	checkAnswer(t, f.send("GET", "/music/playlists/"+uuid.NewString()+"/file", "", f.bert), 404, errcode.NotFound)
}

// Verifies: FR-AUDIO-013 (a playlist with rules finds its songs anew at each
// read, by what its reader heard and likes; it takes no songs by hand)
func TestPlaylistRulesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	f.rdb.roomGrant(f.caraID, f.rdb.room("Loft"), false)
	f.look()
	type list struct {
		ID    string
		Songs int
	}
	answer := func(method, path, body string, status int) (v list) {
		t.Helper()
		resp := f.send(method, path, body, f.bert)
		checkAnswer(t, resp, status, "")
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	made := answer("POST", "/music/playlists", `{"name":"Nineties","shared":true,"rules":{"genres":["pop","Rock"],"yearFrom":1990,"yearTo":1999,"unheardDays":7,"order":"artist","most":50}}`, 201)
	f.want("rules", f.titles(f.bert, "playlist", made.ID), "Moon Mars")
	if made.Songs != 2 {
		t.Errorf("songs of the new playlist = %d, want 2", made.Songs)
	}
	// A song leaves when it was heard, for the user who heard it.
	f.rdb.exec(`INSERT INTO music_plays (id, user_id, library_id, item_id, played_at) VALUES (gen_random_uuid(), $1, $2, $3, now())`, f.bertID, f.lib, itemIDOf("Ada/Orbit/1.flac"))
	var heard struct {
		Plays   int
		Artists []struct{ Artist struct{ Name string } }
		Songs   []struct{ Title string }
	}
	f.read("/music/listening?period=last30Days&zone=Europe%2FBerlin", f.bert, &heard)
	if heard.Plays != 1 || len(heard.Artists) != 1 || len(heard.Songs) != 1 || heard.Songs[0].Title != "Moon" {
		t.Errorf("listening = %+v", heard)
	}
	f.read("/music/listening?period=last12Months&zone=nowhere", f.cara, &heard)
	if heard.Plays != 0 {
		t.Errorf("listening of another user = %+v", heard)
	}
	checkAnswer(t, do(t, f.loose, "GET", f.srv.URL+"/api/v1/music/listening?period=year&zone=UTC", "", stateChanging(access(f.bert.access))), 400, errcode.InvalidRequest)
	f.rdb.exec(`INSERT INTO music_plays (id, user_id, library_id, item_id, played_at) VALUES (gen_random_uuid(), $1, $2, $3, now() - interval '13 months')`, f.caraID, f.lib, itemIDOf("Ada/Orbit/1.flac"))
	if n, err := music.ForgetPlays(t.Context(), f.rdb.pool, time.Now()); err != nil || n != 1 {
		t.Errorf("forgot %d songs heard over a year ago, %v; want 1", n, err)
	}
	f.want("after Moon was heard", f.titles(f.bert, "playlist", made.ID), "Mars")
	f.want("for another user", f.titles(f.cara, "playlist", made.ID), "Moon Mars")

	path := "/music/playlists/" + made.ID
	checkAnswer(t, f.send("POST", path+"/songs", `{"selection":`+f.these("loose.flac")+`}`, f.bert), 400, errcode.ValidationFailed)
	changed := answer("PUT", path, `{"name":"Heard","shared":false,"rules":{"plays":1,"order":"mostPlayed","most":1}}`, 200)
	f.want("other rules", f.titles(f.bert, "playlist", changed.ID), "Moon")
	plain := answer("POST", "/music/playlists", `{"name":"Plain"}`, 201)
	checkAnswer(t, f.send("PUT", "/music/playlists/"+plain.ID, `{"name":"Plain","shared":false,"rules":{"order":"mixed","most":1}}`, f.bert), 400, errcode.ValidationFailed)

	for rules, want := range map[string]string{
		`{"words":"zoo","order":"added","most":5}`:                               "Áct",
		`{"genres":["POP"],"exceptGenres":true,"order":"artist","most":5}`:       "loose Áct",
		`{"addedDays":3650,"order":"longestUnheard","most":500}`:                 "",
		`{"favourites":true,"order":"mixed","most":5}`:                           "",
		`{"yearTo":2003,"unheardDays":30,"order":"artist","most":2,"words":"a"}`: "Mars Áct",
	} {
		resp := f.send("POST", "/music/playlists/preview", rules, f.bert)
		checkAnswer(t, resp, 200, "")
		var page struct {
			Total int
			Items []struct{ Title string }
		}
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			t.Fatal(err)
		}
		titles := []string{}
		for _, s := range page.Items {
			titles = append(titles, s.Title)
		}
		if got := strings.Join(titles, " "); want != "" && got != want || page.Total != len(titles) {
			t.Errorf("preview of %s = %q (%d in all), want %q", rules, got, page.Total, want)
		}
	}
}

// Verifies: FR-AUDIO-014 (what a view shows is what plays, from the song
// chosen on; songs are added at the end or after the current one), FR-AUDIO-013
// (Use on the target)
func TestPlayMusicWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	f.look()
	deck := f.speaker("Deck", f.rdb.room("Hall"), true)
	body := func(selection, more string) string {
		return `{"target":{"kind":"speaker","id":"` + deck.String() + `"},"source":{"kind":"music","selection":` + selection + more + `}}`
	}
	all := `{"view":"allSongs"}`
	checkAnswer(t, f.post(body(all, ""), f.bert), 404, errcode.NotFound)
	// A song beyond the most a queue takes is found too.
	f.app.queueLimit = 2
	loft := strings.Replace(body(all, `,"startAt":`+f.ref("Ada/Orbit/2.flac")), deck.String(), f.speaker("Loft", f.rdb.room("Attic"), true).String(), 1)
	far := decodeFileSession(t, f.post(loft, f.admin), 201)
	f.want("queue from far down", strings.Join(decodeQueue(t, f.getQueue(far.ID, f.admin), 200).names(), " "), "2.flac 1.flac")
	f.app.queueLimit = 0
	decodeStop(t, f.stop(far.ID, "", f.admin))
	s := decodeFileSession(t, f.post(body(all, `,"startAt":`+f.ref("loose.flac")), f.admin), 201)
	names := func() string {
		f.t.Helper()
		return strings.Join(decodeQueue(t, f.getQueue(s.ID, f.admin), 200).names(), " ")
	}
	f.want("queue", names(), "loose.flac 2.flac 1.flac")
	add := func(next, rel string) {
		t.Helper()
		edit := `{"op":"add","next":` + next + `,"selection":` + f.these(rel) + `}`
		decodeQueue(t, f.editQueue(s.ID, s.Incarnation, f.queueRevisionOf(s.ID), edit, f.admin), 200)
	}
	add("false", "Bo/1.flac")
	add("true", "Ada/Orbit/1.flac")
	f.want("queue after the additions", names(), "loose.flac 1.flac 2.flac 1.flac 1.flac")

	// The one who started it hears it.
	now, err := music.PlayingNow(t.Context(), f.pool)
	if err != nil || len(now) != 1 || now[0].User != f.adminID || now[0].Song.ItemID != itemIDOf("loose.flac") {
		t.Fatalf("playing = %+v, %v", now, err)
	}
	for range 2 {
		if err := music.AddPlay(t.Context(), f.pool, now[0].User, now[0].Song, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	f.want("heard", f.titles(f.admin, "mostPlayed", ""), "loose")
	f.want("heard by another", f.titles(f.bert, "mostPlayed", ""), "")
}

// Verifies: FR-AUDIO-013 (an album with songs missing between those it has is named with their numbers; a choice of songs and a disc that counts on are not)
func TestMusicGaps(t *testing.T) {
	t.Parallel()
	f := newMusicFixture(t)
	album := func(name string, disc int, numbers ...int) {
		for _, n := range numbers {
			write(t, filepath.Join(f.dir, name, fmt.Sprintf("%d-%d.flac", disc, n)), songFLAC(fmt.Sprintf("TITLE=%s %d %d", name, disc, n),
				"ARTIST=Cy", "ALBUM="+name, fmt.Sprintf("TRACKNUMBER=%d", n), fmt.Sprintf("DISCNUMBER=%d", disc)))
		}
	}
	album("Gappy", 1, 1, 2, 4, 5, 7)
	album("Whole", 1, 1, 2, 3)
	album("Whole", 2, 4, 5, 6)
	album("Choice", 1, 3, 9, 12)
	album("Double", 1, 1, 2, 3)
	album("Double", 2, 2, 3, 4)
	f.look()
	var tidy struct {
		GapsTotal int
		Gaps      []struct {
			Album struct{ Title string }
			Discs []struct {
				Disc         int
				TrackNumbers []int
			}
		}
	}
	f.read("/music/tidy", f.admin, &tidy)
	f.want("gaps", fmt.Sprint(tidy.GapsTotal, tidy.Gaps), "2 [{{Double} [{2 [1]}]} {{Gappy} [{0 [3 6]}]}]")
	f.read("/music/tidy", f.bert, &tidy)
	f.want("gaps for someone who manages nothing", fmt.Sprint(tidy.GapsTotal), "0")
}
