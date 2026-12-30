package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

const (
	unreadableItem = appapi.PlaybackSessionFileLastItemErrorCodeUnreadable
	corruptItem    = appapi.PlaybackSessionFileLastItemErrorCodeCorrupt
)

func readyRows(refs ...string) []db.ListQueueItemsRow {
	rows := make([]db.ListQueueItemsRow, len(refs))
	for i, r := range refs {
		rows[i].ItemRef = r
	}
	return rows
}

// Verifies: FR-AUDIO-017 (ADR 0165: a prepared file is closed when another
// one takes its place, when it no longer follows, when it is too old, and
// when its preparation or its session ended; one that was taken is not)
func TestReadyItemsClose(t *testing.T) {
	at := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	id := uuid.New()
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		then   func(r *readyItems)
		closed bool
	}{
		{"kept", t.Context(), func(r *readyItems) {
			r.follow(id, 1, readyRows("b", "a"))
			r.follow(id, 2, readyRows("a"))
			r.expire(id, at.Add(-time.Second))
		}, false},
		{"replaced", t.Context(), func(r *readyItems) {
			r.reserve()
			r.put(t.Context(), id, &preparedFile{key: itemKey{ref: "b"}, stream: &fakePCM{}})
		}, true},
		{"follows no more", t.Context(), func(r *readyItems) { r.follow(id, 1, readyRows("b", "c")) }, true},
		{"too old", t.Context(), func(r *readyItems) { r.expire(id, at) }, true},
		{"the session ended", t.Context(), func(r *readyItems) { r.drop(id) }, true},
		{"the preparation ended", ended, func(*readyItems) {}, true},
		{"taken", t.Context(), func(r *readyItems) {
			if r.take(id, itemKey{ref: "b"}) != nil || r.take(id, itemKey{ref: "a"}) == nil || r.take(id, itemKey{ref: "a"}) != nil {
				t.Error("taken: want the prepared file once, and only for its own item")
			}
			r.drop(id)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r readyItems
			r.follow(id, 1, readyRows("a"))
			pcm := &fakePCM{}
			r.reserve()
			r.put(tc.ctx, id, &preparedFile{key: itemKey{ref: "a"}, stream: pcm, at: at})
			tc.then(&r)
			if pcm.closed.Load() != tc.closed {
				t.Errorf("closed %t, want %t", pcm.closed.Load(), tc.closed)
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (ADR 0167: the engine gets the prepared file only
// while it is certain to follow the item playing, and nothing closes it then)
func TestReadyItemsLend(t *testing.T) {
	a, b := itemKey{ref: "a"}, itemKey{ref: "b"}
	id := uuid.New()
	items := readyRows("a", "b")
	for _, tc := range []struct {
		name   string
		before func(r *readyItems) // the look finds b
		after  func(r *readyItems)
		token  uint64
		want   bool
	}{
		{"certain", func(*readyItems) {}, func(*readyItems) {}, 1, true},
		{"another item plays", func(*readyItems) {}, func(*readyItems) {}, 2, false},
		{"changed since", func(*readyItems) {}, func(r *readyItems) { r.changed(id) }, 1, false},
		{"changed during the look", func(r *readyItems) { r.changed(id) }, func(*readyItems) {}, 1, false},
		{"an item before it may open", func(r *readyItems) { r.refuse(id, a, unreadableItem, true, time.Now()) }, func(*readyItems) {}, 1, false},
		{"a new look runs", func(*readyItems) {}, func(r *readyItems) { r.look(id) }, 1, false},
		{"taken", func(*readyItems) {}, func(r *readyItems) { _ = r.take(id, b).stream.Close() }, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r readyItems
			pcm := &fakePCM{}
			r.look(id)
			r.follow(id, 1, items)
			tc.before(&r)
			r.reserve()
			r.put(t.Context(), id, &preparedFile{key: b, stream: pcm})
			r.state(id, items)
			tc.after(&r)
			if _, got := r.lend(id, tc.token); got != tc.want {
				t.Fatalf("lent %t, want %t", got, tc.want)
			}
			if !tc.want {
				return
			}
			if _, again := r.lend(id, 1); again || r.take(id, b) != nil {
				t.Error("the engine's item was given out again")
			}
			if _, ok := r.lentItem(id, b); !ok {
				t.Error("the item the engine plays is not known")
			}
			r.expire(id, time.Now())
			r.follow(id, 2, items)
			if _, ok := r.lentItem(id, b); ok || pcm.closed.Load() {
				t.Errorf("another item plays: still known %t, closed %t, want neither", ok, pcm.closed.Load())
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165: a broken file is skipped without another
// try; one that may only have been slow needs two failures, ten seconds
// apart, in looks that opened a later file; another item playing forgets
// them)
func TestReadyItemsRefused(t *testing.T) {
	at := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	bad, slow, good := itemKey{ref: "bad"}, itemKey{ref: "slow"}, itemKey{ref: "good"}
	type look struct {
		opens   bool // good opens, else it fails too
		verdict bool
	}
	for _, tc := range []struct {
		name  string
		looks []look
		want  bool
	}{
		{"one failure", []look{{true, true}}, false},
		{"two looks that opened a later one", []look{{true, true}, {true, true}}, true},
		{"nothing opened, then a later one", []look{{false, true}, {false, true}, {true, true}}, false},
		{"nothing opened in between", []look{{true, true}, {false, true}, {true, true}}, false},
		{"a look without a verdict", []look{{true, true}, {true, false}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r readyItems
			id := uuid.New()
			now := at
			for _, l := range tc.looks {
				r.follow(id, 1, readyRows("bad", "slow", "good"))
				r.refuse(id, bad, corruptItem, false, now)
				if r.pass(id, slow, now) {
					t.Fatal("the slow item is not tried although it is due")
				}
				r.refuse(id, slow, unreadableItem, true, now)
				if !r.pass(id, slow, now.Add(readyRecheck-1)) {
					t.Error("the slow item is tried again before readyRecheck")
				}
				if l.opens {
					r.reserve()
					r.put(t.Context(), id, &preparedFile{key: good, stream: &fakePCM{}})
				} else {
					r.take(id, good)
					r.refuse(id, good, unreadableItem, true, now)
				}
				r.settle(id, l.verdict)
				now = now.Add(readyRecheck)
			}
			if _, refused := r.refused(id, bad); !refused {
				t.Error("the broken item is tried again")
			}
			f, refused := r.refused(id, slow)
			if refused != tc.want || refused && !f.slow {
				t.Errorf("the slow item is refused %t (slow %t), want %t", refused, f.slow, tc.want)
			}
			r.follow(id, 2, readyRows("bad", "slow", "good"))
			if _, refused := r.refused(id, bad); refused {
				t.Error("another item plays: the broken one is still refused")
			}
		})
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165: only an item before the prepared one
// asks for another look)
func TestReadyItemsDoubt(t *testing.T) {
	var r readyItems
	id := uuid.New()
	rows := readyRows("a", "b", "c")
	r.follow(id, 1, rows)
	r.refuse(id, itemKey{ref: "b"}, unreadableItem, true, time.Time{})
	for _, tc := range []struct {
		opens string
		doubt bool
	}{{"c", true}, {"a", false}} {
		r.reserve()
		r.put(t.Context(), id, &preparedFile{key: itemKey{ref: tc.opens}, stream: &fakePCM{}})
		if ready, doubt := r.state(id, rows); !ready || doubt != tc.doubt {
			t.Errorf("%s ready: ready %t, doubt %t, want doubt %t", tc.opens, ready, doubt, tc.doubt)
		}
	}
}

// Verifies: FR-AUDIO-017 (ADR 0165: the prepared items of all sessions and
// those being opened are bounded together)
func TestReadyItemsBounded(t *testing.T) {
	var r readyItems
	id := uuid.New()
	r.follow(id, 1, readyRows("a"))
	for i := range maxReadyItems {
		if !r.reserve() {
			t.Fatalf("no place %d", i+1)
		}
	}
	if r.reserve() {
		t.Error("a place beyond the bound while all are being opened")
	}
	r.put(t.Context(), id, &preparedFile{key: itemKey{ref: "a"}, stream: &fakePCM{}})
	if r.reserve() {
		t.Error("a prepared item gives its place away")
	}
	r.free()
	if !r.reserve() {
		t.Error("an item that did not open keeps its place")
	}
	r.drop(id)
	if !r.reserve() {
		t.Error("an ended session keeps its place")
	}
}

// Verifies: FR-AUDIO-014 (ADR 0165: a lap drawn while the queue still stood
// at the item before does not serve the end of the one playing now)
func TestReadyItemsLap(t *testing.T) {
	var r readyItems
	id := uuid.New()
	r.follow(id, 7, readyRows("a", "b"))
	r.setLap(id, []int{1, 0}, 3, 0)
	three, four := int64(3), int64(4)
	for _, tc := range []struct {
		name     string
		token    uint64
		revision *int64
		current  int32
		want     bool
	}{
		{"same", 7, &three, 0, true},
		{"another item plays", 8, &three, 0, false},
		{"the queue changed", 7, &four, 0, false},
		{"the queue moved on", 7, &three, 1, false},
		{"no revision", 7, nil, 0, false},
	} {
		if got := r.lapOf(id, tc.token, tc.revision, tc.current, 2) != nil; got != tc.want {
			t.Errorf("%s: a lap %t, want %t", tc.name, got, tc.want)
		}
	}
}
