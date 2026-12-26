package library

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// ---- tag builders ----

// tagVC is a Vorbis comment structure: vendor, count, "KEY=value" fields.
func tagVC(fields ...string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 3)
	b = append(b, "lib"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(fields))) //nolint:gosec // test builder
	for _, f := range fields {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(f))) //nolint:gosec // test builder
		b = append(b, f...)
	}
	return b
}

// tagOggPage is one Ogg page of stream serial whose body is the given
// packets; open leaves the last packet unterminated (it continues on the
// next page), so its length must be a multiple of 255.
func tagOggPage(serial uint32, open bool, packets ...[]byte) []byte {
	b := append([]byte("OggS\x00\x00"), make([]byte, 8)...)
	b = binary.LittleEndian.AppendUint32(b, serial)
	b = append(b, make([]byte, 8)...) // sequence, crc
	var lacing, body []byte
	for i, p := range packets {
		n := len(p)
		for n >= 255 {
			lacing = append(lacing, 255)
			n -= 255
		}
		if !open || i < len(packets)-1 {
			lacing = append(lacing, byte(n)) //nolint:gosec // n < 255
		}
		body = append(body, p...)
	}
	b = append(b, byte(len(lacing))) //nolint:gosec // test builder
	return append(append(b, lacing...), body...)
}

// tagText2 is an ID3 text frame body: the encoding byte, then the text.
func tagText2(enc byte, text []byte) []byte { return append([]byte{enc}, text...) }

// tagUTF16 encodes s as UTF-16 in the given byte order.
func tagUTF16(s string, bigEndian bool) []byte {
	var b []byte
	for _, r := range s {
		units := []uint16{uint16(r)} //nolint:gosec // BMP checked below
		if r > 0xFFFF {
			r -= 0x10000
			units = []uint16{uint16(0xD800 + r>>10), uint16(0xDC00 + r&0x3FF)} //nolint:gosec // surrogates
		}
		for _, u := range units {
			if bigEndian {
				b = binary.BigEndian.AppendUint16(b, u)
			} else {
				b = binary.LittleEndian.AppendUint16(b, u)
			}
		}
	}
	return b
}

// tagItem is an ilst item holding one data atom of the given type.
func tagItem(name string, typ uint32, value string) []byte {
	return picBox(name, picBox("data", picU32(typ), picU32(0), []byte(value)))
}

// Verifies: FR-APP-016, ADR 0096 (title and artist from the tags in the probe window)
func TestReadTags(t *testing.T) {
	streaminfo := picFlacBlock(0, false, make([]byte, 34))
	long := strings.Repeat("ä", 300)
	// A VORBIS_COMMENT block that declares more than the file holds.
	cutVC := func(fields ...string) []byte {
		body := tagVC(fields...)
		return append([]byte{4, 0x01, 0, 0}, body...) // declares 64 KiB
	}
	// A comment packet split across two pages.
	vc := append([]byte("\x03vorbis"), tagVC("TITLE=Ogg Title", "ARTIST=Ogg Artist", "PAD="+strings.Repeat("x", 600))...)
	split := 255 * 2
	oggSplit := cat(tagOggPage(7, false, durVorbisID(44100)),
		tagOggPage(9, false, []byte("other stream")),
		tagOggPage(7, true, vc[:split]),
		tagOggPage(7, false, vc[split:]))
	m4aCut := picM4AWith(picBox("udta", picBox("meta", picU32(0), picBox("ilst", tagItem("\xa9nam", 1, "Whole"), tagItem("\xa9ART", 1, strings.Repeat("a", 1000))))))
	bigAPIC := picFrame(4, "APIC", [2]byte{}, picAPIC(0, "image/jpeg", 3, []byte{0}, picJPEG(ProbeWindow)))
	tests := []struct {
		name string
		file []byte
		want Tags
	}{
		{"flac keys any case", picFLAC(streaminfo, picFlacBlock(4, true, tagVC("title=Song", "Artist=Band"))), Tags{"Song", "Band"}},
		{"flac first of repeated fields", picFLAC(picFlacBlock(4, true, tagVC("NOEQ", "TITLE=", "TITLE=One", "TITLE=Two", "ARTIST=A"))), Tags{"One", "A"}},
		{"flac block cut by window keeps whole fields", cat([]byte("fLaC"), cutVC("TITLE=T", "ARTIST=Cut")[:4+17+11+6]), Tags{Title: "T"}},
		{"flac vendor length beyond block", picFLAC(picFlacBlock(4, true, []byte{0xFF, 0xFF, 0xFF, 0x7F, 'x'})), Tags{}},
		{"flac after picture-free blocks, no comment", picFLAC(streaminfo, picFlacBlock(1, true, make([]byte, 8))), Tags{}},
		{"id3 before flac fills gaps", cat(picID3Tag(3, false, picFrame(3, "TIT2", [2]byte{}, tagText2(0, []byte("Id3 Title")))),
			picFLAC(picFlacBlock(4, true, tagVC("TITLE=Flac Title", "ARTIST=Flac Artist")))), Tags{"Id3 Title", "Flac Artist"}},
		{"ogg vorbis comment across pages", oggSplit, Tags{"Ogg Title", "Ogg Artist"}},
		{"ogg opus tags", cat(tagOggPage(1, false, durOpusHead(312)), tagOggPage(1, false, append([]byte("OpusTags"), tagVC("ARTIST=Opus A", "TITLE=Opus T")...))), Tags{"Opus T", "Opus A"}},
		{"ogg comment packet cut by window", cat(tagOggPage(7, false, durVorbisID(44100)), tagOggPage(7, true, vc[:split])), Tags{"Ogg Title", "Ogg Artist"}},
		{"ogg field cut by window", cat(tagOggPage(7, false, durVorbisID(44100)), tagOggPage(7, false, vc[:7+4+3+4+4+19])), Tags{Title: "Ogg Title"}},
		{"ogg page header garbage", cat(tagOggPage(7, false, durVorbisID(44100)), []byte("OggX garbage that is long enough to look like a page")), Tags{}},
		{"id3v2.3 latin-1 and utf-16 bom", picID3(3, 0,
			picFrame(3, "TIT2", [2]byte{}, tagText2(0, []byte("Caf\xe9\x00"))),
			picFrame(3, "TPE1", [2]byte{}, tagText2(1, append([]byte{0xFF, 0xFE}, tagUTF16("Bänd", false)...)))), Tags{"Café", "Bänd"}},
		{"id3v2.4 utf-16be and utf-8 multi-value", picID3(4, 0,
			picFrame(4, "TIT2", [2]byte{}, tagText2(2, tagUTF16("Ti\U0001F3B5tle", true))),
			picFrame(4, "TPE1", [2]byte{}, tagText2(3, []byte("First\x00Second")))), Tags{"Ti\U0001F3B5tle", "First"}},
		{"id3 utf-16 big-endian bom, lone surrogate dropped", picID3(4, 0,
			picFrame(4, "TIT2", [2]byte{}, tagText2(1, cat([]byte{0xFE, 0xFF}, tagUTF16("A", true), []byte{0xDC, 0x00}, tagUTF16("B", true), []byte{0, 0}, tagUTF16("C", true))))), Tags{Title: "AB"}},
		// ADR 0097: bidirectional controls and invisible separators go; the joiners stay.
		{"id3 drops bidi controls and zero-width spaces", picID3(4, 0,
			picFrame(4, "TIT2", [2]byte{}, tagText2(3, []byte("\u202eevil\u200b \u2066name\u2069\u200e"))),
			picFrame(4, "TPE1", [2]byte{}, tagText2(3, []byte("\u2060\U0001F468\u200d\U0001F469 Band\u200c")))), Tags{"evil name", "\U0001F468\u200d\U0001F469 Band\u200c"}},
		{"id3 utf-16 without bom", picID3(4, 0, picFrame(4, "TIT2", [2]byte{}, tagText2(1, tagUTF16("x", false)))), Tags{}},
		{"id3 unknown encoding", picID3(4, 0, picFrame(4, "TIT2", [2]byte{}, tagText2(9, []byte("x")))), Tags{}},
		{"id3 tag-level unsynchronisation", picID3(3, 0x80, picFrame(3, "TIT2", [2]byte{}, tagText2(0, []byte("x")))), Tags{}},
		{"id3 compressed and unsynchronised frames skipped", picID3(4, 0,
			picFrame(4, "TIT2", [2]byte{0, 0x08}, tagText2(0, []byte("zipped"))),
			picFrame(4, "TPE1", [2]byte{0, 0x02}, tagText2(0, []byte("unsync"))),
			picFrame(4, "TIT2", [2]byte{}, tagText2(0, []byte("Plain")))), Tags{Title: "Plain"}},
		{"id3v2.3 encrypted frame skipped", picID3(3, 0, picFrame(3, "TPE1", [2]byte{0, 0x40}, tagText2(0, []byte("x")))), Tags{}},
		{"id3 frame cut by window", picID3Tag(4, false, picFrame(4, "TIT2", [2]byte{}, tagText2(0, []byte("T"))),
			picFrame(4, "TPE1", [2]byte{}, tagText2(0, bytes.Repeat([]byte("a"), ProbeWindow)))), Tags{Title: "T"}},
		{"id3 title behind a picture beyond window", picID3(4, 0, bigAPIC, picFrame(4, "TIT2", [2]byte{}, tagText2(0, []byte("late")))), Tags{}},
		{"id3 frame size beyond tag", cat([]byte("ID3\x03\x00\x00"), picSS(20), []byte("TIT2\x7f\xff\xff\xff\x00\x00\x00abc")), Tags{}},
		{"m4a ilst under udta, non-utf-8 data skipped", picM4AWith(picBox("udta", picBox("meta", picU32(0), picBox("hdlr", make([]byte, 20)),
			picBox("ilst", tagItem("\xa9nam", 13, "jpeg?"), picBox("\xa9nam", picBox("data", picU32(13), picU32(0), []byte("x")), picBox("data", picU32(1), picU32(0), []byte("M4A Title"))), tagItem("\xa9ART", 1, "M4A Artist"))))),
			Tags{"M4A Title", "M4A Artist"}},
		{"m4a quicktime meta in moov", picM4AWith(picBox("meta", picBox("hdlr", make([]byte, 20)), picBox("ilst", tagItem("\xa9ART", 1, "QT")))), Tags{Artist: "QT"}},
		{"m4a data atom cut by window", m4aCut[:len(m4aCut)-500], Tags{Title: "Whole"}},
		{"m4a moov beyond window", picM4AWith(picBox("free", make([]byte, ProbeWindow)), picBox("udta", picBox("meta", picU32(0), picBox("ilst", tagItem("\xa9nam", 1, "late"))))), Tags{}},
		{"clean-up", picFLAC(picFlacBlock(4, true, tagVC("TITLE=  \ufeffA\x01b\xffc\u0085 ", "ARTIST= \t "))), Tags{Title: "Abc"}},
		{"clean-up caps at 200 characters", picFLAC(picFlacBlock(4, true, tagVC("TITLE="+long, "ARTIST="+strings.Repeat("y", 199)+"  z"))), Tags{strings.Repeat("ä", MaxTagRunes), strings.Repeat("y", 199)}},
		{"wav has no tags read", cat([]byte("RIFF\x00\x00\x00\x00WAVE"), make([]byte, 30)), Tags{}},
		{"empty", nil, Tags{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Probe(bytes.NewReader(tt.file)).Tags; got != tt.want {
				t.Errorf("Probe(...).Tags = %+q, want %+q", got, tt.want)
			}
		})
	}

	dir := t.TempDir()
	f := picFLAC(probeFLACInfo(44100, 2, 16)[4:], picFlacBlock(4, true, tagVC("TITLE=On disk", "ARTIST=Root")))
	if err := os.WriteFile(filepath.Join(dir, "a.flac"), f, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := New(KindServerFolder, dir, "", Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ps, err := r.ProbeFiles(t.Context(), []string{"a.flac"})
	if err != nil || len(ps) != 1 || ps[0].Tags != (Tags{"On disk", "Root"}) {
		t.Fatalf("ProbeFiles = %+v, %v; want the tags", ps, err)
	}
}

// boundReader fails the test on a read outside [0, size).
type boundReader struct {
	t    *testing.T
	r    io.ReaderAt
	size int64
}

func (b boundReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > b.size {
		b.t.Fatalf("read [%d, %d) outside the %d-byte buffer", off, off+int64(len(p)), b.size)
	}
	return b.r.ReadAt(p, off)
}

// FuzzReadTags: no panic, every read inside the buffer and within the scan
// budget, and every value clean.
func FuzzReadTags(f *testing.F) {
	f.Add(picFLAC(picFlacBlock(4, true, tagVC("TITLE=a", "ARTIST=b"))))
	f.Add(picID3(4, 0, picFrame(4, "TIT2", [2]byte{}, tagText2(1, append([]byte{0xFF, 0xFE}, tagUTF16("t", false)...)))))
	f.Add(picID3(3, 0x40, append(picU32(6), 0, 0, 0, 0, 0, 0), picFrame(3, "TPE1", [2]byte{}, tagText2(3, []byte("x")))))
	f.Add(cat(tagOggPage(1, false, durOpusHead(0)), tagOggPage(1, false, append([]byte("OpusTags"), tagVC("TITLE=t")...))))
	f.Add(picM4AWith(picBox("udta", picBox("meta", picU32(0), picBox("ilst", tagItem("\xa9nam", 1, "n"))))))
	f.Fuzz(func(t *testing.T, b []byte) {
		c := &countingReader{r: boundReader{t: t, r: bytes.NewReader(b), size: int64(len(b))}}
		got := tagsIn(c, b)
		if c.n > maxTagScanBytes {
			t.Fatalf("read %d bytes, over maxTagScanBytes", c.n)
		}
		for _, v := range []string{got.Title, got.Artist} {
			if !utf8.ValidString(v) || utf8.RuneCountInString(v) > MaxTagRunes || strings.TrimSpace(v) != v || strings.IndexFunc(v, droppedFromTag) >= 0 {
				t.Fatalf("unclean value %q", v)
			}
		}
	})
}
