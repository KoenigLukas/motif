package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"runtime/debug"

	"golang.org/x/image/draw"
	"golang.org/x/sync/semaphore"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Bounds of the small cover (ADR 0130, NFR-SEC-001). The pictures are
// untrusted: every size is computed from the headers before anything is
// decoded.
const (
	// SmallCoverSide is the shorter side of a small cover in pixels.
	SmallCoverSide = 512
	// ShrinkMinBytes is the size up to which a picture is never shrunk.
	ShrinkMinBytes = 100 << 10
	// maxDecodedBytes bounds the decoded pixels.
	maxDecodedBytes = 100 << 20
	// maxShrinkWork bounds everything one picture allocates: the decoded
	// pixels, what the decoder holds beside them (the coefficients of a
	// progressive JPEG take 4 bytes per sample), the scaler (32 bytes per
	// target column and source row) and the files. It is a sum, since nothing
	// makes the runtime collect one before the next is allocated.
	maxShrinkWork = 256 << 20
	// freeShrinkWork is the work above which the memory goes back to the
	// system before the next picture. An ordinary cover stays below it.
	freeShrinkWork = 128 << 20
	// maxJPEGScans bounds the scans of a JPEG. A few bytes make the decoder
	// visit every block once more; encoders write about ten.
	maxJPEGScans = 32
	// maxCopiedMeta bounds the Exif, ICC and colour data that is copied. A
	// picture with more is not shrunk, since it would look different without.
	maxCopiedMeta = 256 << 10

	smallCoverQuality = 85
)

var (
	exifHeader = []byte("Exif\x00\x00")
	iccHeader  = []byte("ICC_PROFILE\x00")
)

// shrinking is the memory that all pictures being shrunk may need together
// (ADR 0169), so that several small ones run at once and a large one runs
// alone.
var shrinking = semaphore.NewWeighted(maxShrinkWork)

// errKeepOriginal is why a decodable picture is not shrunk.
var errKeepOriginal = errors.New("the stored picture is served")

// ShrinkCover scales a JPEG or PNG down so that its shorter side is
// SmallCoverSide, in the same format and with the data that decides how a
// browser shows it. False means that the stored picture is to be served
// (ADR 0130 point 3); a picture that makes a decoder panic is one of them.
// Calls may run at once: one waits while the others need the memory. log may be
// nil (slog.Default).
func ShrinkCover(log *slog.Logger, data []byte) ([]byte, bool) {
	if len(data) <= ShrinkMinBytes || len(data) > MaxImageBytes {
		return nil, false
	}
	var (
		out  []byte
		work int64 // held of shrinking
	)
	defer func() { shrinking.Release(work) }()
	err := supervise.Recover(log, "cover shrinking", func() error {
		var err error
		switch ImageType(data) {
		case MediaJPEG:
			out, err = shrinkJPEG(data, &work)
		case MediaPNG:
			out, err = shrinkPNG(data, &work)
		default:
			err = errKeepOriginal
		}
		return err
	})
	if work > freeShrinkWork {
		debug.FreeOSMemory()
	}
	return out, err == nil
}

// joinSmaller joins the parts of a result, errKeepOriginal when it is not
// smaller than the stored picture.
func joinSmaller(stored []byte, parts ...[]byte) ([]byte, error) {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	if n >= len(stored) {
		return nil, errKeepOriginal
	}
	return bytes.Join(parts, nil), nil
}

// cappedBuffer ends the encoding once the result is no longer smaller than
// the stored picture.
type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) >= b.limit {
		return 0, errKeepOriginal
	}
	return b.Buffer.Write(p) //nolint:wrapcheck // never fails
}

// smallSize is the target size, false when the picture is small already.
func smallSize(w, h int) (image.Point, bool) {
	short := min(w, h)
	if short <= SmallCoverSide {
		return image.Point{}, false
	}
	scale := func(v int) int { return int((int64(v)*SmallCoverSide + int64(short)/2) / int64(short)) }
	return image.Pt(scale(w), scale(h)), true
}

// shrinkWork is the bytes that shrinking a picture of w by h allocates, false
// when it is over the bounds. pixel is the bytes per pixel of the decoded
// picture, extra what the decoder needs beside them. A float64 cannot
// overflow here: a side is below 2^31.
func shrinkWork(w, h int, pixel, extra float64, to image.Point, stored int) (int64, bool) {
	area := float64(w) * float64(h)
	if area*pixel > maxDecodedBytes {
		return 0, false
	}
	scaler := float64(to.X)*float64(h)*32 + float64(to.X)*float64(to.Y)*4
	files := 4 * float64(stored) // the stored picture, the encoder's growing buffer, the result
	work := area*(pixel+extra) + scaler + files
	if work > maxShrinkWork {
		return 0, false
	}
	return int64(work), true
}

// holdWork takes the memory of shrinkWork from shrinking and tells held how
// much, false when it is over the bounds.
func holdWork(held *int64, w, h int, pixel, extra float64, to image.Point, stored int) bool {
	work, fits := shrinkWork(w, h, pixel, extra, to, stored)
	if !fits {
		return false
	}
	// It waits for pictures that end on their own, so it needs no deadline.
	if err := shrinking.Acquire(context.Background(), work); err != nil {
		return false
	}
	*held = work
	return true
}

// scaleTo draws src at the size to: grey stays grey.
func scaleTo(src image.Image, to image.Point) image.Image {
	r := image.Rectangle{Max: to}
	var dst draw.Image
	switch src := src.(type) {
	case *image.YCbCr:
		return scaleYCbCr(src, to)
	case *image.Gray:
		return scaleGray(src, to)
	case *image.RGBA:
		if src.Opaque() {
			return scaleOpaque(src, to)
		}
		dst = image.NewRGBA(r)
	case *image.Gray16:
		dst = image.NewGray(r)
	default:
		dst = image.NewRGBA(r)
	}
	draw.CatmullRom.Scale(dst, r, src, src.Bounds(), draw.Src, nil)
	return dst
}

// ---------------------------------------------------------------------------
// JPEG

// jpegInfo is what the segments before the first scan say.
type jpegInfo struct {
	w, h        int
	progressive bool
	sampling    [][2]int // per component, horizontal and vertical
	meta        []byte   // the segments to copy: the first Exif, then ICC
	exif        int      // length of the Exif segment at the start of meta
	// end is where the picture ends: behind the first EOI after the first
	// scan. Only the bytes before it are decoded. 0: keep the original.
	end int
}

// readJPEGInfo walks the segments up to the first scan, as liberal as
// image/jpeg: bytes between segments are skipped. A segment that runs past
// the end stops the walk. Behind the first scan it does not follow the
// decoder but counts marker bytes wherever they stand (scanEnd), so the two
// cannot disagree.
func readJPEGInfo(data []byte) jpegInfo {
	var (
		info      jpegInfo
		exif, icc []byte
	)
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF || data[i+1] == 0xFF {
			i++
			continue
		}
		marker := data[i+1]
		if marker == 0 || marker >= 0xD0 && marker <= 0xD7 {
			i += 2
			continue
		}
		end := i + 2 + int(binary.BigEndian.Uint16(data[i+2:]))
		if marker == 0xDA {
			info.end = scanEnd(data, i)
			break
		}
		if marker == 0xD9 || end < i+4 || end > len(data) {
			break
		}
		// DecodeConfig may stop at the frame header, and these markers decide
		// whether the decoder converts to RGB in the end.
		if info.sampling != nil && (marker == 0xE0 || marker == 0xEE) {
			break
		}
		seg, body := data[i:end], data[i+4:end]
		switch {
		case marker <= 0xC2 && marker >= 0xC0 && info.sampling == nil && len(body) >= 6:
			info.h, info.w = int(binary.BigEndian.Uint16(body[1:])), int(binary.BigEndian.Uint16(body[3:]))
			info.progressive = marker == 0xC2
			for c := body[6:]; len(c) >= 3 && len(info.sampling) < int(body[5]); c = c[3:] {
				info.sampling = append(info.sampling, [2]int{int(c[1] >> 4), int(c[1] & 15)})
			}
		case marker == 0xE1 && exif == nil && bytes.HasPrefix(body, exifHeader):
			exif = seg
		case marker == 0xE2 && len(icc) <= maxCopiedMeta && bytes.HasPrefix(body, iccHeader):
			icc = append(icc, seg...)
		}
		i = end
	}
	info.meta, info.exif = append(bytes.Clone(exif), icc...), len(exif)
	return info
}

// scanEnd is the end of the picture whose first scan header is at first, or 0
// when the picture is not to be decoded: no EOI, more than maxJPEGScans scans,
// or an APP0 or APP14 behind the first scan, which can make the decoder
// convert to RGB. Every marker the decoder can act on is such a pair of
// bytes, so none is missed; a pair that is no marker only keeps the original.
func scanEnd(data []byte, first int) int {
	scans := 0
	for i := first; i+2 <= len(data); i++ {
		if data[i] != 0xFF {
			continue
		}
		switch data[i+1] {
		case 0xD9:
			return i + 2
		case 0xDA:
			if scans++; scans > maxJPEGScans {
				return 0
			}
		case 0xE0, 0xEE:
			return 0
		}
	}
	return 0
}

// samples is the number of samples per pixel over all components.
func (i jpegInfo) samples() float64 {
	maxH, maxV, sum := 1, 1, 0
	for _, s := range i.sampling {
		maxH, maxV = max(maxH, s[0]), max(maxV, s[1])
		sum += s[0] * s[1]
	}
	return float64(sum) / float64(maxH*maxV)
}

// planeBytes is the bytes per pixel of the planes image/jpeg decodes into:
// the samples, or full planes where it expands an unusual subsampling.
func (i jpegInfo) planeBytes() float64 {
	if len(i.sampling) != 3 {
		return 1
	}
	y, cb, cr := i.sampling[0], i.sampling[1], i.sampling[2]
	if cb != cr || cb[0] == 0 || cb[1] == 0 || y[0]%cb[0] != 0 || y[1]%cb[1] != 0 {
		return 3
	}
	switch [2]int{y[0] / cb[0], y[1] / cb[1]} {
	case [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1}, [2]int{2, 2}, [2]int{4, 1}, [2]int{4, 2}:
		return i.samples()
	}
	return 3
}

func shrinkJPEG(data []byte, work *int64) ([]byte, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err //nolint:wrapcheck // only its presence counts
	}
	info := readJPEGInfo(data)
	to, larger := smallSize(cfg.Width, cfg.Height)
	if !larger || cfg.ColorModel == color.CMYKModel || len(info.meta) > maxCopiedMeta ||
		info.end == 0 || info.w != cfg.Width || info.h != cfg.Height {
		return nil, errKeepOriginal
	}
	pixel, extra := info.planeBytes(), 0.0
	if info.progressive {
		extra = 4 * info.samples()
	}
	if cfg.ColorModel == color.RGBAModel { // RGB: the planes are converted
		pixel, extra = 4, extra+pixel
	}
	// The decoder's planes end at a whole block of the largest subsampling.
	w, h := (cfg.Width+31)&^31, (cfg.Height+31)&^31
	if !holdWork(work, w, h, pixel, extra, to, len(data)) {
		return nil, errKeepOriginal
	}
	src, err := jpeg.Decode(bytes.NewReader(data[:info.end]))
	if err != nil {
		return nil, err //nolint:wrapcheck // only its presence counts
	}
	enc := cappedBuffer{limit: len(data)}
	if err := jpeg.Encode(&enc, scaleTo(src, to), &jpeg.Options{Quality: smallCoverQuality}); err != nil {
		return nil, err //nolint:wrapcheck // only its presence counts
	}
	if info.exif > 0 {
		setExifSize(info.meta[4+len(exifHeader):info.exif], to)
	}
	soi, rest := enc.Bytes()[:2], enc.Bytes()[2:]
	return joinSmaller(data, soi, info.meta, rest)
}

// ---------------------------------------------------------------------------
// PNG

// pngInfo is what the chunks of a PNG say.
type pngInfo struct {
	depth, colour byte
	interlaced    bool
	transparent   bool // a tRNS chunk
	animated      bool // an acTL chunk
	copied        map[string][]byte
	size          int  // of the copied chunks
	valid         bool // one IHDR, as the first chunk
}

// pngCopied are the chunks that are copied, in the order written.
var pngCopied = []string{"cICP", "iCCP", "sRGB", "gAMA", "cHRM", "eXIf"}

// readPNGInfo walks the chunks, the ones after the pixels included, since
// eXIf may stand there. A chunk that runs past the end stops the walk. The
// decoder reads the same chunks, and only the first IHDR.
func readPNGInfo(data []byte) pngInfo {
	info := pngInfo{copied: map[string][]byte{}}
	for rest := data[len(pngMagic):]; len(rest) >= 12; {
		n := int64(binary.BigEndian.Uint32(rest))
		if n > int64(len(rest)-12) {
			break
		}
		typ, body := string(rest[4:8]), rest[8:8+n]
		rest = rest[12+n:]
		if (typ == "IHDR") == info.valid || typ == "IHDR" && n != 13 {
			info.valid = false
			return info
		}
		switch typ {
		case "IHDR":
			info.valid = true
			info.depth, info.colour, info.interlaced = body[8], body[9], body[12] != 0
		case "tRNS":
			info.transparent = true
		case "acTL":
			info.animated = true
		case "IEND":
			return info
		case "cICP", "iCCP", "sRGB", "gAMA", "cHRM", "eXIf":
			if _, twice := info.copied[typ]; !twice {
				info.copied[typ] = body
				info.size += int(n)
			}
		}
	}
	return info
}

// Colour types of a PNG header.
const (
	pngGrey      = 0
	pngPalette   = 3
	pngGreyAlpha = 4
)

// pixelBytes is the bytes per pixel of the type image/png decodes into. A
// grey picture with a transparent colour becomes NRGBA, which DecodeConfig
// does not tell.
func (i pngInfo) pixelBytes() float64 {
	n := 4.0
	if i.colour == pngPalette || i.colour == pngGrey && !i.transparent {
		n = 1
	}
	if i.depth == 16 {
		n *= 2
	}
	return n
}

func shrinkPNG(data []byte, work *int64) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err //nolint:wrapcheck // only its presence counts
	}
	info := readPNGInfo(data)
	to, larger := smallSize(cfg.Width, cfg.Height)
	if !larger || !info.valid || info.animated || info.size > maxCopiedMeta {
		return nil, errKeepOriginal
	}
	// Grey with transparency is written as RGBA, which a grey ICC profile
	// does not fit.
	if _, icc := info.copied["iCCP"]; icc && (info.colour == pngGreyAlpha || info.colour == pngGrey && info.transparent) {
		return nil, errKeepOriginal
	}
	pixel, extra := info.pixelBytes(), 0.0
	if info.interlaced {
		extra = pixel // the passes are decoded into pictures of their own
	}
	if !holdWork(work, cfg.Width, cfg.Height, pixel, extra, to, len(data)) {
		return nil, errKeepOriginal
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err //nolint:wrapcheck // only its presence counts
	}
	enc := cappedBuffer{limit: len(data)}
	if err := png.Encode(&enc, scaleTo(src, to)); err != nil {
		return nil, err //nolint:wrapcheck // only its presence counts
	}
	var meta []byte
	for _, typ := range pngCopied {
		body, ok := info.copied[typ]
		if !ok {
			continue
		}
		if typ == "eXIf" {
			body = bytes.Clone(body)
			setExifSize(body, to)
		}
		meta = appendPNGChunk(meta, typ, body)
	}
	const head = 8 + 12 + 13 // the signature and IHDR
	return joinSmaller(data, enc.Bytes()[:head], meta, enc.Bytes()[head:])
}

func appendPNGChunk(b []byte, typ string, body []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(body))) //nolint:gosec // at most maxCopiedMeta
	start := len(b)
	b = append(append(b, typ...), body...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[start:]))
}

// ---------------------------------------------------------------------------
// Exif

// Tags and the type SHORT of an Exif directory.
const (
	exifSubIFD = 0x8769
	exifPixelX = 0xA002
	exifPixelY = 0xA003
	exifShort  = 3
)

// setExifSize writes the new size into PixelXDimension and PixelYDimension
// of the TIFF data of an Exif block, in place. Browsers show a picture at
// that size instead of its own when it equals the picture's size at the
// stored resolution (size * 72 / dpi). With the picture's own size written,
// both answers are the same whatever the resolution says, so the resolution
// stays. A missing entry needs nothing: browsers then use the picture's own
// size. Malformed data is left as it is.
func setExifSize(tiff []byte, to image.Point) {
	if len(tiff) < 8 {
		return
	}
	var order binary.ByteOrder = binary.BigEndian
	if tiff[0] == 'I' {
		order = binary.LittleEndian
	}
	var sub []uint32
	directory := func(off uint32, root bool) {
		if int64(off)+2 > int64(len(tiff)) {
			return
		}
		entries := tiff[off+2:]
		for n := order.Uint16(tiff[off:]); n > 0 && len(entries) >= 12; n-- {
			e := entries[:12]
			entries = entries[12:]
			size := to.X
			switch order.Uint16(e) {
			case exifSubIFD:
				if root && len(sub) < 4 {
					sub = append(sub, order.Uint32(e[8:]))
				}
				continue
			case exifPixelX:
			case exifPixelY:
				size = to.Y
			default:
				continue
			}
			order.PutUint16(e[2:], exifShort)
			order.PutUint32(e[4:], 1)
			order.PutUint32(e[8:], 0)
			order.PutUint16(e[8:], uint16(size)) //nolint:gosec // maxShrinkWork keeps a side below 65536
		}
	}
	directory(order.Uint32(tiff[4:]), true)
	for _, off := range sub {
		directory(off, false)
	}
}
