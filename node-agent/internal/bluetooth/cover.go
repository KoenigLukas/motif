package bluetooth

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cover art of the phone's song (FR-AUDIO-023, ADR 0125): one SDP query for
// the port the phone names (cover_sdp.go), one L2CAP channel (l2cap_linux.go)
// and OBEX Basic Imaging on it (cover_obex.go). Everything the phone sends is
// untrusted and bounded in count, bytes and time. Nothing here logs a handle,
// a size, an address or a song.

// ErrNoCover means the phone gives no usable picture for a handle: no cover
// connection, no such picture, a wrong type, too large, or a malformed answer.
var ErrNoCover = errors.New("the phone gives no cover")

const (
	// maxCover is the largest picture that is taken, maxProperties the
	// largest description of a song's pictures (157 bytes on the iPhone).
	maxCover      = 512 << 10
	maxProperties = 4 << 10
	// maxPropertiesDepth bounds the elements' nesting; the format has two.
	maxPropertiesDepth = 4

	typeProperties = "x-bt/img-properties"
	typeImage      = "x-bt/img-img"
	typeThumbnail  = "x-bt/img-thm"
)

// coverTiming holds the client's bounds.
type coverTiming struct {
	connect time.Duration // SDP query, L2CAP and OBEX connect together
	fetch   time.Duration // one whole Fetch
	packet  time.Duration // one OBEX request and its answer
	grace   time.Duration // for the answer in flight once a Fetch is cancelled
	// retries are the pauses before the attempts that follow a failed one,
	// or a lost connection, in the background. A Fetch dials no sooner.
	retries []time.Duration
	// quick is the pause before one more attempt after the first one of a
	// phone failed, so that the first song can still have its handle; 0
	// for none. It is granted at most once per stable.
	quick time.Duration
	// stable is how long a connection that delivered no picture must last
	// for the schedule to start again after its loss.
	stable time.Duration
}

var coverDefaults = coverTiming{
	connect: 15 * time.Second,
	fetch:   15 * time.Second,
	packet:  5 * time.Second,
	grace:   500 * time.Millisecond,
	retries: []time.Duration{5 * time.Second, 15 * time.Second, time.Minute},
	quick:   500 * time.Millisecond,
	stable:  time.Minute,
}

// Covers fetches song covers from the connected phone (ADR 0125). It is the
// controller's CoverLink.
type Covers struct {
	dial channelDialer
	log  *slog.Logger
	tm   coverTiming
	now  func() time.Time
	// at fires at a time of now; a time, not a duration, so that a clock
	// that moves between the two calls does not move the wait.
	at func(time.Time) <-chan time.Time

	mu    sync.Mutex
	phone *coverPhone // nil without a connected phone
	// quickAt is when coverTiming.quick was last used.
	quickAt time.Time
}

// coverPhone is the phone between PhoneConnected and PhoneGone.
type coverPhone struct {
	// open tells the controller whether the connection is open; the holder
	// of the turn calls it, so in order, and without c.mu.
	open   func(bool)
	ctx    context.Context // ends with PhoneGone, and the connection with it
	cancel context.CancelFunc
	addr   net.HardwareAddr
	// changed wakes maintain after a Fetch used the fields below.
	changed chan struct{}

	// turn holds one token: its owner is the one request or connection
	// attempt at a time and alone uses the fields below.
	turn   chan struct{}
	conn   *CoverSession // nil without a connection
	unhook func() bool   // of conn: its closing with ctx
	// failed counts the attempts and losses since a connection last
	// delivered a picture or lasted coverTiming.stable.
	failed int
	since  time.Time // of the latest of them
	opened time.Time // of conn
	offers bool      // it accepted a cover connection: never given up
	quick  bool      // coverTiming.quick is still to be had
	hurry  bool      // the next attempt follows after coverTiming.quick
	final  bool      // the phone offers no covers: not asked again
	told   *bool     // what the log said last: whether covers are there
}

// CoverOption configures Covers.
type CoverOption func(*Covers)

// CoverLog sets the log: one line each time covers come or go.
func CoverLog(l *slog.Logger) CoverOption {
	return func(c *Covers) {
		if l != nil {
			c.log = l
		}
	}
}

var _ CoverLink = (*Covers)(nil)

// NewCovers returns the cover client.
func NewCovers(opts ...CoverOption) *Covers {
	c := &Covers{
		dial: dialL2CAP, log: slog.New(slog.DiscardHandler), tm: coverDefaults,
		now: time.Now, at: func(t time.Time) <-chan time.Time { return time.After(time.Until(t)) },
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// PhoneConnected implements CoverLink. It returns at once and connects in the
// background, so that BlueZ finds the connection when it asks for the first
// song.
func (c *Covers) PhoneConnected(addr net.HardwareAddr, open func(bool)) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &coverPhone{
		open: open, ctx: ctx, cancel: cancel, addr: bytes.Clone(addr),
		changed: make(chan struct{}, 1), turn: make(chan struct{}, 1),
	}
	p.turn <- struct{}{}
	c.mu.Lock()
	old := c.phone
	c.phone = p
	p.quick = c.tm.quick > 0 && (c.quickAt.IsZero() || c.now().Sub(c.quickAt) >= c.tm.stable)
	c.mu.Unlock()
	if old != nil {
		old.cancel()
	}
	go c.maintain(p)
}

// PhoneGone implements CoverLink: the connection closes, a running Fetch or
// connection attempt ends and nothing is tried again.
func (c *Covers) PhoneGone() {
	c.mu.Lock()
	p := c.phone
	c.phone = nil
	c.mu.Unlock()
	if p != nil {
		p.cancel()
	}
}

// maintain connects and, until PhoneGone, notices a lost connection and
// connects again on the schedule of retries. The caller took p.turn.
func (c *Covers) maintain(p *coverPhone) {
	c.attempt(p)
	for {
		var lost <-chan struct{}
		var due <-chan time.Time
		if p.conn != nil {
			lost = p.conn.lost
		} else if c.scheduled(p) {
			due = c.at(c.due(p))
		}
		<-p.turn
		select {
		case <-p.ctx.Done():
			return
		case <-lost:
		case <-due:
		case <-p.changed:
		}
		if !p.take(p.ctx) {
			return
		}
		if p.conn != nil && p.conn.isLost() {
			c.drop(p)
		}
		if p.conn == nil && c.scheduled(p) && !c.now().Before(c.due(p)) {
			c.attempt(p)
		}
	}
}

// scheduled reports whether another attempt follows in the background: until
// the schedule's end, or as long as the phone is there for a phone that
// accepted a connection before, at the last pause. Without a connection such a
// phone names no handle that could make a Fetch dial.
func (c *Covers) scheduled(p *coverPhone) bool {
	return !p.final && (p.hurry || p.failed > 0 && (p.offers || p.failed <= len(c.tm.retries)))
}

// due is the earliest time of the next attempt, for the background and for
// Fetch alike.
func (c *Covers) due(p *coverPhone) time.Time {
	if p.hurry {
		return p.since.Add(c.tm.quick)
	}
	i := min(p.failed, len(c.tm.retries)) - 1
	if i < 0 {
		return p.since
	}
	return p.since.Add(c.tm.retries[i])
}

// attempt opens the cover connection. The caller holds p.turn. After the
// schedule's end it starts the schedule again, unless that goes on.
func (c *Covers) attempt(p *coverPhone) {
	if !p.offers && p.failed > len(c.tm.retries) {
		p.failed = 0
	}
	ctx, cancel := context.WithTimeout(p.ctx, c.tm.connect)
	defer cancel()
	s, err := c.open(ctx, p.addr)
	p.since = c.now()
	p.hurry = false
	switch {
	case p.ctx.Err() != nil:
		if s != nil {
			s.Close()
		}
	case errors.Is(err, errNoCovers):
		p.final = true
		c.tell(p, false, nil)
	case err != nil && p.quick:
		p.quick, p.hurry = false, true
		c.mu.Lock()
		c.quickAt = p.since
		c.mu.Unlock()
	case err != nil:
		p.failed++
		c.tell(p, false, err)
	default:
		p.conn, p.unhook, p.opened = s, context.AfterFunc(p.ctx, s.Close), p.since
		p.offers, p.quick = true, false
		c.tell(p, true, nil)
		p.report(true)
	}
}

// drop gives up a lost connection; the schedule goes on, from its start
// after a stable connection. The caller holds p.turn.
func (c *Covers) drop(p *coverPhone) {
	p.unhook()
	p.conn.Close()
	p.conn, p.unhook = nil, nil
	p.since = c.now()
	if p.since.Sub(p.opened) >= c.tm.stable {
		p.failed = 0
	}
	p.failed++
	if p.ctx.Err() == nil {
		c.tell(p, false, nil)
		p.report(false)
	}
}

func (p *coverPhone) report(open bool) {
	if p.open != nil {
		p.open(open)
	}
}

// tell logs whether covers are there, when that changed.
func (c *Covers) tell(p *coverPhone, there bool, err error) {
	if p.told != nil && *p.told == there {
		return
	}
	p.told = &there
	switch {
	case there:
		c.log.Info("bluetooth: covers available")
	case err != nil:
		c.log.Info("bluetooth: the phone offers no covers", "error", err)
	default:
		c.log.Info("bluetooth: the phone offers no covers")
	}
}

var errNoCovers = errors.New("no cover port in its AVRCP record")

func (c *Covers) open(ctx context.Context, addr net.HardwareAddr) (*CoverSession, error) {
	r, err := queryAVRCP(ctx, c.dial, addr)
	if err != nil {
		return nil, err
	}
	if !validPSM(r.PSM) {
		return nil, errNoCovers
	}
	return dialCover(ctx, c.dial, addr, r.PSM, c.tm)
}

// Fetch returns the picture of a Track.ImgHandle, a JPEG or PNG by its first
// bytes. Every failure but the end of ctx matches ErrNoCover.
func (c *Covers) Fetch(ctx context.Context, handle string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, c.tm.fetch)
	defer cancel()
	b := c.fetch(bounded, handle)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrNoCover
	}
	return b, nil
}

// fetch is Fetch within its time bound; nil is no cover.
func (c *Covers) fetch(ctx context.Context, handle string) []byte {
	c.mu.Lock()
	p := c.phone
	c.mu.Unlock()
	if p == nil || handle == "" || imgHandle(handle) == "" || !p.take(ctx) {
		return nil
	}
	if p.conn != nil && p.conn.isLost() {
		c.drop(p)
		p.wake()
	}
	if p.conn == nil && !p.final && p.ctx.Err() == nil && !c.now().Before(c.due(p)) {
		// In its own goroutine: a cancelled Fetch does not abort the
		// connection.
		go func() {
			c.attempt(p)
			<-p.turn
			p.wake()
		}()
		if !p.take(ctx) {
			return nil
		}
	}
	defer func() { <-p.turn }()
	s := p.conn
	if s == nil || p.ctx.Err() != nil {
		return nil
	}
	b := s.cover(ctx, handle)
	if b != nil {
		p.failed = 0
	}
	if s.dead {
		c.drop(p)
		p.wake()
	}
	return b
}

func (p *coverPhone) wake() {
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

// take waits for the turn.
func (p *coverPhone) take(ctx context.Context) bool {
	select {
	case p.turn <- struct{}{}:
		return true
	case <-ctx.Done():
	case <-p.ctx.Done():
	}
	return false
}

// picture is one image the phone offers for a song.
type picture struct {
	typ, encoding, pixel string // encoding and pixel "": the native one
}

func (p picture) descriptor() string {
	if p.typ != typeImage {
		return ""
	}
	return `<image-descriptor version="1.0"><image encoding="` + p.encoding + `" pixel="` + p.pixel + `"/></image-descriptor>`
}

// cover asks for the properties and then for the pictures of choose, until
// one is a JPEG or PNG within the limit.
func (s *CoverSession) cover(ctx context.Context, handle string) []byte {
	props, _, err := s.Get(ctx, typeProperties, handle, "", maxProperties)
	if err != nil {
		return nil
	}
	pictures, err := choose(props)
	if err != nil {
		return nil
	}
	for _, p := range pictures {
		b, _, err := s.Get(ctx, p.typ, handle, p.descriptor(), maxCover)
		if s.dead || ctx.Err() != nil {
			return nil
		}
		if err == nil && isPicture(b) {
			return b
		}
	}
	return nil
}

func isPicture(b []byte) bool {
	return bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) || bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n"))
}

// choose reads an image-properties object and returns what to ask for, in
// order: the largest JPEG or PNG within the limit, the native picture and the
// thumbnail. Only numbers and the two encoding names of the phone's answer
// reach a request.
func choose(b []byte) ([]picture, error) {
	bad := errors.New("malformed image properties")
	d := xml.NewDecoder(bytes.NewReader(b))
	var best picture
	bestArea, depth, root := 0, 0, false
	native := true // asked for unless the phone says it is unusable
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, bad
		}
		switch e := t.(type) {
		case xml.Directive: // no DTD, so no entities
			return nil, bad
		case xml.EndElement:
			depth--
		case xml.StartElement:
			depth++
			if depth > maxPropertiesDepth || (depth == 1 && (root || e.Name.Local != "image-properties")) {
				return nil, bad
			}
			root = true
			isNative := e.Name.Local == "native"
			if depth != 2 || (!isNative && e.Name.Local != "variant") {
				continue
			}
			var encoding, pixel, size string
			for _, a := range e.Attr {
				switch a.Name.Local {
				case "encoding":
					encoding = strings.ToUpper(a.Value)
				case "pixel":
					pixel = a.Value
				case "size":
					size = a.Value
				}
			}
			fits := true
			if size != "" {
				n, err := strconv.ParseUint(size, 10, 64)
				fits = err == nil && n <= maxCover
			}
			known := encoding == "JPEG" || encoding == "PNG"
			if isNative {
				native = fits && (known || encoding == "")
			}
			w, h, ok := dimensions(pixel)
			if !fits || !known || !ok || w*h <= bestArea {
				continue
			}
			bestArea = w * h
			best = picture{typ: typeImage, encoding: encoding, pixel: strconv.Itoa(w) + "*" + strconv.Itoa(h)}
			if isNative {
				best.encoding, best.pixel = "", ""
			}
		}
	}
	if !root || depth != 0 {
		return nil, bad
	}
	var out []picture
	if bestArea > 0 {
		out = append(out, best)
	}
	if n := (picture{typ: typeImage}); native && best != n {
		out = append(out, n)
	}
	return append(out, picture{typ: typeThumbnail}), nil
}

// dimensions reads "W*H", or the upper end of a range such as "80*60-640*480".
func dimensions(s string) (w, h int, ok bool) {
	s = s[strings.LastIndexByte(s, '-')+1:]
	ws, hs, found := strings.Cut(s, "*")
	wn, werr := strconv.ParseUint(ws, 10, 16)
	hn, herr := strconv.ParseUint(hs, 10, 16)
	if !found || werr != nil || herr != nil || wn == 0 || hn == 0 {
		return 0, 0, false
	}
	return int(wn), int(hn), true
}
