package audiogen

import (
	"bytes"
	"crypto/md5" //nolint:gosec // FLAC's STREAMINFO carries an MD5 of the samples; not a security use.
	"encoding/binary"
	"math/bits"
	"slices"
	"testing"
)

// frames walks the frames of a FLAC stream, checks each frame's CRC-16 and
// returns the offset of each frame in b.
func frames(t *testing.T, b []byte, first int) []int {
	t.Helper()
	if string(b[:4]) != "fLaC" {
		t.Fatal("no fLaC marker")
	}
	var starts []int
	off := first
	for off < len(b) {
		rest := b[off:]
		// The next frame starts at the next sync code whose preceding bytes
		// end in a valid CRC-16; a scan for the checksum is enough for a test.
		end := -1
		for i := 6; i+2 <= len(rest); i++ {
			// The sync code first: the checksum runs over the whole frame, so
			// taking it at every byte is quadratic.
			if (i+2 == len(rest) || (i+3 < len(rest) && rest[i+2] == 0xFF && rest[i+3] == 0xF8)) &&
				crc16(rest[:i]) == binary.BigEndian.Uint16(rest[i:]) {
				end = i + 2
				break
			}
		}
		if end < 0 {
			t.Fatalf("frame %d has no valid CRC", len(starts))
		}
		starts = append(starts, off)
		off += end
	}
	return starts
}

// checkHeaderCRC8 checks the CRC-8 that ends the frame header at b: four fixed
// bytes, the UTF-8-coded frame number, two bytes of block size for a short block.
func checkHeaderCRC8(t *testing.T, b []byte, frame int) {
	t.Helper()
	n := max(1, bits.LeadingZeros8(^b[4])) // the number of leading ones, or 1
	l := 4 + n
	if b[2]>>4 == 7 {
		l += 2
	}
	if crc8(b[:l]) != b[l] {
		t.Errorf("frame %d header CRC-8 %#x, want %#x", frame, b[l], crc8(b[:l]))
	}
}

// checkFLAC checks the frames, header CRCs, STREAMINFO and its MD5, which it
// recomputes from the samples of the WAV of the same Spec.
func checkFLAC(t *testing.T, b []byte, s Spec) {
	t.Helper()
	first := 42
	if len(s.Tags) > 0 {
		// STREAMINFO is not the last block; the VORBIS_COMMENT block (type 4,
		// last flag) follows it and holds the tags.
		if b[4] != 0 || b[42] != 0x84 {
			t.Errorf("block headers %#x, %#x; want a STREAMINFO and a last VORBIS_COMMENT", b[4], b[42])
		}
		n := int(b[43])<<16 | int(b[44])<<8 | int(b[45])
		first = 46 + n
		body := b[46:first]
		vl := int(binary.LittleEndian.Uint32(body))
		count := int(binary.LittleEndian.Uint32(body[4+vl:]))
		rest, got := body[8+vl:], []string(nil)
		for range count {
			l := int(binary.LittleEndian.Uint32(rest))
			got = append(got, string(rest[4:4+l]))
			rest = rest[4+l:]
		}
		if len(rest) != 0 || !slices.Equal(got, s.Tags) {
			t.Errorf("tags %q, want %q", got, s.Tags)
		}
		if first > 64<<10 {
			t.Errorf("metadata ends at %d, past 64 KiB", first)
		}
	} else if b[4] != 0x80 {
		t.Errorf("STREAMINFO header %#x, want the last-block flag", b[4])
	}
	starts := frames(t, b, first)
	if want := (s.Frames() + flacBlock - 1) / flacBlock; len(starts) != want {
		t.Errorf("%d frames, want %d", len(starts), want)
	}
	if len(starts) > 0 && starts[0] != first {
		t.Errorf("first frame at %d", starts[0])
	}
	for i, o := range starts {
		checkHeaderCRC8(t, b[o:], i)
	}
	info := binary.BigEndian.Uint64(b[18:])
	total := uint64(s.Frames()) //nolint:gosec // test values
	if s.UnknownLength {
		total = 0
	}
	if info&(1<<36-1) != total || info>>44 != uint64(s.Rate) || //nolint:gosec // test values
		int(info>>41&7)+1 != s.Channels || int(info>>36&31)+1 != s.Bits {
		t.Errorf("STREAMINFO %x", info)
	}
	var wav bytes.Buffer
	if err := WAV(&wav, s); err != nil {
		t.Fatal(err)
	}
	sum := md5.Sum(wav.Bytes()[44:]) //nolint:gosec // see import.
	if !bytes.Equal(b[26:42], sum[:]) {
		t.Errorf("STREAMINFO MD5 %x, samples %x", b[26:42], sum)
	}
}

// Verifies: FR-AUDIO-011, FR-AUDIO-022
func TestFLAC(t *testing.T) {
	var silent bytes.Buffer
	s := Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: 205}
	if err := FLAC(&silent, s); err != nil {
		t.Fatal(err)
	}
	if silent.Len() > 64<<10 {
		t.Errorf("205 s of silence is %d bytes", silent.Len())
	}
	checkFLAC(t, silent.Bytes(), s)

	for _, ts := range []Spec{
		{Rate: 44100, Channels: 2, Bits: 16, Seconds: 1, Freq: 523},
		{Rate: 48000, Channels: 1, Bits: 24, Seconds: 1, Freq: 440},
		{Rate: 44100, Channels: 1, Bits: 16, Seconds: 1, Freq: 440, Tags: []string{"TITLE=Second Light", "ARTIST=Zoë"}},
	} {
		var tone, again bytes.Buffer
		if err := FLAC(&tone, ts); err != nil {
			t.Fatal(err)
		}
		if err := FLAC(&again, ts); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(tone.Bytes(), again.Bytes()) {
			t.Error("output is not deterministic")
		}
		if raw := ts.WAVDataLen(); int64(tone.Len()) >= raw/2 || tone.Len() < 1000 {
			t.Errorf("tone is %d bytes, want a compressed stream", tone.Len())
		}
		checkFLAC(t, tone.Bytes(), ts)
	}
	// Decodability of tones was also checked once with `flac -t` and ffmpeg;
	// see deploy/library-fixture/tones/README.md.
}
