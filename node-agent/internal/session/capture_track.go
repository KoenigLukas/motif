package session

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
)

// The song and the playback state of the phone (FR-PLAY-007, IR-PLAY-003,
// D-237, D-243). captureRun reports each change after source_connected; the
// sender treats both as the least important events: of each at most one is
// queued, the latest, it is sent only while no other event waits, and it
// gives way to any other event, even while it is being sent or retried. A
// song is sent at most once per trackInterval, a state once per
// playbackInterval. Titles and artists are personal data and never go to a
// log.

// The events of the song and of the playback state.
const (
	EventBluetoothTrackChanged    = controlclient.EventBluetoothTrackChanged
	EventBluetoothPlaybackChanged = controlclient.EventBluetoothPlaybackChanged
)

// The least time between two attempts to send a song or a state: a phone
// that flips between them must not use up the server's request limit, which
// heartbeat and authority renewal share.
const (
	trackInterval    = time.Second
	playbackInterval = 250 * time.Millisecond
)

// cleanTrack is the song as the contract wants it: valid UTF-8 without
// control characters, trimmed and cut to the limits. "" is absent.
func cleanTrack(t bluetooth.Track) controlclient.Track {
	return controlclient.Track{
		Title:  cleanText(t.Title, clientapi.RuleSessionEventTrackTitleMaxLength),
		Artist: cleanText(t.Artist, clientapi.RuleSessionEventTrackArtistMaxLength),
	}
}

// cleanText cuts to limit characters, not bytes.
func cleanText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, string(unicode.ReplacementChar)))
	s = strings.TrimSpace(s)
	n := 0
	for i := range s {
		if n == limit {
			return strings.TrimSpace(s[:i])
		}
		n++
	}
	return s
}

// onTrackChanged reports the song when it differs from the last one since
// the source connected, with a new trackId; a new handle alone only moves
// the cover.
func (r *captureRun) onTrackChanged(ev bluetooth.Event) {
	if !r.connected || r.failed {
		return
	}
	r.handle = ev.Track.ImgHandle
	t := cleanTrack(ev.Track)
	if t == r.track {
		return
	}
	r.track = t
	r.trackID = common.Id{}
	if t != (controlclient.Track{}) {
		r.trackID = newEventID() // any new UUID
		t.TrackID = r.trackID
	}
	r.enqueueSoft(ev, controlclient.SessionEvent{Type: EventBluetoothTrackChanged, Track: &t})
}

// onPlaybackChanged reports the phone's state when it differs from the last
// one since the source connected. The upload follows the transport, not this.
func (r *captureRun) onPlaybackChanged(ev bluetooth.Event) {
	if !r.connected || r.failed || ev.Playback == r.playback {
		return
	}
	r.playback = ev.Playback
	p := &controlclient.Playback{State: string(ev.Playback.State)}
	for _, c := range ev.Playback.Controls() {
		p.Controls = append(p.Controls, string(c))
	}
	r.enqueueSoft(ev, controlclient.SessionEvent{Type: EventBluetoothPlaybackChanged, Playback: p})
}

// enqueueSoft queues a song or a state while the session is held.
func (r *captureRun) enqueueSoft(ev bluetooth.Event, se controlclient.SessionEvent) {
	m := r.m
	at := m.onClock(ev.At)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess == r.s {
		se.EventID = newEventID()
		m.events.push(pendingEvent{ev: se, binding: r.s.binding, detectedAt: at, capture: true})
	}
}

func isTrack(p pendingEvent) bool { return p.ev.Type == EventBluetoothTrackChanged }

// isSoft reports a song or a state, the events that give way.
func isSoft(p pendingEvent) bool { return isTrack(p) || p.ev.Type == EventBluetoothPlaybackChanged }

// pacer decides when the sender may send one of the soft kinds. Only the
// sender's goroutine uses it.
type pacer struct {
	interval time.Duration // least time between two attempts
	started  time.Time     // start of the last attempt
	next     time.Time     // no attempt before
	delay    time.Duration // the retry delay, 0 after an answer
}

// pacerOf is the pacer of the soft event p.
func (q *sender) pacerOf(p pendingEvent) *pacer {
	if isTrack(p) {
		return &q.track
	}
	return &q.playback
}

// makeWayLocked prepares the queue for p: a new song or state replaces the
// old one of its kind (one being sent is finished, but not tried again); any
// other event cancels a soft one in flight, and one that ends the source
// drops them. Called with q.mu held.
func (q *sender) makeWayLocked(p pendingEvent) {
	drop := func(e pendingEvent) bool { return e.ev.Type == p.ev.Type }
	if !isSoft(p) {
		if q.abort != nil {
			q.abort()
			q.abort = nil
		}
		switch p.ev.Type {
		case EventSourceDisconnected, EventSourceFailed, controlclient.EventLocalSessionCleared:
			drop = isSoft
		default:
			return
		}
	}
	kept := q.queue[:0:0]
	for _, e := range q.queue {
		if !drop(e) {
			kept = append(kept, e)
		}
	}
	q.queue = kept
}

// firstLocked is the queue position to send next: the oldest event that is
// not soft, else the soft one that may be sent first. Called with q.mu held.
func (q *sender) firstLocked() int {
	first := 0
	for i := range q.queue {
		if !isSoft(q.queue[i]) {
			return i
		}
		if q.pacerOf(q.queue[i]).next.Before(q.pacerOf(q.queue[first]).next) {
			first = i
		}
	}
	return first
}

// awaitSoft waits until p may be sent or the queue changed. It returns true
// when p may be sent now.
func (q *sender) awaitSoft(ctx context.Context, p pendingEvent, now time.Time) bool {
	next := q.pacerOf(p).next
	if !now.Before(next) {
		return true
	}
	t := q.m.clock.TimerAt(next)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-q.kick:
	case <-t.C():
	}
	return false
}

// beginSoft marks an attempt of p in flight, which cancel ends; false when
// p was replaced or another event came in meanwhile and goes first.
func (q *sender) beginSoft(p pendingEvent, now time.Time, cancel context.CancelFunc) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.index(p.ev.EventID) < 0 || !isSoft(q.queue[q.firstLocked()]) {
		return false
	}
	q.abort = cancel
	pc := q.pacerOf(p)
	pc.started, pc.next = now, now.Add(pc.interval)
	return true
}

// endSoft ends the attempt and reports whether another event cancelled it.
func (q *sender) endSoft() (aborted bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	aborted = q.abort == nil
	q.abort = nil
	return aborted
}

// softFailed delays the next attempt after one without a final answer.
func (q *sender) softFailed(p pendingEvent) {
	tm, pc := q.m.tm, q.pacerOf(p)
	pc.delay = min(max(pc.delay*2, tm.EventRetryMin), tm.EventRetryMax)
	pc.next = pc.started.Add(max(pc.delay, pc.interval))
}

// serverAnswered ends the retry delays: the server is back.
func (q *sender) serverAnswered() {
	for _, pc := range []*pacer{&q.track, &q.playback} {
		if pc.delay > 0 {
			pc.delay = 0
			pc.next = pc.started.Add(pc.interval)
		}
	}
}

// dropTrackID takes the trackId off the queued song eventID, for a server
// that refuses it (one before Client API 1.4.0 refuses unknown members);
// false when there is none to take off.
func (q *sender) dropTrackID(eventID common.Id) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index(eventID)
	if i < 0 || q.queue[i].ev.Track == nil || q.queue[i].ev.Track.TrackID == (common.Id{}) {
		return false
	}
	t := *q.queue[i].ev.Track
	t.TrackID = common.Id{}
	q.queue[i].ev.Track = &t
	return true
}
