package library

import (
	"sync"
	"time"
)

// What the server remembers of unchanged files and folders, in memory
// (ADR 0156, ADR 0158).

const (
	// memoryGeneration is the most entries one generation holds; two are
	// kept. An entry takes a few hundred bytes.
	memoryGeneration = 10_000
	// settledAge is the age a change must have before what was read is
	// remembered: a file written again within the resolution of its
	// modification time would look unchanged.
	settledAge = 3 * time.Second
)

// oldEnough reports whether a modification time (Unix nanoseconds) is old
// enough at now for what was read to be remembered.
func oldEnough(now time.Time, modified int64) bool {
	return now.Sub(time.Unix(0, modified)) >= settledAge
}

// generations is a map of bounded size that keeps the entries used last. It is
// safe for concurrent use.
type generations[K comparable, V any] struct {
	limit int

	mu sync.Mutex
	// recent takes every entry used; when it is full it becomes older, and the
	// older one is dropped.
	recent, older map[K]V
}

func newGenerations[K comparable, V any](limit int) *generations[K, V] {
	return &generations[K, V]{limit: limit, recent: map[K]V{}}
}

func (g *generations[K, V]) get(k K) (V, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	v, ok := g.recent[k]
	if !ok {
		if v, ok = g.older[k]; ok {
			g.add(k, v)
		}
	}
	return v, ok
}

func (g *generations[K, V]) put(k K, v V) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.add(k, v)
}

// add is put with the lock held.
func (g *generations[K, V]) add(k K, v V) {
	if len(g.recent) >= g.limit {
		g.older, g.recent = g.recent, map[K]V{}
	}
	g.recent[k] = v
}
