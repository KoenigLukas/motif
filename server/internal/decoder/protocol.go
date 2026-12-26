package decoder

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// The output profile of NFR-AUDIO-004: what every PCM frame holds.
const (
	SampleRate    = 48000
	Channels      = 2
	BytesPerFrame = 4 // one s16le sample per channel
)

// ProtocolVersion is the first byte of every frame (see the package doc).
const ProtocolVersion byte = 1

// MaxPayload bounds the payload of one frame.
const MaxPayload = 64 * 1024

// headerSize is version, type and the 32-bit length.
const headerSize = 6

// Frame types.
const (
	frameRequest  byte = 'Q'
	frameAnalysis byte = 'A'
	framePCM      byte = 'P'
	frameTrailer  byte = 'T'
)

// errProtocol marks a frame that breaks the wire protocol.
var errProtocol = errors.New("decoder protocol error")

// request is the payload of the request frame. Raw, when set, asks for the
// raw mode (ADR 0077 point 6): the descriptor is a pipe carrying raw PCM as
// Raw describes, not a library file (see the package doc).
type request struct {
	StartMs int64     `json:"startMs"`
	Raw     *rawInput `json:"raw,omitempty"`
}

// rawInput describes the raw PCM of a raw-mode request. The helper accepts
// exactly s16le stereo at one of rawRates, nothing else.
type rawInput struct {
	Format   string `json:"format"`
	Rate     int    `json:"rate"`
	Channels int    `json:"channels"`
}

// rawFormat is the one raw sample format: signed 16-bit little-endian,
// interleaved (BlueALSA's S16_LE, ADR 0077 point 5).
const rawFormat = "s16le"

// rawRates are the input rates of the raw mode: what an A2DP source
// negotiates (44.1 kHz, ADR 0077 point 5) and the output rate itself.
var rawRates = map[int]bool{44100: true, SampleRate: true}

// validRaw reports whether in is a raw input the helper accepts.
func validRaw(in rawInput) bool {
	return in.Format == rawFormat && rawRates[in.Rate] && in.Channels == Channels
}

// parseRequest decodes a request payload. A file-mode request is read as
// before; the raw description is decoded strictly (no unknown fields, no
// wrong types) and validated, and a raw request with a start position is
// refused: a live stream has no position to start from.
func parseRequest(payload []byte) (request, error) {
	var wire struct {
		StartMs int64           `json:"startMs"`
		Raw     json.RawMessage `json:"raw"`
	}
	if err := json.Unmarshal(payload, &wire); err != nil {
		return request{}, err
	}
	req := request{StartMs: max(wire.StartMs, 0)}
	if len(wire.Raw) == 0 || bytes.Equal(wire.Raw, []byte("null")) {
		return req, nil
	}
	// The raw mode is new, so its whole request is strict: no member beyond
	// startMs and raw (file mode stays lenient for compatibility).
	whole := json.NewDecoder(bytes.NewReader(payload))
	whole.DisallowUnknownFields()
	if err := whole.Decode(&wire); err != nil {
		return request{}, fmt.Errorf("%w: raw request: %w", errProtocol, err)
	}
	var in rawInput
	dec := json.NewDecoder(bytes.NewReader(wire.Raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return request{}, fmt.Errorf("%w: raw input: %w", errProtocol, err)
	}
	if !validRaw(in) {
		return request{}, fmt.Errorf("%w: raw input not accepted", errProtocol)
	}
	if wire.StartMs != 0 {
		return request{}, fmt.Errorf("%w: raw input with a start position", errProtocol)
	}
	req.Raw = &in
	return req, nil
}

// trailer is the payload of the trailer frame. Busy marks the refusal of a
// helper at its -max-procs limit: a capacity problem, not the file's, so it
// carries no kind (the client answers ErrBusy).
type trailer struct {
	ExitOK bool        `json:"exitOK"`
	Busy   bool        `json:"busy,omitempty"`
	Kind   FailureKind `json:"kind,omitempty"`
	Reason string      `json:"reason,omitempty"`
}

// appendFrame appends one frame to dst.
func appendFrame(dst []byte, typ byte, payload []byte) []byte {
	var h [headerSize]byte
	h[0] = ProtocolVersion
	h[1] = typ
	binary.BigEndian.PutUint32(h[2:], uint32(len(payload))) //nolint:gosec // callers keep payloads within MaxPayload
	dst = append(dst, h[:]...)
	return append(dst, payload...)
}

// writeFrame writes one frame in a single Write.
func writeFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > MaxPayload {
		return fmt.Errorf("%w: payload of %d bytes", errProtocol, len(payload))
	}
	_, err := w.Write(appendFrame(make([]byte, 0, headerSize+len(payload)), typ, payload))
	return err
}

// readHeader reads a frame header and checks its version, type and length.
func readHeader(r io.Reader) (typ byte, length int, err error) {
	var h [headerSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, 0, err
	}
	if h[0] != ProtocolVersion {
		return 0, 0, fmt.Errorf("%w: version %d, want %d", errProtocol, h[0], ProtocolVersion)
	}
	switch h[1] {
	case frameRequest, frameAnalysis, framePCM, frameTrailer:
	default:
		return 0, 0, fmt.Errorf("%w: unknown frame type 0x%02x", errProtocol, h[1])
	}
	n := binary.BigEndian.Uint32(h[2:])
	if n > MaxPayload {
		return 0, 0, fmt.Errorf("%w: frame of %d bytes", errProtocol, n)
	}
	return h[1], int(n), nil
}

// readFrame reads a whole frame.
func readFrame(r io.Reader) (typ byte, payload []byte, err error) {
	typ, n, err := readHeader(r)
	if err != nil {
		return 0, nil, err
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, unexpected(err)
	}
	return typ, payload, nil
}

// unexpected turns an EOF inside a frame into io.ErrUnexpectedEOF.
func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
