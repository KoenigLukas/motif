// The bounded readers of the duration and picture scans: the one budgeted scan
// type with its ReadAt and the MP4 box header reader. Each scan passes its own
// byte limit (MaxDurationScanBytes, MaxPictureScanBytes).

package library

import (
	"encoding/binary"
	"errors"
	"io"
)

// budgetScan is one bounded scan of a file: reads past the file, at a negative
// offset or over the byte limit are refused. The duration scan runs with
// MaxDurationScanBytes, the picture scan with MaxPictureScanBytes.
type budgetScan struct {
	r      io.ReaderAt
	size   int64
	used   int64
	limit  int64
	blocks int // the picture scan's count of blocks, frames and boxes (next)
	err    error
}

// read fills p from off; false when it lies outside the file, over the
// budget or unreadable. A non-EOF read error is kept in err.
func (s *budgetScan) read(p []byte, off int64) bool {
	n := int64(len(p))
	if off < 0 || n > s.size || off > s.size-n || s.used+n > s.limit {
		return false
	}
	s.used += n
	got, err := s.r.ReadAt(p, off)
	if int64(got) == n {
		return true
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		s.err = err
	}
	return false
}

// mp4Box reads the box header at pos inside [pos, limit): the box type, its
// payload range and the next box position. The header is read in the 8+8 form:
// 8 bytes first, the 8-byte extended size only for a 64-bit box (size 1), so a
// plain box costs 8 bytes of the budget.
func (s *budgetScan) mp4Box(pos, limit int64) (typ string, payload, end int64, ok bool) {
	var h [16]byte
	if limit-pos < 8 || !s.read(h[:8], pos) {
		return "", 0, 0, false
	}
	size := int64(binary.BigEndian.Uint32(h[:4]))
	hdr := int64(8)
	switch size {
	case 0:
		size = limit - pos
	case 1:
		if limit-pos < 16 || !s.read(h[8:16], pos+8) {
			return "", 0, 0, false
		}
		u := binary.BigEndian.Uint64(h[8:16])
		if u > uint64(limit-pos) { //nolint:gosec // limit > pos, checked above
			return "", 0, 0, false
		}
		size, hdr = int64(u), 16 //nolint:gosec // u <= limit-pos, checked above
	}
	if size < hdr || size > limit-pos {
		return "", 0, 0, false
	}
	return string(h[4:8]), pos + hdr, pos + size, true
}
