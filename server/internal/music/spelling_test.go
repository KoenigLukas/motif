package music

import "testing"

// Verifies: FR-AUDIO-013
func TestSpelledIsTheSameForOneName(t *testing.T) {
	t.Parallel()
	for _, same := range [][]string{
		{"The Beatles", "Beatles", "Beatles, The", "beatles"},
		{"AC/DC", "AC DC", "ACDC", "AC-DC"},
		{"Simon & Garfunkel", "Simon and Garfunkel", "Simon + Garfunkel", "Simon und Garfunkel"},
		{"David Bowie", "Bowie, David"},
		{"Guns N' Roses", "Guns n’ Roses", "Guns and Roses"},
		{"Hip-Hop", "Hip Hop", "HipHop"},
		{"R&B", "RnB", "R'n'B"},
		{"Rock & Roll", "Rock'n'Roll", "Rock and Roll"},
	} {
		for _, name := range same[1:] {
			if a, b := spelled(same[0]), spelled(name); a != b {
				t.Errorf("%q is %q and %q is %q", same[0], a, name, b)
			}
		}
	}
	for _, other := range [][2]string{{"!!!", "???"}, {"Nena", "Nina"}, {"Tyler, The Creator", "Creator"}, {"Rock", "Hard Rock"}} {
		if a := spelled(other[0]); a == "" || a == spelled(other[1]) {
			t.Errorf("%q and %q are both %q", other[0], other[1], a)
		}
	}
}

// Verifies: FR-AUDIO-013
func TestRenameArtistKeepsGuests(t *testing.T) {
	t.Parallel()
	track := Track{Artist: "Beatles, The feat. Billy Preston", AlbumArtist: "Beatles, The"}
	artist, albumArtist := track.renameArtist([]string{nameID("Beatles, The")}, "The Beatles")
	if artist == nil || *artist != "The Beatles feat. Billy Preston" || albumArtist == nil || *albumArtist != "The Beatles" {
		t.Errorf("renamed to %+v", track)
	}
	other := Track{Artist: "Billy Preston", AlbumArtist: "Beatles, The"}
	if artist, _ := other.renameArtist([]string{nameID("Beatles, The")}, "The Beatles"); artist != nil || other.Artist != "Billy Preston" {
		t.Errorf("another artist was renamed: %+v", other)
	}
}
