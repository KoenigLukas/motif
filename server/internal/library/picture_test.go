package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// ---- fixture builders ----

func picJPEG(n int) []byte {
	b := bytes.Repeat([]byte{0x11}, n)
	copy(b, []byte{0xFF, 0xD8, 0xFF, 0xE0})
	return b
}

func picPNG(n int) []byte {
	b := bytes.Repeat([]byte{0x22}, n)
	copy(b, pngMagic)
	return b
}

func picU32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func picFlacBlock(typ byte, last bool, body []byte) []byte {
	h := []byte{typ, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))} //nolint:gosec // test builder, small bodies
	if last {
		h[0] |= 0x80
	}
	return append(h, body...)
}

func picFlacPic(ptype uint32, mime, desc string, data []byte) []byte {
	var b []byte
	b = append(b, picU32(ptype)...)
	b = append(b, picU32(uint32(len(mime)))...) //nolint:gosec // test builder
	b = append(b, mime...)
	b = append(b, picU32(uint32(len(desc)))...) //nolint:gosec // test builder
	b = append(b, desc...)
	b = append(b, make([]byte, 16)...)
	b = append(b, picU32(uint32(len(data)))...) //nolint:gosec // test builder
	return append(b, data...)
}

func picFLAC(blocks ...[]byte) []byte {
	out := []byte("fLaC")
	for _, b := range blocks {
		out = append(out, b...)
	}
	return append(out, 0xFF, 0xF8, 0, 0)
}

func picSS(v int) []byte {
	return []byte{byte(v >> 21 & 0x7f), byte(v >> 14 & 0x7f), byte(v >> 7 & 0x7f), byte(v & 0x7f)}
}

func picAPIC(enc byte, mime string, ptype byte, desc []byte, data []byte) []byte {
	b := []byte{enc}
	b = append(b, mime...)
	b = append(b, 0, ptype)
	b = append(b, desc...)
	return append(b, data...)
}

func picFrame(ver int, id string, flags [2]byte, body []byte) []byte {
	f := []byte(id)
	if ver == 4 {
		f = append(f, picSS(len(body))...)
	} else {
		f = append(f, picU32(uint32(len(body)))...) //nolint:gosec // test builder
	}
	f = append(f, flags[:]...)
	return append(f, body...)
}

func picID3(ver int, tagFlags byte, frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	h := append([]byte("ID3"), byte(ver), 0, tagFlags) //nolint:gosec // test builder
	h = append(h, picSS(len(body))...)
	out := append(h, body...)
	return append(out, 0xFF, 0xFB, 0x90, 0)
}

func picBox(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	return append(append(picU32(uint32(8+len(body))), typ...), body...) //nolint:gosec // test builder
}

func picData(img []byte) []byte {
	return picBox("data", picU32(13), picU32(0), img)
}

func picM4A(covr ...[]byte) []byte {
	ftyp := picBox("ftyp", []byte("M4A "), picU32(0))
	ilst := picBox("ilst", picBox("covr", covr...))
	meta := picBox("meta", picU32(0), ilst)
	moov := picBox("moov", picBox("udta", meta))
	return bytes.Join([][]byte{ftyp, moov, picBox("mdat", []byte{1, 2, 3})}, nil)
}

func picLocate(b []byte) (Picture, bool) { return LocatePicture(bytes.NewReader(b), int64(len(b))) }

func picNone(t *testing.T, file []byte) {
	t.Helper()
	if p, ok := picLocate(file); ok {
		t.Fatalf("unexpected picture %+v", p)
	}
}

// ---- tests ----

// Verifies: FR-AUDIO-021, ADR 0158 (a read error is no "no picture" to
// remember; a panic of the parser is)
func TestPictureError(t *testing.T) {
	denied := errors.New("permission denied")
	for _, tc := range []struct{ in, want error }{
		{denied, denied},
		{syscall.EIO, ErrUnavailable},
		{context.Canceled, context.Canceled},
		{supervise.ErrPanicked, nil},
	} {
		if got := pictureError(context.Background(), tc.in); !errors.Is(got, tc.want) {
			t.Errorf("pictureError(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// Verifies: FR-AUDIO-021, NFR-SEC-001
func TestPictureMalformed(t *testing.T) {
	jpg := picJPEG(300)
	files := map[string][]byte{
		"flac":  picFLAC(picFlacBlock(0, false, make([]byte, 34)), picFlacBlock(6, true, picFlacPic(3, "image/jpeg", "front", jpg))),
		"id3":   picID3(4, 0, picFrame(4, "APIC", [2]byte{}, picAPIC(1, "image/jpeg", 3, []byte{'a', 0, 0, 0}, jpg))),
		"id3v3": picID3(3, 0, picFrame(3, "APIC", [2]byte{}, picAPIC(0, "image/jpeg", 3, []byte{0}, jpg))),
		"mp4":   picM4A(picData(jpg)),
	}
	for name, f := range files {
		t.Run(name+" truncated at every cut", func(t *testing.T) {
			if _, ok := picLocate(f); !ok {
				t.Fatal("full file must have a picture")
			}
			for cut := 0; cut < len(f); cut++ {
				p, ok := picLocate(f[:cut])
				if ok && (p.Offset < 0 || p.Length <= 0 || p.Offset+p.Length > int64(cut)) {
					t.Fatalf("cut %d: out of bounds %+v", cut, p)
				}
			}
		})
	}
	t.Run("FLAC huge declared lengths", func(t *testing.T) {
		b := picFlacPic(3, "image/jpeg", "", jpg)
		for _, off := range []int{4, 8 + len("image/jpeg"), len(b) - len(jpg) - 4} {
			c := bytes.Clone(b)
			binary.BigEndian.PutUint32(c[off:], 0xFFFFFFFF)
			picNone(t, picFLAC(picFlacBlock(6, true, c)))
		}
		picNone(t, append([]byte("fLaC"), 0x86, 0xFF, 0xFF, 0xFF, 1, 2, 3))
	})
	t.Run("ID3 sizes past the end", func(t *testing.T) {
		f := bytes.Clone(files["id3"])
		copy(f[6:], picSS(1<<27-1))
		picNone(t, f)
		g := bytes.Clone(files["id3"])
		copy(g[14:], picSS(1<<27-1)) // frame size
		picNone(t, g)
		h := bytes.Clone(files["id3v3"])
		binary.BigEndian.PutUint32(h[14:], 0xFFFFFFFF)
		picNone(t, h)
		k := bytes.Clone(files["id3"])
		copy(k[6:], []byte{0xFF, 0xFF, 0xFF, 0xFF}) // not syncsafe
		picNone(t, k)
	})
	t.Run("ID3 description without terminator", func(t *testing.T) {
		body := append([]byte{0}, "image/jpeg\x00\x03"...)
		body = append(body, bytes.Repeat([]byte("a"), 6000)...)
		picNone(t, picID3(4, 0, picFrame(4, "APIC", [2]byte{}, body)))
	})
	t.Run("picture over MaxImageBytes", func(t *testing.T) {
		big := picJPEG(MaxImageBytes + 1)
		picNone(t, picFLAC(picFlacBlock(6, true, picFlacPic(3, "", "", big))))
	})
	t.Run("many FLAC blocks are bounded", func(t *testing.T) {
		f := []byte("fLaC")
		for range 3 * maxPictureBlocks {
			f = append(f, picFlacBlock(1, false, nil)...)
		}
		f = append(f, picFlacBlock(6, true, picFlacPic(3, "", "", jpg))...)
		picNone(t, f)
	})
	t.Run("files without a tag", func(t *testing.T) {
		picNone(t, nil)
		picNone(t, []byte{0xFF, 0xFB, 0x90, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
		picNone(t, bytes.Repeat([]byte{0}, 100))
		picNone(t, picJPEG(100))
	})
}

// Verifies: FR-AUDIO-021
func TestRootEmbeddedPicture(t *testing.T) {
	dir := t.TempDir()
	jpg := picJPEG(500)
	f := picFLAC(picFlacBlock(6, true, picFlacPic(3, "image/jpeg", "", jpg)))
	if err := os.WriteFile(filepath.Join(dir, "a.flac"), f, 0o600); err != nil {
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
	p, ok, err := r.EmbeddedPicture(ctx, "a.flac")
	if err != nil || !ok || p.MediaType != MediaJPEG || !bytes.Equal(f[p.Offset:p.Offset+p.Length], jpg) {
		t.Fatalf("got %+v %v %v", p, ok, err)
	}
	if _, ok, err := r.EmbeddedPicture(ctx, "b.txt"); ok || err != nil {
		t.Fatalf("text file: %v %v", ok, err)
	}
	if _, _, err := r.EmbeddedPicture(ctx, "missing.flac"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, _, err := r.EmbeddedPicture(ctx, "../a.flac"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("escape: %v", err)
	}
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.ReaderAt
	n int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += int64(n)
	return n, err
}

func picCountedScan(t *testing.T, b []byte) {
	t.Helper()
	c := &countingReader{r: bytes.NewReader(b)}
	LocatePicture(c, int64(len(b)))
	if c.n > MaxPictureScanBytes {
		t.Fatalf("read %d bytes, over MaxPictureScanBytes", c.n)
	}
}

// Verifies: NFR-SEC-001 (the scan of one file stays within its byte budget)
func TestPictureScanBudget(t *testing.T) {
	var f3, f4 [][]byte
	for range 600 {
		f3 = append(f3, picFrame(3, "APIC", [2]byte{}, picAPIC(0, "text/plain", 3, []byte{0}, bytes.Repeat([]byte{'x'}, 3000))))
		f4 = append(f4, picFrame(4, "APIC", [2]byte{}, picAPIC(0, "text/plain", 3, []byte{0}, bytes.Repeat([]byte{'x'}, 3000))))
	}
	picCountedScan(t, picID3(3, 0, f3...))
	picCountedScan(t, picID3(4, 0, f4...))
}

// ---- locator layouts of FEAT-023 ----

// picM4AWith builds an M4A whose moov holds the given children.
func picM4AWith(moovChildren ...[]byte) []byte {
	ftyp := picBox("ftyp", []byte("M4A "), picU32(0))
	return bytes.Join([][]byte{ftyp, picBox("moov", moovChildren...), picBox("mdat", []byte{1, 2, 3})}, nil)
}

// picID3Tag is an ID3v2 tag alone (no audio after it); footer adds the 10-byte footer.
func picID3Tag(ver int, footer bool, frames ...[]byte) []byte {
	body := bytes.Join(frames, nil)
	flags := byte(0)
	if footer {
		flags = 0x10
	}
	out := append([]byte("ID3"), byte(ver), 0, flags) //nolint:gosec // test builder
	out = append(out, picSS(len(body))...)
	out = append(out, body...)
	if footer {
		out = append(out, []byte("3DI\x04\x00\x10\x00\x00\x00\x00")...)
	}
	return out
}

// picPlainFrame is a v2.4 frame with a plain (non-synchsafe) size, as old iTunes wrote.
func picPlainFrame(id string, body []byte) []byte {
	f := append([]byte(id), picU32(uint32(len(body)))...) //nolint:gosec // test builder
	f = append(f, 0, 0)
	return append(f, body...)
}

// FuzzLocatePicture: no panic, and a returned picture is inside the file.
func FuzzLocatePicture(f *testing.F) {
	jpg := picJPEG(40)
	f.Add(picFLAC(picFlacBlock(0, false, make([]byte, 34)), picFlacBlock(6, true, picFlacPic(3, "image/jpeg", "x", jpg))))
	f.Add(picID3(4, 0, picFrame(4, "APIC", [2]byte{}, picAPIC(1, "image/png", 3, []byte{'a', 0, 0, 0}, picPNG(30)))))
	f.Add(picID3(3, 0x40, append(picU32(6), 0, 0, 0, 0, 0, 0), picFrame(3, "APIC", [2]byte{}, picAPIC(0, "image/jpeg", 3, []byte{0}, jpg))))
	f.Add(picM4A(picData(jpg)))
	f.Add(append(picID3Tag(4, false, picFrame(4, "TIT2", [2]byte{}, []byte("\x03abc"))), picFLAC(picFlacBlock(6, true, picFlacPic(3, "image/jpeg", "x", jpg)))...))
	f.Add(picM4AWith(picBox("udta", picBox("meta", picBox("hdlr", make([]byte, 20)), picBox("ilst", picBox("covr", picData(jpg)))))))
	f.Add(picM4AWith(picBox("meta", picU32(0), picBox("hdlr", make([]byte, 20)), picBox("ilst", picBox("covr", picData(jpg))))))
	f.Add(picID3(4, 0, picPlainFrame("APIC", picAPIC(0, "image/jpeg", 3, []byte{0}, picJPEG(300)))))
	f.Add([]byte("fLaC"))
	f.Add([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		c := &countingReader{r: bytes.NewReader(b)}
		p, ok := LocatePicture(c, int64(len(b)))
		if c.n > MaxPictureScanBytes {
			t.Fatalf("read %d bytes, over MaxPictureScanBytes", c.n)
		}
		if !ok {
			return
		}
		if p.Offset < 0 || p.Length <= 0 || p.Length > MaxImageBytes || p.Offset+p.Length > int64(len(b)) {
			t.Fatalf("out of bounds %+v for %d bytes", p, len(b))
		}
		if ImageType(b[p.Offset:p.Offset+p.Length]) != p.MediaType {
			t.Fatalf("media type %q does not match the bytes", p.MediaType)
		}
	})
}
