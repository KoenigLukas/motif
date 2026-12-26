package main

// The VM-stall canary (FEAT-047.8). The load run's process runs in a container
// on the same Docker Desktop VM as the stack. A goroutine ticks every 5 ms and
// records how late each tick is. When the VM stalls (the host pauses it), every
// container, the software receivers among them, stops for the same time; a
// late tick of the canary at the time of a gap at a receiver says the gap is
// the VM's, not the server's.

import (
	"context"
	"sort"
	"sync"
	"time"
)

const (
	canaryTick = 5 * time.Millisecond
	// canaryStall is how late a tick must be to count as a stall.
	canaryStall = 20 * time.Millisecond
	// canaryKeep is the most stalls the canary remembers for the summary.
	canaryKeep = 5000
	// canaryWindow is how far from a gap's estimated start a stall counts as
	// coinciding with it, and canaryGroup how close the starts of gaps are for
	// them to be one group.
	canaryWindow = 2 * time.Second
	canaryGroup  = time.Second
)

// Stall is one late tick: the time it came and how late it was.
type Stall struct {
	At     time.Time `json:"at"`
	LateMs int64     `json:"lateMs"`
}

// vmCanary measures the lateness of a periodic tick. observe is the whole of
// the work per tick and allocates nothing.
type vmCanary struct {
	onStall func(at time.Time, late time.Duration) // called outside the lock; may be nil

	mu      sync.Mutex
	last    time.Time
	maxLate time.Duration // since the last Take
	count   int           // ticks late by canaryStall or more since the last Take
	stalls  []Stall
}

// observe takes the time of a tick. The first one only sets the reference.
func (c *vmCanary) observe(now time.Time) {
	c.mu.Lock()
	prev := c.last
	c.last = now
	if prev.IsZero() {
		c.mu.Unlock()
		return
	}
	late := now.Sub(prev) - canaryTick
	if late > c.maxLate {
		c.maxLate = late
	}
	stalled := late >= canaryStall
	if stalled {
		c.count++
		if len(c.stalls) < canaryKeep {
			c.stalls = append(c.stalls, Stall{At: now, LateMs: late.Milliseconds()})
		}
	}
	cb := c.onStall
	c.mu.Unlock()
	if stalled && cb != nil {
		cb(now, late)
	}
}

// Run ticks until ctx ends.
func (c *vmCanary) Run(ctx context.Context) {
	t := time.NewTicker(canaryTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			c.observe(now)
		}
	}
}

// Take returns the largest lateness (in ms) and the number of stalls since the
// previous Take, and starts over.
func (c *vmCanary) Take() (maxMs int64, count int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maxMs, count = c.maxLate.Milliseconds(), c.count
	c.maxLate, c.count = 0, 0
	return maxMs, count
}

// Stalls are the stalls seen so far.
func (c *vmCanary) Stalls() []Stall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Stall(nil), c.stalls...)
}

// gapGroupStalls groups the estimated starts of gaps (those within canaryGroup
// of the previous start of the group) and says for each group whether a stall
// lies within canaryWindow of its first start. It returns the number of groups
// and of those with a stall.
func gapGroupStalls(starts []time.Time, stalls []Stall) (groups, withStall int) {
	sorted := append([]time.Time(nil), starts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	for i := 0; i < len(sorted); {
		first := sorted[i]
		j := i + 1
		for j < len(sorted) && sorted[j].Sub(sorted[j-1]) <= canaryGroup {
			j++
		}
		groups++
		for _, s := range stalls {
			if d := s.At.Sub(first); d >= -canaryWindow && d <= canaryWindow {
				withStall++
				break
			}
		}
		i = j
	}
	return groups, withStall
}
