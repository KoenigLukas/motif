// Package audiogen writes small, real, decodable WAV and FLAC audio from
// plain Go (FEAT-040.3): silence or a sine tone, in any length, without
// ffmpeg. It serves the integration stack's library fixtures
// (deploy/stackcontrol) and the committed tone fixtures (tools/tonegen).
//
// Output is deterministic: the same Spec gives the same bytes.
package audiogen

import (
	"bufio"
	"crypto/md5" //nolint:gosec // FLAC's STREAMINFO carries an MD5 of the samples; not a security use.
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// Spec describes one stream. Freq 0 is silence; otherwise a sine of that
// frequency at a quarter of full scale (-12 dBFS), optionally faded. Bits is 16 or 24, Channels 1 or 2
// (the same signal on both), Seconds a whole number of seconds.
type Spec struct {
	Rate     int
	Channels int
	Bits     int
	Seconds  int
	Freq     float64
	// FadeMs is a linear fade in at the start and out at the end of a tone, in
	// milliseconds (0: none), so the tone starts and stops without a click.
	FadeMs int
	// UnknownLength writes FLAC STREAMINFO with total samples 0 ("unknown"
	// per the FLAC format, as a streaming encoder leaves it); the frames and
	// the MD5 stay those of the whole stream. WAV ignores it.
	UnknownLength bool
	// Tags are Vorbis comments ("KEY=value") that FLAC writes as a
	// VORBIS_COMMENT metadata block after STREAMINFO (empty: no block).
	// WAV ignores them.
	Tags []string
}

func (s Spec) validate() error {
	if s.Rate <= 0 || s.Rate > 655350 || s.Seconds <= 0 || (s.Channels != 1 && s.Channels != 2) || (s.Bits != 16 && s.Bits != 24) {
		return errors.New("audiogen: invalid spec")
	}
	return nil
}

// Frames is the number of samples per channel.
func (s Spec) Frames() int { return s.Rate * s.Seconds }

// sample returns the signed value of sample i (the same on every channel).
func (s Spec) sample(i int) int32 {
	if s.Freq == 0 {
		return 0
	}
	amp := 0.25 * float64(int64(1)<<(s.Bits-1)-1)
	if fade := s.Rate * s.FadeMs / 1000; fade > 0 {
		// Multiplications only (no add), so no platform fuses them differently.
		env := 1.0
		if i < fade {
			env = float64(i) / float64(fade)
		} else if j := s.Frames() - 1 - i; j < fade {
			env = float64(j) / float64(fade)
		}
		amp *= env
	}
	return int32(math.Round(amp * math.Sin(2*math.Pi*s.Freq*float64(i)/float64(s.Rate))))
}

// ---------------------------------------------------------------- WAV

// WAVDataLen is the length of the data chunk in bytes.
func (s Spec) WAVDataLen() int64 { return int64(s.Frames()) * int64(s.Channels) * int64(s.Bits/8) }

// WAVHeader is the 44-byte header of a PCM WAV file of the Spec. A silent
// file can be written sparse: this header, then a truncate to
// 44 + WAVDataLen bytes.
func (s Spec) WAVHeader() ([]byte, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	dataLen := s.WAVDataLen()
	if dataLen > math.MaxUint32-36 {
		return nil, errors.New("audiogen: WAV too long")
	}
	align := s.Channels * s.Bits / 8
	b := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(36+dataLen)) //nolint:gosec // bounded above
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1)                    // PCM
	b = binary.LittleEndian.AppendUint16(b, uint16(s.Channels))   //nolint:gosec // validated
	b = binary.LittleEndian.AppendUint32(b, uint32(s.Rate))       //nolint:gosec // validated
	b = binary.LittleEndian.AppendUint32(b, uint32(s.Rate*align)) //nolint:gosec // validated
	b = binary.LittleEndian.AppendUint16(b, uint16(align))        //nolint:gosec // validated
	b = binary.LittleEndian.AppendUint16(b, uint16(s.Bits))       //nolint:gosec // validated
	b = append(b, "data"...)
	return binary.LittleEndian.AppendUint32(b, uint32(dataLen)), nil //nolint:gosec // bounded above
}

// WAV streams the whole file to w.
func WAV(w io.Writer, s Spec) error {
	h, err := s.WAVHeader()
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	if _, err := bw.Write(h); err != nil {
		return err
	}
	n := s.Bits / 8
	var buf [4]byte
	for i := range s.Frames() {
		v := s.sample(i)
		for range s.Channels {
			for k := range n {
				buf[k] = byte(v >> (8 * k)) //nolint:gosec // low byte
			}
			if _, err := bw.Write(buf[:n]); err != nil {
				return err
			}
		}
	}
	return bw.Flush()
}

// ---------------------------------------------------------------- FLAC

const flacBlock = 4096

// FLAC streams a FLAC file (STREAMINFO with the MD5 of the samples, then
// frames) to w. Silence becomes CONSTANT subframes, so a long silent file is
// a few KB; a tone is coded with FIXED predictors and Rice residuals.
func FLAC(w io.Writer, s Spec) error {
	if err := s.validate(); err != nil {
		return err
	}
	total := s.Frames()
	bw := bufio.NewWriterSize(w, 64<<10)
	if _, err := bw.Write(s.flacHeader(total)); err != nil {
		return err
	}
	block := make([]int64, flacBlock)
	for start, num := 0, 0; start < total; start, num = start+flacBlock, num+1 {
		n := min(flacBlock, total-start)
		for i := range n {
			block[i] = int64(s.sample(start + i))
		}
		if _, err := bw.Write(s.flacFrame(num, block[:n])); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func (s Spec) flacHeader(total int) []byte {
	h := md5.New() //nolint:gosec // see import.
	n := s.Bits / 8
	buf := make([]byte, 0, 64<<10)
	for i := range total {
		v := s.sample(i)
		for range s.Channels {
			for k := range n {
				buf = append(buf, byte(v>>(8*k))) //nolint:gosec // low byte
			}
		}
		if len(buf) > 64<<10-8 {
			h.Write(buf)
			buf = buf[:0]
		}
	}
	h.Write(buf)
	bs := uint16(min(flacBlock, total)) //nolint:gosec // at most 4096
	last := byte(0x80)                  // STREAMINFO is the last metadata block unless tags follow
	if len(s.Tags) > 0 {
		last = 0
	}
	b := append([]byte("fLaC"), last, 0, 0, 34)
	b = binary.BigEndian.AppendUint16(b, bs)
	b = binary.BigEndian.AppendUint16(b, bs)
	b = append(b, make([]byte, 6)...) // frame sizes not known
	known := uint64(total)            //nolint:gosec // validated
	if s.UnknownLength {
		known = 0
	}
	info := uint64(s.Rate)<<44 | uint64(s.Channels-1)<<41 | uint64(s.Bits-1)<<36 | known //nolint:gosec // validated
	b = binary.BigEndian.AppendUint64(b, info)
	b = h.Sum(b)
	if len(s.Tags) > 0 {
		b = append(b, s.vorbisComment()...)
	}
	return b
}

// vorbisComment is the VORBIS_COMMENT metadata block (type 4, the last
// block): little-endian vendor length and vendor string, the comment count and
// each comment as a little-endian length and its UTF-8 "KEY=value".
func (s Spec) vorbisComment() []byte {
	const vendor = "motif audiogen"
	body := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	body = append(body, vendor...)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(s.Tags))) //nolint:gosec // a few tags
	for _, t := range s.Tags {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(t))) //nolint:gosec // short tag
		body = append(body, t...)
	}
	n := len(body)
	return append([]byte{0x84, byte(n >> 16), byte(n >> 8), byte(n)}, body...) //nolint:gosec // below 16 MiB
}

type bitWriter struct {
	b   []byte
	acc uint64
	n   int
}

// put writes the low bits of v, most significant first.
func (w *bitWriter) put(v uint64, bits int) {
	for bits > 0 {
		take := min(bits, 8-w.n)
		w.acc = w.acc<<take | (v>>(bits-take))&(1<<take-1)
		w.n += take
		bits -= take
		if w.n == 8 {
			w.b = append(w.b, byte(w.acc)) //nolint:gosec // eight bits
			w.acc, w.n = 0, 0
		}
	}
}

func (w *bitWriter) align() {
	if w.n > 0 {
		w.put(0, 8-w.n)
	}
}

func (w *bitWriter) putSigned(v int64, bits int) { w.put(uint64(v), bits) } //nolint:gosec // put keeps the low bits

func crc8(b []byte) byte {
	var c byte
	for _, x := range b {
		c ^= x
		for range 8 {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
	}
	return c
}

func crc16(b []byte) uint16 {
	var c uint16
	for _, x := range b {
		c ^= uint16(x) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x8005
			} else {
				c <<= 1
			}
		}
	}
	return c
}

// utf8Number is FLAC's UTF-8-like coding of the frame number.
func utf8Number(v uint64) []byte {
	if v < 0x80 {
		return []byte{byte(v)}
	}
	n := 2
	for v >= 1<<(5*n+1) && n < 7 {
		n++
	}
	out := make([]byte, n)
	for i := n - 1; i > 0; i-- {
		out[i] = 0x80 | byte(v&0x3F)
		v >>= 6
	}
	out[0] = byte(0xFF<<(8-n)) | byte(v)
	return out
}

func (s Spec) flacFrame(num int, x []int64) []byte {
	bs := len(x)
	hdr := []byte{0xFF, 0xF8, 0x00, byte(s.Channels-1) << 4} //nolint:gosec // 0 or 1; fixed block size; rate and sample size from STREAMINFO
	if bs == flacBlock {
		hdr[2] = 12 << 4
	} else {
		hdr[2] = 7 << 4
	}
	hdr = append(hdr, utf8Number(uint64(num))...) //nolint:gosec // non-negative
	if bs != flacBlock {
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(bs-1)) //nolint:gosec // below 4096
	}
	hdr = append(hdr, crc8(hdr))
	w := &bitWriter{b: hdr}
	for range s.Channels {
		subframe(w, x, s.Bits)
	}
	w.align()
	return binary.BigEndian.AppendUint16(w.b, crc16(w.b))
}

// residual returns the order-p FIXED residual of x.
func residual(x []int64, p int) []int64 {
	coef := [][]int64{{}, {1}, {2, -1}, {3, -3, 1}, {4, -6, 4, -1}}[p]
	out := make([]int64, 0, len(x)-p)
	for i := p; i < len(x); i++ {
		pred := int64(0)
		for k, c := range coef {
			pred += c * x[i-1-k]
		}
		out = append(out, x[i]-pred)
	}
	return out
}

func zigzag(v int64) uint64 { return uint64(v<<1) ^ uint64(v>>63) } //nolint:gosec // zigzag

// rice returns the best Rice parameter for r and the coded size in bits.
func rice(r []int64) (k int, bits int64) {
	bits = math.MaxInt64
	for c := 0; c <= 14; c++ {
		var t int64
		for _, v := range r {
			t += int64(zigzag(v)>>c) + int64(c) + 1 //nolint:gosec // bounded by the sample range
		}
		if t < bits {
			k, bits = c, t
		}
	}
	return k, bits
}

func subframe(w *bitWriter, x []int64, bps int) {
	constant := true
	for _, v := range x {
		if v != x[0] {
			constant = false
			break
		}
	}
	if constant {
		w.put(0, 8) // pad, CONSTANT, no wasted bits
		w.putSigned(x[0], bps)
		return
	}
	best, bestBits := -1, int64(len(x))*int64(bps) // VERBATIM
	var bestK int
	for p := 0; p <= 4 && p < len(x); p++ {
		k, bits := rice(residual(x, p))
		if bits += int64(p*bps + 10); bits < bestBits {
			best, bestBits, bestK = p, bits, k
		}
	}
	if best < 0 {
		w.put(1<<1, 8) // VERBATIM
		for _, v := range x {
			w.putSigned(v, bps)
		}
		return
	}
	w.put(uint64(8+best)<<1, 8)
	for _, v := range x[:best] {
		w.putSigned(v, bps)
	}
	w.put(0, 2) // Rice coding method with 4-bit parameters
	w.put(0, 4) // one partition
	w.put(uint64(bestK), 4)
	for _, v := range residual(x, best) {
		u := zigzag(v)
		for q := u >> bestK; q > 0; q-- {
			w.put(0, 1)
		}
		w.put(1, 1)
		w.put(u, bestK)
	}
}
