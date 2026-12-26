package library

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// ---- synthetic header builders (no audio payload) ----

func probeBE32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func probeLE32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func probeLE16(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }

func probeCat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func probeMP3Frame(version, layer, brIdx, srIdx byte, stereo bool) []byte {
	mode := byte(3)
	if stereo {
		mode = 0
	}
	return []byte{0xFF, 0xE0 | version<<3 | layer<<1 | 1, brIdx<<4 | srIdx<<2, mode << 6}
}

// two consecutive 128 kbit/s 44.1 kHz MPEG-1 Layer III frames (417 bytes each).
func probeMP3Stream() []byte {
	f := make([]byte, 417*2)
	copy(f, probeMP3Frame(3, 1, 9, 0, true))
	copy(f[417:], probeMP3Frame(3, 1, 9, 0, true))
	return f
}

func probeID3(size int) []byte {
	return probeCat([]byte("ID3\x04\x00\x00"), []byte{byte(size >> 21 & 0x7F), byte(size >> 14 & 0x7F), byte(size >> 7 & 0x7F), byte(size & 0x7F)}, make([]byte, size))
}

func probeFLACInfo(rate uint32, channels, bps int) []byte {
	d := make([]byte, 34)
	d[10], d[11] = byte(rate>>12), byte(rate>>4)                       //nolint:gosec // test builder
	d[12] = byte(rate&0xF)<<4 | byte(channels-1)<<1 | byte((bps-1)>>4) //nolint:gosec // test builder
	d[13] = byte((bps - 1) & 0xF << 4)
	return probeCat([]byte("fLaC"), []byte{0x00, 0, 0, 34}, d)
}

func probeFmt(tag uint16, ch uint16, rate uint32, bits uint16) []byte {
	align := ch * bits / 8
	return probeCat([]byte("fmt "), probeLE32(16), probeLE16(tag), probeLE16(ch), probeLE32(rate),
		probeLE32(rate*uint32(align)), probeLE16(align), probeLE16(bits))
}

func probeWAVFile(fmtChunk []byte) []byte {
	return probeCat([]byte("RIFF"), probeLE32(uint32(4+len(fmtChunk))), []byte("WAVE"), fmtChunk, []byte("data"), probeLE32(0)) //nolint:gosec // test builder
}

func probeWAVExt(sub byte, ch uint16, rate uint32, bits uint16) []byte {
	align := ch * bits / 8
	guid := probeCat([]byte{sub, 0, 0, 0}, []byte{0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71})
	return probeCat([]byte("fmt "), probeLE32(40), probeLE16(0xFFFE), probeLE16(ch), probeLE32(rate),
		probeLE32(rate*uint32(align)), probeLE16(align), probeLE16(bits), probeLE16(22), probeLE16(bits), probeLE32(3), guid)
}

func probeOggPage(packet []byte) []byte {
	return probeCat([]byte("OggS\x00\x02"), make([]byte, 20), []byte{1, byte(len(packet))}, packet) //nolint:gosec // test builder
}

func probeVorbis(ch byte, rate uint32) []byte {
	return probeOggPage(probeCat([]byte("\x01vorbis"), probeLE32(0), []byte{ch}, probeLE32(rate), make([]byte, 14)))
}

func probeOpus(ch byte, rate uint32) []byte {
	return probeOggPage(probeCat([]byte("OpusHead\x01"), []byte{ch}, probeLE16(312), probeLE32(rate), probeLE16(0), []byte{0}))
}

func probeBox0(typ string, body ...[]byte) []byte {
	b := probeCat(body...)
	return probeCat(probeBE32(uint32(8+len(b))), []byte(typ), b) //nolint:gosec // test builder
}

func probeDesc(tag byte, body ...[]byte) []byte {
	b := probeCat(body...)
	return probeCat([]byte{tag, byte(len(b))}, b) //nolint:gosec // test builder
}

// asc builds the 2-byte AudioSpecificConfig for aot (<31), rate index and channels.
func probeASC(aot, idx, ch uint16) []byte {
	v := aot<<11 | idx<<7 | ch<<3
	return []byte{byte(v >> 8), byte(v)} //nolint:gosec // test builder
}

func probeM4AFile(brand string, asc []byte, entry string, hdlr string, tailMdat []byte) []byte {
	esds := probeBox0("esds", probeBE32(0), probeDesc(3, []byte{0, 1, 0},
		probeDesc(4, []byte{0x40, 0x15}, make([]byte, 11), probeDesc(5, asc)), probeDesc(6, []byte{2})))
	ent := probeBox0(entry, make([]byte, 6), []byte{0, 1}, make([]byte, 8), []byte{0, 2, 0, 16, 0, 0, 0, 0}, []byte{0xAC, 0x44, 0, 0}, esds)
	stsd := probeBox0("stsd", probeBE32(0), probeBE32(1), ent)
	hd := probeBox0("hdlr", probeBE32(0), probeBE32(0), []byte(hdlr), make([]byte, 13))
	trak := probeBox0("trak", probeBox0("mdia", hd, probeBox0("minf", probeBox0("stbl", stsd))))
	ftyp := probeBox0("ftyp", []byte(brand), probeBE32(0), []byte(brand))
	return probeCat(ftyp, probeBox0("moov", probeBox0("mvhd", make([]byte, 100)), trak), tailMdat)
}

func TestProbe(t *testing.T) {
	const (
		S = ProbeSupported
		U = ProbeUnsupported
		C = ProbeCorrupt
	)
	flacOgg := probeOggPage([]byte("\x7fFLAC\x01\x00"))
	cases := []struct {
		name   string
		data   []byte
		want   ProbeVerdict
		format string
	}{
		// Verifies: FR-AUDIO-011 (Required profile rows)
		{"mp3 stereo 44.1", probeMP3Stream(), S, "mp3"},
		{"mp3 mono 48k", probeCat(probeMP3Frame(3, 1, 9, 1, false), make([]byte, 100)), S, "mp3"},
		{"mp3 after id3v2", probeCat(probeID3(300), probeMP3Stream()), S, "mp3"},
		{"flac stereo 44.1", probeFLACInfo(44100, 2, 16), S, "flac"},
		{"flac mono 48k 24-bit", probeFLACInfo(48000, 1, 24), S, "flac"},
		{"wav pcm16", probeWAVFile(probeFmt(1, 2, 44100, 16)), S, "wav"},
		{"wav pcm24 48k mono", probeWAVFile(probeFmt(1, 1, 48000, 24)), S, "wav"},
		{"wav extensible pcm24", probeWAVFile(probeWAVExt(1, 2, 48000, 24)), S, "wav"},
		{"wav with LIST before fmt", probeCat([]byte("RIFF"), probeLE32(100), []byte("WAVE"), []byte("LIST"), probeLE32(5), make([]byte, 6), probeFmt(1, 2, 44100, 16)), S, "wav"},
		{"m4a aac-lc 44.1 stereo", probeM4AFile("M4A ", probeASC(2, 4, 2), "mp4a", "soun", nil), S, "aac-lc"},
		{"m4a aac-lc 48 mono mp42", probeM4AFile("mp42", probeASC(2, 3, 1), "mp4a", "soun", nil), S, "aac-lc"},
		{"vorbis stereo 44.1", probeVorbis(2, 44100), S, "vorbis"},
		{"opus stereo", probeOpus(2, 48000), S, "opus"},
		{"opus 48k output whatever input rate", probeOpus(1, 8000), S, "opus"},

		// Limit violations: unsupported
		{"mp3 mpeg-2 22.05k", probeCat(probeMP3Frame(2, 1, 9, 0, true), make([]byte, 100)), U, "mp3"},
		{"mp3 32k", probeCat(probeMP3Frame(3, 1, 9, 2, true), make([]byte, 100)), U, "mp3"},
		{"mp3 layer II", probeCat(probeMP3Frame(3, 2, 9, 0, true), make([]byte, 100)), U, "mpeg-audio"},
		{"flac 5.1", probeFLACInfo(48000, 6, 16), U, "flac"},
		{"flac 96k", probeFLACInfo(96000, 2, 24), U, "flac"},
		{"wav 8-bit", probeWAVFile(probeFmt(1, 2, 44100, 8)), U, "wav"},
		{"wav 32-bit pcm", probeWAVFile(probeFmt(1, 2, 44100, 32)), U, "wav"},
		{"wav float", probeWAVFile(probeFmt(3, 2, 44100, 32)), U, "wav"},
		{"wav extensible float", probeWAVFile(probeWAVExt(3, 2, 44100, 32)), U, "wav"},
		{"wav 96k", probeWAVFile(probeFmt(1, 2, 96000, 24)), U, "wav"},
		{"wav 5.1", probeWAVFile(probeFmt(1, 6, 48000, 24)), U, "wav"},
		{"wav adpcm", probeWAVFile(probeFmt(2, 2, 44100, 4)), U, "wav"},
		{"riff avi", probeCat([]byte("RIFF"), probeLE32(4), []byte("AVI "), make([]byte, 20)), U, "riff"},
		{"m4a he-aac (sbr)", probeM4AFile("M4A ", probeASC(5, 4, 2), "mp4a", "soun", nil), U, "aac"},
		{"m4a aac 96k", probeM4AFile("M4A ", probeASC(2, 0, 2), "mp4a", "soun", nil), U, "aac-lc"},
		{"m4a aac 5.1", probeM4AFile("M4A ", probeASC(2, 3, 6), "mp4a", "soun", nil), U, "aac-lc"},
		{"m4a alac", probeM4AFile("M4A ", probeASC(2, 3, 2), "alac", "soun", nil), U, "alac"},
		{"m4a video track", probeM4AFile("isom", probeASC(2, 3, 2), "mp4a", "vide", nil), U, "mp4"},
		{"vorbis 5.1", probeVorbis(6, 48000), U, "vorbis"},
		{"vorbis 96k", probeVorbis(2, 96000), U, "vorbis"},
		{"opus 5.1", probeOpus(6, 48000), U, "opus"},
		{"ogg flac", flacOgg, U, "ogg-flac"},
		{"ogg unknown", probeOggPage([]byte("Speex   ......")), U, "ogg"},

		// Truncated or inconsistent headers: corrupt
		{"mp3 sync truncated", []byte{0xFF, 0xFB, 0x90}, C, "mp3"},
		{"mp3 reserved sample rate", probeCat(probeMP3Frame(3, 1, 9, 3, true), make([]byte, 100)), C, "mp3"},
		{"mp3 bad bitrate index", probeCat(probeMP3Frame(3, 1, 15, 0, true), make([]byte, 100)), C, "mp3"},
		{"mp3 no sync at second frame", probeCat(probeMP3Frame(3, 1, 9, 0, true), make([]byte, 600)), C, "mp3"},
		{"mp3 id3 without frame", probeCat(probeID3(10), make([]byte, 20)), C, "mp3"},
		{"mp3 file ends in id3 tag", probeCat([]byte("ID3\x04\x00\x00\x00\x00\x10\x00"), make([]byte, 50)), C, "mp3"},
		{"mp3 id3 truncated", []byte("ID3\x04\x00"), C, "mp3"},
		{"flac truncated", probeFLACInfo(44100, 2, 16)[:30], C, "flac"},
		{"flac no streaminfo", probeCat([]byte("fLaC"), []byte{0x04, 0, 0, 34}, make([]byte, 34)), C, "flac"},
		{"flac zero rate", probeFLACInfo(0, 2, 16), C, "flac"},
		{"wav truncated before fmt", []byte("RIFF\x24\x00\x00\x00WAVE"), C, "wav"},
		{"wav truncated fmt", probeWAVFile(probeFmt(1, 2, 44100, 16))[:30], C, "wav"},
		{"wav zero channels", probeWAVFile(probeFmt(1, 0, 44100, 16)), C, "wav"},
		{"wav bad block align", func() []byte {
			f := probeWAVFile(probeFmt(1, 2, 44100, 16))
			f[12+8+12] = 9
			return f
		}(), C, "wav"},
		{"ogg truncated", []byte("OggS\x00\x02abc"), C, "ogg"},
		{"ogg not bos", probeCat([]byte("OggS\x00\x00"), make([]byte, 30)), C, "ogg"},
		{"vorbis header short", probeOggPage([]byte("\x01vorbis\x00\x00\x00\x00")), C, "vorbis"},
		{"opus zero channels", probeOpus(0, 48000), C, "opus"},
		{"m4a ftyp only", probeBox0("ftyp", []byte("M4A "), probeBE32(0), []byte("M4A ")), C, "m4a"},
		{"m4a truncated in stsd", probeM4AFile("M4A ", probeASC(2, 4, 2), "mp4a", "soun", nil)[:150], C, "m4a"},
		{"m4a bad box size", probeCat(probeBox0("ftyp", []byte("M4A "), probeBE32(0)), probeBE32(3), []byte("moov")), C, "m4a"},

		// Verifies: FR-AUDIO-011 (Extension is not evidence): the name is never an input
		{"song.flac holding garbage", []byte("this is not audio at all, just text"), U, ""},
		{"song.flac holding wav", probeWAVFile(probeFmt(1, 2, 44100, 16)), S, "wav"},
		{"song.flac holding truncated flac magic", []byte("fLaC\x00\x00"), C, "flac"},
		{"empty", nil, U, ""},
		{"single 0xFF", []byte{0xFF}, U, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Verifies: FR-AUDIO-011
			got := Probe(bytes.NewReader(tc.data))
			if got.Verdict != tc.want || got.Format != tc.format {
				t.Fatalf("got %v %q (%s), want %v %q", got.Verdict, got.Format, got.Detail, tc.want, tc.format)
			}
			if got.Verdict != ProbeSupported && got.Detail == "" {
				t.Fatalf("non-supported verdict without detail")
			}
		})
	}
}

func TestProbeReadsAtMostWindow(t *testing.T) {
	r := &probeCountReader{}
	_ = Probe(r)
	if r.n > ProbeWindow {
		t.Fatalf("read %d bytes, want at most %d", r.n, ProbeWindow)
	}
}

type probeCountReader struct{ n int }

func (r *probeCountReader) Read(p []byte) (int, error) {
	r.n += len(p)
	return len(p), nil
}
