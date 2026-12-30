package library

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Limits of the embedded-picture locator (ADR 0064 point 3, NFR-SEC-001).
// Nothing a file declares sizes an allocation: every buffer is fixed.
const (
	// MaxPictureScanBytes is the most the locator reads from one file to
	// find a picture, headers and the picture's magic bytes together.
	MaxPictureScanBytes = 1 << 20
	// maxPictureBlocks bounds FLAC metadata blocks, ID3 frames and MP4
	// boxes visited in one file.
	maxPictureBlocks = 4096
	// id3FrameHead is how much of an APIC frame is read to find its
	// MIME type, picture type and description.
	id3FrameHead = 4096
)

// Picture is where the embedded cover lies in an audio file.
type Picture struct {
	// Offset and Length delimit the picture's bytes in the file.
	Offset, Length int64
	// MediaType is MediaJPEG or MediaPNG, decided by the picture's own
	// magic bytes, never by the MIME type declared in the tag.
	MediaType string
}

// EmbeddedPicture locates the embedded picture of the file at rel, opened
// through the root (FR-AUDIO-021). "No picture" (absent, malformed or not
// a supported format) is false with a nil error; the error is only for the
// causes of OpenFile, and ErrUnavailable for a failing share.
func (r *Root) EmbeddedPicture(ctx context.Context, rel string) (Picture, bool, error) {
	f, err := r.OpenFile(ctx, rel)
	if err != nil {
		return Picture{}, false, err
	}
	defer f.Close()
	return r.PictureIn(ctx, f)
}

// PictureIn is EmbeddedPicture for a file that OpenFile opened.
func (r *Root) PictureIn(ctx context.Context, f *os.File) (Picture, bool, error) {
	var (
		pic Picture
		ok  bool
	)
	err := r.Do(ctx, func() error {
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		var rerr error
		pic, ok, rerr = locatePicture(f, fi.Size())
		return rerr
	})
	if err != nil {
		if perr := pictureError(ctx, err); perr != nil {
			return Picture{}, false, perr
		}
		return Picture{}, false, nil
	}
	return pic, ok, nil
}

// pictureError maps the error of a picture scan: the end of ctx is returned
// as it is (a caller that stores the result must not take it for "no
// picture"), a failing share is ErrUnavailable and any other read error is
// returned too, so nothing is remembered after it. A panic of the parser on a
// malformed file is nil, meaning "no picture".
func pictureError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case IsShareError(err):
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	case errors.Is(err, supervise.ErrPanicked):
		return nil
	}
	return err
}

// LocatePicture finds the embedded cover of the audio file of size bytes
// read through r: FLAC, ID3v2.3 or ID3v2.4 (MP3 and others) and M4A. It
// prefers the front cover (picture type 3), else the first picture. Only
// JPEG and PNG count, decided by magic bytes. Every malformed input is
// "no picture".
func LocatePicture(r io.ReaderAt, size int64) (Picture, bool) {
	p, ok, _ := locatePicture(r, size)
	return p, ok
}

// locatePicture is LocatePicture, also returning the first read error that
// was not just the end of the data.
func locatePicture(r io.ReaderAt, size int64) (Picture, bool, error) {
	s := &budgetScan{r: r, size: size, limit: MaxPictureScanBytes}
	p, ok := s.picture()
	if s.err != nil {
		return Picture{}, false, s.err
	}
	return p, ok, nil
}

// picture finds the picture by the file's first bytes.
func (s *budgetScan) picture() (Picture, bool) {
	var head [8]byte
	if !s.read(head[:4], 0) {
		return Picture{}, false
	}
	switch {
	case string(head[:4]) == "fLaC":
		return s.flac(4)
	case string(head[:3]) == "ID3":
		return s.id3OrFLAC()
	case s.read(head[4:8], 4) && string(head[4:8]) == "ftyp":
		return s.mp4()
	}
	return Picture{}, false
}

// next counts one visited block; false when the limit is reached.
func (s *budgetScan) next() bool {
	s.blocks++
	return s.blocks <= maxPictureBlocks
}

// image checks that [off, off+length) is inside the file, at most
// MaxImageBytes, and starts with JPEG or PNG magic bytes.
func (s *budgetScan) image(off, length int64) (Picture, bool) {
	if length <= 0 || length > MaxImageBytes || off < 0 || off > s.size || length > s.size-off {
		return Picture{}, false
	}
	var magic [8]byte
	m := magic[:min(int64(len(magic)), length)]
	if !s.read(m, off) {
		return Picture{}, false
	}
	mt := ImageType(m)
	if mt == "" {
		return Picture{}, false
	}
	return Picture{Offset: off, Length: length, MediaType: mt}, true
}

// pick keeps the first valid picture and returns true at a front cover.
func pick(best *Picture, have *bool, p Picture, ptype uint32) bool {
	if ptype == 3 {
		*best, *have = p, true
		return true
	}
	if !*have {
		*best, *have = p, true
	}
	return false
}

// flacBlocks walks the metadata blocks that start at pos, after "fLaC", and
// calls visit with each block's type and data range [start, end) until visit
// returns true. A block that ends past limit is not visited and ends the walk.
func (s *budgetScan) flacBlocks(pos, limit int64, visit func(typ byte, start, end int64) bool) {
	for s.next() {
		var h [4]byte
		if !s.read(h[:], pos) {
			return
		}
		last := h[0]&0x80 != 0
		length := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		start := pos + 4
		end := start + length
		if end > limit || visit(h[0]&0x7f, start, end) || last {
			return
		}
		pos = end
	}
}

// flac scans the metadata blocks that start at pos, after "fLaC".
func (s *budgetScan) flac(pos int64) (Picture, bool) {
	var best Picture
	var have bool
	s.flacBlocks(pos, s.size, func(typ byte, start, end int64) bool {
		if typ != 6 {
			return false
		}
		p, ptype, ok := s.flacPicture(start, end)
		return ok && pick(&best, &have, p, ptype)
	})
	return best, have
}

// flacPicture parses the PICTURE block in [start, end).
func (s *budgetScan) flacPicture(start, end int64) (Picture, uint32, bool) {
	var b [8]byte
	if !s.read(b[:], start) {
		return Picture{}, 0, false
	}
	ptype := binary.BigEndian.Uint32(b[:4])
	pos := start + 8 + int64(binary.BigEndian.Uint32(b[4:])) // after the MIME type
	if !s.read(b[:4], pos) {
		return Picture{}, 0, false
	}
	pos += 4 + int64(binary.BigEndian.Uint32(b[:4])) + 16 // after the description and dimensions
	if !s.read(b[:4], pos) {
		return Picture{}, 0, false
	}
	n := int64(binary.BigEndian.Uint32(b[:4]))
	pos += 4
	if pos > end || n > end-pos {
		return Picture{}, 0, false
	}
	p, ok := s.image(pos, n)
	return p, ptype, ok
}

func syncsafe(b []byte) (int64, bool) {
	var v int64
	for _, c := range b {
		if c&0x80 != 0 {
			return 0, false
		}
		v = v<<7 | int64(c)
	}
	return v, true
}

// id3OrFLAC handles a file that starts with an ID3v2 tag: a FLAC stream after
// the tag has its PICTURE block preferred, else the tag's own APIC counts.
func (s *budgetScan) id3OrFLAC() (Picture, bool) {
	if after, ok := s.flacAfterID3(); ok {
		if p, ok := s.flac(after); ok {
			return p, true
		}
	}
	return s.id3()
}

// flacAfterID3 returns where the metadata blocks of a FLAC stream start
// (after its "fLaC") when one follows the ID3v2 tag at the start of the file.
func (s *budgetScan) flacAfterID3() (int64, bool) {
	var h [10]byte
	if !s.read(h[:], 0) || h[3] < 2 || h[3] > 4 {
		return 0, false
	}
	n, ok := syncsafe(h[6:10])
	if !ok {
		return 0, false
	}
	after := 10 + n
	if h[5]&0x10 != 0 { // footer
		after += 10
	}
	var m [4]byte
	if !s.read(m[:], after) || string(m[:]) != "fLaC" {
		return 0, false
	}
	return after + 4, true
}

// id3FrameID reports whether b is a valid ID3v2.3/2.4 frame ID.
func id3FrameID(b []byte) bool {
	for _, c := range b {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return len(b) == 4
}

// Ranks of where an ID3v2.4 frame ends (id3FrameEndRank).
const (
	id3EndNone    = 0
	id3EndNextID  = 1 // a valid frame ID follows
	id3EndTagEnd  = 2 // the exact tag end, or padding of zeros
	id3PadMaxScan = 4096
)

// id3FrameEndRank ranks pos, the end of a frame: the exact tag end or padding
// (one zero byte is not enough, image data holds zeros) beats a following
// frame ID (image data or text can look like one), which beats nothing.
// Padding is checked for up to id3PadMaxScan zero bytes through a fixed buffer.
func (s *budgetScan) id3FrameEndRank(pos, end int64) int {
	if pos == end {
		return id3EndTagEnd
	}
	if pos > end {
		return id3EndNone
	}
	var b [4]byte
	if !s.read(b[:1], pos) {
		return id3EndNone
	}
	if b[0] == 0 {
		var z [256]byte
		n := min(end-pos, id3PadMaxScan)
		for off := int64(0); off < n; {
			c := min(n-off, int64(len(z)))
			if !s.read(z[:c], pos+off) {
				return id3EndNone
			}
			for _, v := range z[:c] {
				if v != 0 {
					return id3EndNone
				}
			}
			off += c
		}
		return id3EndTagEnd
	}
	if end-pos >= 10 {
		var h [10]byte
		// A frame header: valid ID, no reserved flag bits, a size that fits the tag.
		if s.read(h[:], pos) && id3FrameID(h[:4]) && h[8]&0x8F == 0 && h[9]&0xB0 == 0 {
			room := end - pos - 10
			ss, ok := syncsafe(h[4:8])
			if (ok && ss <= room) || int64(binary.BigEndian.Uint32(h[4:8])) <= room {
				return id3EndNextID
			}
		}
	}
	return id3EndNone
}

// id3v24Size reads the size of a v2.4 frame whose data starts at start.
// Frame sizes are synchsafe, but old iTunes wrote plain 32-bit sizes: when
// both readings are ranked by where the frame would end (id3FrameEndRank) and
// the plain one is used only when it ends strictly better; a tie keeps the
// synchsafe one.
func (s *budgetScan) id3v24Size(raw []byte, start, end int64) (int64, bool) {
	ss, ok := syncsafe(raw)
	rank := id3EndNone
	if ok {
		rank = s.id3FrameEndRank(start+ss, end)
		if rank == id3EndTagEnd {
			return ss, true
		}
	}
	plain := int64(binary.BigEndian.Uint32(raw))
	if plain <= end-start && s.id3FrameEndRank(start+plain, end) > rank {
		return plain, true
	}
	return ss, ok
}

func (s *budgetScan) id3() (Picture, bool) {
	var best Picture
	var have bool
	s.id3Frames(s.size, func(id string, _ byte, start, n int64) bool {
		if id != "APIC" {
			return false
		}
		p, ptype, ok := s.apic(start, n)
		return ok && pick(&best, &have, p, uint32(ptype))
	})
	return best, have
}

// id3Frames walks the frames of the ID3v2.3 or ID3v2.4 tag at the start of
// the file and calls visit with each usable frame's ID, the tag version and
// the frame data range (id3FrameData) until visit returns true. A tag with
// tag-level unsynchronisation, or one that ends past limit, is not walked.
// With a limit past the file, frames are walked as far as they lie in it.
func (s *budgetScan) id3Frames(limit int64, visit func(id string, ver byte, start, n int64) bool) {
	var h [10]byte
	if !s.read(h[:], 0) {
		return
	}
	ver, flags := h[3], h[5]
	if (ver != 3 && ver != 4) || flags&0x80 != 0 { // tag-level unsynchronisation
		return
	}
	tagSize, ok := syncsafe(h[6:10])
	if !ok {
		return
	}
	end := 10 + tagSize
	if end > limit { // truncated or lying tag
		return
	}
	pos := int64(10)
	if flags&0x40 != 0 { // extended header
		var e [4]byte
		if !s.read(e[:], pos) {
			return
		}
		if ver == 4 {
			n, ok := syncsafe(e[:])
			if !ok || n < 6 {
				return
			}
			pos += n
		} else {
			pos += 4 + int64(binary.BigEndian.Uint32(e[:]))
		}
	}
	for s.next() && pos+10 <= end {
		var f [10]byte
		if !s.read(f[:], pos) || f[0] == 0 {
			return
		}
		var n int64
		start := pos + 10
		if ver == 4 {
			if n, ok = s.id3v24Size(f[4:8], start, end); !ok {
				return
			}
		} else {
			n = int64(binary.BigEndian.Uint32(f[4:8]))
		}
		if n > end-start {
			return
		}
		pos = start + n
		if ds, dn, usable := id3FrameData(ver, f[9], start, n); usable && visit(string(f[:4]), ver, ds, dn) {
			return
		}
	}
}

// id3FrameData applies the frame flags: the data range, or false for a
// frame that is compressed, encrypted or unsynchronised.
func id3FrameData(ver, f1 byte, start, n int64) (int64, int64, bool) {
	if ver == 3 {
		if f1&0xC0 != 0 { // compression, encryption
			return 0, 0, false
		}
		if f1&0x20 != 0 { // group identity byte
			start, n = start+1, n-1
		}
	} else {
		if f1&0x0E != 0 { // compression, encryption, unsynchronisation
			return 0, 0, false
		}
		if f1&0x40 != 0 { // group identity byte
			start, n = start+1, n-1
		}
		if f1&0x01 != 0 { // data length indicator
			start, n = start+4, n-4
		}
	}
	return start, n, n > 0
}

// apic parses the APIC frame data in [start, start+n).
func (s *budgetScan) apic(start, n int64) (Picture, byte, bool) {
	var buf [id3FrameHead]byte
	head := buf[:min(int64(len(buf)), n)]
	if !s.read(head, start) || len(head) < 4 {
		return Picture{}, 0, false
	}
	enc := head[0]
	if enc > 3 {
		return Picture{}, 0, false
	}
	i := 1
	for i < len(head) && head[i] != 0 { // MIME type, ISO-8859-1
		i++
	}
	if i+2 > len(head) {
		return Picture{}, 0, false
	}
	i++ // the NUL
	ptype := head[i]
	i++
	// The description ends with one NUL, or an aligned double NUL in UTF-16.
	if enc == 1 || enc == 2 {
		for {
			if i+2 > len(head) {
				return Picture{}, 0, false
			}
			if head[i] == 0 && head[i+1] == 0 {
				i += 2
				break
			}
			i += 2
		}
	} else {
		for i < len(head) && head[i] != 0 {
			i++
		}
		if i >= len(head) {
			return Picture{}, 0, false
		}
		i++
	}
	p, ok := s.image(start+int64(i), n-int64(i))
	return p, ptype, ok
}

// mp4Find returns the payload range of the first child of type want in
// [start, limit).
func (s *budgetScan) mp4Find(start, limit int64, want string) (int64, int64, bool) {
	for pos := start; s.next(); {
		typ, payload, end, ok := s.mp4Box(pos, limit)
		if !ok {
			return 0, 0, false
		}
		if typ == want {
			return payload, end, true
		}
		pos = end
	}
	return 0, 0, false
}

func (s *budgetScan) mp4() (Picture, bool) {
	var p Picture
	ok := s.mp4Ilst(s.size, func(start, end int64) bool {
		var found bool
		if start, end, found = s.mp4Find(start, end, "covr"); !found {
			return false
		}
		p, found = s.mp4Cover(start, end)
		return found
	})
	return p, ok
}

// mp4Ilst calls visit with the payload range of the ilst box under
// moov/udta/meta, and then under moov/meta, inside [0, limit) until visit
// returns true; it reports whether visit did. With a limit past the file,
// boxes are walked as far as they lie in it.
func (s *budgetScan) mp4Ilst(limit int64, visit func(start, end int64) bool) bool {
	ms, me, ok := s.mp4Find(0, limit, "moov")
	if !ok {
		return false
	}
	// The usual place is moov/udta/meta; some writers put meta directly in moov.
	for _, viaUdta := range []bool{true, false} {
		start, end := ms, me
		if viaUdta {
			if start, end, ok = s.mp4Find(start, end, "udta"); !ok {
				continue
			}
		}
		if start, end, ok = s.mp4MetaIlst(start, end); ok && visit(start, end) {
			return true
		}
	}
	return false
}

// mp4MetaIlst finds the ilst box under the meta box inside [start, end).
func (s *budgetScan) mp4MetaIlst(start, end int64) (int64, int64, bool) {
	start, end, ok := s.mp4Find(start, end, "meta")
	if !ok {
		return 0, 0, false
	}
	// ISO meta is a full box (4 bytes version and flags first); the QuickTime
	// one is not, and its first child's size and type follow at once.
	var h [8]byte
	if !s.read(h[:], start) || !looksLikeBox(h[:], end-start) {
		start += 4
	}
	return s.mp4Find(start, end, "ilst")
}

// mp4Cover finds the first JPEG or PNG data box in the covr payload [start, end).
func (s *budgetScan) mp4Cover(start, end int64) (Picture, bool) {
	for pos := start; s.next(); {
		typ, payload, next, ok := s.mp4Box(pos, end)
		if !ok {
			break
		}
		pos = next
		if typ != "data" || next-payload <= 8 {
			continue
		}
		// 4 bytes type indicator, 4 bytes locale, then the picture.
		if p, ok := s.image(payload+8, next-payload-8); ok {
			return p, true
		}
	}
	return Picture{}, false
}

// looksLikeBox reports whether h (8 bytes) is a box header inside avail
// bytes: a size of at least 8 within them and a printable four-character type.
func looksLikeBox(h []byte, avail int64) bool {
	size := int64(binary.BigEndian.Uint32(h[:4]))
	if size < 8 || size > avail {
		return false
	}
	for _, c := range h[4:8] {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}
