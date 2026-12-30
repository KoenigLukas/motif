package bluetooth

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake phone replays the exchange of the contact test of 2026-12-23
// (docs/research): AVRCP 1.6 with features 0x01d1 and the cover port 0x1009,
// properties of 157 bytes with a native 200*200 and a variant 280*280, and
// packets of at most 1024 bytes.

const handle = "0000001"

var (
	recordedProps = xmlProps(`<native encoding="JPEG" pixel="200*200"/>` + "\r\n" + `<variant encoding="JPEG" pixel="280*280"/>`)
	native200     = jpeg(10_000, 2)
	variant280    = jpeg(41_000, 8)
	thumbnail     = jpeg(9_000, 3)
)

func xmlProps(inner string) []byte {
	s := `<image-properties version="1.0" handle="0000001">` + "\r\n" + inner + "\r\n</image-properties>"
	return []byte(s + strings.Repeat(" ", max(157-len(s), 0)))
}

func jpeg(n int, fill byte) []byte {
	b := bytes.Repeat([]byte{fill}, n)
	copy(b, []byte{0xff, 0xd8, 0xff})
	return b
}

func uintElem(v uint16) []byte { return binary.BigEndian.AppendUint16([]byte{0x09}, v) }
func uuidElem(v uint16) []byte { return binary.BigEndian.AppendUint16([]byte{0x19}, v) }
func seqElem(items ...[]byte) []byte {
	b := bytes.Join(items, nil)
	return append([]byte{0x35, byte(len(b))}, b...) //nolint:gosec // short test records
}

// attributeLists is the SDP answer: one record, with the OBEX stack on psm
// (0: no cover art).
func attributeLists(psm uint16) []byte {
	items := [][]byte{
		uintElem(0x0009), seqElem(seqElem(uuidElem(0x110e), uintElem(0x0106))),
		uintElem(0x0311), uintElem(0x01d1),
	}
	if psm != 0 {
		items = append(items, uintElem(0x000d), seqElem(
			seqElem(seqElem(uuidElem(0x0100), uintElem(0x001b)), seqElem(uuidElem(0x0017))),
			seqElem(seqElem(uuidElem(0x0100), uintElem(psm)), seqElem(uuidElem(0x0008))),
		))
	}
	return seqElem(seqElem(items...))
}

func sdpReply(req, part, cont []byte) []byte {
	params := binary.BigEndian.AppendUint16(nil, uint16(len(part)))                    //nolint:gosec // short test answers
	params = append(append(append(params, part...), byte(len(cont))), cont...)         //nolint:gosec // as above
	b := binary.BigEndian.AppendUint16([]byte{7, req[1], req[2]}, uint16(len(params))) //nolint:gosec // as above
	return append(b, params...)
}

// fakePhone answers on in-memory channels.
type fakePhone struct {
	mu      sync.Mutex
	psms    []uint16
	ertm    []bool
	reqs    [][]byte // every request on the cover port
	open    int
	sdp     func(req []byte) []byte // nil answer: silence
	obex    func(req []byte) []byte // nil: the phone's own
	dialErr error

	// objects by "type|pixel", the pixel of the descriptor; a missing one is
	// refused.
	objects map[string][]byte
	rest    []byte // of the get under way
	channel *peerChannel
}

func recordedPhone() *fakePhone {
	f := &fakePhone{objects: map[string][]byte{
		typeProperties + "|":   recordedProps,
		typeImage + "|280*280": variant280,
		typeImage + "|":        native200,
		typeThumbnail + "|":    thumbnail,
	}}
	f.sdp = func(req []byte) []byte { return sdpReply(req, attributeLists(0x1009), nil) }
	return f
}

// answer is the phone's OBEX side: packets of at most 1024 bytes.
func (f *fakePhone) answer(req []byte) []byte {
	switch req[0] {
	case obexConnect:
		return obexPacket(obexSuccess, append([]byte{0x15, 0, 0x04, 0x00}, headerConnection, 0, 0, 0, 1))
	case obexAbort:
		f.rest = nil
		return obexPacket(obexSuccess, nil)
	}
	if len(req) > 3 {
		var typ, pixel string
		_ = obexHeaders(req[3:], func(id byte, v []byte) {
			switch id {
			case headerType:
				typ = string(bytes.TrimRight(v, "\x00"))
			case headerDescriptor:
				_, after, _ := strings.Cut(string(v), `pixel="`)
				pixel, _, _ = strings.Cut(after, `"`)
			}
		})
		var ok bool
		if f.rest, ok = f.objects[typ+"|"+pixel]; !ok {
			return obexPacket(0xc4, nil)
		}
	}
	n := min(len(f.rest), 1024-6)
	part := f.rest[:n]
	f.rest = f.rest[n:]
	if len(f.rest) > 0 {
		return obexPacket(obexContinue, obexHeader(headerBody, part))
	}
	return obexPacket(obexSuccess, obexHeader(headerEndOfBody, part))
}

func (f *fakePhone) dial(_ context.Context, _ net.HardwareAddr, psm uint16, ertm bool) (channel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.psms, f.ertm = append(f.psms, psm), append(f.ertm, ertm)
	if f.dialErr != nil {
		return nil, f.dialErr
	}
	f.open++
	c := &peerChannel{f: f, psm: psm, in: make(chan []byte, 4), closed: make(chan struct{})}
	if psm != psmSDP {
		f.channel = c
	}
	return c, nil
}

func (f *fakePhone) seen() (dials, open int, reqs [][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.psms), f.open, slices.Clone(f.reqs)
}

type peerChannel struct {
	f      *fakePhone
	psm    uint16
	in     chan []byte // an empty packet: the phone closes
	closed chan struct{}
	once   sync.Once
}

func (c *peerChannel) Send(b []byte) error {
	select {
	case <-c.closed:
		return os.ErrClosed
	default:
	}
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	var reply []byte
	if c.psm == psmSDP {
		reply = c.f.sdp(b)
	} else {
		c.f.reqs = append(c.f.reqs, bytes.Clone(b))
		if c.f.obex != nil {
			reply = c.f.obex(b)
		} else {
			reply = c.f.answer(b)
		}
	}
	if reply != nil {
		c.in <- reply
	}
	return nil
}

func (c *peerChannel) Recv() ([]byte, error) {
	select {
	case b := <-c.in:
		if len(b) == 0 {
			return nil, io.EOF
		}
		return b, nil
	case <-c.closed:
		return nil, os.ErrClosed
	}
}

func (c *peerChannel) SetWriteDeadline(time.Time) error { return nil }

func (c *peerChannel) Close() error {
	c.once.Do(func() {
		close(c.closed)
		c.f.mu.Lock()
		c.f.open--
		c.f.mu.Unlock()
	})
	return nil
}

// hangUp closes the cover channel from the phone's side.
func (f *fakePhone) hangUp() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.channel.in <- []byte{}
}

func (f *fakePhone) setDialErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dialErr = err
}

// steppedClock is time that moves when a test says so.
type steppedClock struct {
	mu    sync.Mutex
	at    time.Time
	waits map[chan time.Time]time.Time
}

func newSteppedClock() *steppedClock {
	return &steppedClock{at: time.Unix(1000, 0), waits: map[chan time.Time]time.Time{}}
}

func (s *steppedClock) now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at
}

func (s *steppedClock) wake(at time.Time) <-chan time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan time.Time, 1)
	if at.After(s.at) {
		s.waits[ch] = at
	} else {
		ch <- s.at
	}
	return ch
}

func (s *steppedClock) advance(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.at = s.at.Add(d)
	for ch, at := range s.waits {
		if !at.After(s.at) {
			ch <- s.at
			delete(s.waits, ch)
		}
	}
}

// awaits waits until something sleeps for d from now.
func (s *steppedClock) awaits(t *testing.T, d time.Duration) {
	t.Helper()
	waitFor(t, "a wait of "+d.String(), func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, at := range s.waits {
			if at.Equal(s.at.Add(d)) {
				return true
			}
		}
		return false
	})
}

func (s *steppedClock) use(c *Covers) { c.now, c.at = s.now, s.wake }

// dialled waits until the phone was dialled n times.
func dialled(t *testing.T, f *fakePhone, n int) {
	t.Helper()
	waitFor(t, strconv.Itoa(n)+" dials", func() bool {
		dials, _, _ := f.seen()
		return dials >= n
	})
	if dials, _, _ := f.seen(); dials != n {
		t.Fatalf("%d dials, want %d", dials, n)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var fastCover = coverTiming{
	connect: time.Second, fetch: time.Second, packet: 100 * time.Millisecond,
	grace:   50 * time.Millisecond,
	retries: []time.Duration{time.Hour, 2 * time.Hour, 3 * time.Hour},
}

// patientCover is for a phone that answers: the limits of the product, so
// that a loaded machine does not end an exchange.
var patientCover = coverTiming{
	connect: coverDefaults.connect, fetch: coverDefaults.fetch, packet: coverDefaults.packet,
	grace: fastCover.grace, retries: fastCover.retries,
}

// covers is the client with the phone already there.
func covers(t *testing.T, f *fakePhone, tm coverTiming, opts ...CoverOption) *Covers {
	t.Helper()
	c := NewCovers(opts...)
	c.dial, c.tm = f.dial, tm
	return appear(t, c, f)
}

// steppedCovers is covers on the default schedule and a stepped clock.
func steppedCovers(t *testing.T, f *fakePhone, opts ...CoverOption) (*Covers, *steppedClock) {
	t.Helper()
	c, clock := NewCovers(opts...), newSteppedClock()
	c.dial, c.tm = f.dial, fastCover
	c.tm.retries, c.tm.stable = coverDefaults.retries, coverDefaults.stable
	clock.use(c)
	return appear(t, c, f), clock
}

func appear(t *testing.T, c *Covers, f *fakePhone) *Covers {
	t.Helper()
	addr, err := net.ParseMAC(peerAddr)
	if err != nil {
		t.Fatal(err)
	}
	c.PhoneConnected(addr, nil)
	t.Cleanup(func() {
		c.PhoneGone()
		waitFor(t, "the channels to close", func() bool { _, open, _ := f.seen(); return open == 0 })
	})
	return c
}

// Verifies: FR-AUDIO-023 (the cover comes over the SDP query and the OBEX
// requests that worked against the iPhone, the largest picture offered; the
// log names neither the phone nor the picture).
func TestCoverFetchRecordedExchange(t *testing.T) {
	f := recordedPhone()
	log := &syncBuffer{}
	c := covers(t, f, patientCover, CoverLog(slog.New(slog.NewTextHandler(log, nil))))
	b, err := c.Fetch(context.Background(), handle)
	if err != nil || !bytes.Equal(b, variant280) {
		t.Fatalf("Fetch: %d bytes, %v", len(b), err)
	}
	dials, _, reqs := f.seen()
	if dials != 2 || !slices.Equal(f.psms, []uint16{1, 0x1009}) || !slices.Equal(f.ertm, []bool{false, true}) {
		t.Fatalf("dialled %v, ERTM %v", f.psms, f.ertm)
	}
	connect := "80001a15007fff4600137163dd544a7e11e2b47c0050c2490048"
	if got := hex.EncodeToString(reqs[0]); got != connect {
		t.Fatalf("connect %s", got)
	}
	// The properties request: connection id, type, the handle in UTF-16.
	get := "83" + "0032" + "cb00000001" + "42" + "0017" + hex.EncodeToString([]byte(typeProperties+"\x00")) +
		"30" + "0013" + "0030003000300030003000300031" + "0000"
	if got := hex.EncodeToString(reqs[1]); got != get {
		t.Fatalf("get %s, want %s", got, get)
	}
	want := `<image-descriptor version="1.0"><image encoding="JPEG" pixel="280*280"/></image-descriptor>`
	if !bytes.Contains(reqs[2], []byte(want)) {
		t.Fatal("the variant's descriptor is not the recorded one")
	}
	if l := log.String(); strings.Count(l, "covers available") != 1 || strings.Count(l, "\n") != 1 ||
		strings.Contains(l, "11:22") || strings.Contains(l, handle) {
		t.Fatalf("log: %s", l)
	}
}

// Verifies: FR-AUDIO-023 (only a JPEG or PNG of at most 512 KiB is taken,
// else the next best picture; a description that is malformed, too large or
// declares entities gives none).
func TestCoverPictureChoice(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...)
	gif := append([]byte("GIF89a"), make([]byte, 100)...)
	full, over := jpeg(maxCover, 1), jpeg(maxCover+1, 1)
	variant := typeImage + "|280*280"
	for _, s := range []struct {
		name    string
		props   []byte            // nil: the recorded ones
		objects map[string][]byte // nil value: the phone refuses
		want    []byte            // nil: no cover
	}{
		{"exactly the limit", nil, map[string][]byte{variant: full}, full},
		{"the variant too large", nil, map[string][]byte{variant: over}, native200},
		{"the variant refused", nil, map[string][]byte{variant: nil}, native200},
		{"the variant of a wrong type", nil, map[string][]byte{variant: gif}, native200},
		{"only the thumbnail", nil, map[string][]byte{variant: nil, typeImage + "|": nil}, thumbnail},
		{"all too large", nil, map[string][]byte{variant: over, typeImage + "|": over, typeThumbnail + "|": over}, nil},
		{"all of a wrong type", nil, map[string][]byte{variant: gif, typeImage + "|": gif, typeThumbnail + "|": gif}, nil},
		{"nothing offered", nil, map[string][]byte{variant: nil, typeImage + "|": nil, typeThumbnail + "|": nil}, nil},
		{"a PNG variant in a range", xmlProps(`<native encoding="BMP" pixel="900*900"/><variant encoding="png" pixel="80*60-640*480"/>`),
			map[string][]byte{typeImage + "|640*480": png}, png},
		{"a larger variant over the limit by its size", xmlProps(`<native encoding="JPEG" pixel="200*200"/><variant encoding="JPEG" pixel="280*280" size="524289"/>`),
			nil, native200},
		{"an unusable native and no variant", xmlProps(`<native encoding="BMP" pixel="200*200"/>`), nil, thumbnail},
		{"an injected pixel", xmlProps(`<variant encoding="JPEG" pixel="280*280&quot; x=&quot;"/>`), nil, native200},
		{"malformed", []byte("<image-properties><native"), nil, nil},
		{"another root", []byte("<x/>"), nil, nil},
		{"two roots", []byte("<image-properties/><image-properties/>"), nil, nil},
		{"nested deeply", xmlProps(strings.Repeat("<a>", 8) + strings.Repeat("</a>", 8)), nil, nil},
		{"an unknown entity", xmlProps(`<native encoding="&big;"/>`), nil, nil},
		{"a DTD", append([]byte(`<!DOCTYPE x [<!ENTITY a "aaaa">]>`), recordedProps...), nil, nil},
		{"too large a description", xmlProps(strings.Repeat(" ", maxProperties)), nil, nil},
	} {
		t.Run(s.name, func(t *testing.T) {
			f := recordedPhone()
			if s.props != nil {
				f.objects[typeProperties+"|"] = s.props
			}
			for k, v := range s.objects {
				if v == nil {
					delete(f.objects, k)
				} else {
					f.objects[k] = v
				}
			}
			c := covers(t, f, patientCover)
			b, err := c.Fetch(context.Background(), handle)
			if !bytes.Equal(b, s.want) || (s.want == nil) != errors.Is(err, ErrNoCover) {
				t.Fatalf("Fetch: %d bytes, %v; want %d", len(b), err, len(s.want))
			}
			// The connection stays usable.
			if dials, open, _ := f.seen(); dials != 2 || open != 1 {
				t.Fatalf("%d dials, %d open", dials, open)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (a phone that is silent, lies about lengths, never
// ends or drops the connection gives no cover in bounded time; a connection
// lost by it is opened anew in the background).
func TestCoverHostileTransfer(t *testing.T) {
	get := func(reply []byte) func(*fakePhone, []byte) []byte {
		return func(*fakePhone, []byte) []byte { return reply }
	}
	lie := obexPacket(obexSuccess, obexHeader(headerEndOfBody, []byte("x")))
	lie[2]++
	headerLie := obexPacket(obexSuccess, []byte{headerBody, 0xff, 0xff, 'x'})
	for _, s := range []struct {
		name  string
		reply func(f *fakePhone, req []byte) []byte
		lost  bool // the connection with it
	}{
		{"silent", get(nil), true},
		{"closes", get([]byte{}), true},
		{"a packet length that lies", get(lie), true},
		{"a header length that lies", get(headerLie), true},
		{"empty bodies for ever", get(obexPacket(obexContinue, obexHeader(headerBody, nil))), true},
		{"a body for ever", get(obexPacket(obexContinue, obexHeader(headerBody, make([]byte, 1000)))), false},
		{"announces too much", get(obexPacket(obexContinue, []byte{headerLength, 0xff, 0xff, 0xff, 0xff})), false},
	} {
		t.Run(s.name, func(t *testing.T) {
			f := recordedPhone()
			f.obex = func(req []byte) []byte {
				if req[0] != obexGet {
					return f.answer(req)
				}
				return s.reply(f, req)
			}
			c, clock := steppedCovers(t, f)
			if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
				t.Fatalf("Fetch: %v", err)
			}
			want := 2
			if s.lost {
				clock.awaits(t, 5*time.Second)
				clock.advance(5 * time.Second)
				want = 4
			}
			dialled(t, f, want)
		})
	}
}

// Verifies: FR-AUDIO-023 (a phone whose record names no cover port is asked
// once per connection of the phone).
func TestCoverUnsupportedIsFinal(t *testing.T) {
	for _, s := range []struct {
		name string
		psm  uint16
	}{{"no cover stack", 0}, {"an even PSM", 0x1002}, {"a reserved PSM", 0x0019}} {
		t.Run(s.name, func(t *testing.T) {
			f := recordedPhone()
			f.sdp = func(req []byte) []byte { return sdpReply(req, attributeLists(s.psm), nil) }
			log := &syncBuffer{}
			c, clock := steppedCovers(t, f, CoverLog(slog.New(slog.NewTextHandler(log, nil))))
			for range 2 {
				clock.advance(time.Hour)
				if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
					t.Fatalf("Fetch: %v", err)
				}
			}
			dialled(t, f, 1)
			if l := log.String(); strings.Count(l, "offers no covers") != 1 || strings.Count(l, "\n") != 1 {
				t.Fatalf("log: %s", l)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (a broken or looping SDP answer or a failed
// connection gives no cover, and a fetch does not dial again before the
// schedule allows it).
func TestCoverConnectionFails(t *testing.T) {
	part := func(p, cont []byte) func([]byte) []byte {
		return func(req []byte) []byte { return sdpReply(req, p, cont) }
	}
	for _, s := range []struct {
		name string
		set  func(f *fakePhone)
	}{
		{"a continuation loop", func(f *fakePhone) { f.sdp = part([]byte{0}, []byte{1}) }},
		{"a continuation without bytes", func(f *fakePhone) { f.sdp = part(nil, []byte{1}) }},
		{"a long continuation state", func(f *fakePhone) { f.sdp = part([]byte{0}, make([]byte, 17)) }},
		{"a length that lies", func(f *fakePhone) {
			f.sdp = func(req []byte) []byte { return []byte{7, req[1], req[2], 0, 5, 0xff, 0xff, 0} }
		}},
		{"an element longer than the answer", func(f *fakePhone) { f.sdp = part([]byte{0x37, 0xff, 0xff, 0xff, 0xff}, nil) }},
		{"nested deeply", func(f *fakePhone) {
			deep := []byte{}
			for range 20 {
				deep = seqElem(deep)
			}
			f.sdp = part(deep, nil)
		}},
		{"an error answer", func(f *fakePhone) { f.sdp = func([]byte) []byte { return []byte{1, 0, 1, 0, 2, 0, 3, 0} } }},
		{"silent", func(f *fakePhone) { f.sdp = func([]byte) []byte { return nil } }},
		{"no connection", func(f *fakePhone) { f.dialErr = errors.New("host is down") }},
		{"OBEX refused", func(f *fakePhone) { f.obex = func([]byte) []byte { return obexPacket(0xc3, []byte{0, 0, 0, 0}) } }},
	} {
		t.Run(s.name, func(t *testing.T) {
			f := recordedPhone()
			s.set(f)
			tm := fastCover
			tm.connect = 200 * time.Millisecond
			c := covers(t, f, tm)
			if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
				t.Fatalf("Fetch: %v", err)
			}
			dials, open, _ := f.seen()
			if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
				t.Fatalf("Fetch: %v", err)
			}
			if after, _, _ := f.seen(); after != dials || open != 0 {
				t.Fatalf("%d dials after %d, %d open", after, dials, open)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (failed connections are tried again after 5, 15 and
// 60 s, then only by a fetch, and no sooner than the schedule by either).
func TestCoverRetrySchedule(t *testing.T) {
	f := recordedPhone()
	f.dialErr = errors.New("host is down")
	c, clock := steppedCovers(t, f)
	fetchFails := func() {
		t.Helper()
		if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
			t.Fatalf("Fetch: %v", err)
		}
	}
	for i, d := range []time.Duration{5 * time.Second, 15 * time.Second, time.Minute} {
		dialled(t, f, i+1)
		clock.awaits(t, d)
		clock.advance(d - time.Millisecond)
		fetchFails()
		dialled(t, f, i+1)
		clock.advance(time.Millisecond)
	}
	dialled(t, f, 4)
	fetchFails() // waits for the attempt's end
	clock.advance(time.Minute - time.Millisecond)
	fetchFails()
	dialled(t, f, 4)

	clock.advance(time.Hour) // the background has stopped
	time.Sleep(20 * time.Millisecond)
	dialled(t, f, 4)
	fetchFails()
	dialled(t, f, 5)
	f.setDialErr(nil)
	clock.awaits(t, 5*time.Second) // and the schedule starts again
	clock.advance(5 * time.Second)
	if b, err := c.Fetch(context.Background(), handle); err != nil || !bytes.Equal(b, variant280) {
		t.Fatalf("Fetch: %d bytes, %v", len(b), err)
	}
	dialled(t, f, 7)
}

// Verifies: FR-AUDIO-023 (after a failed first connect and after a loss while
// idle the connection comes back without a fetch, and the log tells each
// change once).
func TestCoverReconnectsInBackground(t *testing.T) {
	f := recordedPhone()
	f.dialErr = errors.New("host is down")
	log := &syncBuffer{}
	c, clock := steppedCovers(t, f, CoverLog(slog.New(slog.NewTextHandler(log, nil))))
	clock.awaits(t, 5*time.Second)
	f.setDialErr(nil)
	clock.advance(5 * time.Second)
	dialled(t, f, 3)
	waitFor(t, "the connection", func() bool { return strings.Contains(log.String(), "covers available") })
	if b, err := c.Fetch(context.Background(), handle); err != nil || !bytes.Equal(b, variant280) {
		t.Fatalf("Fetch: %d bytes, %v", len(b), err)
	}

	for _, want := range []int{5, 7} { // a delivered picture resets the schedule
		f.hangUp()
		clock.awaits(t, 5*time.Second)
		if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
			t.Fatalf("Fetch: %v", err)
		}
		clock.advance(5 * time.Second)
		dialled(t, f, want)
		if b, err := c.Fetch(context.Background(), handle); err != nil || !bytes.Equal(b, variant280) {
			t.Fatalf("Fetch: %d bytes, %v", len(b), err)
		}
	}
	l := log.String()
	if strings.Count(l, "offers no covers") != 3 || strings.Count(l, "covers available") != 3 || strings.Count(l, "\n") != 6 {
		t.Fatalf("log: %s", l)
	}
}

// Verifies: FR-AUDIO-023 (a phone that accepts and soon closes the connection
// is dialled ever less often, once a minute at the end; a connection that
// lasted a minute starts the schedule again).
func TestCoverShortConnectionsBackOff(t *testing.T) {
	f := recordedPhone()
	log := &syncBuffer{}
	_, clock := steppedCovers(t, f, CoverLog(slog.New(slog.NewTextHandler(log, nil))))
	connections := 0
	connected := func() {
		t.Helper()
		connections++
		dialled(t, f, 2*connections) // the SDP query and the cover channel
		waitFor(t, "the connection", func() bool { return strings.Count(log.String(), "covers available") == connections })
	}
	for _, c := range []struct{ up, pause time.Duration }{
		{0, 5 * time.Second},
		{0, 15 * time.Second},
		{59 * time.Second, time.Minute},
		{0, time.Minute},
		{time.Minute, 5 * time.Second},
	} {
		connected()
		clock.advance(c.up)
		f.hangUp()
		clock.awaits(t, c.pause)
		clock.advance(c.pause)
	}
	connected()
}

// Verifies: FR-AUDIO-023 (a phone that had a cover connection is dialled again
// once a minute for as long as it is connected, however often it refuses).
func TestCoverKeepsDiallingAfterLoss(t *testing.T) {
	f := recordedPhone()
	log := &syncBuffer{}
	_, clock := steppedCovers(t, f, CoverLog(slog.New(slog.NewTextHandler(log, nil))))
	waitFor(t, "the connection", func() bool { return strings.Contains(log.String(), "covers available") })
	f.setDialErr(errors.New("host is down"))
	f.hangUp()
	for i, pause := range []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, time.Minute, time.Minute} {
		clock.awaits(t, pause)
		clock.advance(pause)
		dialled(t, f, 3+i)
	}
}

// Verifies: FR-AUDIO-023 (the loss of the phone ends the wait for another
// attempt, and nothing of the client keeps running).
func TestCoverPhoneGoneWhileWaiting(t *testing.T) {
	before := runtime.NumGoroutine()
	f := recordedPhone()
	f.dialErr = errors.New("host is down")
	c, clock := steppedCovers(t, f)
	clock.awaits(t, 5*time.Second)
	c.PhoneGone()
	waitFor(t, "everything to end", func() bool { return runtime.NumGoroutine() <= before })
	clock.advance(time.Hour)
	dialled(t, f, 1)
}

// Verifies: FR-AUDIO-023 (a fetch cancelled by a song change returns ctx's
// error, aborts the transfer and keeps the connection for the next song).
func TestCoverFetchCancelled(t *testing.T) {
	f := recordedPhone()
	ctx, cancel := context.WithCancel(context.Background())
	gets := 0
	f.obex = func(req []byte) []byte {
		if req[0] == obexGet {
			if gets++; gets == 5 {
				cancel()
			}
		}
		return f.answer(req)
	}
	c := covers(t, f, fastCover)
	if _, err := c.Fetch(ctx, handle); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch: %v", err)
	}
	if _, _, reqs := f.seen(); reqs[len(reqs)-1][0] != obexAbort {
		t.Fatalf("last request 0x%02x", reqs[len(reqs)-1][0])
	}
	if b, err := c.Fetch(context.Background(), handle); err != nil || !bytes.Equal(b, variant280) {
		t.Fatalf("Fetch: %d bytes, %v", len(b), err)
	}
	if _, err := c.Fetch(ctx, handle); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch with an ended ctx: %v", err)
	}
	if dials, _, _ := f.seen(); dials != 2 {
		t.Fatalf("%d dials", dials)
	}
}

// Verifies: FR-AUDIO-023 (the loss of the phone ends a fetch that waits for
// the transfer or for the connection, and closes everything).
func TestCoverPhoneGoneDuringFetch(t *testing.T) {
	for _, s := range []struct {
		name string
		set  func(f *fakePhone)
	}{
		{"during the transfer", func(f *fakePhone) {
			f.obex = func(req []byte) []byte {
				if req[0] == obexGet {
					return nil
				}
				return f.answer(req)
			}
		}},
		{"while connecting", func(f *fakePhone) { f.sdp = func([]byte) []byte { return nil } }},
	} {
		t.Run(s.name, func(t *testing.T) {
			f := recordedPhone()
			s.set(f)
			tm := fastCover
			tm.connect, tm.fetch, tm.packet = time.Minute, time.Minute, time.Minute
			c := covers(t, f, tm)
			res := make(chan error, 1)
			go func() {
				_, err := c.Fetch(context.Background(), handle)
				res <- err
			}()
			time.Sleep(20 * time.Millisecond)
			c.PhoneGone()
			answered(t, res, ErrNoCover)
			if _, err := c.Fetch(context.Background(), handle); !errors.Is(err, ErrNoCover) {
				t.Fatalf("Fetch without a phone: %v", err)
			}
		})
	}
}

// Verifies: FR-AUDIO-023 (phones that come and go leave no goroutine and no
// channel behind).
func TestCoverManyPhones(t *testing.T) {
	before := runtime.NumGoroutine()
	f := recordedPhone()
	c := NewCovers()
	c.dial, c.tm = f.dial, fastCover
	addr := net.HardwareAddr{1, 2, 3, 4, 5, 6}
	for i := range 100 {
		c.PhoneConnected(addr, nil)
		if i%3 == 0 {
			_, _ = c.Fetch(context.Background(), handle)
		}
		if i%2 == 0 {
			c.PhoneGone()
		}
	}
	c.PhoneGone()
	waitFor(t, "everything to end", func() bool {
		_, open, _ := f.seen()
		return open == 0 && runtime.NumGoroutine() <= before
	})
}

// Verifies: FR-AUDIO-023 (no SDP answer of a phone makes the parser fail
// other than with an error).
func FuzzSDPAnswer(f *testing.F) {
	f.Add(attributeLists(0x1009))
	f.Add(sdpReply([]byte{6, 0, 1}, attributeLists(0x1009), []byte{1, 2}))
	f.Add([]byte{0x37, 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _, _ = sdpAnswer(b)
		_, _ = avrcpRecord(b)
	})
}

// Verifies: FR-AUDIO-023 (no OBEX packet or image description of a phone
// makes the client fail other than with an error).
func FuzzOBEXAnswer(f *testing.F) {
	f.Add(obexPacket(obexSuccess, obexHeader(headerEndOfBody, recordedProps)))
	f.Add(obexPacket(obexContinue, []byte{headerLength, 0, 0, 0, 9, 0x97, 1}))
	f.Add([]byte{obexSuccess, 0, 0, headerBody, 0xff})
	f.Add(recordedProps)
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) == 0 {
			return
		}
		_, _ = choose(b)
		p := recordedPhone()
		p.obex = func([]byte) []byte { return b }
		ch, _ := p.dial(context.Background(), nil, 0x1009, true)
		defer func() { _ = ch.Close() }()
		s := newCoverSession(ch, fastCover)
		_ = s.connect(context.Background())
		if got, _, _ := s.Get(context.Background(), typeImage, handle, "", 2048); len(got) > 2048 {
			t.Fatalf("%d bytes over the limit", len(got))
		}
	})
}

// Verifies: FR-AUDIO-023, FR-PLAY-007 (a failed first connect is tried again
// soon, once, so the first song can still have its handle; a phone that comes
// back within a minute waits for the schedule).
func TestCoverQuickFirstRetry(t *testing.T) {
	f := recordedPhone()
	f.dialErr = errors.New("host is down")
	c, clock := NewCovers(), newSteppedClock()
	c.dial, c.tm = f.dial, fastCover
	c.tm.retries, c.tm.stable, c.tm.quick = coverDefaults.retries, coverDefaults.stable, coverDefaults.quick
	clock.use(c)
	appear(t, c, f)
	clock.awaits(t, coverDefaults.quick)
	clock.advance(coverDefaults.quick)
	clock.awaits(t, 5*time.Second)
	dialled(t, f, 2)

	c.PhoneGone()
	clock.advance(time.Millisecond) // the ended wait is not taken for the next
	appear(t, c, f)
	clock.awaits(t, 5*time.Second)
	dialled(t, f, 3)

	c.PhoneGone()
	clock.advance(time.Minute)
	appear(t, c, f)
	clock.awaits(t, coverDefaults.quick)
	dialled(t, f, 4)
}

// Verifies: FR-AUDIO-023 (the client tells when the cover connection opens,
// and when it is lost).
func TestCoverReportsConnection(t *testing.T) {
	f := recordedPhone()
	c := NewCovers()
	c.dial, c.tm = f.dial, fastCover
	open := make(chan bool, 4)
	c.PhoneConnected(net.HardwareAddr{1, 2, 3, 4, 5, 6}, func(o bool) { open <- o })
	defer c.PhoneGone()
	for _, want := range []bool{true, false} {
		select {
		case got := <-open:
			if got != want {
				t.Fatalf("open %v, want %v", got, want)
			}
		case <-time.After(eventWait):
			t.Fatalf("not told %v", want)
		}
		if want {
			f.hangUp()
		}
	}
}
