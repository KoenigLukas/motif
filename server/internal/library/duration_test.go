package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ---- fixture builders ----

// durSparse is a reader of a size that may be huge: given segments hold
// bytes, the rest is zero. It counts the bytes read.
type durSeg struct {
	off  int64
	data []byte
}

type durSparse struct {
	size int64
	segs []durSeg
	read int64
}

func (d *durSparse) ReadAt(p []byte, off int64) (int, error) {
	if off >= d.size {
		return 0, io.EOF
	}
	n := len(p)
	var err error
	if int64(n) > d.size-off {
		n, err = int(d.size-off), io.EOF
	}
	d.read += int64(n)
	clear(p[:n])
	for _, s := range d.segs {
		lo, hi := max(off, s.off), min(off+int64(n), s.off+int64(len(s.data)))
		if lo < hi {
			copy(p[lo-off:hi-off], s.data[lo-s.off:hi-s.off])
		}
	}
	return n, err
}

func durFLAC(rate, total uint64) []byte {
	b := []byte("fLaC\x00\x00\x00\x22")
	si := make([]byte, 34)
	v := rate<<44 | 1<<41 | 15<<36 | total // rate 20, channels-1 3, bps-1 5, total 36
	binary.BigEndian.PutUint64(si[10:], v)
	return append(b, si...)
}

func durID3(n int) []byte {
	b := []byte{'I', 'D', '3', 4, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	return append(b, make([]byte, n)...)
}

func durWAV(rate, byteRate uint32, dataSize uint32, actual int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt ")
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 2)
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, byteRate)
	b = binary.LittleEndian.AppendUint16(b, 4)
	b = binary.LittleEndian.AppendUint16(b, 16)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, dataSize)
	return append(b, make([]byte, actual)...)
}

// MPEG 1 Layer III, 128 kbit/s, 44.1 kHz, stereo: frames of 417 bytes.
var durMP3Head = []byte{0xff, 0xfb, 0x90, 0x00}

const durMP3Len = 417

func durMP3Frames(n int) []byte {
	var b []byte
	for range n {
		f := make([]byte, durMP3Len)
		copy(f, durMP3Head)
		b = append(b, f...)
	}
	return b
}

// durXing is a first frame carrying tag (Xing, Info or VBRI) with frames,
// followed by three ordinary frames.
func durXing(tag string, frames uint32) []byte {
	f := make([]byte, durMP3Len)
	copy(f, durMP3Head)
	if tag == "VBRI" {
		copy(f[4+32:], tag)
		binary.BigEndian.PutUint32(f[4+32+14:], frames)
	} else {
		copy(f[4+32:], tag)
		f[4+32+7] = 1
		binary.BigEndian.PutUint32(f[4+32+8:], frames)
	}
	return append(f, durMP3Frames(3)...)
}

func durBox(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body))) //nolint:gosec // fixture sizes are small
	b = append(b, typ...)
	return append(b, body...)
}

func durFtyp() []byte { return durBox("ftyp", []byte("M4A \x00\x00\x00\x00")) }

func durMvhd(version byte, ts uint32, dur uint64) []byte {
	b := []byte{version, 0, 0, 0}
	if version == 0 {
		b = append(b, make([]byte, 8)...)
		b = binary.BigEndian.AppendUint32(b, ts)
		b = binary.BigEndian.AppendUint32(b, uint32(dur)) //nolint:gosec // fixture sizes are small
	} else {
		b = append(b, make([]byte, 16)...)
		b = binary.BigEndian.AppendUint32(b, ts)
		b = binary.BigEndian.AppendUint64(b, dur)
	}
	return durBox("mvhd", b, make([]byte, 80))
}

func durOggPage(flag byte, granule int64, serial uint32, payload []byte) []byte {
	b := []byte("OggS\x00")
	b = append(b, flag)
	b = binary.LittleEndian.AppendUint64(b, uint64(granule)) //nolint:gosec // fixture sizes are small
	b = binary.LittleEndian.AppendUint32(b, serial)
	b = append(b, 0, 0, 0, 0, 0, 0, 0, 0) // sequence, crc
	var lacing []byte
	n := len(payload)
	for n >= 255 {
		lacing = append(lacing, 255)
		n -= 255
	}
	lacing = append(lacing, byte(n)) //nolint:gosec // fixture sizes are small
	b = append(b, byte(len(lacing))) //nolint:gosec // fixture sizes are small
	b = append(b, lacing...)
	return append(b, payload...)
}

func durVorbisID(rate uint32) []byte {
	b := []byte("\x01vorbis\x00\x00\x00\x00\x02")
	return binary.LittleEndian.AppendUint32(b, rate)
}

func durOpusHead(preskip uint16) []byte {
	b := []byte("OpusHead\x01\x02")
	b = binary.LittleEndian.AppendUint16(b, preskip)
	return binary.LittleEndian.AppendUint32(b, 44100)
}

func durOgg(id []byte, serial uint32, granule int64, otherSerialLast bool) []byte {
	b := durOggPage(2, 0, serial, id)
	b = append(b, durOggPage(0, granule, serial, make([]byte, 600))...)
	if otherSerialLast {
		b = append(b, durOggPage(4, 1, serial+1, make([]byte, 20))...)
	}
	return b
}

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// ---- tests ----

func durWant(t *testing.T, name string, b []byte, want time.Duration) {
	t.Helper()
	got, ok := Duration(bytes.NewReader(b), int64(len(b)))
	if want == 0 {
		if ok {
			t.Fatalf("%s: got %v, want not known", name, got)
		}
		return
	}
	if !ok || got < want-100*time.Millisecond || got > want+100*time.Millisecond {
		t.Fatalf("%s: got %v %v, want %v", name, got, ok, want)
	}
}

// Verifies: FR-AUDIO-022
func TestDurationFormats(t *testing.T) {
	const s200 = 200 * time.Second
	const cbrSize = 200 * 16000 // bytes of 200 s at 128 kbit/s
	cbr := make([]byte, cbrSize)
	copy(cbr, durMP3Frames(200))
	cbrV1 := make([]byte, cbrSize+128)
	copy(cbrV1, durMP3Frames(200))
	copy(cbrV1[cbrSize:], "TAG")

	cases := []struct {
		name string
		b    []byte
		want time.Duration
	}{
		{"flac", durFLAC(44100, 44100*200), s200},
		{"flac after id3", cat(durID3(500), durFLAC(48000, 48000*200)), s200},
		{"flac total unknown", durFLAC(44100, 0), 0},
		{"flac rate zero", durFLAC(0, 1000), 0},
		{"wav", durWAV(44100, 176400, 176400*200, 176400*200), s200},
		{"wav data over file", durWAV(44100, 176400, 176400*200, 1000), 0},
		{"wav max data size", durWAV(44100, 176400, 0xffffffff, 1000), 0},
		{"wav byte rate zero", durWAV(44100, 0, 1000, 1000), 0},
		{"mp3 cbr", cbr, s200},
		{"mp3 cbr id3v1", cbrV1, s200},
		{"mp3 cbr after id3", cat(durID3(1000), cbr), s200},
		{"mp3 xing", cat(durXing("Xing", 7657), make([]byte, 100)), s200},
		{"mp3 info", durXing("Info", 7657), s200},
		{"mp3 vbri", durXing("VBRI", 7657), s200},
		{"mp3 xing after id3", cat(durID3(300), durXing("Xing", 7657)), s200},
		{"m4a moov first v0", cat(durFtyp(), durBox("moov", durMvhd(0, 1000, 200000)), durBox("mdat", make([]byte, 50))), s200},
		{"m4a moov last v1", cat(durFtyp(), durBox("mdat", make([]byte, 50)), durBox("moov", durMvhd(1, 44100, 44100*200))), s200},
		{"m4a duration 0", cat(durFtyp(), durBox("moov", durMvhd(0, 1000, 0))), 0},
		{"m4a fragmented", cat(durFtyp(), durBox("moov", durMvhd(0, 1000, 200000), durBox("mvex"))), 0},
		{"m4a timescale 0", cat(durFtyp(), durBox("moov", durMvhd(0, 0, 200000))), 0},
		{"vorbis", durOgg(durVorbisID(44100), 7, 44100*200, false), s200},
		{"vorbis other serial last", durOgg(durVorbisID(44100), 7, 44100*200, true), s200},
		{"opus", durOgg(durOpusHead(312), 9, 48000*200+312, false), s200},
		{"opus granule below preskip", durOgg(durOpusHead(312), 9, 100, false), 0},
		{"ogg no packet ends", durOgg(durVorbisID(44100), 7, -1, false), 0},
		{"short flac", durFLAC(44100, 22050), 0},
		{"short wav", durWAV(44100, 176400, 1000, 1000), 0},
		{"over 24 h flac", durFLAC(44100, 44100*86401), 0},
		{"24 h flac", durFLAC(44100, 44100*86400), 24 * time.Hour},
		{"short vorbis", durOgg(durVorbisID(44100), 7, 100, false), 0},
	}
	for _, c := range cases {
		durWant(t, c.name, c.b, c.want)
	}
}

// Verifies: FR-AUDIO-022, NFR-SEC-001 (hostile and truncated input)
func TestDurationHostile(t *testing.T) {
	good := [][]byte{
		durFLAC(44100, 44100*200),
		durWAV(44100, 176400, 176400*5, 176400*5),
		durMP3Frames(10),
		durXing("Xing", 7657),
		cat(durFtyp(), durBox("moov", durMvhd(0, 1000, 200000))),
		durOgg(durVorbisID(44100), 7, 44100*200, false),
	}
	for _, g := range good {
		for n := 0; n < len(g); n += 1 + n/16 {
			Duration(bytes.NewReader(g[:n]), int64(n)) // must not panic
		}
		// A reader claiming more than it holds, and a zero or negative size.
		Duration(bytes.NewReader(g), int64(len(g))+1000)
		Duration(bytes.NewReader(g), 0)
		Duration(bytes.NewReader(g), -5)
	}
	box := binary.BigEndian.AppendUint32(nil, 1)
	box = append(box, "moov"...)
	box = binary.BigEndian.AppendUint64(box, 1<<63+5)
	durWant(t, "huge 64-bit box", cat(durFtyp(), box), 0)
	free := bytes.Repeat(durBox("free"), 1000)
	durWant(t, "box loop", cat(durFtyp(), free), 0)
	id3 := append([]byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f"), make([]byte, 100)...)
	durWant(t, "id3 size beyond file", id3, 0)
	durWant(t, "ogg truncated", append([]byte("OggS\x00\x02"), make([]byte, 22)...), 0)
	durWant(t, "opus huge granule", durOgg(durOpusHead(0), 1, 1<<62, false), 0)
	durWant(t, "wav tiny rate", durWAV(1, 1, 1<<31, 100), 0)
}

// Verifies: NFR-SEC-001 (reads are bounded to 256 KiB on a 1 GiB file)
func TestDurationReadBound(t *testing.T) {
	const gib = 1 << 30
	ogg := durOgg(durVorbisID(44100), 7, 44100*200, false)
	moov := durBox("moov", durMvhd(0, 1000, 200000))
	cases := []struct {
		name string
		s    *durSparse
		want bool
	}{
		{"flac", &durSparse{size: gib, segs: []durSeg{{0, durFLAC(44100, 44100*200)}}}, true},
		{"wav", &durSparse{size: gib, segs: []durSeg{{0, durWAV(44100, 176400, gib-44, 0)}}}, true},
		{"mp3 xing", &durSparse{size: gib, segs: []durSeg{{0, durXing("Xing", 7657)}}}, true},
		{"mp3 cbr", &durSparse{size: gib, segs: []durSeg{{0, durMP3Frames(200)}}}, true},
		{"ogg", &durSparse{size: gib, segs: []durSeg{{0, ogg}, {gib - int64(len(ogg)-44), ogg[44:]}}}, true},
		{"zeros", &durSparse{size: gib}, false},
		{"id3 far", &durSparse{size: gib, segs: []durSeg{{0, []byte("ID3\x04\x00\x00\x40\x00\x00\x00")}}}, false},
	}
	for _, c := range cases {
		_, ok := Duration(c.s, c.s.size)
		if c.s.read > MaxDurationScanBytes {
			t.Fatalf("%s: read %d bytes", c.name, c.s.read)
		}
		if ok != c.want {
			t.Fatalf("%s: ok = %v, want %v (read %d)", c.name, ok, c.want, c.s.read)
		}
	}
	// M4A with moov at the very end of 1 GiB, behind an mdat of the rest.
	ftyp := durFtyp()
	mdatLen := gib - int64(len(ftyp)) - int64(len(moov))
	head := binary.BigEndian.AppendUint32(append([]byte(nil), ftyp...), uint32(mdatLen)) //nolint:gosec // fixture sizes are small
	head = append(head, "mdat"...)
	s := &durSparse{size: gib, segs: []durSeg{{0, head}, {gib - int64(len(moov)), moov}}}
	if d, ok := Duration(s, s.size); !ok || d != 200*time.Second || s.read > MaxDurationScanBytes {
		t.Fatalf("m4a: %v %v read %d", d, ok, s.read)
	}
}

// Verifies: FR-AUDIO-022
func TestRootItemDuration(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.flac"), durFLAC(44100, 44100*200), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := New(KindServerFolder, dir, "", Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if d, ok, err := r.ItemDuration(ctx, "a.flac"); err != nil || !ok || d != 200*time.Second {
		t.Fatalf("flac: %v %v %v", d, ok, err)
	}
	if _, ok, err := r.ItemDuration(ctx, "b.txt"); ok || err != nil {
		t.Fatalf("text: %v %v", ok, err)
	}
	if _, _, err := r.ItemDuration(ctx, "missing.flac"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, _, err := r.ItemDuration(ctx, "../a.flac"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("escape: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := r.ItemDuration(cctx, "a.flac"); err == nil {
		t.Fatal("cancelled context gave no error")
	}
}

// Verifies: NFR-SEC-001 (fuzz: never panics, never over budget)
func FuzzDuration(f *testing.F) {
	f.Add(durFLAC(44100, 44100*200))
	f.Add(durWAV(44100, 176400, 176400*5, 176400*5))
	f.Add(durXing("Xing", 7657))
	f.Add(durMP3Frames(20))
	f.Add(cat(durFtyp(), durBox("moov", durMvhd(0, 1000, 200000))))
	f.Add(durOgg(durVorbisID(44100), 7, 44100*200, false))
	f.Add(durOgg(durOpusHead(312), 9, 48000*200, false))
	f.Add(durID3(20))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := &durSparse{size: int64(len(b)), segs: []durSeg{{0, b}}}
		d, ok := Duration(s, s.size)
		if s.read > MaxDurationScanBytes {
			t.Fatalf("read %d bytes", s.read)
		}
		if ok && (d < MinDuration || d > MaxDuration) {
			t.Fatalf("duration %v out of range", d)
		}
	})
}
