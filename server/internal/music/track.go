// Package music is the index of the songs of all libraries by their tags
// (ADR 0182): what one file becomes in it (track.go), what the index stores and
// reads (store.go) and how a selection of songs is read (select.go). The files
// stay the truth; every track can be read again from its file.
package music

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/KoenigLukas/motif/server/internal/library"
)

// Track is one audio file of a library as the index keeps it.
type Track struct {
	ItemID, Folder, FileName                    string
	Title                                       string
	Tagged                                      bool // title, artist and album are all known
	Artist, ArtistName, ArtistID                string
	Album, AlbumArtist                          string
	AlbumArtistID, AlbumID                      string
	Genre                                       string
	Year, TrackNumber, DiscNumber               int
	Duration                                    time.Duration
	Size                                        int64
	ModifiedAt, AddedAt                         time.Time
	CoverItemID                                 string
	Playable                                    bool
	ArtistKey, SortTitle, SortArtist, SortAlbum string
	Search                                      string
}

// Edit corrects tags without touching the file; nil leaves a value as the
// file has it.
type Edit struct {
	Title, Artist, Album, AlbumArtist, Genre *string
	Year, TrackNumber                        *int32
}

// NewTrack derives the track of the file e from what was read of it. libraryID
// is part of the album ID: the same album in two libraries stays two albums.
func NewTrack(libraryID string, e library.Entry, info library.TrackInfo, edit *Edit) Track {
	t := Track{
		ItemID: e.ItemID, Folder: folderOf(e.Rel), FileName: e.Name, Title: info.Title, Artist: info.Artist,
		Album: info.Album, AlbumArtist: info.AlbumArtist, Genre: info.GenreName(), Year: info.Year(),
		TrackNumber: library.Number(info.Track), DiscNumber: library.Number(info.Disc),
		Duration: info.Duration, Size: e.Size, ModifiedAt: e.ModifiedAt.Truncate(time.Microsecond), Playable: info.Supported,
	}
	if t.DiscNumber == 0 {
		if m := discFolder.FindStringSubmatch(t.Folder); m != nil {
			t.DiscNumber = library.Number(m[3])
		}
	}
	if edit != nil {
		for _, v := range []struct {
			dst *string
			src *string
		}{{&t.Title, edit.Title}, {&t.Artist, edit.Artist}, {&t.Album, edit.Album}, {&t.AlbumArtist, edit.AlbumArtist}, {&t.Genre, edit.Genre}} {
			if v.src != nil {
				*v.dst = *v.src
			}
		}
		if edit.Year != nil {
			t.Year = int(*edit.Year)
		}
		if edit.TrackNumber != nil {
			t.TrackNumber = int(*edit.TrackNumber)
		}
	}
	t.Tagged = t.Title != "" && t.Artist != "" && t.Album != ""
	if t.Title == "" {
		t.Title = strings.TrimSuffix(e.Name, path.Ext(e.Name))
	}
	t.derive(libraryID)
	return t
}

// derive fills what follows from the details of the track: the names it is
// grouped, sorted and found by.
func (t *Track) derive(libraryID string) {
	if manyArtists.MatchString(t.AlbumArtist) {
		t.AlbumArtist = ""
	}
	t.ArtistName = MainArtist(t.Artist)
	if t.ArtistName == "" {
		t.ArtistName = t.AlbumArtist
	}
	t.ArtistID = nameID(t.ArtistName)
	t.AlbumArtistID = nameID(t.AlbumArtist)
	if t.Album != "" {
		// Without an album artist the folder keeps albums of the same name apart
		// ("Greatest Hits"); the folders of the discs of one album count as one.
		by := t.AlbumArtistID
		if by == "" {
			by = "/" + strings.TrimSuffix(discFolder.ReplaceAllString(t.Folder, ""), "/")
		}
		t.AlbumID = hash(libraryID, Fold(t.Album), by)
	}
	t.SortTitle, t.SortAlbum = sortKey(t.Title), sortKey(t.Album)
	t.ArtistKey = sortKey(t.ArtistName)
	t.SortArtist = t.ArtistKey
	if t.AlbumArtist != "" {
		t.SortArtist = sortKey(t.AlbumArtist)
	}
	t.Search = Fold(strings.Join([]string{t.Title, t.Artist, t.Album, t.AlbumArtist}, " "))
}

var (
	manyArtists = regexp.MustCompile(`(?i)^(various( artists)?|va|v\.a\.|verschiedene( interpreten)?|diverse)$`)
	guest       = regexp.MustCompile(`(?i)\s+[(\[]?(feat\.?|ft\.?|featuring)\s.*$`)
	discFolder  = regexp.MustCompile(`(?i)(^|/)(cd|disc|disk)[ _-]*(\d+)$`)
	article     = regexp.MustCompile(`^the `)
)

func folderOf(rel string) string {
	if d := path.Dir(rel); d != "." {
		return d
	}
	return ""
}

// MainArtist is the artist without guests ("A feat. B" is A).
func MainArtist(a string) string { return strings.TrimSpace(guest.ReplaceAllString(a, "")) }

func nameID(name string) string {
	if name == "" {
		return ""
	}
	return hash(Fold(name))
}

func hash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:8])
}

func sortKey(s string) string { return article.ReplaceAllString(Fold(s), "") }

// Fold is text for comparing and searching: lower case, without accents, with
// single spaces.
func Fold(s string) string {
	var b strings.Builder
	space := false
	for _, r := range norm.NFKD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '’':
		case unicode.IsSpace(r):
			space = b.Len() > 0
		default:
			if space {
				b.WriteByte(' ')
				space = false
			}
			switch r {
			case 'ß':
				b.WriteString("ss")
			case 'ø':
				b.WriteByte('o')
			case 'æ':
				b.WriteString("ae")
			default:
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}
