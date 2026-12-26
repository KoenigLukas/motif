package playback

import "github.com/KoenigLukas/motif/server/internal/contract/appapi"

// Trigger is what makes a file session advance.
type Trigger int

const (
	// TriggerNext is a control asking for the next item.
	TriggerNext Trigger = iota
	// TriggerPrevious is a control going back.
	TriggerPrevious
	// TriggerNaturalEnd is the current item reaching its known duration.
	TriggerNaturalEnd
)

// PreviousRestartMs is the media position above which going back restarts
// the current item (FR-AUDIO-017).
const PreviousRestartMs = 3000

// Candidates returns the queue positions an advance tries, each at most once
// (FR-AUDIO-017): before, in order, and then, when the queue continues from
// its first item, lap. A continuation may take a new order first, so lap is
// only the set of positions not yet tried (ascending): the caller tries them
// in the order of the lap. cur is the current position, n the number of
// queue items and positionMs the media position of the current item.
//
//   - Next: the later items; under repeat all or one then, as the lap, the
//     items from the first up to and including the current one.
//   - Natural end: as Next; under repeat one the current item first.
//   - Previous: the current item when it is the first or its position is
//     above PreviousRestartMs, otherwise the earlier items, nearest first,
//     then the current one; then the items and the lap of Next not yet tried.
//     It never wraps backwards.
//
// No candidate that opens means normal ending.
func Candidates(trigger Trigger, mode appapi.RepeatMode, cur, n int, positionMs int64) (before, lap []int) {
	tried := make([]bool, n)
	add := func(i int) {
		if i >= 0 && i < n && !tried[i] {
			tried[i] = true
			before = append(before, i)
		}
	}
	switch trigger {
	case TriggerPrevious:
		if positionMs <= PreviousRestartMs {
			for i := cur - 1; i >= 0; i-- {
				add(i)
			}
		}
		add(cur)
	case TriggerNaturalEnd:
		if mode == appapi.One {
			add(cur)
		}
	case TriggerNext:
	}
	for i := cur + 1; i < n; i++ {
		add(i)
	}
	if mode == appapi.All || mode == appapi.One {
		for i := 0; i <= cur && i < n; i++ {
			if !tried[i] {
				lap = append(lap, i)
			}
		}
	}
	return before, lap
}
