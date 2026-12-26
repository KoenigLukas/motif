package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

// The one SDP query of the cover client: the AVRCP target record of the phone.

// channel is one L2CAP channel; every Send and Recv is one SDU. Close may be
// called at any time and ends a waiting Recv or Send.
type channel interface {
	Send(b []byte) error
	Recv() ([]byte, error)
	SetWriteDeadline(t time.Time) error
	Close() error
}

// channelDialer connects to a PSM. ertm asks for enhanced retransmission
// mode, which OBEX over L2CAP needs. ctx bounds the connect only.
type channelDialer func(ctx context.Context, addr net.HardwareAddr, psm uint16, ertm bool) (channel, error)

const (
	psmSDP = 1
	// Bounds of the answers: nesting, rounds of continuation, bytes of all
	// rounds and bytes of a continuation state (16 by the SDP specification).
	maxSDPDepth        = 8
	maxSDPRounds       = 49
	maxSDPBytes        = 16 << 10
	maxSDPContinuation = 16
)

// AVRCPRecord is what the phone's AVRCP target record says.
type AVRCPRecord struct {
	Version  uint64
	Features uint64
	PSM      uint16 // of the cover art responder, 0 without one
}

// validPSM reports whether psm is in the dynamic range of L2CAP: from
// 0x1001, the low byte odd and the high byte even.
func validPSM(psm uint16) bool { return psm >= 0x1001 && psm&0x0101 == 1 }

// QueryAVRCP asks the phone for its AVRCP target record. ctx bounds it.
func QueryAVRCP(ctx context.Context, addr net.HardwareAddr) (AVRCPRecord, error) {
	return queryAVRCP(ctx, dialL2CAP, addr)
}

func queryAVRCP(ctx context.Context, dial channelDialer, addr net.HardwareAddr) (AVRCPRecord, error) {
	var r AVRCPRecord
	ch, err := dial(ctx, addr, psmSDP, false)
	if err != nil {
		return r, err
	}
	defer func() { _ = ch.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = ch.Close() })
	defer stop()

	var all, cont []byte
	for tid := uint16(1); ; tid++ {
		if tid > maxSDPRounds || ctx.Err() != nil {
			return r, errors.New("the SDP answer does not end")
		}
		// Search 0x110C, at most 1000 bytes, attributes 0x0000-0xffff.
		p := []byte{0x35, 3, 0x19, 0x11, 0x0c, 0x03, 0xe8, 0x35, 5, 0x0a, 0, 0, 0xff, 0xff}
		p = append(append(p, byte(len(cont))), cont...) //nolint:gosec // at most maxSDPContinuation
		req := binary.BigEndian.AppendUint16([]byte{6}, tid)
		req = binary.BigEndian.AppendUint16(req, uint16(len(p))) //nolint:gosec // a short request
		if err := ch.Send(append(req, p...)); err != nil {
			return r, err
		}
		b, err := ch.Recv()
		if err != nil {
			return r, err
		}
		var part []byte
		if part, cont, err = sdpAnswer(b); err != nil {
			return r, err
		}
		all = append(all, part...)
		if len(cont) == 0 {
			break
		}
		if len(part) == 0 || len(all) > maxSDPBytes {
			return r, errors.New("the SDP answer does not end")
		}
	}
	return avrcpRecord(all)
}

// sdpAnswer splits one ServiceSearchAttributeResponse into its bytes of the
// attribute lists and its continuation state.
func sdpAnswer(b []byte) (part, cont []byte, err error) {
	bad := errors.New("malformed SDP answer")
	if len(b) < 8 || b[0] != 7 || int(binary.BigEndian.Uint16(b[3:])) != len(b)-5 {
		return nil, nil, bad
	}
	n := int(binary.BigEndian.Uint16(b[5:]))
	if n > len(b)-8 {
		return nil, nil, bad
	}
	cont = b[7+n+1:]
	if int(b[7+n]) != len(cont) || len(cont) > maxSDPContinuation {
		return nil, nil, bad
	}
	return b[7 : 7+n], cont, nil
}

// sdpElem is one SDP data element: a number, a UUID or a sequence.
type sdpElem struct {
	num uint64
	seq []sdpElem
}

func sdpParse(b []byte, depth int) (sdpElem, []byte, error) {
	var e sdpElem
	bad := errors.New("malformed SDP element")
	if len(b) == 0 || depth > maxSDPDepth {
		return e, nil, bad
	}
	kind, idx := b[0]>>3, b[0]&7
	b = b[1:]
	n := uint64(0)
	switch {
	case kind == 0:
	case idx < 5:
		n = 1 << idx
	default:
		w := 1 << (idx - 5)
		if len(b) < w {
			return e, nil, bad
		}
		for _, c := range b[:w] {
			n = n<<8 | uint64(c)
		}
		b = b[w:]
	}
	if n > uint64(len(b)) {
		return e, nil, bad
	}
	raw, b := b[:n], b[n:]
	if kind == 6 || kind == 7 {
		for rest := raw; len(rest) > 0; {
			var c sdpElem
			var err error
			if c, rest, err = sdpParse(rest, depth+1); err != nil {
				return e, nil, err
			}
			e.seq = append(e.seq, c)
		}
	} else if n <= 8 {
		for _, c := range raw {
			e.num = e.num<<8 | uint64(c)
		}
	}
	return e, b, nil
}

// avrcpRecord reads the profile version, the features and the PSM of the
// OBEX stack among the additional protocol lists.
func avrcpRecord(b []byte) (AVRCPRecord, error) {
	var r AVRCPRecord
	top, _, err := sdpParse(b, 0)
	if err != nil {
		return r, err
	}
	for _, rec := range top.seq {
		for i := 0; i+1 < len(rec.seq); i += 2 {
			v := rec.seq[i+1]
			switch rec.seq[i].num {
			case 0x0009:
				if len(v.seq) > 0 && len(v.seq[0].seq) > 1 {
					r.Version = v.seq[0].seq[1].num
				}
			case 0x0311:
				r.Features = v.num
			case 0x000d:
				for _, stack := range v.seq {
					var psm uint64
					obex := false
					for _, proto := range stack.seq {
						if len(proto.seq) == 0 {
							continue
						}
						switch proto.seq[0].num {
						case 0x0100:
							if len(proto.seq) > 1 {
								psm = proto.seq[1].num
							}
						case 0x0008:
							obex = true
						}
					}
					if obex && psm <= 0xffff {
						r.PSM = uint16(psm)
					}
				}
			}
		}
	}
	return r, nil
}
