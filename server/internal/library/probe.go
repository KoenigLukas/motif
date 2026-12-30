package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// ProbeVerdict is the outcome of the input-profile probe (FR-AUDIO-011).
type ProbeVerdict int

const (
	// ProbeUnsupported means the file is not recognized, or is a recognized
	// container whose parameters lie outside the input profile.
	ProbeUnsupported ProbeVerdict = iota
	// ProbeSupported means the header is inside the input profile.
	ProbeSupported
	// ProbeCorrupt means a recognized magic with a truncated or inconsistent
	// header (or the file could not be read at all, see ProbeResult.Err).
	ProbeCorrupt
)

// String returns the verdict as a lower-case word.
func (v ProbeVerdict) String() string {
	switch v {
	case ProbeSupported:
		return "supported"
	case ProbeCorrupt:
		return "corrupt"
	default:
		return "unsupported"
	}
}

// ProbeResult is what Probe found.
type ProbeResult struct {
	Verdict ProbeVerdict
	// Format names the detected codec or container for logs ("mp3", "flac",
	// "wav", "aac-lc", "vorbis", "opus", ...); empty when unrecognized.
	Format string
	// Detail says in one phrase why the verdict is not supported (or notes
	// an unverified acceptance); for logs and file errors.
	Detail string
	// Err is set only when reading the file failed (Verdict is then ProbeCorrupt).
	Err error
	// Tags are the title and artist found, whatever the verdict (ADR 0096).
	Tags Tags
}

// ProbeWindow is how much of a file's start a probe reads.
const ProbeWindow = 64 * 1024

var (
	errProbeShort   = errors.New("header ends early")
	errProbeCorrupt = errors.New("inconsistent header")
)

// Probe decides from the first bytes of r (at most ProbeWindow) whether the
// file is in the FR-AUDIO-011 input profile, and reads the title and artist
// tags in the same bytes (ADR 0096). The file name is never used.
func Probe(r io.Reader) ProbeResult {
	return probeWindow(r, nil, nil)
}

// ProbeOpened is Probe for a file opened at its start; tags that lie behind the
// window are read too (ADR 0178).
func ProbeOpened(f *os.File) ProbeResult { return probeOpened(f, nil) }

func probeOpened(f *os.File, seen func(window []byte)) ProbeResult {
	fi, err := f.Stat()
	if err != nil {
		return ProbeResult{Verdict: ProbeCorrupt, Detail: "file could not be read", Err: err}
	}
	return probeWindow(f, io.NewSectionReader(f, 0, fi.Size()), seen)
}

// windows are the buffers of probeWindow: a folder of thousands of songs would
// allocate hundreds of megabytes otherwise.
var windows = sync.Pool{New: func() any { return new([ProbeWindow]byte) }}

// probeWindow is Probe, also showing seen the window, which it must not keep.
// whole is the same file for tags that lie behind the window; nil reads none of
// them. seen may be nil.
func probeWindow(r io.Reader, whole *io.SectionReader, seen func(window []byte)) ProbeResult {
	window := windows.Get().(*[ProbeWindow]byte)
	defer windows.Put(window)
	buf := window[:]
	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ProbeResult{Verdict: ProbeCorrupt, Detail: "file could not be read", Err: err}
	}
	res := probeBytes(buf[:n], n == ProbeWindow)
	if n < ProbeWindow {
		whole = nil // the window holds all of it
	}
	// Any other read error behind the window costs the tags only, not the song.
	if res.Tags, err = readTags(buf[:n], whole); IsShareError(err) {
		return ProbeResult{Verdict: ProbeCorrupt, Detail: "file could not be read", Err: err}
	}
	if seen != nil {
		seen(buf[:n])
	}
	return res
}

func probeCorrupt(format, detail string, args ...any) ProbeResult {
	return ProbeResult{Verdict: ProbeCorrupt, Format: format, Detail: fmt.Sprintf(detail, args...)}
}

func probeUnsupported(format, detail string, args ...any) ProbeResult {
	return ProbeResult{Verdict: ProbeUnsupported, Format: format, Detail: fmt.Sprintf(detail, args...)}
}

func probeOK(format string) ProbeResult {
	return ProbeResult{Verdict: ProbeSupported, Format: format}
}

// probeBytes classifies b. full reports that b is a full window, so the file
// may continue beyond it.
func probeBytes(b []byte, full bool) ProbeResult {
	switch {
	case bytes.HasPrefix(b, []byte("ID3")):
		return probeMP3(b, full)
	case bytes.HasPrefix(b, []byte("fLaC")):
		return probeFLAC(b)
	case bytes.HasPrefix(b, []byte("RIFF")):
		return probeWAV(b, full)
	case bytes.HasPrefix(b, []byte("OggS")):
		return probeOgg(b)
	case len(b) >= 8 && string(b[4:8]) == "ftyp":
		return probeM4A(b, full)
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xF6 == 0xF0: // ADTS: sync 0xFFF, layer bits 00
		return probeUnsupported("aac-adts", "raw ADTS AAC (only AAC-LC in M4A is in the profile)")
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0:
		return probeMP3(b, full)
	}
	return probeUnsupported("", "unrecognized content")
}

func probeProfileRate(rate uint32) bool { return rate == 44100 || rate == 48000 }

// ---------------------------------------------------------------- MP3

var probeMP3Bitrates = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, -1}

func probeMP3(b []byte, full bool) ProbeResult {
	pos := 0
	if bytes.HasPrefix(b, []byte("ID3")) {
		if len(b) < 10 {
			return probeCorrupt("mp3", "ID3v2 header truncated")
		}
		if b[3] < 2 || b[3] > 4 || b[4] == 0xFF {
			return probeCorrupt("mp3", "unknown ID3v2 version")
		}
		size := 0
		for _, c := range b[6:10] {
			if c&0x80 != 0 {
				return probeCorrupt("mp3", "invalid ID3v2 size")
			}
			size = size<<7 | int(c)
		}
		pos = 10 + size
		if b[3] == 4 && b[5]&0x10 != 0 {
			pos += 10 // footer
		}
		if pos >= len(b) {
			if full {
				// The tag (typically cover art) is larger than the probe
				// window, so the first frame cannot be seen. The tag itself is
				// consistent, so accept it; the real decoder has the last word.
				return ProbeResult{Verdict: ProbeSupported, Format: "mp3", Detail: "first frame beyond probe window, not verified"}
			}
			return probeCorrupt("mp3", "file ends inside the ID3v2 tag")
		}
		if bytes.HasPrefix(b[pos:], []byte("fLaC")) { // tagged native FLAC
			return probeFLAC(b[pos:])
		}
		// Scan for the frame sync (padding or junk may follow the tag), up to
		// the end of the window.
		for pos+1 < len(b) && (b[pos] != 0xFF || b[pos+1]&0xE0 != 0xE0) {
			pos++
		}
		if pos+4 > len(b) {
			if full {
				return ProbeResult{Verdict: ProbeSupported, Format: "mp3", Detail: "first frame beyond probe window, not verified"}
			}
			return probeCorrupt("mp3", "no MPEG audio frame after the ID3v2 tag")
		}
	}
	if pos+4 > len(b) {
		return probeCorrupt("mp3", "frame header truncated")
	}
	h := b[pos : pos+4]
	version := (h[1] >> 3) & 3
	layer := (h[1] >> 1) & 3
	brIdx := h[2] >> 4
	srIdx := (h[2] >> 2) & 3
	if version == 1 || layer == 0 || brIdx == 15 || srIdx == 3 {
		return probeCorrupt("mp3", "invalid MPEG audio frame header")
	}
	if layer != 1 {
		return probeUnsupported("mpeg-audio", "MPEG audio layer I or II")
	}
	if version != 3 {
		return probeUnsupported("mp3", "MPEG-2 or MPEG-2.5 sample rate")
	}
	rate := [3]int{44100, 48000, 32000}[srIdx]
	if rate == 32000 {
		return probeUnsupported("mp3", "sample rate 32000 Hz")
	}
	// Consistency: when the next frame lies inside the window it must start
	// with a sync word (free-format frames have no computable length).
	if br := probeMP3Bitrates[brIdx]; br > 0 {
		next := pos + 144*br*1000/rate + int((h[2]>>1)&1)
		if next+2 <= len(b) && (b[next] != 0xFF || b[next+1]&0xE0 != 0xE0) {
			return probeCorrupt("mp3", "no frame sync after the first frame")
		}
	}
	return probeOK("mp3") // mono or stereo by construction (channel mode has no >2 case)
}

// ---------------------------------------------------------------- FLAC

func probeFLAC(b []byte) ProbeResult {
	if len(b) < 4+4+34 {
		return probeCorrupt("flac", "STREAMINFO truncated")
	}
	if b[4]&0x7F != 0 || b[5] != 0 || b[6] != 0 || b[7] != 34 {
		return probeCorrupt("flac", "first metadata block is not STREAMINFO")
	}
	d := b[8:42]
	rate := uint32(d[10])<<12 | uint32(d[11])<<4 | uint32(d[12])>>4
	channels := int(d[12]>>1&7) + 1
	bps := int(d[12]&1)<<4 | int(d[13]>>4) + 1
	if rate == 0 || bps < 4 {
		return probeCorrupt("flac", "invalid STREAMINFO")
	}
	if channels > 2 {
		return probeUnsupported("flac", "%d channels", channels)
	}
	if !probeProfileRate(rate) {
		return probeUnsupported("flac", "sample rate %d Hz", rate)
	}
	return probeOK("flac")
}

// ---------------------------------------------------------------- WAV

var probePCMGUIDTail = []byte{0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}

func probeWAV(b []byte, full bool) ProbeResult {
	if len(b) < 12 {
		return probeCorrupt("wav", "RIFF header truncated")
	}
	if string(b[8:12]) != "WAVE" {
		return probeUnsupported("riff", "RIFF container is not WAVE")
	}
	pos := 12
	for {
		if pos+8 > len(b) {
			if full {
				return probeUnsupported("wav", "fmt beyond probe window")
			}
			return probeCorrupt("wav", "no fmt chunk found")
		}
		id := string(b[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(b[pos+4 : pos+8]))
		if id == "fmt " {
			return probeWAVFmt(b[pos+8:], size)
		}
		pos += 8 + size + size&1
	}
}

func probeWAVFmt(d []byte, size int) ProbeResult {
	if size < 16 || len(d) < 16 {
		return probeCorrupt("wav", "fmt chunk truncated")
	}
	tag := binary.LittleEndian.Uint16(d[0:2])
	channels := int(binary.LittleEndian.Uint16(d[2:4]))
	rate := binary.LittleEndian.Uint32(d[4:8])
	align := int(binary.LittleEndian.Uint16(d[12:14]))
	bits := int(binary.LittleEndian.Uint16(d[14:16]))
	if channels == 0 || rate == 0 || bits == 0 {
		return probeCorrupt("wav", "zero channels, rate or bit depth")
	}
	switch tag {
	case 1:
	case 0xFFFE:
		if size < 40 || len(d) < 40 {
			return probeCorrupt("wav", "extensible fmt chunk truncated")
		}
		if v := int(binary.LittleEndian.Uint16(d[18:20])); v > bits {
			return probeCorrupt("wav", "valid bits exceed container bits")
		}
		sub := d[24:40]
		switch {
		case sub[0] == 1 && sub[1] == 0 && bytes.Equal(sub[4:], probePCMGUIDTail) && sub[2] == 0 && sub[3] == 0:
		case sub[0] == 3 && sub[1] == 0:
			return probeUnsupported("wav", "floating-point samples")
		default:
			return probeUnsupported("wav", "extensible subformat is not PCM")
		}
	case 3:
		return probeUnsupported("wav", "floating-point samples")
	default:
		return probeUnsupported("wav", "format tag 0x%04X is not PCM", tag)
	}
	if bits%8 == 0 && align != channels*bits/8 {
		return probeCorrupt("wav", "block align does not match channels and bit depth")
	}
	if bits != 16 && bits != 24 {
		return probeUnsupported("wav", "%d-bit samples", bits)
	}
	if channels > 2 {
		return probeUnsupported("wav", "%d channels", channels)
	}
	if !probeProfileRate(rate) {
		return probeUnsupported("wav", "sample rate %d Hz", rate)
	}
	return probeOK("wav")
}

// ---------------------------------------------------------------- Ogg

func probeOgg(b []byte) ProbeResult {
	if len(b) < 27 {
		return probeCorrupt("ogg", "page header truncated")
	}
	if b[4] != 0 || b[5]&0x02 == 0 {
		return probeCorrupt("ogg", "first page is not a valid beginning-of-stream page")
	}
	nseg := int(b[26])
	if len(b) < 27+nseg {
		return probeCorrupt("ogg", "segment table truncated")
	}
	pktLen := 0
	for _, s := range b[27 : 27+nseg] {
		pktLen += int(s)
		if s < 255 {
			break
		}
	}
	p := b[27+nseg:]
	if len(p) > pktLen {
		p = p[:pktLen]
	}
	switch {
	case bytes.HasPrefix(p, []byte("\x01vorbis")):
		if len(p) < 30 {
			return probeCorrupt("vorbis", "identification header truncated")
		}
		if binary.LittleEndian.Uint32(p[7:11]) != 0 {
			return probeUnsupported("vorbis", "unknown Vorbis version")
		}
		channels := int(p[11])
		rate := binary.LittleEndian.Uint32(p[12:16])
		if channels == 0 || rate == 0 {
			return probeCorrupt("vorbis", "zero channels or rate")
		}
		if channels > 2 {
			return probeUnsupported("vorbis", "%d channels", channels)
		}
		if !probeProfileRate(rate) {
			return probeUnsupported("vorbis", "sample rate %d Hz", rate)
		}
		return probeOK("vorbis")
	case bytes.HasPrefix(p, []byte("OpusHead")):
		if len(p) < 19 {
			return probeCorrupt("opus", "identification header truncated")
		}
		if p[8]&0xF0 != 0 {
			return probeUnsupported("opus", "unknown Opus version")
		}
		channels := int(p[9])
		if channels == 0 {
			return probeCorrupt("opus", "zero channels")
		}
		if channels > 2 {
			return probeUnsupported("opus", "%d channels", channels)
		}
		// The input-rate field is informational; decoded output is 48 kHz.
		return probeOK("opus")
	case bytes.HasPrefix(p, []byte("\x7fFLAC")):
		return probeUnsupported("ogg-flac", "FLAC in Ogg (only native FLAC is in the profile)")
	}
	return probeUnsupported("ogg", "Ogg stream is neither Vorbis nor Opus")
}

// ---------------------------------------------------------------- M4A

// probeBox is one ISO base media box. body is clamped to the data available;
// cut reports that the box declares more than that.
type probeBox struct {
	typ  string
	body []byte
	cut  bool
}

// probeBoxList splits b into boxes. cut reports that b ended inside a box or
// box header (b is the whole file, or the window, or a clamped parent body).
func probeBoxList(b []byte) (boxes []probeBox, cut bool, err error) {
	for len(b) > 0 {
		if len(b) < 8 {
			return boxes, true, nil
		}
		size := uint64(binary.BigEndian.Uint32(b[0:4]))
		hdr := 8
		switch size {
		case 1:
			if len(b) < 16 {
				return boxes, true, nil
			}
			size = binary.BigEndian.Uint64(b[8:16])
			hdr = 16
		case 0:
			size = uint64(len(b))
		}
		if size < uint64(hdr) {
			return boxes, false, errProbeCorrupt
		}
		box := probeBox{typ: string(b[4:8])}
		if size > uint64(len(b)) {
			box.body, box.cut = b[hdr:], true
			boxes = append(boxes, box)
			return boxes, true, nil
		}
		box.body = b[hdr:size]
		boxes = append(boxes, box)
		b = b[size:]
	}
	return boxes, false, nil
}

func probeFind(boxes []probeBox, typ string) (probeBox, bool) {
	for _, bx := range boxes {
		if bx.typ == typ {
			return bx, true
		}
	}
	return probeBox{}, false
}

// probeM4A walks ftyp then moov/trak/mdia/minf/stbl/stsd/mp4a/esds.
//
// moov beyond the window: files written without "faststart" carry moov after
// mdat, usually past 64 KiB. Then the audio object type cannot be read, and
// the probe answers supported only when ftyp names the "M4A " brand (the
// brand written by encoders for audio-only AAC files) and unsupported
// otherwise. The decoder-time check remains the last word for those files.
func probeM4A(b []byte, full bool) ProbeResult {
	boxes, cut, err := probeBoxList(b)
	if err != nil || len(boxes) == 0 || boxes[0].typ != "ftyp" || boxes[0].cut || len(boxes[0].body) < 8 {
		return probeCorrupt("m4a", "ftyp box invalid")
	}
	ftyp := boxes[0].body
	m4a := string(ftyp[0:4]) == "M4A "
	for i := 8; i+4 <= len(ftyp); i += 4 {
		m4a = m4a || string(ftyp[i:i+4]) == "M4A "
	}
	moov, found := probeFind(boxes, "moov")
	res, err := probeMoov(moov, found, cut || moov.cut)
	if errors.Is(err, errProbeShort) {
		if !full {
			return probeCorrupt("m4a", "file ends before the audio sample entry")
		}
		if m4a {
			return ProbeResult{Verdict: ProbeSupported, Format: "aac-lc", Detail: "moov beyond probe window, not verified"}
		}
		return probeUnsupported("mp4", "moov beyond probe window and brand is not M4A")
	}
	if err != nil {
		return probeCorrupt("m4a", "%v", err)
	}
	return res
}

func probeMoov(moov probeBox, found, cut bool) (ProbeResult, error) {
	if !found {
		return ProbeResult{}, errProbeShort
	}
	traks, tcut, err := probeBoxList(moov.body)
	if err != nil {
		return ProbeResult{}, err
	}
	var audio *ProbeResult
	for _, t := range traks {
		if t.typ != "trak" {
			continue
		}
		res, video, err := probeTrak(t)
		if err != nil {
			return ProbeResult{}, err
		}
		if video {
			return probeUnsupported("mp4", "file has a video track"), nil
		}
		if res != nil && (audio == nil || audio.Verdict == ProbeSupported) {
			audio = res
		}
	}
	if audio != nil {
		return *audio, nil
	}
	if cut || tcut {
		return ProbeResult{}, errProbeShort
	}
	return probeUnsupported("mp4", "no audio track"), nil
}

// probeTrak returns the verdict of an audio track (nil for other tracks).
func probeTrak(t probeBox) (res *ProbeResult, video bool, err error) {
	short := func(c bool) error {
		if c {
			return errProbeShort
		}
		return errProbeCorrupt
	}
	kids, cut, err := probeBoxList(t.body)
	if err != nil {
		return nil, false, err
	}
	mdia, ok := probeFind(kids, "mdia")
	if !ok {
		return nil, false, nil // no media box: not a track we can judge
	}
	mk, mcut, err := probeBoxList(mdia.body)
	if err != nil {
		return nil, false, err
	}
	if h, ok := probeFind(mk, "hdlr"); ok && len(h.body) >= 12 {
		switch string(h.body[8:12]) {
		case "vide":
			return nil, true, nil
		case "soun":
		default:
			return nil, false, nil
		}
	}
	minf, ok := probeFind(mk, "minf")
	if !ok {
		return nil, false, short(cut || mdia.cut || mcut)
	}
	ik, icut, err := probeBoxList(minf.body)
	if err != nil {
		return nil, false, err
	}
	stbl, ok := probeFind(ik, "stbl")
	if !ok {
		return nil, false, short(cut || mdia.cut || minf.cut || icut)
	}
	sk, scut, err := probeBoxList(stbl.body)
	if err != nil {
		return nil, false, err
	}
	stsd, ok := probeFind(sk, "stsd")
	if !ok {
		return nil, false, short(cut || stbl.cut || scut)
	}
	r, err := probeStsd(stsd)
	if err != nil {
		return nil, false, err
	}
	return &r, false, nil
}

func probeStsd(stsd probeBox) (ProbeResult, error) {
	if len(stsd.body) < 8 {
		return ProbeResult{}, errProbeShort
	}
	entries, ecut, err := probeBoxList(stsd.body[8:])
	if err != nil {
		return ProbeResult{}, err
	}
	if len(entries) == 0 {
		if ecut || stsd.cut {
			return ProbeResult{}, errProbeShort
		}
		return ProbeResult{}, errProbeCorrupt
	}
	e := entries[0]
	if e.typ != "mp4a" {
		return probeUnsupported(e.typ, "audio codec %q is not AAC", e.typ), nil
	}
	if len(e.body) < 28 {
		if e.cut {
			return ProbeResult{}, errProbeShort
		}
		return ProbeResult{}, errProbeCorrupt
	}
	off := 28
	switch binary.BigEndian.Uint16(e.body[8:10]) {
	case 0:
	case 1:
		off += 16
	default:
		return probeUnsupported("mp4a", "unsupported sound sample entry version"), nil
	}
	if len(e.body) < off {
		if e.cut {
			return ProbeResult{}, errProbeShort
		}
		return ProbeResult{}, errProbeCorrupt
	}
	kids, kcut, err := probeBoxList(e.body[off:])
	if err != nil {
		return ProbeResult{}, err
	}
	esds, ok := probeFind(kids, "esds")
	if !ok {
		if e.cut || kcut {
			return ProbeResult{}, errProbeShort
		}
		return ProbeResult{}, errProbeCorrupt
	}
	if esds.cut {
		return ProbeResult{}, errProbeShort
	}
	return probeESDS(esds.body)
}

// probeDescriptor reads one MPEG-4 descriptor header: tag and (1 to 4 byte) length.
func probeDescriptor(d []byte) (tag byte, body []byte, ok bool) {
	if len(d) < 2 {
		return 0, nil, false
	}
	tag = d[0]
	n, i := 0, 1
	for ; i < len(d) && i <= 4; i++ {
		n = n<<7 | int(d[i]&0x7F)
		if d[i]&0x80 == 0 {
			i++
			break
		}
	}
	if i > len(d) || n > len(d)-i {
		return tag, d[min(i, len(d)):], false
	}
	return tag, d[i : i+n], true
}

var probeAACRates = [13]uint32{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

func probeESDS(body []byte) (ProbeResult, error) {
	bad := errProbeCorrupt
	if len(body) < 4 {
		return ProbeResult{}, bad
	}
	tag, es, ok := probeDescriptor(body[4:])
	if !ok || tag != 0x03 || len(es) < 3 {
		return ProbeResult{}, bad
	}
	flags := es[2]
	es = es[3:]
	if flags&0x80 != 0 {
		if len(es) < 2 {
			return ProbeResult{}, bad
		}
		es = es[2:]
	}
	if flags&0x40 != 0 {
		if len(es) < 1 || len(es) < 1+int(es[0]) {
			return ProbeResult{}, bad
		}
		es = es[1+int(es[0]):]
	}
	if flags&0x20 != 0 {
		if len(es) < 2 {
			return ProbeResult{}, bad
		}
		es = es[2:]
	}
	tag, dc, ok := probeDescriptor(es)
	if !ok || tag != 0x04 || len(dc) < 13 {
		return ProbeResult{}, bad
	}
	if dc[0] != 0x40 && dc[0] != 0x67 { // MPEG-4 audio, or MPEG-2 AAC-LC
		return probeUnsupported("mp4a", "object type indication 0x%02X is not MPEG-4 audio", dc[0]), nil
	}
	tag, asc, ok := probeDescriptor(dc[13:])
	if !ok || tag != 0x05 || len(asc) < 2 {
		return ProbeResult{}, bad
	}
	// AudioSpecificConfig: 5 bits object type (31 escapes to 6 more),
	// 4 bits rate index (15 escapes to a 24-bit rate), 4 bits channel config.
	br := probeBitReader{b: asc}
	aot := br.bits(5)
	if aot == 31 {
		aot = 32 + br.bits(6)
	}
	idx := br.bits(4)
	var rate uint32
	if idx == 15 {
		rate = uint32(br.bits(24)) //nolint:gosec // 24-bit value
	} else if int(idx) < len(probeAACRates) {
		rate = probeAACRates[idx]
	} else {
		return ProbeResult{}, bad
	}
	ch := br.bits(4)
	if br.over {
		return ProbeResult{}, bad
	}
	// HE-AAC signalled implicitly (SBR hidden in an AAC-LC config) cannot be
	// seen from the header; explicit signalling is rejected: object type 5 or
	// 29, or the 0x2B7 sync extension with sbrPresentFlag 1 after an
	// object-type-2 config.
	if aot == 2 && (ch >= 1 && ch <= 2) {
		br.bits(1)           // frameLengthFlag
		if br.bits(1) == 1 { // dependsOnCoreCoder
			br.bits(14)
		}
		br.bits(1) // extensionFlag
		if !br.over && len(asc)*8-br.pos >= 11 && br.bits(11) == 0x2B7 {
			// Explicit backward-compatible extension (ISO 14496-3 1.6.6):
			// 5 bits extension object type, then for SBR (5) the
			// sbrPresentFlag. With flag 0 (ffmpeg's AAC encoder writes
			// 12 10 56 e5 00) the stream is plain AAC-LC.
			if len(asc)*8-br.pos < 6 {
				return ProbeResult{}, bad
			}
			ext := br.bits(5)
			if ext != 5 {
				return probeUnsupported("aac", "AAC extension object type %d", ext), nil
			}
			if br.bits(1) == 1 {
				// HE-AAC (with PS when a 0x548 extension follows); both
				// are outside the AAC-LC profile.
				return probeUnsupported("aac", "explicit HE-AAC (SBR extension)"), nil
			}
		}
	}
	switch {
	case aot != 2:
		return probeUnsupported("aac", "AAC object type %d is not AAC-LC", aot), nil
	case ch < 1 || ch > 2:
		return probeUnsupported("aac-lc", "channel configuration %d", ch), nil
	case !probeProfileRate(rate):
		return probeUnsupported("aac-lc", "sample rate %d Hz", rate), nil
	}
	return probeOK("aac-lc"), nil
}

type probeBitReader struct {
	b    []byte
	pos  int
	over bool
}

func (r *probeBitReader) bits(n int) uint {
	var v uint
	for range n {
		if r.pos/8 >= len(r.b) {
			r.over = true
			return 0
		}
		v = v<<1 | uint(r.b[r.pos/8]>>(7-r.pos%8)&1)
		r.pos++
	}
	return v
}
