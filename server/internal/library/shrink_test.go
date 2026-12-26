package library

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"log/slog"
	"math/rand/v2"
	"runtime"
	"testing"
)

// noise fills m with noise, so that its file is over ShrinkMinBytes.
func noise[M draw.Image](m M, alpha func(x int) uint8) M {
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // test picture
	b := m.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			v := rnd.Uint32()
			m.Set(x, y, color.NRGBA{R: uint8(v), G: uint8(v >> 8), B: uint8(v >> 16), A: alpha(x)}) //nolint:gosec // noise
		}
	}
	return m
}

func solid(int) uint8 { return 255 }

func encodeJPEG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// encodeLowJPEG is a picture that quality 85 makes larger, not smaller.
func encodeLowJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, noise(image.NewRGBA(image.Rect(0, 0, 520, 520)), solid), &jpeg.Options{Quality: 5}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodePNG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegSegment(marker byte, body []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xFF, marker}, uint16(len(body)+2)), body...) //nolint:gosec // test builder
}

// insertAt is data with more put in at off.
func insertAt(data []byte, off int, more ...[]byte) []byte {
	return bytes.Join([][]byte{data[:off], bytes.Join(more, nil), data[off:]}, nil)
}

// exifTIFF is an Exif block of orientation 6 whose directory at 38 holds a
// pixel size of w by h (one SHORT, one LONG).
func exifTIFF(order binary.AppendByteOrder, w, h int) []byte {
	b := []byte("MM")
	if order.AppendUint16(nil, 1)[0] == 1 {
		b = []byte("II")
	}
	entry := func(tag, typ uint16, value int) {
		b = order.AppendUint32(order.AppendUint16(order.AppendUint16(b, tag), typ), 1)
		if typ == exifShort {
			b = order.AppendUint16(order.AppendUint16(b, uint16(value)), 0) //nolint:gosec // test builder
		} else {
			b = order.AppendUint32(b, uint32(value)) //nolint:gosec // test builder
		}
	}
	b = order.AppendUint16(order.AppendUint32(order.AppendUint16(b, 42), 8), 2)
	entry(0x0112, exifShort, 6)
	entry(exifSubIFD, 4, 38)
	b = order.AppendUint16(order.AppendUint32(b, 0), 2)
	entry(exifPixelX, exifShort, w)
	entry(exifPixelY, 4, h)
	return order.AppendUint32(b, 0)
}

// shortSize rewrites the LONG pixel height of exifTIFF as ShrinkCover does.
func shortSize(b []byte, order binary.ByteOrder, h int) []byte {
	const entry = 38 + 2 + 12
	order.PutUint16(b[entry+2:], exifShort)
	order.PutUint32(b[entry+8:], 0)
	order.PutUint16(b[entry+8:], uint16(h)) //nolint:gosec // test builder
	return b
}

// cmykJPEG is a decodable four-component JPEG: the scan of a grey one, once
// per component.
func cmykJPEG(t *testing.T) []byte {
	t.Helper()
	grey := encodeJPEG(t, noise(image.NewGray(image.Rect(0, 0, 600, 600)), solid))
	sof := bytes.Index(grey, []byte{0xFF, 0xC0})
	sos := bytes.Index(grey, []byte{0xFF, 0xDA})
	size := grey[sof+4 : sof+9]
	frame := append(bytes.Clone(size), 4, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0, 4, 0x11, 0)
	out := bytes.Join([][]byte{grey[:2], jpegSegment(0xEE, append([]byte("Adobe"), 0, 100, 0, 0, 0, 0, 0)),
		grey[2:sof], jpegSegment(0xC0, frame), grey[sof+13 : sos]}, nil)
	for id := range byte(4) {
		scan := bytes.Clone(grey[sos : len(grey)-2])
		scan[5] = id + 1
		out = append(out, scan...)
	}
	return append(out, 0xFF, 0xD9)
}

// Verifies: FR-AUDIO-021 (a small cover has a shorter side of 512 pixels,
// the same format and what decides how it is shown; every picture that
// cannot or need not be shrunk is served as stored), NFR-SEC-001
func TestShrinkCover(t *testing.T) {
	photo := encodeJPEG(t, noise(image.NewRGBA(image.Rect(0, 0, 1000, 800)), solid))
	icc := jpegSegment(0xE2, append(bytes.Clone(iccHeader), 1, 1, 'i', 'c', 'c'))
	exif := func(w, h int) []byte {
		return jpegSegment(0xE1, append(bytes.Clone(exifHeader), exifTIFF(binary.LittleEndian, w, h)...))
	}
	wantExif := exif(640, 0)
	shortSize(wantExif[4+len(exifHeader):], binary.LittleEndian, 512)

	const pngHead = 33
	seeThrough := encodePNG(t, noise(image.NewNRGBA(image.Rect(0, 0, 600, 900)), func(x int) uint8 { return uint8(255 * (x / 300)) })) //nolint:gosec // 0 or 255
	iccp := appendPNGChunk(nil, "iCCP", []byte("p\x00\x00zlib"))
	gama := appendPNGChunk(nil, "gAMA", []byte{0, 0, 0xB1, 0x8F})
	wantPNGExif := appendPNGChunk(nil, "eXIf", shortSize(exifTIFF(binary.BigEndian, 512, 0), binary.BigEndian, 768))
	grey := noise(image.NewGray(image.Rect(0, 0, 700, 700)), solid)
	cmyk := cmykJPEG(t)
	if m, err := jpeg.Decode(bytes.NewReader(cmyk)); err != nil || m.ColorModel() != color.CMYKModel {
		t.Fatalf("the CMYK fixture does not decode: %v", err)
	}
	large := make([]byte, 60000)
	manyICC := bytes.Repeat(jpegSegment(0xE2, append(bytes.Clone(iccHeader), large...)), 5)

	for _, c := range []struct {
		name string
		data []byte
		want image.Point // zero: the stored picture
		has  [][]byte    // in this order in the result
		is   func(image.Image) bool
	}{
		{name: "JPEG", data: photo, want: image.Pt(640, 512)},
		{name: "JPEG with Exif and ICC", data: insertAt(photo, 2, exif(1000, 800), icc), want: image.Pt(640, 512), has: [][]byte{wantExif, icc}},
		{name: "JPEG with a cut Exif directory", data: insertAt(photo, 2, jpegSegment(0xE1, []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\xFF\xFF\x69"))), want: image.Pt(640, 512)},
		{name: "grey JPEG", data: encodeJPEG(t, grey), want: image.Pt(512, 512), is: func(m image.Image) bool { return m.ColorModel() == color.GrayModel }},
		{name: "transparent PNG", data: insertAt(seeThrough, pngHead, gama, iccp, appendPNGChunk(nil, "eXIf", exifTIFF(binary.BigEndian, 600, 900))), want: image.Pt(512, 768),
			has: [][]byte{iccp, gama, wantPNGExif},
			is: func(m image.Image) bool {
				_, _, _, left := m.At(10, 10).RGBA()
				_, _, _, right := m.At(500, 10).RGBA()
				return left == 0 && right == 0xffff
			}},
		{name: "grey PNG", data: encodePNG(t, grey), want: image.Pt(512, 512), is: func(m image.Image) bool { return m.ColorModel() == color.GrayModel }},
		{name: "CMYK JPEG", data: cmyk},
		{name: "animated PNG", data: insertAt(seeThrough, pngHead, appendPNGChunk(nil, "acTL", make([]byte, 8)))},
		{name: "transparent grey PNG with a profile", data: insertAt(encodePNG(t, grey), pngHead, iccp, appendPNGChunk(nil, "tRNS", []byte{0, 1}))},
		{name: "more metadata than is copied", data: insertAt(photo, 2, manyICC)},
		{name: "cut JPEG", data: photo[:len(photo)/2]},
		{name: "JPEG with a second picture behind it", data: append(bytes.Clone(photo), bytes.Repeat(photo[:200], maxJPEGScans)...), want: image.Pt(640, 512)},
		{name: "corrupt PNG", data: append(bytes.Clone(seeThrough[:len(seeThrough)/2]), large...)},
		{name: "no picture", data: make([]byte, 2*ShrinkMinBytes)},
		{name: "shorter side small already", data: encodeJPEG(t, noise(image.NewRGBA(image.Rect(0, 0, 1200, 512)), solid))},
		{name: "small file", data: encodePNG(t, image.NewGray(image.Rect(0, 0, 2000, 2000)))},
		{name: "result not smaller", data: insertAt(encodeLowJPEG(t), 2, manyICC[:len(manyICC)/5*2])},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := ShrinkCover(slog.New(slog.DiscardHandler), c.data)
			if ok != (c.want != image.Point{}) {
				t.Fatalf("shrunk = %v", ok)
			}
			if !ok {
				return
			}
			m, format, err := image.Decode(bytes.NewReader(got))
			if err != nil || "image/"+format != ImageType(c.data) || m.Bounds().Size() != c.want || len(got) >= len(c.data) {
				t.Fatalf("result = %s %v, %d of %d bytes, %v; want %v", format, m.Bounds(), len(got), len(c.data), err, c.want)
			}
			if c.is != nil && !c.is(m) {
				t.Errorf("pixels are not kept: %T", m)
			}
			rest := got
			for i, part := range c.has {
				at := bytes.Index(rest, part)
				if at < 0 {
					t.Fatalf("part %d is missing or out of order", i)
				}
				rest = rest[at+len(part):]
			}
		})
	}
}

// Verifies: NFR-SEC-001 (a picture whose header announces more memory than
// allowed is refused before it is decoded), FR-AUDIO-021
func TestShrinkCoverRefusesByHeader(t *testing.T) {
	photo := encodeJPEG(t, noise(image.NewRGBA(image.Rect(0, 0, 800, 800)), solid))
	sized := func(sof byte, w, h uint16) []byte {
		b := bytes.Clone(photo)
		at := bytes.Index(b, []byte{0xFF, 0xC0})
		b[at+1] = sof
		binary.BigEndian.PutUint16(b[at+5:], h)
		binary.BigEndian.PutUint16(b[at+7:], w)
		if sof == 0xC2 { // a first progressive scan holds the DC values only
			b[bytes.Index(b, []byte{0xFF, 0xDA})+12] = 0
		}
		return b
	}
	pngOf := func(w, h uint32, depth, colour, interlace byte, more ...[]byte) []byte {
		head := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
		b := appendPNGChunk(bytes.Clone(pngMagic), "IHDR", append(head, depth, colour, 0, 0, interlace))
		b = append(b, bytes.Join(more, nil)...)
		// An empty zlib stream header: the decoder allocates, then fails.
		return appendPNGChunk(b, "IDAT", append([]byte{0x78, 0x9C}, make([]byte, 2*ShrinkMinBytes)...))
	}
	// The scan of a grey JPEG once more: the decoder decodes it again.
	grey := encodeJPEG(t, image.NewGray(image.Rect(0, 0, 1600, 1600)))
	scan := grey[bytes.Index(grey, []byte{0xFF, 0xDA}) : len(grey)-2]
	adobe := jpegSegment(0xEE, append([]byte("Adobe"), 0, 100, 0, 0, 0, 0, 0))
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"JPEG of many scans", insertAt(grey, len(grey)-2, bytes.Repeat(scan, maxJPEGScans))},
		{"RGB told after the scan", insertAt(photo, len(photo)-2, adobe)},
		{"RGB told after the frame header", insertAt(photo, bytes.Index(photo, []byte{0xFF, 0xDA}), adobe)},
		{"decoder and scaler within the limit only apart", sized(0xC2, 5200, 5200)}, // 39 + 155 and 81 MiB
		{"PNG with a second header", append(pngOf(4000, 4000, 16, 6, 0), appendPNGChunk(nil, "IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 3, 0, 0, 0})...)},
		{"JPEG", sized(0xC0, 65000, 65000)},
		{"progressive JPEG", sized(0xC2, 6500, 6500)}, // 60 MiB of pixels, 242 MiB of coefficients
		{"tall JPEG", sized(0xC0, 600, 60000)},        // the scaler's buffer
		{"PNG", pngOf(1<<30, 1<<30, 8, 6, 0)},
		{"16-bit PNG", pngOf(4000, 4000, 16, 2, 0)},
		{"grey PNG with a transparent colour", pngOf(6000, 6000, 8, 0, 0, appendPNGChunk(nil, "tRNS", []byte{0, 1}))},
		{"interlaced PNG", pngOf(1000, 26000, 8, 6, 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, ok := ShrinkCover(slog.New(slog.DiscardHandler), c.data)
			runtime.ReadMemStats(&after)
			if used := after.TotalAlloc - before.TotalAlloc; ok || used > 4<<20 {
				t.Errorf("shrunk = %v with %d bytes allocated", ok, used)
			}
		})
	}
}
