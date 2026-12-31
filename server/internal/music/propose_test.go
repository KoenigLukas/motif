package music

import "testing"

// Verifies: FR-AUDIO-013
func TestProposeReadsFileAndFolderNames(t *testing.T) {
	t.Parallel()
	song := func(folder, file string) Song {
		n := file[:len(file)-4]
		return Song{Track: Track{Folder: folder, FileName: file, Title: n}}
	}
	for _, c := range []struct {
		name string
		in   []Song
		want Proposal // of the first song
	}{
		{"artist and album folders", []Song{song("Nena/99 Luftballons (1984)", "03 - Kino.mp3")}, Proposal{Title: "Kino", Artist: "Nena", Album: "99 Luftballons", Year: 1984, TrackNumber: 3}},
		{"discs", []Song{song("The Band/Live/CD 2", "2-07 Encore.mp3")}, Proposal{Title: "Encore", Artist: "The Band", Album: "Live", TrackNumber: 7}},
		{"one folder for both", []Song{song("Orbit - 2019 - Far Out", "01. Dawn.mp3")}, Proposal{Title: "Dawn", Artist: "Orbit", Album: "Far Out", Year: 2019, TrackNumber: 1}},
		{"a downloaded video", []Song{song("Downloads", "Orbit - Dawn (Official Video) [dQw4w9WgXcQ].mp3")}, Proposal{Title: "Dawn", Artist: "Orbit"}},
		{"all in the file name", []Song{song("", "Orbit - Far Out - 04 - Dawn.mp3")}, Proposal{Title: "Dawn", Artist: "Orbit", Album: "Far Out", TrackNumber: 4}},
		{"underscores", []Song{song("Orbit/Far Out", "04_Dawn_Chorus.mp3")}, Proposal{Title: "Dawn Chorus", Artist: "Orbit", Album: "Far Out", TrackNumber: 4}},
		{"a number that is the title", []Song{song("Nena/Best", "99 Luftballons.mp3"), song("Nena/Best", "Kino.mp3")}, Proposal{Artist: "Nena", Album: "Best"}},
		{"a number that counts", []Song{song("Nena/Best", "11 Kino.mp3"), song("Nena/Best", "12 Leuchtturm.mp3")}, Proposal{Title: "Kino", Artist: "Nena", Album: "Best", TrackNumber: 11}},
		{"a dash in the title", []Song{song("Orbit/Far Out", "Dawn - Live.mp3"), song("Orbit/Far Out", "Dusk.mp3")}, Proposal{Artist: "Orbit", Album: "Far Out"}},
		{"the artist's folder", []Song{song("Orbit", "Orbit - Dawn.mp3")}, Proposal{Title: "Dawn", Artist: "Orbit"}},
		{"names that say nothing", []Song{song("Music", "Dawn.mp3")}, Proposal{}},
	} {
		if got := Propose(c.in)[0]; got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	known := song("Nena/Best", "03 - Kino.mp3")
	known.Title, known.Artist = "Kino (Live)", "NENA"
	if got := Propose([]Song{known})[0]; got != (Proposal{Album: "Best", TrackNumber: 3}) {
		t.Errorf("what the file says itself is proposed again: %+v", got)
	}
}
