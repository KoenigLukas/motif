package httpapi

import (
	"testing"

	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-ROOM-012 (speakers stay where they stand when walls move: a
// chain of odd and even sizes that returns to the first one returns every
// speaker to its centimetre)
func TestPlanResizeReturnsPositions(t *testing.T) {
	t.Parallel()
	type shape struct {
		at            roomMiddle
		width, height int32
	}
	resize := func(from, to shape, x, y int32) (int32, int32) {
		r := planResize{width: to.width, height: to.height, from: from.at, to: to.at}
		return r.position(db.GetRoomPlanRow{Width: from.width, Height: from.height}, x, y)
	}
	start := shape{roomMiddle{-7, 13}, 401, 300}
	// Every size is wide enough to clamp nothing.
	chain := []shape{
		{roomMiddle{-6, 12}, 402, 301},
		{roomMiddle{-6, 13}, 403, 303},
		{roomMiddle{-57, 63}, 504, 402},
		{roomMiddle{-8, 14}, 404, 301},
		{roomMiddle{-7, 14}, 401, 301},
		start,
	}
	for _, p := range [][2]int32{{1, 1}, {100, 50}, {101, 51}, {400, 299}} {
		at, x, y := start, p[0], p[1]
		for _, next := range chain {
			// One step there and back.
			nx, ny := resize(at, next, x, y)
			if bx, by := resize(next, at, nx, ny); bx != x || by != y {
				t.Errorf("%v from %v to %v and back: (%d, %d), want (%d, %d)", p, at, next, bx, by, x, y)
			}
			at, x, y = next, nx, ny
		}
		if x != p[0] || y != p[1] {
			t.Errorf("after the chain: (%d, %d), want %v", x, y, p)
		}
	}
}
