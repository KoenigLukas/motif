package music

import (
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/library"
)

func entry(rel, name string) library.Entry { return library.Entry{ItemID: rel, Rel: rel, Name: name} }

func ptr[T any](v T) *T { return &v }

// Verifies: FR-AUDIO-003 (a song is found by its tags; without them it keeps
// the name of its file)
func TestNewTrackNamesSong(t *testing.T) {
	t.Parallel()
	info := library.TrackInfo{Title: "The Águas ß", Artist: "Ada Voss feat. Halden", Album: "Orbit", AlbumArtist: "Ada Voss", Track: "3/9", Supported: true, Duration: time.Minute}
	got := NewTrack("lib", entry("a/b/x.mp3", "x.mp3"), info, nil)
	if got.ArtistName != "Ada Voss" || got.ArtistID != got.AlbumArtistID || got.TrackNumber != 3 || !got.Tagged || got.Folder != "a/b" {
		t.Errorf("track = %+v", got)
	}
	if got.SortTitle != "aguas ss" || got.Search != "the aguas ss ada voss feat. halden orbit ada voss" {
		t.Errorf("sort %q, search %q", got.SortTitle, got.Search)
	}
	if plain := NewTrack("lib", entry("y.flac", "y.flac"), library.TrackInfo{}, nil); plain.Title != "y" || plain.Tagged || plain.AlbumID != "" || plain.ArtistID != "" {
		t.Errorf("without tags = %+v", plain)
	}
}

// Verifies: FR-AUDIO-003 (one album of several discs or guests stays one; two
// albums of the same name stay two)
func TestAlbumsOfTracks(t *testing.T) {
	t.Parallel()
	album := func(lib, rel, artist, albumArtist string) string {
		return NewTrack(lib, entry(rel, "x.mp3"), library.TrackInfo{Title: "t", Artist: artist, Album: "Greatest Hits", AlbumArtist: albumArtist}, nil).AlbumID
	}
	base := album("lib", "Hits/CD 1/x.mp3", "A", "")
	for _, tc := range []struct {
		name string
		id   string
		same bool
	}{
		{"second disc", album("lib", "Hits/CD 2/x.mp3", "B", ""), true},
		{"no disc folder", album("lib", "Hits/x.mp3", "B", ""), true},
		{"various artists", album("lib", "Hits/x.mp3", "B", "Various Artists"), true},
		{"other folder", album("lib", "Other/x.mp3", "A", ""), false},
		{"other library", album("two", "Hits/x.mp3", "A", ""), false},
		{"album artist", album("lib", "Hits/x.mp3", "A", "A"), false},
	} {
		if (tc.id == base) != tc.same {
			t.Errorf("%s: same album = %v, want %v", tc.name, tc.id == base, tc.same)
		}
	}
	for rel, want := range map[string]int{"Hits/CD 1/x.mp3": 1, "Hits/disc_02/x.mp3": 2, "Hits/x.mp3": 0} {
		if n := NewTrack("lib", entry(rel, "x.mp3"), library.TrackInfo{}, nil).DiscNumber; n != want {
			t.Errorf("disc of %s = %d, want %d", rel, n, want)
		}
	}
	if n := NewTrack("lib", entry("Hits/CD 2/x.mp3", "x.mp3"), library.TrackInfo{Disc: "3/4"}, nil).DiscNumber; n != 3 {
		t.Errorf("the tag says disc 3, got %d", n)
	}
	if album("lib", "x/1.mp3", "A", "Q") != album("lib", "y/2.mp3", "B", "q") {
		t.Error("an album artist does not hold the folders of an album together")
	}
}

// Verifies: FR-AUDIO-003 (a corrected tag counts, the others stay as in the
// file)
func TestEditedTrack(t *testing.T) {
	t.Parallel()
	info := library.TrackInfo{Title: "Old", Artist: "A", Album: "B", Genre: "Rock"}
	got := NewTrack("lib", entry("x.mp3", "x.mp3"), info, &Edit{Title: ptr("New"), Genre: ptr("Pop"), Year: ptr(int32(1999))})
	if got.Title != "New" || got.SortTitle != "new" || got.Artist != "A" || got.Genre != "Pop" || got.Year != 1999 {
		t.Errorf("edited = %+v", got)
	}
}
