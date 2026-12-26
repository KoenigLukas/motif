package logging

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

func line(i int) Line {
	return Line{LoggedAt: time.Unix(int64(i), 0).UTC(), Level: common.Info, Text: "line " + strconv.Itoa(i)}
}

func texts(ls []Line) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Text
	}
	return out
}

func fill(s *Sink, from, to int) {
	for i := from; i < to; i++ {
		s.add(line(i), true)
	}
}

// Verifies: FR-SEC-003, ADR 0075 point 5: the ring keeps the last 2000
// lines, oldest first, and Recent returns the newest n.
func TestRingWrapsAt2000(t *testing.T) {
	s := NewSink()
	fill(s, 0, RingLines+500)
	all := s.Recent(RingLines + 100)
	if len(all) != RingLines {
		t.Fatalf("%d lines, want %d", len(all), RingLines)
	}
	if all[0].Text != "line 500" || all[len(all)-1].Text != "line 2499" {
		t.Errorf("first %q last %q", all[0].Text, all[len(all)-1].Text)
	}
	last := s.Recent(3)
	if got := texts(last); got[0] != "line 2497" || got[2] != "line 2499" {
		t.Errorf("newest three %v", got)
	}
	if len(s.Recent(0)) != 0 || len(NewSink().Recent(5)) != 0 {
		t.Error("an empty answer has lines")
	}
}

// Verifies: FR-OPS-014, ADR 0075 point 5: the upload queue holds at most
// 5000 lines, drops the oldest and counts the drops.
func TestQueueDropsOldestAt5000(t *testing.T) {
	s := NewSink()
	fill(s, 0, QueueLines+7)
	if s.Pending() != QueueLines || s.Dropped() != 7 {
		t.Fatalf("pending %d dropped %d", s.Pending(), s.Dropped())
	}
	got := s.Take(1, 1<<20)
	if got[0].Text != "line 7" {
		t.Errorf("oldest kept %q, want line 7", got[0].Text)
	}
}

// Verifies: FR-OPS-014: Take stops at maxLines and at maxBytes, measured
// as each line's JSON plus one comma; the lines fit the encoded batch.
func TestTakeRespectsLimits(t *testing.T) {
	s := NewSink()
	fill(s, 0, 50)
	if got := s.Take(10, 1<<20); len(got) != 10 || got[0].Text != "line 0" || got[9].Text != "line 9" {
		t.Fatalf("by lines %v", texts(got))
	}
	one := line(10).Cost()
	raw, _ := json.Marshal(line(10))
	if one != len(raw)+1 {
		t.Errorf("cost %d, want %d", one, len(raw)+1)
	}
	got := s.Take(1000, 3*one+one/2)
	if len(got) != 3 || got[0].Text != "line 10" {
		t.Fatalf("by bytes %v", texts(got))
	}
	// The batch body is at most the costs plus the envelope.
	body, _ := json.Marshal(struct {
		Lines []Line `json:"lines"`
	}{got})
	if len(body) > 3*one+len(`{"lines":[]}`) {
		t.Errorf("batch %d bytes exceeds the measure", len(body))
	}
	// One line is always taken, even over the byte budget.
	if got := s.Take(5, 1); len(got) != 1 {
		t.Errorf("over budget: %d lines, want 1", len(got))
	}
	if got := s.Take(0, 1<<20); len(got) != 0 {
		t.Errorf("maxLines 0 took %d", len(got))
	}
	if s.Pending() != 50-14 {
		t.Errorf("pending %d", s.Pending())
	}
}

// Verifies: ADR 0075 point 5 (failures keep the lines): Return puts lines
// back in front in their order; what no longer fits is the oldest and is
// counted as dropped.
func TestReturnPutsLinesInFront(t *testing.T) {
	s := NewSink()
	fill(s, 0, 10)
	got := s.Take(4, 1<<20)
	s.add(line(10), true)
	s.Return(got)
	if all := texts(s.Take(100, 1<<20)); len(all) != 11 || all[0] != "line 0" || all[3] != "line 3" || all[4] != "line 4" || all[10] != "line 10" {
		t.Fatalf("after return %v", all)
	}

	small := newSink(4, 5)
	fill(small, 0, 5)
	taken := small.Take(3, 1<<20)
	fill(small, 5, 8) // the queue is full again
	small.Return(taken)
	if small.Dropped() != 3 || small.Pending() != 5 {
		t.Fatalf("dropped %d pending %d", small.Dropped(), small.Pending())
	}
	small = newSink(4, 5)
	fill(small, 0, 5)
	taken = small.Take(3, 1<<20)
	fill(small, 5, 6) // room for two of the three
	small.Return(taken)
	if got := texts(small.Take(10, 1<<20)); small.Dropped() != 1 || got[0] != "line 1" || got[1] != "line 2" || got[4] != "line 5" {
		t.Errorf("partial return %v dropped %d", got, small.Dropped())
	}
}
