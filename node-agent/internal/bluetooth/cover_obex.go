package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"time"
	"unicode/utf16"
)

// The OBEX session with the phone's cover art responder (Basic Imaging).

const (
	obexConnect  = 0x80
	obexGet      = 0x83
	obexAbort    = 0xff
	obexContinue = 0x90
	obexSuccess  = 0xa0

	headerName       = 0x30 // Img-Handle
	headerType       = 0x42
	headerTarget     = 0x46
	headerBody       = 0x48
	headerEndOfBody  = 0x49
	headerDescriptor = 0x71
	headerLength     = 0xc3
	headerConnection = 0xcb

	// Bounds of one get: its packets, and those in a row without a byte of
	// the object.
	maxGetPackets   = 5000
	maxEmptyPackets = 16
)

var bipTarget = []byte{0x71, 0x63, 0xdd, 0x54, 0x4a, 0x7e, 0x11, 0xe2, 0xb4, 0x7c, 0x00, 0x50, 0xc2, 0x49, 0x00, 0x48}

var (
	// errRefused: the phone answered with an error code.
	errRefused  = errors.New("the phone refuses the OBEX request")
	errTooLarge = errors.New("the object is too large")
	errOBEX     = errors.New("malformed OBEX answer")
)

// CoverSession is an OBEX connection for covers. It serves one call at a
// time; only Close may run beside another.
type CoverSession struct {
	ch channel
	tm coverTiming
	// in takes the answers that read receives; lost closes when the channel
	// ended, with readErr set, also while no call waits.
	in        chan []byte
	lost      chan struct{}
	readErr   error
	connID    []byte // the whole Connection Id header, or nil
	maxPacket int
	// dead: the two sides no longer agree where they are; Close it.
	dead bool
}

// DialCover opens the cover connection on the PSM of QueryAVRCP. ctx bounds
// the connect.
func DialCover(ctx context.Context, addr net.HardwareAddr, psm uint16) (*CoverSession, error) {
	return dialCover(ctx, dialL2CAP, addr, psm, coverDefaults)
}

func dialCover(ctx context.Context, dial channelDialer, addr net.HardwareAddr, psm uint16, tm coverTiming) (*CoverSession, error) {
	ch, err := dial(ctx, addr, psm, true)
	if err != nil {
		return nil, err
	}
	s := newCoverSession(ch, tm)
	// A ctx that ends during the connect closes at once, without a grace.
	stop := context.AfterFunc(ctx, s.Close)
	defer stop()
	if err := s.connect(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func newCoverSession(ch channel, tm coverTiming) *CoverSession {
	s := &CoverSession{ch: ch, tm: tm, in: make(chan []byte, 1), lost: make(chan struct{})}
	go s.read()
	return s
}

// read receives until the channel ends, so that its loss shows while no call
// waits. A phone that sends what nobody asked for loses the channel.
func (s *CoverSession) read() {
	defer close(s.lost)
	for {
		b, err := s.ch.Recv()
		if err != nil {
			s.readErr = err
			return
		}
		select {
		case s.in <- b:
		default:
			s.readErr = errOBEX
			s.Close()
			return
		}
	}
}

func (s *CoverSession) isLost() bool {
	select {
	case <-s.lost:
		return true
	default:
		return false
	}
}

func (s *CoverSession) connect(ctx context.Context) error {
	body := append([]byte{0x15, 0, 0x7f, 0xff}, obexHeader(headerTarget, bipTarget)...)
	b, err := s.exchange(ctx, obexPacket(obexConnect, body))
	if err != nil {
		return err
	}
	if len(b) < 7 || b[0] != obexSuccess || int(binary.BigEndian.Uint16(b[1:])) != len(b) {
		return errors.New("OBEX connect refused")
	}
	s.maxPacket = int(binary.BigEndian.Uint16(b[5:]))
	return obexHeaders(b[7:], func(id byte, v []byte) {
		if id == headerConnection {
			s.connID = append([]byte{headerConnection}, v...)
		}
	})
}

// MaxPacket is the largest packet the phone takes.
func (s *CoverSession) MaxPacket() int { return s.maxPacket }

// Close closes the connection.
func (s *CoverSession) Close() { _ = s.ch.Close() }

// exchange sends one request and reads its answer, within the packet bound
// and ctx's deadline. A cancelled ctx leaves the answer a short grace, so
// that the connection stays usable.
func (s *CoverSession) exchange(ctx context.Context, req []byte) ([]byte, error) {
	select {
	case <-s.in:
		return nil, errOBEX // an answer to no request
	default:
	}
	deadline := time.Now().Add(s.tm.packet)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := s.ch.SetWriteDeadline(deadline); err != nil {
		return nil, err
	}
	if err := s.ch.Send(req); err != nil {
		return nil, err
	}
	bound := time.NewTimer(time.Until(deadline))
	defer bound.Stop()
	done := ctx.Done()
	for {
		select {
		case b := <-s.in:
			return b, nil
		case <-s.lost:
			select {
			case b := <-s.in:
				return b, nil
			default:
				return nil, s.readErr
			}
		case <-bound.C:
			return nil, os.ErrDeadlineExceeded
		case <-done:
			if !errors.Is(ctx.Err(), context.Canceled) {
				return nil, ctx.Err()
			}
			done = nil
			bound.Reset(min(s.tm.grace, time.Until(deadline)))
		}
	}
}

// Get fetches one object of at most limit bytes and returns the packets it
// took. ctx ends it between two packets, with an OBEX abort.
func (s *CoverSession) Get(ctx context.Context, typ, handle, descriptor string, limit int) ([]byte, int, error) {
	h := append([]byte(nil), s.connID...)
	h = append(h, obexHeader(headerType, append([]byte(typ), 0))...)
	var u []byte
	for _, r := range utf16.Encode([]rune(handle)) {
		u = binary.BigEndian.AppendUint16(u, r)
	}
	h = append(h, obexHeader(headerName, append(u, 0, 0))...)
	if descriptor != "" {
		h = append(h, obexHeader(headerDescriptor, []byte(descriptor))...)
	}
	req := obexPacket(obexGet, h)

	var out []byte
	empty := 0
	for n := 1; n <= maxGetPackets; n++ {
		if err := ctx.Err(); err != nil {
			if n > 1 {
				s.abort()
			}
			return nil, n - 1, err
		}
		b, err := s.exchange(ctx, req)
		if err != nil {
			s.dead = true
			return nil, n, err
		}
		if len(b) < 3 || int(binary.BigEndian.Uint16(b[1:])) != len(b) {
			s.dead = true
			return nil, n, errOBEX
		}
		if b[0] != obexContinue && b[0] != obexSuccess {
			return nil, n, errRefused // that ends the operation
		}
		got, over := len(out), false
		err = obexHeaders(b[3:], func(id byte, v []byte) {
			switch id {
			case headerBody, headerEndOfBody:
				if over = over || len(v) > limit-len(out); !over {
					out = append(out, v...)
				}
			case headerLength:
				if len(v) == 4 && uint64(binary.BigEndian.Uint32(v)) > uint64(max(limit, 0)) {
					over = true
				}
			}
		})
		switch {
		case err != nil:
			s.dead = true
			return nil, n, err
		case over:
			if b[0] == obexContinue {
				s.abort()
			}
			return nil, n, errTooLarge
		case b[0] == obexSuccess:
			return out, n, nil
		}
		if len(out) > got {
			empty = 0
		} else if empty++; empty > maxEmptyPackets {
			break
		}
		req = obexPacket(obexGet, nil)
	}
	s.dead = true
	return nil, maxGetPackets, errOBEX
}

// abort ends an unfinished get, so that the next one starts afresh.
func (s *CoverSession) abort() {
	ctx, cancel := context.WithTimeout(context.Background(), s.tm.grace)
	defer cancel()
	b, err := s.exchange(ctx, obexPacket(obexAbort, s.connID))
	if err != nil || len(b) < 1 || b[0] != obexSuccess {
		s.dead = true
	}
}

func obexHeader(id byte, v []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{id}, uint16(len(v)+3)), v...) //nolint:gosec // short headers
}

func obexPacket(op byte, body []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{op}, uint16(len(body)+3)), body...) //nolint:gosec // short packets
}

// obexHeaders calls f for every header of b; the top bits of the id give its
// form.
func obexHeaders(b []byte, f func(id byte, v []byte)) error {
	for len(b) > 0 {
		start, n := 1, 0
		switch b[0] >> 6 {
		case 0, 1: // id, length, bytes
			if len(b) < 3 {
				return errOBEX
			}
			start, n = 3, int(binary.BigEndian.Uint16(b[1:]))
		case 2: // id, one byte
			n = 2
		case 3: // id, four bytes
			n = 5
		}
		if n < start || n > len(b) {
			return errOBEX
		}
		f(b[0], b[start:n])
		b = b[n:]
	}
	return nil
}
