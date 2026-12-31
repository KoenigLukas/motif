package music

import (
	"testing"
	"time"
)

// Verifies: FR-AUDIO-013 (the days and hours of what was heard are the
// reader's, and a change of the clock loses no day)
func TestListeningOf(t *testing.T) {
	t.Parallel()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	heard := func(item, artist, album string, at time.Time) play {
		return play{Track: Track{Artist: artist, ArtistID: artist, Album: album, AlbumID: album, Duration: time.Minute}, song: Ref{ItemID: item}, at: at}
	}
	now := time.Date(2026, 4, 10, 12, 0, 0, 0, berlin)
	// 23:30 UTC is the next day in Berlin.
	late := time.Date(2026, 4, 8, 23, 30, 0, 0, time.UTC)
	got := listeningOf([]play{heard("1", "Ada", "Orbit", late), heard("2", "Bo", "Orbit", late.Add(-time.Hour)), heard("1", "Ada", "Orbit", late.AddDate(0, 0, -2))}, PeriodMonth, now)
	if len(got.Steps) != 30 || got.Steps[28].Duration != 2*time.Minute || got.Steps[26].Duration != time.Minute || got.Hours[1] != 2*time.Minute || got.Hours[0] != time.Minute {
		t.Errorf("steps = %v, hours = %v", got.Steps, got.Hours)
	}
	if len(got.Artists) != 2 || got.Artists[0].What.Name != "Ada" || got.Artists[0].Plays != 2 {
		t.Errorf("artists = %+v", got.Artists)
	}
	if len(got.Albums) != 1 || got.Albums[0].Plays != 3 || got.Albums[0].What.Artist != "" || got.Albums[0].What.Songs != 2 {
		t.Errorf("albums = %+v", got.Albums)
	}
	if n := len(listeningOf(nil, PeriodYear, now).Steps); n != 12 {
		t.Errorf("%d months", n)
	}
	if got := listeningOf([]play{heard("1", "", "", now)}, PeriodYear, now); got.Plays != 1 || len(got.Artists) != 0 {
		t.Errorf("a song without an artist = %+v", got)
	}
}
