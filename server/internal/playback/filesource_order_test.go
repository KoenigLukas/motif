package playback

import (
	"slices"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// Verifies: FR-AUDIO-017 (candidate order of next, previous and the natural
// end for repeat off, all and one; each item at most once; the 3 second
// rule; no backward wrap; the positions left for the lap)
func TestCandidates(t *testing.T) {
	const off, all, one = appapi.Off, appapi.All, appapi.One
	tests := []struct {
		name    string
		trigger Trigger
		mode    appapi.RepeatMode
		cur, n  int
		ms      int64
		before  []int
		lap     []int
	}{
		{"next off", TriggerNext, off, 1, 4, 0, []int{2, 3}, nil},
		{"next off at the end", TriggerNext, off, 3, 4, 0, nil, nil},
		{"next all", TriggerNext, all, 1, 4, 0, []int{2, 3}, []int{0, 1}},
		{"next one", TriggerNext, one, 1, 4, 0, []int{2, 3}, []int{0, 1}},
		{"next all at the end", TriggerNext, all, 3, 4, 0, nil, []int{0, 1, 2, 3}},
		{"next off, one item", TriggerNext, off, 0, 1, 0, nil, nil},
		{"next all, one item", TriggerNext, all, 0, 1, 0, nil, []int{0}},
		{"next one, one item", TriggerNext, one, 0, 1, 0, nil, []int{0}},
		{"end off", TriggerNaturalEnd, off, 1, 4, 9000, []int{2, 3}, nil},
		{"end off at the end", TriggerNaturalEnd, off, 3, 4, 9000, nil, nil},
		{"end all", TriggerNaturalEnd, all, 1, 4, 9000, []int{2, 3}, []int{0, 1}},
		{"end one", TriggerNaturalEnd, one, 1, 4, 9000, []int{1, 2, 3}, []int{0}},
		{"end one, one item", TriggerNaturalEnd, one, 0, 1, 9000, []int{0}, nil},
		{"previous", TriggerPrevious, off, 2, 4, 1000, []int{1, 0, 2, 3}, nil},
		{"previous at 3 s", TriggerPrevious, off, 2, 4, 3000, []int{1, 0, 2, 3}, nil},
		{"previous above 3 s", TriggerPrevious, off, 2, 4, 3001, []int{2, 3}, nil},
		{"previous all", TriggerPrevious, all, 2, 4, 0, []int{1, 0, 2, 3}, nil},
		{"previous all above 3 s", TriggerPrevious, all, 2, 4, 3001, []int{2, 3}, []int{0, 1}},
		{"previous one above 3 s", TriggerPrevious, one, 2, 4, 3001, []int{2, 3}, []int{0, 1}},
		{"previous at the first", TriggerPrevious, off, 0, 3, 1000, []int{0, 1, 2}, nil},
		{"previous at the first, all", TriggerPrevious, all, 0, 3, 1000, []int{0, 1, 2}, nil},
		{"previous, one item", TriggerPrevious, one, 0, 1, 9000, []int{0}, nil},
		{"empty queue", TriggerNext, all, 0, 0, 0, nil, nil},
		{"next past the queue", TriggerNext, all, 5, 2, 0, nil, []int{0, 1}},
		{"current past the queue", TriggerPrevious, all, 5, 2, 0, []int{1, 0}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before, lap := Candidates(tc.trigger, tc.mode, tc.cur, tc.n, tc.ms)
			if !slices.Equal(before, tc.before) || !slices.Equal(lap, tc.lap) {
				t.Errorf("Candidates = %v, %v; want %v, %v", before, lap, tc.before, tc.lap)
			}
		})
	}
}
