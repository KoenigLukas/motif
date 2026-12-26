package logging

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

// Capacities of ADR 0075 point 5.
const (
	// RingLines is how many recent lines readNodeLogs can serve.
	RingLines = 2000
	// QueueLines is how many lines wait for upload; beyond it the oldest
	// are dropped and counted.
	QueueLines = 5000
	// MaxTextBytes caps each line's text in bytes (FEAT-053), cut at a whole
	// UTF-8 character. It is NodeLogLine.text's maxLength (4096 characters),
	// so a text of at most that many bytes always fits, and the ring and
	// queue hold at most about 2000 and 5000 times this.
	MaxTextBytes = clientapi.RuleNodeLogLineTextMaxLength
)

// Line is one log line: the shape of the Client API NodeLogLine and of a
// readNodeLogs line. Text never holds a credential, key or pairing code
// (NFR-OPS-002): values are resolved through their LogValue methods.
type Line struct {
	// LoggedAt is the node's wall-clock time in UTC (D-078).
	LoggedAt time.Time       `json:"loggedAt"`
	Level    common.LogLevel `json:"level"`
	Text     string          `json:"text"`
}

// Cost is what a line counts against Take's maxBytes: the length of its
// encoding/json encoding as a NodeLogLine plus one byte for the comma that
// separates it from the next line in the batch. The lines of a batch thus
// cost at least the encoded "lines" array minus its brackets, so an
// uploader passes its body limit minus len(`{"lines":[]}`) (12 bytes).
func (l Line) Cost() int {
	b, err := json.Marshal(l)
	if err != nil { // a time outside years 0..9999; never from the handler
		return MaxTextBytes*6 + 128
	}
	return len(b) + 1
}

// Sink holds the lines the Handler feeds: a ring of the last RingLines
// lines and an upload queue of at most QueueLines lines. It is safe for
// concurrent use and its memory is bounded by the two capacities.
type Sink struct {
	mu    sync.Mutex
	ring  ring
	queue lineDeque
}

// NewSink returns an empty Sink with the capacities of ADR 0075.
func NewSink() *Sink { return newSink(RingLines, QueueLines) }

func newSink(ringCap, queueCap int) *Sink {
	return &Sink{
		ring:  ring{buf: make([]Line, ringCap)},
		queue: lineDeque{buf: make([]entry, queueCap)},
	}
}

// add records a line in the ring and, when upload is true, in the queue.
func (s *Sink) add(l Line, upload bool) {
	cost := 0
	if upload {
		cost = l.Cost() // outside the lock
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ring.push(l)
	if upload {
		s.queue.pushBack(entry{line: l, cost: cost})
	}
}

// Recent returns the newest n lines (all when fewer are held), oldest
// first: readNodeLogs answers newest lines last.
func (s *Sink) Recent(n int) []Line {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ring.last(n)
}

// Take removes and returns the oldest queued lines, at most maxLines of
// them and at most maxBytes by Line.Cost. It returns at least one line
// while the queue is not empty and maxLines > 0, even if that line alone
// costs more than maxBytes, so no line can block the queue (a line costs
// at most about 24.6 KiB, well under the 64 KiB submission limit).
func (s *Sink) Take(maxLines, maxBytes int) []Line {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Line
	total := 0
	for len(out) < maxLines && s.queue.n > 0 {
		e := s.queue.front()
		if len(out) > 0 && total+e.cost > maxBytes {
			break
		}
		total += e.cost
		out = append(out, e.line)
		s.queue.popFront()
	}
	return out
}

// Return puts lines that Take returned and that could not be uploaded back
// in front of the queue, in their order. Lines that no longer fit are the
// oldest; they are dropped and counted.
func (s *Sink) Return(lines []Line) {
	costs := make([]int, len(lines))
	for i, l := range lines {
		costs[i] = l.Cost()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(lines) - 1; i >= 0; i-- {
		if s.queue.n == len(s.queue.buf) {
			s.queue.dropped += uint64(i + 1)
			return
		}
		s.queue.pushFront(entry{line: lines[i], cost: costs[i]})
	}
}

// Pending reports how many lines wait for upload.
func (s *Sink) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queue.n
}

// Dropped reports how many lines the queue has dropped since the start,
// because it was full.
func (s *Sink) Dropped() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queue.dropped
}

// ring is a fixed-size circular buffer that overwrites the oldest line.
type ring struct {
	buf   []Line
	start int // index of the oldest line
	n     int
}

func (r *ring) push(l Line) {
	if len(r.buf) == 0 {
		return
	}
	if r.n < len(r.buf) {
		r.buf[(r.start+r.n)%len(r.buf)] = l
		r.n++
		return
	}
	r.buf[r.start] = l
	r.start = (r.start + 1) % len(r.buf)
}

func (r *ring) last(n int) []Line {
	n = max(0, min(n, r.n))
	out := make([]Line, n)
	first := r.start + r.n - n
	for i := range out {
		out[i] = r.buf[(first+i)%len(r.buf)]
	}
	return out
}

// entry is a queued line with its cached Cost.
type entry struct {
	line Line
	cost int
}

// lineDeque is a fixed-size circular deque that drops its oldest entry when a
// new one is pushed at the back while it is full.
type lineDeque struct {
	buf     []entry
	head    int
	n       int
	dropped uint64
}

func (q *lineDeque) pushBack(e entry) {
	if len(q.buf) == 0 {
		q.dropped++
		return
	}
	if q.n == len(q.buf) {
		q.popFront()
		q.dropped++
	}
	q.buf[(q.head+q.n)%len(q.buf)] = e
	q.n++
}

// pushFront needs room; the caller checks.
func (q *lineDeque) pushFront(e entry) {
	q.head = (q.head - 1 + len(q.buf)) % len(q.buf)
	q.buf[q.head] = e
	q.n++
}

func (q *lineDeque) front() entry { return q.buf[q.head] }

func (q *lineDeque) popFront() {
	q.buf[q.head] = entry{} // release the text
	q.head = (q.head + 1) % len(q.buf)
	q.n--
}
