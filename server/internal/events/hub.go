package events

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/config"
)

// KeepAlive is the interval of the stream's keep-alive comment and session
// re-check (ADR 0012, CON-APP-002). It is fixed, not configurable.
const KeepAlive = 15 * time.Second

// The defaults of Options, equal to the configuration defaults.
const (
	DefaultReplayEvents         = 1000
	DefaultReplayAge            = 5 * time.Minute
	DefaultMaxStreamsPerSession = 10
	// DefaultBuffer is the number of events a subscriber may fall behind
	// before it is closed with ReasonOverflow.
	DefaultBuffer = 256
)

// Errors of Subscribe and Publish.
var (
	// ErrTooManyStreams: the session already has MaxStreamsPerSession open
	// streams (429 too_many_streams).
	ErrTooManyStreams = errors.New("events: too many open streams for this session")
	// ErrClosed: the hub is closed (server shutdown).
	ErrClosed = errors.New("events: hub closed")
	// ErrInvalidEvent: only resource_changed and resource_deleted with a
	// resource type of the contract and an audience can be published.
	ErrInvalidEvent = errors.New("events: invalid event")
)

// Options configures a Hub. Zero values mean the defaults.
type Options struct {
	ReplayEvents         int
	ReplayAge            time.Duration
	MaxStreamsPerSession int
	Buffer               int
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// OptionsFromConfig returns the options of the events configuration.
func OptionsFromConfig(c config.Events) Options {
	return Options{
		ReplayEvents:         c.ReplayEvents,
		ReplayAge:            c.ReplayAge.Std(),
		MaxStreamsPerSession: c.MaxStreamsPerSession,
	}
}

// Reason tells why a subscription ended.
type Reason int

// The reasons.
const (
	// ReasonOpen: the subscription has not ended.
	ReasonOpen Reason = iota
	// ReasonClosed: Close was called.
	ReasonClosed
	// ReasonSignedOut: the session ended; the stream sends signed_out.
	ReasonSignedOut
	// ReasonOverflow: the subscriber's buffer was full.
	ReasonOverflow
	// ReasonShutdown: the hub was closed.
	ReasonShutdown
)

func (r Reason) String() string {
	switch r {
	case ReasonOpen:
		return "open"
	case ReasonClosed:
		return "closed"
	case ReasonSignedOut:
		return "signed_out"
	case ReasonOverflow:
		return "overflow"
	case ReasonShutdown:
		return "shutdown"
	}
	return "reason(" + strconv.Itoa(int(r)) + ")"
}

type ringEntry struct {
	id  uint64
	at  time.Time
	ev  ChangeEvent
	aud Audience
}

// Hub is the event hub. Its methods are safe for concurrent use. The zero
// value is not usable; call New.
type Hub struct {
	opts Options

	mu   sync.Mutex
	boot uint64 // ID of the first event of this run
	next uint64 // ID of the next event
	// ring holds the window, oldest at head.
	ring       []ringEntry
	head, size int
	subs       map[*Subscription]struct{}
	perSession map[uuid.UUID]int
	// ended remembers sessions ended by EndSessions, so a stream subscribed
	// just after its session ended still gets signed_out (session IDs are
	// never reused). admins remembers SetUserAdmin, so a stream that
	// authenticated before the change but subscribes after it gets the new
	// flag. Both are kept for memoryAge, at most memoryMax IDs.
	ended  recent[struct{}]
	admins recent[bool]
	// adminGen counts the SetUserAdmin calls per user, so a stream's re-read
	// of the flag can tell whether a change landed meanwhile (SetAdminIf).
	// It holds one counter per user ever changed, a handful in a home.
	adminGen map[uuid.UUID]uint64
	closed   bool
}

// New returns a hub whose event IDs start at a random 62-bit base.
func New(opts Options) *Hub {
	if opts.ReplayEvents <= 0 {
		opts.ReplayEvents = DefaultReplayEvents
	}
	if opts.ReplayAge <= 0 {
		opts.ReplayAge = DefaultReplayAge
	}
	if opts.MaxStreamsPerSession <= 0 {
		opts.MaxStreamsPerSession = DefaultMaxStreamsPerSession
	}
	if opts.Buffer <= 0 {
		opts.Buffer = DefaultBuffer
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	// A random 62-bit base, not the clock: IDs of an earlier run then fall
	// outside this run's window whatever the clock did (ADR 0078 point 9).
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		panic("events: no random source: " + err.Error())
	}
	boot := binary.BigEndian.Uint64(rnd[:])&(1<<62-1) | 1 // 1 .. 2^62-1, never 0
	return &Hub{
		opts:       opts,
		boot:       boot,
		next:       boot,
		ring:       make([]ringEntry, opts.ReplayEvents),
		subs:       map[*Subscription]struct{}{},
		perSession: map[uuid.UUID]int{},
		adminGen:   map[uuid.UUID]uint64{},
	}
}

// Publish numbers ev, keeps it in the replay window and delivers it to every
// open subscription whose identity aud admits. It never blocks: a
// subscription whose buffer is full is ended with ReasonOverflow. Call it
// after the change is committed. It returns the event ID.
func (h *Hub) Publish(ev ChangeEvent, aud Audience) (uint64, error) {
	if aud == nil || (ev.Type != TypeResourceChanged && ev.Type != TypeResourceDeleted) || ev.ResourceType == nil || !ev.ResourceType.Valid() {
		return 0, ErrInvalidEvent
	}
	ev = clone(ev)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return 0, ErrClosed
	}
	now := h.opts.Now()
	h.prune(now)
	id := h.next
	h.next++
	if h.size == len(h.ring) {
		h.ring[h.head] = ringEntry{}
		h.head = (h.head + 1) % len(h.ring)
		h.size--
	}
	h.ring[(h.head+h.size)%len(h.ring)] = ringEntry{id: id, at: now, ev: ev, aud: aud}
	h.size++

	for s := range h.subs {
		if !aud.Admits(s.who) {
			continue
		}
		select {
		case s.ch <- Event{ID: id, Change: clone(ev)}:
		default:
			h.end(s, ReasonOverflow)
		}
	}
	return id, nil
}

// PublishLogged publishes ev to aud (Publish) for a caller that has no use
// for the event ID: call it after the change is committed (ADR 0012), never
// for a refused or failed request. A closed hub (shutdown) is no fault; any
// other failure, an invalid event being a programming error, is logged to
// log at Error as "change event not published".
func (h *Hub) PublishLogged(ctx context.Context, log *slog.Logger, ev ChangeEvent, aud Audience) {
	if _, err := h.Publish(ev, aud); err != nil && !errors.Is(err, ErrClosed) {
		log.LogAttrs(ctx, slog.LevelError, "change event not published", slog.String("error", err.Error()))
	}
}

// Subscribe opens a stream for who. lastEventID is the Last-Event-ID header
// ("" when absent): the subscription then carries either the missed events
// who may see (Replay) or the instruction to resync (Resync). Replay and
// registration happen under one lock, so every later event arrives on
// Events.
//
// It fails with ErrTooManyStreams when the session already has
// MaxStreamsPerSession open subscriptions, and with ErrClosed after Close.
// When the session was ended (EndSessions) shortly before, the subscription
// is returned already done with ReasonSignedOut and takes no slot.
func (h *Hub) Subscribe(who Identity, lastEventID string) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	now := h.opts.Now()
	h.prune(now)
	if admin, ok := h.admins.get(who.UserID, now); ok {
		who.Admin = admin
	}
	s := &Subscription{
		hub:    h,
		ch:     make(chan Event, h.opts.Buffer),
		done:   make(chan struct{}),
		who:    who,
		cursor: h.next - 1,
	}
	if _, ended := h.ended.get(who.SessionID, now); ended {
		s.reason = ReasonSignedOut
		close(s.done)
		return s, nil
	}
	if h.perSession[who.SessionID] >= h.opts.MaxStreamsPerSession {
		return nil, ErrTooManyStreams
	}
	if lastEventID != "" {
		s.replay, s.resync = h.backlog(lastEventID, who)
	}
	h.subs[s] = struct{}{}
	h.perSession[who.SessionID]++
	return s, nil
}

// backlog returns the events after last that who may see, or resync.
func (h *Hub) backlog(last string, who Identity) ([]Event, bool) {
	l, err := strconv.ParseUint(last, 10, 64)
	if err != nil {
		return nil, true
	}
	// newest is boot-1 while the run has no event: the cursor of a stream
	// that subscribed then (Subscription.Cursor).
	newest := h.next - 1
	if l == newest {
		return nil, false
	}
	// l may be the ID just before the oldest event: the client has seen
	// everything up to the window. boot-1 is the cursor of this run before
	// its first event; IDs below it belong to an earlier run.
	if l+1 < h.boot || l > newest || h.size == 0 || l+1 < h.ring[h.head].id {
		return nil, true
	}
	var out []Event
	for i := range h.size {
		e := h.ring[(h.head+i)%len(h.ring)]
		if e.id > l && e.aud.Admits(who) {
			out = append(out, Event{ID: e.id, Change: clone(e.ev)})
		}
	}
	return out, false
}

// prune drops the events older than ReplayAge.
func (h *Hub) prune(now time.Time) {
	for h.size > 0 && now.Sub(h.ring[h.head].at) > h.opts.ReplayAge {
		h.ring[h.head] = ringEntry{}
		h.head = (h.head + 1) % len(h.ring)
		h.size--
	}
}

// EndSessions ends every subscription of the given sessions with
// ReasonSignedOut, and makes a Subscribe for them in the next minute return
// an ended subscription. Call it after the sessions are deleted.
func (h *Hub) EndSessions(sessionIDs ...uuid.UUID) {
	if len(sessionIDs) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.opts.Now()
	set := make(map[uuid.UUID]bool, len(sessionIDs))
	for _, id := range sessionIDs {
		set[id] = true
		h.ended.put(id, struct{}{}, now)
	}
	for s := range h.subs {
		if set[s.who.SessionID] {
			h.end(s, ReasonSignedOut)
		}
	}
}

// EndUserSessions ends every open subscription of the user with
// ReasonSignedOut. Unlike EndSessions it remembers nothing, because the
// user may sign in again at once; a stream that subscribes after this call
// with an already-deleted session is caught by the stream's session
// re-check at the next keep-alive.
func (h *Hub) EndUserSessions(userID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.who.UserID == userID {
			h.end(s, ReasonSignedOut)
		}
	}
}

// SetUserAdmin sets the administrator flag of every open subscription of the
// user, so audiences see a changed administrator status at once. For the
// next minute, Subscribe also applies it to the user's new streams, because
// a stream may have read the old flag when it authenticated. Call it after
// the change is committed.
func (h *Hub) SetUserAdmin(userID uuid.UUID, admin bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.admins.put(userID, admin, h.opts.Now())
	h.adminGen[userID]++
	for s := range h.subs {
		if s.who.UserID == userID {
			s.who.Admin = admin
		}
	}
}

// OpenStreams returns the number of open subscriptions of the session.
func (h *Hub) OpenStreams(sessionID uuid.UUID) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.perSession[sessionID]
}

// Streams returns the number of open streams.
func (h *Hub) Streams() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Close ends every subscription with ReasonShutdown and refuses later
// Subscribe and Publish calls with ErrClosed. Call it before the HTTP
// server's graceful shutdown, which waits for open streams.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		h.end(s, ReasonShutdown)
	}
}

// end ends s with reason and frees its slot; h.mu is held.
func (h *Hub) end(s *Subscription, reason Reason) {
	if s.reason != ReasonOpen {
		return
	}
	s.reason = reason
	close(s.done)
	delete(h.subs, s)
	if n := h.perSession[s.who.SessionID] - 1; n > 0 {
		h.perSession[s.who.SessionID] = n
	} else {
		delete(h.perSession, s.who.SessionID)
	}
}

// Subscription is one open stream. Its methods are safe for concurrent use.
type Subscription struct {
	hub  *Hub
	ch   chan Event
	done chan struct{}
	// replay, resync and cursor are set by Subscribe and never change.
	replay []Event
	resync bool
	cursor uint64
	// who and reason are guarded by hub.mu.
	who    Identity
	reason Reason
}

// Events delivers the events published after Subscribe that the
// subscriber's audience admits, in ID order. The channel is never closed;
// select on Done as well.
func (s *Subscription) Events() <-chan Event { return s.ch }

// Done is closed when the subscription ends; Reason tells why.
func (s *Subscription) Done() <-chan struct{} { return s.done }

// Reason is ReasonOpen until Done is closed, then why it ended.
func (s *Subscription) Reason() Reason {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.reason
}

// Replay returns the missed events of Last-Event-ID, oldest first, to send
// before anything from Events.
func (s *Subscription) Replay() []Event { return s.replay }

// Resync reports whether the stream must start with a resync event.
func (s *Subscription) Resync() bool { return s.resync }

// Cursor is the newest event ID when Subscribe ran, boot-1 when the run had
// no event yet. Every later event the subscriber may see arrives on Events,
// so a stream that starts without Last-Event-ID, or with resync, sends it as
// the browser's Last-Event-ID: reconnecting with it replays what the stream
// missed on this hub and resyncs on a restarted one.
func (s *Subscription) Cursor() uint64 { return s.cursor }

// Identity returns the subscriber's current identity.
func (s *Subscription) Identity() Identity {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.who
}

// AdminGeneration returns the number of SetUserAdmin calls for the
// subscriber's user so far. Take it before reading the flag from the
// database, and apply the result with SetAdminIf.
func (s *Subscription) AdminGeneration() uint64 {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.hub.adminGen[s.who.UserID]
}

// SetAdminIf sets the subscriber's administrator flag unless SetUserAdmin
// was called for the user since gen was taken (AdminGeneration): then the
// value read may be stale, and the flag SetUserAdmin set stays. It reports
// whether the flag was applied.
func (s *Subscription) SetAdminIf(gen uint64, admin bool) bool {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	if s.hub.adminGen[s.who.UserID] != gen {
		return false
	}
	s.who.Admin = admin
	return true
}

// SetAdmin updates the subscriber's administrator flag unconditionally.
// Streams use SetAdminIf.
func (s *Subscription) SetAdmin(admin bool) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.who.Admin = admin
}

// Close ends the subscription with ReasonClosed, unless it has ended
// already, and frees the session's slot. It is idempotent.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.end(s, ReasonClosed)
}
