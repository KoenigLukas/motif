package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Limits of ReadLyrics.
const (
	// maxLyricsBytes is the most read of a file with words; a whole opera
	// with a time for every line needs less.
	maxLyricsBytes = 256 * 1024
	maxLyricsLines = 2000
)

// LyricsLine is one line of a song's words. An empty text is a pause.
type LyricsLine struct {
	At   time.Duration // 0 in words without times
	Text string
}

// Lyrics are the words of a song.
type Lyrics struct {
	// Timed says that every line has the time it is sung at, in order.
	Timed bool
	Lines []LyricsLine
}

// ReadLyrics reads the words of the song at rel: the file of the same name
// that ends in .lrc, else what the song's own tags hold. No words are an empty
// result. The errors are those of OpenFile for the song.
func (r *Root) ReadLyrics(ctx context.Context, rel string) (Lyrics, error) {
	stem := strings.TrimSuffix(rel, path.Ext(rel))
	for _, ext := range []string{".lrc", ".LRC"} {
		text, err := r.readText(ctx, stem+ext)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return Lyrics{}, err
		}
		if l := ParseLyrics(text); len(l.Lines) > 0 {
			return l, nil
		}
	}
	return r.lyricsInTags(ctx, rel)
}

// readText reads the start of a text file.
func (r *Root) readText(ctx context.Context, rel string) (string, error) {
	f, err := r.OpenFile(ctx, rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	read := make(chan []byte, 1)
	if err := r.Do(ctx, func() error {
		b, err := io.ReadAll(io.LimitReader(f, maxLyricsBytes))
		read <- b
		return err //nolint:wrapcheck // Do says what failed
	}); err != nil {
		return "", err
	}
	b := <-read
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		return utf16Value(b[2:], false), nil
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		return utf16Value(b[2:], true), nil
	}
	return string(b), nil
}

func (r *Root) lyricsInTags(ctx context.Context, rel string) (Lyrics, error) {
	return readTagged(ctx, r, rel, func(_ *os.File, _ int64, p *tagPieces) (Lyrics, error) { return lyricsIn(p), nil })
}

// lyricsIn finds the words among the tags of a file, as readTags does.
func lyricsIn(p *tagPieces) Lyrics {
	tags := &AlbumTags{lyrics: &Lyrics{}}
	allTagsIn(p, p, tags)
	return *tags.lyrics
}

// keepLyrics takes the words found in one tag. Words with times win over
// words without.
func (a *AlbumTags) keepLyrics(l Lyrics) {
	if a != nil && a.lyrics != nil && len(l.Lines) > 0 && (len(a.lyrics.Lines) == 0 || l.Timed && !a.lyrics.Timed) {
		*a.lyrics = l
	}
}

// wantsLyrics says whether anybody asked for the words.
func (a *AlbumTags) wantsLyrics() bool { return a != nil && a.lyrics != nil }

// id3Lyrics reads a frame USLT (words) or SYLT (words with times): the
// encoding, three letters of language, for SYLT the kind of its times and of
// its content, a description, and the words.
func id3Lyrics(id string, d []byte) Lyrics {
	head := 4
	if id == "SYLT" {
		head = 6
	}
	if len(d) < head {
		return Lyrics{}
	}
	enc := d[0]
	_, rest, ok := id3Value(enc, d[head:])
	if !ok {
		return Lyrics{}
	}
	if id == "USLT" {
		text, _, _ := id3Value(enc, rest)
		return ParseLyrics(text)
	}
	if d[4] != 2 { // times in MPEG frames and not in milliseconds
		return Lyrics{}
	}
	out := Lyrics{Timed: true}
	for len(rest) > 0 && len(out.Lines) < maxLyricsLines {
		text, next, ended := id3Value(enc, rest)
		if !ended || len(next) < 4 {
			break
		}
		at := time.Duration(binary.BigEndian.Uint32(next)) * time.Millisecond
		out.Lines = append(out.Lines, LyricsLine{At: at, Text: TagText(text)})
		rest = next[4:]
	}
	return out.inOrder()
}

// id3Value reads one text of an ID3v2 frame up to its NUL and gives what
// follows; ended is false when it goes to the end of d.
func id3Value(enc byte, d []byte) (text string, rest []byte, ended bool) {
	if enc == 0 || enc == 3 {
		v, rest, ended := bytes.Cut(d, []byte{0})
		if enc == 3 {
			return string(v), rest, ended
		}
		r := make([]rune, len(v))
		for i, c := range v {
			r[i] = rune(c)
		}
		return string(r), rest, ended
	}
	end := len(d)
	for i := 0; i+1 < len(d); i += 2 {
		if d[i] == 0 && d[i+1] == 0 {
			end, rest, ended = i, d[i+2:], true
			break
		}
	}
	v, big := d[:end], enc == 2
	if bytes.HasPrefix(v, []byte{0xFF, 0xFE}) {
		v = v[2:]
	} else if bytes.HasPrefix(v, []byte{0xFE, 0xFF}) {
		v, big = v[2:], true
	}
	return utf16Value(v, big), rest, ended
}

var (
	lyricsTime   = regexp.MustCompile(`^\s*\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	lyricsNote   = regexp.MustCompile(`^\s*\[([a-zA-Z#]+):(.*)\]\s*$`)
	lyricsBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

	lyricsWord = regexp.MustCompile(`<\d{1,3}:\d{1,2}(?:[.:]\d{1,3})?>`)
)

// ParseLyrics reads words in the LRC form: lines that begin with one or more
// times ("[01:23.45]"), and notes such as "[ar:Name]", of which only
// "[offset:ms]" counts. Text without any time is words without times.
func ParseLyrics(text string) Lyrics {
	var timed, plain []LyricsLine
	var shift time.Duration
	for line := range strings.Lines(lyricsBreaks.Replace(text)) {
		if len(timed) >= maxLyricsLines || len(plain) >= maxLyricsLines {
			break
		}
		line = strings.TrimPrefix(line, "\uFEFF")
		if m := lyricsNote.FindStringSubmatch(line); m != nil {
			if strings.EqualFold(m[1], "offset") {
				ms, _ := strconv.Atoi(strings.TrimSpace(m[2]))
				shift = time.Duration(ms) * time.Millisecond
			}
			continue
		}
		var times []time.Duration
		for m := lyricsTime.FindStringSubmatch(line); m != nil; m = lyricsTime.FindStringSubmatch(line) {
			line = line[len(m[0]):]
			times = append(times, lyricsAt(m[1], m[2], m[3]))
		}
		words := TagText(lyricsWord.ReplaceAllString(line, ""))
		for _, at := range times {
			timed = append(timed, LyricsLine{At: at, Text: words})
		}
		if len(times) == 0 && (words != "" || len(plain) > 0 && plain[len(plain)-1].Text != "") {
			plain = append(plain, LyricsLine{Text: words})
		}
	}
	if len(timed) > 0 {
		for i := range timed {
			// A positive offset lets the words come earlier.
			timed[i].At = max(0, timed[i].At-shift)
		}
		return Lyrics{Timed: true, Lines: timed}.inOrder()
	}
	if n := len(plain); n > 0 && plain[n-1].Text == "" {
		plain = plain[:n-1]
	}
	return Lyrics{Lines: plain}
}

func lyricsAt(minutes, seconds, part string) time.Duration {
	m, _ := strconv.Atoi(minutes)
	s, _ := strconv.Atoi(seconds)
	ms, _ := strconv.Atoi((part + "000")[:3])
	return time.Duration(m)*time.Minute + time.Duration(s)*time.Second + time.Duration(ms)*time.Millisecond
}

// inOrder sorts lines with times; words without any text are none.
func (l Lyrics) inOrder() Lyrics {
	if !slices.ContainsFunc(l.Lines, func(line LyricsLine) bool { return line.Text != "" }) {
		return Lyrics{}
	}
	slices.SortStableFunc(l.Lines, func(a, b LyricsLine) int { return int(a.At - b.At) })
	return l
}
