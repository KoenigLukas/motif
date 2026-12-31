package music

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Proposal is what the names of a file and its folders say about a song that
// lacks details; empty and 0 where they say nothing new.
type Proposal struct {
	Title, Artist, Album string
	Year, TrackNumber    int
}

var (
	// What video sites and download programs add to a name.
	clutter = regexp.MustCompile(`(?i)\s*[(\[](official\s*)?((hd|hq|4k|lyrics?|music|audio|video|visuali[sz]er)\s*)+[)\]]|\s*\[[\w-]{11}\]$`)
	dash    = regexp.MustCompile(`\s+[-–—]+\s+`)
	// "01 - ", "01. ", "1-07 " and "03_"; a bare number and a space may be part
	// of the title ("99 Red Balloons").
	numbered     = regexp.MustCompile(`^(?:\d-)?(\d{1,3})(\s*[-–.)]\s*|\s+)(\S.*)$`)
	yearFirst    = regexp.MustCompile(`^[(\[]?((?:19|20)\d\d)[)\]]?\s*[-–—]?\s+(\S.*)$`)
	yearLast     = regexp.MustCompile(`^(.*\S)\s*[(\[]((?:19|20)\d\d)[)\]]$`)
	anyFolder    = regexp.MustCompile(`(?i)^(my |meine )?(music|musik|audio|songs?|lieder|mp3s?|downloads?|uploads?|albums?|alben|singles?|misc|unsorted|unsortiert|sonstiges?|new|neu|various( artists)?|verschiedene.*|compilations?|sampler|flac)$`)
	manySpaces   = regexp.MustCompile(`\s+`)
	onlyANumber  = regexp.MustCompile(`^\d{1,3}$`)
	leadingZeros = regexp.MustCompile(`^(\d-)?0`)
)

// named is a file name taken apart.
type named struct {
	number int
	// sure says that the number is no part of the title.
	sure  bool
	whole string // the name with a number that is not sure
	parts []string
}

func readName(fileName string) named {
	s := plainName(strings.TrimSuffix(fileName, path.Ext(fileName)))
	n := named{whole: s}
	if m := numbered.FindStringSubmatch(s); m != nil {
		n.number, _ = strconv.Atoi(m[1])
		n.sure = strings.TrimSpace(m[2]) != "" || leadingZeros.MatchString(s)
		s = m[3]
	}
	for _, p := range dash.Split(s, -1) {
		if onlyANumber.MatchString(p) && n.number == 0 {
			n.number, _ = strconv.Atoi(p)
			n.sure = true
			continue
		}
		n.parts = append(n.parts, p)
	}
	return n
}

func plainName(s string) string {
	if !strings.Contains(s, " ") {
		s = strings.ReplaceAll(s, "_", " ")
	}
	return strings.TrimSpace(manySpaces.ReplaceAllString(clutter.ReplaceAllString(s, ""), " "))
}

// Propose reads the names of the songs, those of one folder together: only
// its neighbours tell whether a number in front counts the songs, and whether
// "A - B" names an artist.
func Propose(songs []Song) []Proposal {
	names := make([]named, len(songs))
	type folder struct{ songs, numbered, pairs int }
	folders := map[string]*folder{}
	key := func(s Song) string { return string(s.LibraryID.Bytes[:]) + s.Folder }
	for i, s := range songs {
		names[i] = readName(s.FileName)
		f := folders[key(s)]
		if f == nil {
			f = &folder{}
			folders[key(s)] = f
		}
		f.songs++
		if names[i].number > 0 {
			f.numbered++
		}
		if len(names[i].parts) > 1 {
			f.pairs++
		}
	}
	out := make([]Proposal, len(songs))
	for i, s := range songs {
		f := folders[key(s)]
		counted := f.songs > 1 && f.numbered == f.songs
		out[i] = propose(s, names[i], counted, f.songs > 1 && f.pairs == f.songs)
	}
	return out
}

func propose(s Song, n named, counted, paired bool) Proposal {
	if n.number > 0 && !n.sure && !counted {
		n.number, n.parts = 0, dash.Split(n.whole, -1)
	}
	p := readFolders(s.Folder, counted || n.sure)
	p.TrackNumber = n.number
	same := func(a, b string) bool { return a != "" && Fold(a) == Fold(b) }
	artist := s.Artist
	if artist == "" {
		artist = p.Artist
	}
	parts := n.parts
	switch {
	case len(parts) == 0:
	case len(parts) == 1:
		p.Title = parts[0]
	case same(parts[0], artist):
		if parts = parts[1:]; len(parts) > 1 {
			if p.Album == "" || same(parts[0], p.Album) {
				p.Album, parts = parts[0], parts[1:]
			}
		}
		p.Title = strings.Join(parts, " - ")
	case len(parts) == 2 && same(parts[1], artist):
		p.Title = parts[0]
	case artist != "" && !paired:
		p.Title = strings.Join(parts, " - ")
	case len(parts) == 2:
		p.Artist, p.Title = parts[0], parts[1]
	default:
		p.Artist, p.Album, p.Title = parts[0], parts[1], strings.Join(parts[2:], " - ")
	}
	if same(p.Album, p.Artist) && !strings.Contains(s.Folder, "/") {
		p.Album = "" // The only folder is the artist's.
	}
	return p.missing(s)
}

// readFolders reads "Artist/Album", "Artist - Album" and years beside the
// album. A folder on its own is an album only when its songs are numbered.
func readFolders(folder string, isAlbum bool) Proposal {
	names := strings.Split(strings.TrimSuffix(discFolder.ReplaceAllString(folder, ""), "/"), "/")
	var p Proposal
	album := plainName(names[len(names)-1])
	if m := yearFirst.FindStringSubmatch(album); m != nil {
		p.Year, _ = strconv.Atoi(m[1])
		album = m[2]
	} else if m := yearLast.FindStringSubmatch(album); m != nil {
		p.Year, _ = strconv.Atoi(m[2])
		album = m[1]
	}
	if album == "" || anyFolder.MatchString(album) {
		return Proposal{}
	}
	if len(names) > 1 {
		if by := plainName(names[len(names)-2]); !anyFolder.MatchString(by) {
			p.Artist, isAlbum = by, true
		}
	}
	if parts := dash.Split(album, -1); len(parts) > 1 && (p.Artist == "" || Fold(parts[0]) == Fold(p.Artist)) {
		p.Artist, parts, isAlbum = parts[0], parts[1:], true
		if y, err := strconv.Atoi(parts[0]); err == nil && len(parts) > 1 && len(parts[0]) == 4 {
			p.Year, parts = y, parts[1:]
		}
		album = strings.Join(parts, " - ")
	}
	if !isAlbum {
		return Proposal{}
	}
	p.Album = album
	return p
}

// missing keeps what s lacks. A title that is only the file name counts as
// lacking.
func (p Proposal) missing(s Song) Proposal {
	if s.Title != strings.TrimSuffix(s.FileName, path.Ext(s.FileName)) || p.Title == s.Title {
		p.Title = ""
	}
	if s.Artist != "" {
		p.Artist = ""
	}
	if s.Album != "" {
		p.Album = ""
	}
	if s.Year != 0 {
		p.Year = 0
	}
	if s.TrackNumber != 0 {
		p.TrackNumber = 0
	}
	if p.Artist == "" && p.Album == "" && (p.Title == "" || s.Artist == "" || s.Album == "") {
		return Proposal{} // The song would lack the same details afterwards.
	}
	return p
}
