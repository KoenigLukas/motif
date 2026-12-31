package library

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AlbumTags are the tags beside title and artist that the music index keeps. A
// value is cleaned as TagText does it; empty means absent.
type AlbumTags struct {
	Album, AlbumArtist, Genre string
	// Date, Track and Disc are as the file writes them ("2019-04-01", "3/12").
	Date, Track, Disc string
	// lyrics takes the words of the song; nil: nobody asked for them.
	lyrics *Lyrics
}

// TrackInfo is what ReadTrack finds in one audio file.
type TrackInfo struct {
	Tags
	AlbumTags
	Supported bool
	Format    string
	Duration  time.Duration // 0: not known
	HasCover  bool
}

// ReadTrack reads everything the music index keeps of the file at rel, in one
// bounded call. The errors are those of OpenFile; a share that fails while the
// file is read is ErrUnavailable, so that no song is kept without its details.
func (r *Root) ReadTrack(ctx context.Context, rel string) (TrackInfo, error) {
	return readTagged(ctx, r, rel, func(f *os.File, size int64, p *tagPieces) (TrackInfo, error) {
		res := probeBytes(p.window, p.whole != nil)
		info := TrackInfo{Supported: res.Verdict == ProbeSupported, Format: res.Format}
		info.Tags = allTagsIn(p, p, &info.AlbumTags)
		length, _, scan := duration(f, size)
		info.Duration = length
		_, hasCover, err := locatePicture(f, size)
		info.HasCover = hasCover
		return info, errors.Join(scan.err, err)
	})
}

// readTagged opens the file at rel and gives read its beginning and the rest
// for the tags behind it, in one bounded call; read must not keep them. As in
// probeWindow, a read error behind the beginning costs only what it hit, unless
// the share failed: that is ErrUnavailable.
func readTagged[T any](ctx context.Context, r *Root, rel string, read func(f *os.File, size int64, p *tagPieces) (T, error)) (T, error) {
	var none T
	f, err := r.OpenFile(ctx, rel)
	if err != nil {
		return none, err
	}
	defer f.Close()
	done := make(chan T, 1)
	if err := r.Do(ctx, func() error {
		fi, err := f.Stat()
		if err != nil {
			return err //nolint:wrapcheck // mapped below
		}
		buf := windows.Get().(*[ProbeWindow]byte)
		defer windows.Put(buf)
		n, err := f.ReadAt(buf[:], 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return err //nolint:wrapcheck // mapped below
		}
		p := &tagPieces{window: buf[:n]}
		if n == ProbeWindow {
			p.whole = io.NewSectionReader(f, 0, fi.Size())
		}
		defer p.release()
		v, err := read(f, fi.Size(), p)
		for _, err := range []error{p.err, err} {
			if IsShareError(err) {
				return err
			}
		}
		done <- v
		return nil
	}); err != nil {
		if IsShareError(err) {
			err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		return none, err
	}
	return <-done, nil
}

func setTag(dst *string, v string) {
	if *dst == "" {
		*dst = TagText(v)
	}
}

func (a *AlbumTags) vorbis(key, val string) {
	switch key {
	case "ALBUM":
		setTag(&a.Album, val)
	case "ALBUMARTIST", "ALBUM ARTIST", "ALBUM_ARTIST":
		setTag(&a.AlbumArtist, val)
	case "GENRE":
		setTag(&a.Genre, val)
	case "DATE", "YEAR", "ORIGINALDATE":
		setTag(&a.Date, val)
	case "TRACKNUMBER", "TRACK":
		setTag(&a.Track, val)
	case "DISCNUMBER", "DISC":
		setTag(&a.Disc, val)
	case "LYRICS", "SYNCEDLYRICS", "UNSYNCEDLYRICS", "UNSYNCED LYRICS":
		if a.wantsLyrics() {
			a.keepLyrics(ParseLyrics(val))
		}
	}
}

// id3 is where the value of the frame id goes; nil: nowhere.
func (a *AlbumTags) id3(id string) *string {
	if a == nil {
		return nil
	}
	switch id {
	case "TALB":
		return &a.Album
	case "TPE2":
		return &a.AlbumArtist
	case "TCON":
		return &a.Genre
	case "TDRC", "TYER", "TDRL":
		return &a.Date
	case "TRCK":
		return &a.Track
	case "TPOS":
		return &a.Disc
	}
	return nil
}

func (s *tagScan) mp4Album(typ string, payload, end int64) {
	a := s.album
	switch typ {
	case "\xa9alb":
		setTag(&a.Album, s.mp4Text(payload, end))
	case "aART":
		setTag(&a.AlbumArtist, s.mp4Text(payload, end))
	case "\xa9gen":
		setTag(&a.Genre, s.mp4Text(payload, end))
	case "\xa9day":
		setTag(&a.Date, s.mp4Text(payload, end))
	case "trkn", "disk":
		// A data atom of its own form: 8 bytes head, then 16-bit numbers.
		if d, ok := s.p.slice(payload, end-payload); ok && len(d) >= 20 {
			n := strconv.Itoa(int(binary.BigEndian.Uint16(d[18:])))
			if typ == "trkn" {
				setTag(&a.Track, n)
			} else {
				setTag(&a.Disc, n)
			}
		}
	case "\xa9lyr":
		if a.wantsLyrics() {
			if d, ok := s.p.slice(payload, end-payload); ok && len(d) > 16 {
				a.keepLyrics(ParseLyrics(string(d[16:])))
			}
		}
	}
}

var (
	yearIn     = regexp.MustCompile(`\b(1[89]\d\d|20\d\d)\b`)
	oldGenre   = regexp.MustCompile(`^\((\d+)\)`)
	leadNumber = regexp.MustCompile(`^\d+`)
)

// Year is the year of the date tag; 0: none.
func (a AlbumTags) Year() int {
	y, _ := strconv.Atoi(yearIn.FindString(a.Date))
	return y
}

// Number is the leading number of a track or disc tag; 0: none.
func Number(v string) int {
	n, _ := strconv.Atoi(leadNumber.FindString(strings.TrimSpace(v)))
	if n > 9999 {
		return 0
	}
	return n
}

// GenreName is the genre in words: an ID3v1 number is looked up, and of
// several genres the first one counts.
func (a AlbumTags) GenreName() string {
	g := a.Genre
	if m := oldGenre.FindStringSubmatch(g); m != nil {
		if rest := strings.TrimSpace(g[len(m[0]):]); rest != "" {
			g = rest
		} else {
			g = m[1]
		}
	}
	if n, err := strconv.Atoi(g); err == nil {
		if n < 0 || n >= len(id3Genres) {
			return ""
		}
		return id3Genres[n]
	}
	if i := strings.IndexAny(g, ";/"); i > 0 && !strings.EqualFold(g, "R&B/Soul") {
		g = g[:i]
	}
	return strings.TrimSpace(g)
}

var id3Genres = strings.Split("Blues,Classic Rock,Country,Dance,Disco,Funk,Grunge,Hip-Hop,Jazz,Metal,New Age,Oldies,Other,Pop,R&B,Rap,Reggae,Rock,Techno,Industrial,Alternative,Ska,Death Metal,Pranks,Soundtrack,Euro-Techno,Ambient,Trip-Hop,Vocal,Jazz+Funk,Fusion,Trance,Classical,Instrumental,Acid,House,Game,Sound Clip,Gospel,Noise,Alternative Rock,Bass,Soul,Punk,Space,Meditative,Instrumental Pop,Instrumental Rock,Ethnic,Gothic,Darkwave,Techno-Industrial,Electronic,Pop-Folk,Eurodance,Dream,Southern Rock,Comedy,Cult,Gangsta,Top 40,Christian Rap,Pop/Funk,Jungle,Native US,Cabaret,New Wave,Psychedelic,Rave,Showtunes,Trailer,Lo-Fi,Tribal,Acid Punk,Acid Jazz,Polka,Retro,Musical,Rock & Roll,Hard Rock,Folk,Folk-Rock,National Folk,Swing", ",")
