package main

import (
	"testing"
	"time"
)

// Verifies: NFR-AUDIO-004 (the VM-stall canary measures late ticks on a fake clock)
func TestCanaryObserve(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var got []time.Duration
	c := &vmCanary{onStall: func(_ time.Time, late time.Duration) { got = append(got, late) }}
	now := t0
	c.observe(now) // reference only
	for _, step := range []time.Duration{5, 5, 12, 5, 45, 5, 24} {
		now = now.Add(step * time.Millisecond)
		c.observe(now)
	}
	// Lateness is step-5: 0, 0, 7, 0, 40, 0, 19.
	maxMs, count := c.Take()
	if maxMs != 40 || count != 1 {
		t.Errorf("max %d ms, count %d; want 40, 1", maxMs, count)
	}
	if len(got) != 1 || got[0] != 40*time.Millisecond {
		t.Errorf("callback: %v", got)
	}
	if m, n := c.Take(); m != 0 || n != 0 {
		t.Errorf("Take does not start over: %d, %d", m, n)
	}
	now = now.Add(25 * time.Millisecond) // exactly 20 ms late counts
	c.observe(now)
	if _, n := c.Take(); n != 1 {
		t.Errorf("a tick 20 ms late is not counted")
	}
	if s := c.Stalls(); len(s) != 2 || s[0].LateMs != 40 || s[1].LateMs != 20 {
		t.Errorf("stalls: %+v", s)
	}
}
