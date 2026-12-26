// Package nodes holds the server's knowledge about its speaker nodes that
// lives in memory only. The liveness tracker decides which adopted speakers
// are online (FR-DISC-004, NFR-DISC-001, NFR-DISC-002).
package nodes

import (
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"
)

// PersistInterval is the longest time an unchanged heartbeat goes without a
// database write. last_heartbeat_at is display only (FR-DISC-005), so a
// heartbeat that changes nothing else is written at most once a minute
// instead of every period; the first heartbeat after a restart, a return
// from offline and every address change are written at once.
const PersistInterval = time.Minute

// Options configures a Liveness.
type Options struct {
	// Timeout is nodes.offline_timeout: a speaker is offline once no
	// heartbeat arrived for this long. Required.
	Timeout time.Duration
	// Now is the clock; nil means time.Now. Elapsed time is measured by
	// subtracting two readings of it, so a clock whose values carry the
	// monotonic reading (time.Now does) is immune to wall-clock steps
	// (NFR-DISC-002).
	Now func() time.Time
	// Changed is called, outside the tracker's lock, when a speaker comes
	// online or goes offline. It may do I/O. Nil means no callback.
	Changed func(speakerID uuid.UUID, online bool)
}

type speakerLiveness struct {
	seen      time.Time // clock reading of the last heartbeat
	addr      netip.Addr
	persisted time.Time // clock reading of the last database write
}

// Liveness tracks the online state of adopted speakers in memory, on the
// server's monotonic clock. It starts empty, so after a restart every
// speaker is offline until its first heartbeat (FR-DISC-004). Safe for
// concurrent use.
type Liveness struct {
	timeout time.Duration
	now     func() time.Time
	changed func(uuid.UUID, bool)

	mu    sync.Mutex
	state map[uuid.UUID]*speakerLiveness
}

// NewLiveness returns an empty tracker.
func NewLiveness(o Options) *Liveness {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Liveness{timeout: o.Timeout, now: o.Now, changed: o.Changed, state: map[uuid.UUID]*speakerLiveness{}}
}

// online reports whether e is within the timeout at now.
func (l *Liveness) online(e *speakerLiveness, now time.Time) bool { return now.Sub(e.seen) < l.timeout }

// Online reports whether the speaker's last heartbeat is younger than the
// timeout. An unknown speaker is offline.
func (l *Liveness) Online(speakerID uuid.UUID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.state[speakerID]
	return ok && l.online(e, l.now())
}

// NeedsPersist reports whether a heartbeat from addr must be written to the
// database: the speaker is not known to the tracker (first heartbeat since
// the start), is offline, comes from another address, or its last write is
// older than PersistInterval.
func (l *Liveness) NeedsPersist(speakerID uuid.UUID, addr netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e, ok := l.state[speakerID]
	return !ok || !l.online(e, now) || e.addr != addr || now.Sub(e.persisted) >= PersistInterval
}

// Beat records a valid heartbeat of the speaker from addr; persisted says
// it was written to the database. A transition to online is published.
func (l *Liveness) Beat(speakerID uuid.UUID, addr netip.Addr, persisted bool) {
	l.mu.Lock()
	now := l.now()
	e, ok := l.state[speakerID]
	cameOnline := !ok || !l.online(e, now)
	if !ok {
		e = &speakerLiveness{}
		l.state[speakerID] = e
	}
	if persisted || cameOnline || e.addr != addr {
		e.persisted = now
	}
	e.seen, e.addr = now, addr
	l.mu.Unlock()
	if cameOnline && l.changed != nil {
		l.changed(speakerID, true)
	}
}

// Sweep marks every speaker whose last heartbeat is older than the timeout
// offline, once, and publishes each transition. It returns the speakers
// that went offline.
func (l *Liveness) Sweep() []uuid.UUID {
	l.mu.Lock()
	now := l.now()
	var gone []uuid.UUID
	for id, e := range l.state {
		if !l.online(e, now) {
			gone = append(gone, id)
			delete(l.state, id)
		}
	}
	l.mu.Unlock()
	if l.changed != nil {
		for _, id := range gone {
			l.changed(id, false)
		}
	}
	return gone
}

// Forget drops the speaker without publishing, for a removed speaker (the
// removal publishes its own deletion).
func (l *Liveness) Forget(speakerID uuid.UUID) {
	l.mu.Lock()
	delete(l.state, speakerID)
	l.mu.Unlock()
}
