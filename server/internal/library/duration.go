package library

import (
	"context"
	"encoding/binary"
	"io"
	"time"
)

// Limits of the duration reader (FR-AUDIO-022, NFR-SEC-001). Nothing a file
// declares sizes an allocation: every buffer is fixed.
const (
	// MaxDurationScanBytes is the most the reader reads from one file.
	MaxDurationScanBytes = 256 << 10
	// durWindow is the window read for MP3 frames and the Ogg tail.
	durWindow = 64 << 10
	// maxDurationHops bounds the chunks, boxes and frames visited.
	maxDurationHops = 256
	// MinDuration and MaxDuration delimit what is reported: anything
	// outside is "not known".
	MinDuration = time.Second
	MaxDuration = 24 * time.Hour
)

// ItemDuration returns the duration of the file at rel, opened through the
// root like EmbeddedPicture. "Not known" (unsupported, malformed, too short
// or too long) is false with a nil error; the error is only for the causes
// of OpenFile, ErrUnavailable for a failing share, and the end of ctx.
func (r *Root) ItemDuration(ctx context.Context, rel string) (time.Duration, bool, error) {
	f, err := r.OpenFile(ctx, rel)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	var (
		d  time.Duration
		ok bool
	)
	err = r.Do(ctx, func() error {
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		var s *budgetScan
		d, ok, s = duration(f, fi.Size())
		return s.err
	})
	if err != nil {
		if perr := pictureError(ctx, err); perr != nil {
			return 0, false, perr
		}
		return 0, false, nil
	}
	return d, ok, nil
}

// Duration returns the duration of the audio file of size bytes read through
// r: FLAC, WAV, MP3, M4A or Ogg (Vorbis, Opus). It reads at most
// MaxDurationScanBytes. Anything it cannot determine with confidence, and any
// duration under one second or over 24 hours, is "not known" (false).
func Duration(r io.ReaderAt, size int64) (time.Duration, bool) {
	d, ok, _ := duration(r, size)
	return d, ok
}

func duration(r io.ReaderAt, size int64) (time.Duration, bool, *budgetScan) {
	s := &budgetScan{r: r, size: size, limit: MaxDurationScanBytes}
	var d time.Duration
	var ok bool
	var h [8]byte
	if s.read(h[:], 0) {
		switch {
		case string(h[:4]) == "fLaC":
			d, ok = s.flacDuration(0)
		case string(h[:4]) == "RIFF":
			d, ok = s.wav()
		case string(h[:4]) == "OggS":
			d, ok = s.ogg()
		case string(h[4:8]) == "ftyp":
			d, ok = s.m4a()
		case string(h[:3]) == "ID3":
			d, ok = s.afterID3()
		default:
			d, ok = s.mp3(0)
		}
	}
	if !ok || d < MinDuration || d > MaxDuration {
		return 0, false, s
	}
	return d, true, s
}

// durationOf converts n units at rate units per second, without overflow;
// false for a zero rate or more than 24 hours.
func durationOf(n uint64, rate uint64) (time.Duration, bool) {
	if rate == 0 || rate > 1<<32 {
		return 0, false
	}
	secs := n / rate
	if secs > uint64(MaxDuration/time.Second) {
		return 0, false
	}
	ns := secs*1e9 + (n%rate)*1e9/rate
	return time.Duration(ns), true //nolint:gosec // bounded by the checks above
}

// afterID3 skips an ID3v2 tag by offset and reads what follows.
func (s *budgetScan) afterID3() (time.Duration, bool) {
	var h [10]byte
	if !s.read(h[:], 0) {
		return 0, false
	}
	n, ok := syncsafe(h[6:10])
	if !ok {
		return 0, false
	}
	start := 10 + n
	if h[5]&0x10 != 0 {
		start += 10
	}
	var m [4]byte
	if s.read(m[:], start) && string(m[:]) == "fLaC" {
		return s.flacDuration(start)
	}
	return s.mp3(start)
}

// flacDuration reads STREAMINFO of the stream starting at base ("fLaC").
func (s *budgetScan) flacDuration(base int64) (time.Duration, bool) {
	var b [4 + 18]byte
	if !s.read(b[:], base+4) {
		return 0, false
	}
	if b[0]&0x7f != 0 || binary.BigEndian.Uint32(b[:4])&0xffffff != 34 {
		return 0, false
	}
	p := b[4+10:]
	rate := uint64(p[0])<<12 | uint64(p[1])<<4 | uint64(p[2])>>4
	total := uint64(p[3]&0x0f)<<32 | uint64(binary.BigEndian.Uint32(p[4:8]))
	if total == 0 {
		return 0, false
	}
	return durationOf(total, rate)
}

// wav walks the RIFF chunks for fmt and data.
func (s *budgetScan) wav() (time.Duration, bool) {
	var h [12]byte
	if !s.read(h[:], 0) || string(h[8:12]) != "WAVE" {
		return 0, false
	}
	var byteRate, dataSize uint64
	haveFmt, haveData := false, false
	pos := int64(12)
	for i := 0; i < maxDurationHops && (!haveFmt || !haveData); i++ {
		var c [8]byte
		if !s.read(c[:], pos) {
			return 0, false
		}
		n := int64(binary.LittleEndian.Uint32(c[4:8]))
		body := pos + 8
		switch string(c[:4]) {
		case "fmt ":
			var f [16]byte
			if n < 16 || !s.read(f[:], body) {
				return 0, false
			}
			byteRate = uint64(binary.LittleEndian.Uint32(f[8:12]))
			haveFmt = true
		case "data":
			if body+n > s.size {
				return 0, false
			}
			dataSize = uint64(n) //nolint:gosec // bounded by the checks above
			haveData = true
		}
		pos = body + n + n&1
	}
	if !haveFmt || !haveData {
		return 0, false
	}
	return durationOf(dataSize, byteRate)
}

var (
	mp3BitrateV1 = [16]uint64{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitrateV2 = [16]uint64{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mp3RateV1    = [4]uint64{44100, 48000, 32000, 0}
)

// mp3Head is one parsed Layer III frame header.
type mp3Head struct {
	v1       bool
	version  byte // header bits: 3 (MPEG 1), 2 (MPEG 2), 0 (MPEG 2.5)
	bitrate  uint64
	rate     uint64
	length   int64
	crc      bool
	samples  uint64
	sideInfo int64
}

func parseMP3Head(b []byte) (mp3Head, bool) {
	if len(b) < 4 || b[0] != 0xff || b[1]&0xe0 != 0xe0 {
		return mp3Head{}, false
	}
	h := mp3Head{version: b[1] >> 3 & 3}
	if h.version == 1 || b[1]>>1&3 != 1 { // reserved version; not Layer III
		return mp3Head{}, false
	}
	h.v1 = h.version == 3
	bi, si := b[2]>>4, b[2]>>2&3
	if bi == 0 || bi == 15 || si == 3 {
		return mp3Head{}, false
	}
	mono := b[3]>>6 == 3
	h.rate = mp3RateV1[si]
	coef := uint64(72)
	if h.v1 {
		h.bitrate = mp3BitrateV1[bi] * 1000
		h.samples = 1152
		coef = 144
		h.sideInfo = 32
		if mono {
			h.sideInfo = 17
		}
	} else {
		h.bitrate = mp3BitrateV2[bi] * 1000
		h.samples = 576
		h.rate /= 2
		if h.version == 0 {
			h.rate /= 2
		}
		h.sideInfo = 17
		if mono {
			h.sideInfo = 9
		}
	}
	h.crc = b[1]&1 == 0
	h.length = int64(coef * h.bitrate / h.rate) //nolint:gosec // bounded by the checks above
	if b[2]>>1&1 != 0 {
		h.length++
	}
	return h, h.length >= 4
}

// mp3 reads the duration of MPEG audio whose data starts at start.
func (s *budgetScan) mp3(start int64) (time.Duration, bool) {
	n := s.size - start
	if n < 4 {
		return 0, false
	}
	if n > durWindow {
		n = durWindow
	}
	var buf [durWindow]byte
	w := buf[:n]
	if !s.read(w, start) {
		return 0, false
	}
	// A trailing ID3v1 tag is not audio: shorten the end and the window.
	end := s.size
	var t [3]byte
	if end-start > 128 && s.read(t[:], end-128) && string(t[:]) == "TAG" {
		end -= 128
		if end-start < int64(len(w)) {
			w = w[:end-start]
		}
	}
	// First frame: a header whose successor (if in the window) also fits.
	first := -1
	var fh mp3Head
	for i := 0; i+4 <= len(w) && i < maxDurationHops*16; i++ {
		h, ok := parseMP3Head(w[i:])
		if !ok {
			continue
		}
		nx := i + int(h.length)
		if nx+4 <= len(w) {
			h2, ok := parseMP3Head(w[nx:])
			if !ok || h2.version != h.version || h2.rate != h.rate {
				continue
			}
		}
		first, fh = i, h
		break
	}
	if first < 0 {
		return 0, false
	}
	// Xing/Info and VBRI carry the frame count.
	// LAME writes the tag right after the side info, with or without the
	// frame CRC; for CRC frames the offset behind the CRC is tried too.
	tag := first + 4 + int(fh.sideInfo)
	for _, at := range []int{tag, tag + 2} {
		if at == tag+2 && !fh.crc {
			break
		}
		if at+12 <= len(w) {
			if t := string(w[at : at+4]); (t == "Xing" || t == "Info") && w[at+7]&1 != 0 {
				return durationOf(uint64(binary.BigEndian.Uint32(w[at+8:]))*fh.samples, fh.rate)
			}
		}
	}
	if v := first + 4 + 32; v+18 <= len(w) && string(w[v:v+4]) == "VBRI" {
		return durationOf(uint64(binary.BigEndian.Uint32(w[v+14:]))*fh.samples, fh.rate)
	}
	// CBR: every frame inspected shares the bitrate.
	frames, pos := 0, first
	for pos+4 <= len(w) && frames < maxDurationHops*16 {
		h, ok := parseMP3Head(w[pos:])
		if !ok || h.bitrate != fh.bitrate || h.version != fh.version || h.rate != fh.rate {
			return 0, false
		}
		frames++
		pos += int(h.length)
	}
	if frames < 2 {
		return 0, false
	}
	audio := end - start - int64(first)
	if audio <= 0 || audio > 1<<50 {
		return 0, false
	}
	return durationOf(uint64(audio)*8, fh.bitrate)
}

// m4a hops over the top-level boxes to moov, then reads mvhd. Hopping by
// offset finds moov at either end without reading mdat.
func (s *budgetScan) m4a() (time.Duration, bool) {
	pos := int64(0)
	for i := 0; i < maxDurationHops; i++ {
		typ, body, end, ok := s.mp4Box(pos, s.size)
		if !ok {
			return 0, false
		}
		if typ == "moov" {
			return s.mvhd(body, end)
		}
		pos = end
	}
	return 0, false
}

func (s *budgetScan) mvhd(pos, limit int64) (time.Duration, bool) {
	found := int64(-1)
	for i := 0; i < maxDurationHops && pos < limit; i++ {
		typ, body, end, ok := s.mp4Box(pos, limit)
		if !ok {
			return 0, false
		}
		switch typ {
		case "mvex":
			return 0, false // fragmented
		case "mvhd":
			if found < 0 {
				found = body
			}
		}
		pos = end
	}
	if found < 0 {
		return 0, false
	}
	var b [32]byte
	if !s.read(b[:4], found) {
		return 0, false
	}
	var ts, dur uint64
	switch b[0] {
	case 0:
		if !s.read(b[:20], found) {
			return 0, false
		}
		ts, dur = uint64(binary.BigEndian.Uint32(b[12:])), uint64(binary.BigEndian.Uint32(b[16:]))
		if dur == 0xffffffff {
			return 0, false
		}
	case 1:
		if !s.read(b[:32], found) {
			return 0, false
		}
		ts, dur = uint64(binary.BigEndian.Uint32(b[20:])), binary.BigEndian.Uint64(b[24:])
	default:
		return 0, false
	}
	if dur == 0 {
		return 0, false
	}
	return durationOf(dur, ts)
}

// oggPage is a parsed page header.
type oggPage struct {
	granule int64
	serial  uint32
	nsegs   int
	bodyLen int64
}

// parseOggPage parses the header h; seg returns the n lacing values or nil
// when they are not available.
func parseOggPage(h []byte, seg func(n int) []byte) (oggPage, bool) {
	if len(h) < 27 || string(h[:4]) != "OggS" || h[4] != 0 {
		return oggPage{}, false
	}
	p := oggPage{
		granule: int64(binary.LittleEndian.Uint64(h[6:14])), //nolint:gosec // negative means "no packet ends" and is checked
		serial:  binary.LittleEndian.Uint32(h[14:18]),
		nsegs:   int(h[26]),
	}
	t := seg(p.nsegs)
	if t == nil && p.nsegs > 0 {
		return oggPage{}, false
	}
	for _, v := range t {
		p.bodyLen += int64(v)
	}
	return p, true
}

// ogg reads the codec header of the first page and the granule position of
// the last page of the same stream in the last 64 KiB.
func (s *budgetScan) ogg() (time.Duration, bool) {
	var h [27 + 255 + 30]byte
	if !s.read(h[:27], 0) {
		return 0, false
	}
	ns := int(h[26])
	if ns == 0 || !s.read(h[27:27+ns], 27) {
		return 0, false
	}
	first, ok := parseOggPage(h[:27], func(n int) []byte { return h[27 : 27+n] })
	if !ok {
		return 0, false
	}
	n := int64(30)
	if first.bodyLen < n {
		n = first.bodyLen
	}
	body := h[27+255 : 27+255+n]
	if !s.read(body, int64(27+ns)) {
		return 0, false
	}
	var rate, skip uint64
	switch {
	case len(body) >= 16 && string(body[:7]) == "\x01vorbis":
		rate = uint64(binary.LittleEndian.Uint32(body[12:16]))
	case len(body) >= 12 && string(body[:8]) == "OpusHead":
		skip = uint64(binary.LittleEndian.Uint16(body[10:12]))
		rate = 48000
	default:
		return 0, false
	}
	// Last page of the same stream in the tail.
	wn := s.size
	if wn > durWindow {
		wn = durWindow
	}
	var buf [durWindow]byte
	w := buf[:wn]
	if !s.read(w, s.size-wn) {
		return 0, false
	}
	for i := len(w) - 27; i >= 0; i-- {
		if w[i] != 'O' || string(w[i:i+4]) != "OggS" {
			continue
		}
		at := i
		p, ok := parseOggPage(w[at:], func(n int) []byte {
			if at+27+n > len(w) {
				return nil
			}
			return w[at+27 : at+27+n]
		})
		if !ok || p.serial != first.serial || int64(at)+27+int64(p.nsegs)+p.bodyLen > int64(len(w)) {
			continue
		}
		if p.granule < 0 {
			continue // -1: no packet ends on this page
		}
		g := uint64(p.granule)
		if g < skip {
			return 0, false
		}
		return durationOf(g-skip, rate)
	}
	return 0, false
}
