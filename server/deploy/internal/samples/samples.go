// Package samples is the catalogue of the invented music on staging: made by
// deploy/samplemusic, and named by the playlists, favourites and listening
// history of deploy/stackseed. Nothing in it belongs to anybody. Some of it is
// untidy on purpose, for the page "Tidy up" of the library.
package samples

import (
	"fmt"
	"path"
	"strings"
)

// The kinds of words a song has.
const (
	NoWords    = ""
	TimedWords = "timed" // a .lrc file beside the song
	PlainWords = "plain" // in the tags, without times
)

// Album is a folder of songs that share their tags.
type Album struct {
	Artist, Name, Genre string
	Year                int
	Style               string // how it sounds, a key of sounds in deploy/samplemusic
	Codec               string // file extension
	Words               string
	Loudness            float64 // 1 is normal
	Seconds             int     // of the first song; the others are a little longer or shorter
	Discs               int     // 0 is one disc without a number
	Titles              []string
	SingerOf            []string // a compilation: the artist of each song

	NoCover, EmbeddedCover bool
	NoTags                 bool // loose downloads
	SkipTrack              int  // this number is left out, as if the song were missing
}

// Song is one file.
type Song struct {
	Album        *Album
	Path         string // below the library, with slashes
	Title        string
	Artist       string
	Track, Disc  int
	Index        int
	CopyOf, Junk bool // the same song once more; a file that is no music
}

// Albums is the catalogue. Every title is there once.
var Albums = []Album{
	{Artist: "Nora Lindqvist", Name: "Paper Harbour", Genre: "Folk", Year: 2019, Style: "piano", Codec: "mp3", Words: TimedWords, Loudness: .8, Seconds: 50,
		Titles: []string{"Leave the Porch Light On", "Paper Boats", "Between Two Floors", "Salt and Neon", "What the Rain Said"}},
	{Artist: "Nora Lindqvist", Name: "The Long Light", Genre: "Folk", Year: 2022, Style: "strings", Codec: "flac", Words: PlainWords, Loudness: .7, Seconds: 40,
		Titles: []string{"The Long Light", "Count to Nine", "Bicycle Weather", "Turn the Lamp Down"}},
	{Artist: "Velvet Transit", Name: "Night Bus Home", Genre: "Electronic", Year: 2021, Style: "synthwave", Codec: "m4a", Words: TimedWords, Loudness: 1, Seconds: 52,
		Titles: []string{"Night Bus Home", "Chrome Garden", "Half Past Blue", "Last One Out", "Signal Lost"}},
	{Artist: "Velvet Transit", Name: "Afterimage", Genre: "Electronic", Year: 2025, Style: "house", Codec: "opus", Loudness: 1, Seconds: 46,
		Titles: []string{"Afterimage", "Glass Tide", "Lucid Avenue", "Two Trains Leaving"}},
	{Artist: "Okonkwo Trio", Name: "Tuesday Rooms", Genre: "Jazz", Year: 2016, Style: "jazz", Codec: "flac", Loudness: .8, Seconds: 44,
		Titles: []string{"Tuesday Rooms", "Slow River, Fast Train", "Say It Twice", "The Neighbours Dance", "Postcards from Nowhere"}},
	{Artist: "Halden", Name: "Weather Diary", Genre: "Ambient", Year: 2024, Style: "ambient", Codec: "ogg", Loudness: .15, Seconds: 180,
		Titles: []string{"Moss", "Stone", "Just Before It Snows", "Northern Window"}},
	{Artist: "Mira Castellanos", Name: "Calle Azul", Genre: "Latin", Year: 1998, Style: "latin", Codec: "mp3", Loudness: 1, Seconds: 48,
		Titles: []string{"Calle Azul", "Domingo", "Golden Balcony", "Kites", "Sleep in the Sun"}},
	{Artist: "Static Orchard", Name: "Grid", Genre: "Techno", Year: 2024, Style: "techno", Codec: "mp3", Loudness: 1.25, Seconds: 55,
		Titles: []string{"Grid", "Fruit of the Machine", "Electric Staircase", "Restless Satellite"}},
	{Artist: "The Quiet Hours", Name: "Rain on Copper", Genre: "Lo-Fi", Year: 2020, Style: "lofi", Codec: "mp3", Loudness: .6, Seconds: 47,
		Titles: []string{"Rain on Copper", "Window Seat", "Early Kitchen", "Ordinary Magic", "Something About August"}},
	{Artist: "Quiet Hours, The", Name: "Second Cup", Genre: "LoFi", Year: 2021, Style: "lofi", Codec: "mp3", Loudness: .6, Seconds: 43,
		Titles: []string{"Second Cup", "Hollow Telephone", "Late Compass"}},
	{Artist: "Elias Brandt", Name: "Études for an Empty House", Genre: "Classical", Year: 2015, Style: "piano", Codec: "flac", Loudness: .35, Seconds: 40, Discs: 2,
		Titles: []string{"Prelude: The Hallway", "Étude in Dust", "Étude for the Left Stair", "Nocturne: The Attic", "Prelude: The Garden Door", "Étude in Blue", "Étude for Two Clocks", "Finale: Everyone Comes Home"}},
	{Artist: "Delta Vesper", Name: "Cinder", Genre: "Rock", Year: 1987, Style: "rock", Codec: "mp3", Loudness: 1.4, Seconds: 58, SkipTrack: 3,
		Titles: []string{"Cinder", "Red Interval", "(not there)", "Burning Parade", "Keep the Change", "Roof of the World"}},
	{Artist: "Fennimore", Name: "Maps We Lost", Genre: "Indie", Year: 2017, Style: "soul", Codec: "mp3", Loudness: .9, Seconds: 49, NoCover: true,
		Titles: []string{"Maps We Lost", "A Map of Your Hands", "Where the Road Bends", "Everything on the Left"}},
	{Artist: "Fennimore", Name: "Everything Is Weather", Genre: "Indie", Year: 2023, Style: "soul", Codec: "mp3", Loudness: .9, Seconds: 45,
		Titles: []string{"Everything Is Weather", "Small Machines", "We Were Never Late", "Again, but Softer"}},
	{Artist: "Various Artists", Name: "Kitchen Dance, Vol. 1", Genre: "Pop", Year: 2021, Style: "house", Codec: "mp3", Loudness: 1.1, Seconds: 46,
		Titles:   []string{"Silver Carousel", "Honey & Static", "Lantern Street", "Midnight Orchard", "Tell It to the Tide"},
		SingerOf: []string{"Kaito Mori", "Sunday Cartel", "Kaito Mori", "Static Orchard", "Ada Voss"}},
	{Artist: "Ada Voss", Name: "Orbit", Genre: "Pop", Year: 2024, Style: "synthwave", Codec: "mp3", Words: TimedWords, Loudness: 1, Seconds: 51, EmbeddedCover: true,
		Titles: []string{"Orbit", "Weightless", "All the Small Hours", "Soft Launch"}},
	{Artist: "Unknown", Name: "Downloads", Style: "lofi", Codec: "mp3", Loudness: .8, Seconds: 41, NoTags: true,
		Titles: []string{"adavoss_velvet_mirror_final", "track07", "Kaito Mori - Amber Shoreline"}},
}

// copies are titles that are in the folder Downloads once more.
var copies = []string{"Weightless", "Domingo"}

// Gone are the titles whose files stackseed deletes once the server knows
// them, so that they are missing.
var Gone = []string{"Small Machines", "Again, but Softer"}

// Hidden is the title of copies that stackseed hides behind the other.
const Hidden = "Domingo"

// Songs lists every file of the catalogue.
func Songs() []Song {
	var out []Song
	for i := range Albums {
		a := &Albums[i]
		perDisc := len(a.Titles)
		if a.Discs > 1 {
			perDisc /= a.Discs
		}
		for n, title := range a.Titles {
			s := Song{Album: a, Title: title, Artist: a.Artist, Track: n%perDisc + 1, Index: len(out)}
			if n+1 == a.SkipTrack {
				continue
			}
			if a.SingerOf != nil {
				s.Artist = a.SingerOf[n]
			}
			folder, name := path.Join(clean(a.Artist), fmt.Sprintf("%d - %s", a.Year, clean(a.Name))), fmt.Sprintf("%02d %s", s.Track, clean(title))
			if a.Discs > 1 {
				s.Disc = n/perDisc + 1
				name = fmt.Sprintf("%d-%s", s.Disc, name)
			}
			if a.NoTags {
				folder, name = a.Name, clean(title)
			}
			s.Path = path.Join(folder, name+"."+a.Codec)
			out = append(out, s)
		}
	}
	for _, title := range copies {
		s := Find(out, title)
		s.Path, s.CopyOf = path.Join("Downloads", clean(s.Artist)+" - "+clean(title)+" (1)."+s.Album.Codec), true
		out = append(out, s)
	}
	return append(out, Song{Path: "Downloads/broken.mp3", Junk: true})
}

// Find returns the song with this title that is no copy. It panics without
// one: the names are fixed, and a test covers them.
func Find(songs []Song, title string) Song {
	for _, s := range songs {
		if s.Title == title && !s.CopyOf {
			return s
		}
	}
	panic("no sample song " + title)
}

func clean(s string) string { return strings.NewReplacer("/", "-", ":", "", "?", "").Replace(s) }
