// The title and artist reader (ADR 0096, FR-APP-016): an own bounded reader
// over the probe buffer, with a few more reads for tags that lie behind it
// (ADR 0178). It reuses the block, frame and box walkers of
// the picture locator (picture.go) and the Ogg page parser (duration.go).

package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// Limits of the tag reader (ADR 0096, NFR-SEC-001).
const (
	// MaxTagRunes is the most characters (runes) of a title or artist: the
	// maxLength every title and artist of app-api.yaml shares.
	MaxTagRunes = appapi.RuleLibraryEntryTitleMaxLength
	// maxTagScanBytes bounds the header reads of one tag scan; all of them
	// come from the pieces in memory.
	maxTagScanBytes = 4 * ProbeWindow
	// maxTagPieces is the most pieces of ProbeWindow bytes one tag scan reads
	// from the file behind the probe buffer (ADR 0178). A song needs one or
	// two: the index at the end of an M4A file, and what follows a long table
	// in it.
	maxTagPieces = 4
	// pastWindow is the limit the walkers get: what can be read may be only the
	// start of a longer file, so a tag, block or box may run past its end and
	// is read as far as it goes.
	pastWindow = math.MaxInt64
)

// Tags are the title and artist a file names in its tags. Each is valid UTF-8 without control characters, trimmed and at
// most MaxTagRunes characters; empty means absent.
type Tags struct {
	Title  string
	Artist string
}

// complete reports whether both values are found.
func (t Tags) complete() bool { return t.Title != "" && t.Artist != "" }

// readTags reads the tags of b, the probe buffer of one file. whole is that file
// when it goes on behind b and may be read further, else nil. A malformed or
// truncated structure gives no value, never an error; the error is that of
// reading whole.
func readTags(b []byte, whole *io.SectionReader) (Tags, error) {
	p := &tagPieces{window: b, whole: whole}
	defer p.release()
	t := tagsIn(p, p)
	return t, p.err
}

// tagPieces are the bytes one tag scan can see: the probe buffer, and the piece
// of the file read last.
type tagPieces struct {
	window []byte
	whole  *io.SectionReader // nil: nothing behind window
	buf    *[ProbeWindow]byte
	at     int64 // where piece starts in the file
	piece  []byte
	reads  int
	err    error
}

func (p *tagPieces) release() {
	if p.buf != nil {
		windows.Put(p.buf)
	}
}

// size is how far the bytes can be read.
func (p *tagPieces) size() int64 {
	if p.whole == nil {
		return int64(len(p.window))
	}
	return p.whole.Size()
}

// slice returns [off, off+n), reading a piece from the file when it lies behind
// the window. It is valid until the next call.
func (p *tagPieces) slice(off, n int64) ([]byte, bool) {
	if off < 0 || n < 0 || off > p.size() || n > p.size()-off {
		return nil, false
	}
	if off+n <= int64(len(p.window)) {
		return p.window[off : off+n], true
	}
	if off < p.at || off+n > p.at+int64(len(p.piece)) {
		if n > ProbeWindow || !p.load(off) || n > int64(len(p.piece)) {
			return nil, false
		}
	}
	return p.piece[off-p.at : off-p.at+n], true
}

// load reads the piece at off, unless the scan has read enough.
func (p *tagPieces) load(off int64) bool {
	if p.whole == nil || p.err != nil || p.reads == maxTagPieces {
		return false
	}
	p.reads++
	if p.buf == nil {
		p.buf = windows.Get().(*[ProbeWindow]byte)
	}
	n, err := p.whole.ReadAt(p.buf[:], off)
	p.at, p.piece = off, p.buf[:n]
	if err != nil && !errors.Is(err, io.EOF) {
		p.err, p.piece = err, nil
		return false
	}
	return true
}

func (p *tagPieces) ReadAt(b []byte, off int64) (int, error) {
	d, ok := p.slice(off, int64(len(b)))
	if !ok {
		return 0, io.EOF
	}
	return copy(b, d), nil
}

// tagScan is one tag scan: the bounded header reads go through the embedded
// scan, the values are sliced from p, the same bytes.
type tagScan struct {
	*budgetScan
	p *tagPieces
	t Tags
	// album, when set, is filled too (ReadTrack); the scan then goes on once
	// title and artist are found.
	album *AlbumTags
}

// done reports whether nothing is left to look for.
func (s *tagScan) done() bool { return s.album == nil && s.t.complete() }

// tagsIn is readTags with the header reads going through r, which reads p.
func tagsIn(r io.ReaderAt, p *tagPieces) Tags { return allTagsIn(r, p, nil) }

func allTagsIn(r io.ReaderAt, p *tagPieces, album *AlbumTags) Tags {
	b := p.window
	s := &tagScan{budgetScan: &budgetScan{r: r, size: p.size(), limit: maxTagScanBytes}, p: p, album: album}
	switch {
	case bytes.HasPrefix(b, []byte("fLaC")):
		s.flacTags(4)
	case bytes.HasPrefix(b, []byte("ID3")):
		s.id3Tags()
		if s.t.complete() {
			break
		}
		if at, ok := s.flacAfterID3(); ok {
			s.flacTags(at)
		}
	case bytes.HasPrefix(b, []byte("OggS")):
		pkt := oggCommentPacket(b)
		if c, ok := bytes.CutPrefix(pkt, []byte("\x03vorbis")); ok {
			vorbisFields(c, &s.t, s.album)
		} else if c, ok := bytes.CutPrefix(pkt, []byte("OpusTags")); ok {
			vorbisFields(c, &s.t, s.album)
		}
	case len(b) >= 8 && string(b[4:8]) == "ftyp":
		s.mp4Tags()
	}
	return s.t
}

// start returns the part of [start, end) that can be read, at most ProbeWindow
// bytes of it.
func (s *tagScan) start(start, end int64) []byte {
	if d, ok := s.p.slice(start, min(end-start, s.size-start, ProbeWindow)); ok {
		return d
	}
	// Behind the last read allowed: what the window holds of it.
	n := int64(len(s.p.window))
	return s.p.window[min(max(start, 0), n):min(max(end, 0), n)]
}

// flacTags reads the VORBIS_COMMENT block among the metadata blocks that
// start at pos, as far as it can be read.
func (s *tagScan) flacTags(pos int64) {
	s.flacBlocks(pos, pastWindow, func(typ byte, start, end int64) bool {
		if typ != 4 {
			return false
		}
		vorbisFields(s.start(start, end), &s.t, s.album)
		return true
	})
}

// vorbisFields fills the empty values of t, and of album unless it is nil, from a Vorbis comment structure
// (vendor string, then a count of "KEY=value" fields, all lengths 32-bit
// little-endian). Only fields wholly inside d count; a repeated key keeps its
// first non-empty value.
func vorbisFields(d []byte, t *Tags, album *AlbumTags) {
	if len(d) < 4 {
		return
	}
	n := int64(binary.LittleEndian.Uint32(d))
	if n > int64(len(d)-4) {
		return
	}
	d = d[4+n:]
	if len(d) < 4 {
		return
	}
	count := binary.LittleEndian.Uint32(d)
	d = d[4:]
	for range count {
		if len(d) < 4 {
			return
		}
		l := int64(binary.LittleEndian.Uint32(d))
		if l > int64(len(d)-4) {
			return
		}
		field := d[4 : 4+l]
		d = d[4+l:]
		key, val, ok := bytes.Cut(field, []byte("="))
		if !ok {
			continue
		}
		switch {
		case t.Title == "" && bytes.EqualFold(key, []byte("TITLE")):
			t.Title = TagText(string(val))
		case t.Artist == "" && bytes.EqualFold(key, []byte("ARTIST")):
			t.Artist = TagText(string(val))
		case album != nil:
			album.vorbis(strings.ToUpper(string(key)), string(val))
		}
	}
}

// oggCommentPacket reassembles the second packet of the first logical stream
// in b (the comment header of Vorbis and Opus) across pages, as far as it
// lies in b. The result is at most len(b) bytes; nil when there is none.
func oggCommentPacket(b []byte) []byte {
	var (
		pkt    []byte
		serial uint32
		packet int // index of the packet being read
	)
	for at := 0; at+27 <= len(b); {
		p, ok := parseOggPage(b[at:], func(n int) []byte {
			if at+27+n > len(b) {
				return nil
			}
			return b[at+27 : at+27+n]
		})
		if !ok {
			break
		}
		if at == 0 {
			serial = p.serial
		}
		pos := at + 27 + p.nsegs
		if p.serial == serial {
			for _, l := range b[at+27 : at+27+p.nsegs] {
				end := pos + int(l)
				if packet == 1 {
					pkt = append(pkt, b[min(pos, len(b)):min(end, len(b))]...)
				}
				pos = end
				if l < 255 {
					if packet == 1 {
						return pkt
					}
					packet++
				}
			}
		}
		at += 27 + p.nsegs + int(p.bodyLen)
	}
	return pkt
}

// id3Tags reads TIT2 and TPE1 of an ID3v2.3 or ID3v2.4 tag, as far as the
// tag can be read. Frames that are unsynchronised, compressed or
// encrypted are skipped by the walker; a frame that cannot be read whole gives no value.
func (s *tagScan) id3Tags() {
	s.id3Frames(pastWindow, func(id string, _ byte, start, n int64) bool {
		var dst *string
		switch id {
		case "TIT2":
			dst = &s.t.Title
		case "TPE1":
			dst = &s.t.Artist
		case "USLT", "SYLT":
			if s.album.wantsLyrics() {
				if d, ok := s.p.slice(start, n); ok {
					s.album.keepLyrics(id3Lyrics(id, d))
				}
			}
			return false
		default:
			if dst = s.album.id3(id); dst == nil {
				return false
			}
		}
		if d, ok := s.p.slice(start, n); ok && *dst == "" {
			*dst = id3Text(d)
		}
		return s.done()
	})
}

// id3Text decodes the first value of an ID3v2 text frame: an encoding byte
// (0 ISO-8859-1, 1 UTF-16 with BOM, 2 UTF-16BE, 3 UTF-8), then the text,
// whose values (ID3v2.4) are separated by NUL.
func id3Text(d []byte) string {
	if len(d) < 1 {
		return ""
	}
	enc, d := d[0], d[1:]
	switch enc {
	case 0:
		v, _, _ := bytes.Cut(d, []byte{0})
		r := make([]rune, len(v))
		for i, c := range v {
			r[i] = rune(c)
		}
		return TagText(string(r))
	case 1:
		switch {
		case bytes.HasPrefix(d, []byte{0xFF, 0xFE}):
			return TagText(utf16Value(d[2:], false))
		case bytes.HasPrefix(d, []byte{0xFE, 0xFF}):
			return TagText(utf16Value(d[2:], true))
		}
	case 2:
		return TagText(utf16Value(bytes.TrimPrefix(d, []byte{0xFE, 0xFF}), true))
	case 3:
		v, _, _ := bytes.Cut(d, []byte{0})
		return TagText(string(v))
	}
	return ""
}

// utf16Value decodes UTF-16 up to the first NUL unit; unpaired surrogates
// and an odd last byte are dropped.
func utf16Value(d []byte, bigEndian bool) string {
	order := binary.ByteOrder(binary.LittleEndian)
	if bigEndian {
		order = binary.BigEndian
	}
	var sb strings.Builder
	for i := 0; i+1 < len(d); i += 2 {
		u := order.Uint16(d[i:])
		switch {
		case u == 0:
			return sb.String()
		case !utf16.IsSurrogate(rune(u)):
			sb.WriteRune(rune(u))
		case i+3 < len(d):
			if r := utf16.DecodeRune(rune(u), rune(order.Uint16(d[i+2:]))); r != utf8.RuneError {
				sb.WriteRune(r)
				i += 2
			}
		}
	}
	return sb.String()
}

// mp4Tags reads the UTF-8 data atoms of ©nam and ©ART under ilst.
func (s *tagScan) mp4Tags() {
	s.mp4Ilst(pastWindow, func(start, end int64) bool {
		for pos := start; s.next(); {
			typ, payload, next, ok := s.mp4Box(pos, end)
			if !ok {
				break
			}
			pos = next
			switch {
			case typ == "\xa9nam" && s.t.Title == "":
				s.t.Title = s.mp4Text(payload, next)
			case typ == "\xa9ART" && s.t.Artist == "":
				s.t.Artist = s.mp4Text(payload, next)
			case s.album != nil:
				s.mp4Album(typ, payload, next)
			}
		}
		return s.t.Title != "" || s.t.Artist != ""
	})
}

// mp4Text returns the first non-empty UTF-8 data atom in the item [start, end).
// A data atom is 4 bytes version and type (1 = UTF-8), 4 bytes locale, then
// the value; one that cannot be read whole gives no value.
func (s *tagScan) mp4Text(start, end int64) string {
	for pos := start; s.next(); {
		typ, payload, next, ok := s.mp4Box(pos, end)
		if !ok {
			return ""
		}
		pos = next
		d, whole := s.p.slice(payload, next-payload)
		if typ != "data" || !whole || len(d) < 8 || binary.BigEndian.Uint32(d) != 1 {
			continue
		}
		if v := TagText(string(d[8:])); v != "" {
			return v
		}
	}
	return ""
}

// TagText cleans a decoded value: invalid UTF-8, control characters, byte
// order marks, bidirectional controls and invisible separators are dropped
// (ADR 0096, ADR 0097), the value is trimmed and cut to MaxTagRunes. The song
// a Bluetooth phone names is cleaned with it too (FR-PLAY-007).
func TagText(v string) string {
	var sb strings.Builder
	n := 0
	for i := 0; i < len(v) && n < MaxTagRunes; {
		r, size := utf8.DecodeRuneInString(v[i:])
		i += size
		if (r == utf8.RuneError && size == 1) || droppedFromTag(r) || (n == 0 && unicode.IsSpace(r)) {
			continue
		}
		sb.WriteRune(r)
		n++
	}
	return strings.TrimRightFunc(sb.String(), unicode.IsSpace)
}

// droppedFromTag reports a character a tag value never keeps: a control
// character, a byte order mark, a bidirectional control (U+061C, U+200E,
// U+200F, U+202A to U+202E, U+2066 to U+2069), or the invisible separators
// U+200B and U+2060. The joiners U+200C and U+200D stay: emoji sequences and
// some scripts need them (ADR 0097).
func droppedFromTag(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\ufeff' || r == '\u200b' || r == '\u2060'
}
