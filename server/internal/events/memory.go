package events

import (
	"time"

	"github.com/google/uuid"
)

// memoryAge is how long, and memoryMax how many keys, a recent memory keeps.
// It covers the race between a stream's authentication and its Subscribe,
// which takes milliseconds.
const (
	memoryAge = time.Minute
	memoryMax = 4096
)

// recent remembers a value per ID for memoryAge, at most memoryMax IDs
// (oldest forgotten first). The caller holds the hub's lock.
type recent[V any] struct {
	m     map[uuid.UUID]recentValue[V]
	order []recentKey
	seq   uint64
}

type recentValue[V any] struct {
	v   V
	seq uint64
}

type recentKey struct {
	id  uuid.UUID
	at  time.Time
	seq uint64
}

// put remembers v for id at now, replacing an older value.
func (r *recent[V]) put(id uuid.UUID, v V, now time.Time) {
	if r.m == nil {
		r.m = map[uuid.UUID]recentValue[V]{}
	}
	r.seq++
	r.m[id] = recentValue[V]{v: v, seq: r.seq}
	r.order = append(r.order, recentKey{id: id, at: now, seq: r.seq})
	r.prune(now)
}

// get returns the value remembered for id.
func (r *recent[V]) get(id uuid.UUID, now time.Time) (V, bool) {
	r.prune(now)
	e, ok := r.m[id]
	return e.v, ok
}

// prune forgets what is older than memoryAge or beyond memoryMax entries.
// An order entry whose ID was put again later only shortens the order.
func (r *recent[V]) prune(now time.Time) {
	drop := 0
	for drop < len(r.order) && (now.Sub(r.order[drop].at) > memoryAge || len(r.order)-drop > memoryMax) {
		k := r.order[drop]
		if e, ok := r.m[k.id]; ok && e.seq == k.seq {
			delete(r.m, k.id)
		}
		drop++
	}
	if drop > 0 {
		r.order = append(r.order[:0], r.order[drop:]...)
	}
}

// len is the number of remembered IDs.
func (r *recent[V]) len() int { return len(r.m) }
