package httpapi

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

func rowsOf(names ...string) []queueRow {
	out := make([]queueRow, len(names))
	for i, n := range names {
		out[i] = queueRow{itemRef: n, fileName: n}
	}
	return out
}

func namesOf(rows []queueRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.fileName
	}
	return out
}

// Verifies: FR-AUDIO-014 (only pending items move or go; the current and
// played items never change), DR-AUDIO-003
func TestReorderQueue(t *testing.T) {
	rows := rowsOf("a", "b", "c", "d")
	move := func(from, to int) queueOp {
		return queueOp{kind: "move", move: appapi.QueueEditEdit1{FromPosition: from, ToPosition: to}}
	}
	remove := func(p int) queueOp { return queueOp{kind: "remove", remove: appapi.QueueEditEdit2{Position: p}} }
	tests := []struct {
		name    string
		current int
		op      queueOp
		want    []string
		problem string // field/problem of the first problem
	}{
		{"remove pending", 0, remove(2), []string{"a", "b", "d"}, ""},
		{"move later", 0, move(1, 3), []string{"a", "c", "d", "b"}, ""},
		{"move earlier", 0, move(3, 1), []string{"a", "d", "b", "c"}, ""},
		{"remove current", 1, remove(1), nil, "/edit/position not_allowed"},
		{"remove played", 2, remove(1), nil, "/edit/position not_allowed"},
		{"remove beyond", 0, remove(4), nil, "/edit/position out_of_range"},
		{"move current", 1, move(1, 2), nil, "/edit/fromPosition not_allowed"},
		{"move before current", 2, move(3, 1), nil, "/edit/toPosition not_allowed"},
		{"move beyond", 0, move(1, 4), nil, "/edit/toPosition out_of_range"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(rows)
			got, problems := reorderQueue(rows, tc.current, true, tc.op)
			if tc.problem != "" {
				if len(problems) == 0 || problems[0].Field+" "+problems[0].Problem != tc.problem {
					t.Fatalf("problems = %v, want %s", problems, tc.problem)
				}
			} else if problems != nil || !slices.Equal(namesOf(got), tc.want) {
				t.Fatalf("got %v, %v; want %v", namesOf(got), problems, tc.want)
			}
			if !slices.Equal(rows, before) {
				t.Error("input queue modified")
			}
		})
	}
}

// Verifies: FR-AUDIO-014 (shuffle of the pending items: the current and
// played items stay, the set stays, each row keeps its cover, and with two or
// more distinct pending items the order differs from the old one)
func TestShufflePending(t *testing.T) {
	seeded := rand.New(rand.NewPCG(1, 2)).Shuffle //nolint:gosec // a reproducible play order
	identity := func(int, func(i, j int)) {}
	withCovers := func(rows []queueRow) []queueRow {
		for i := range rows {
			rows[i].coverRef = "cover-" + rows[i].itemRef
		}
		return rows
	}
	tests := []struct {
		name     string
		rows     []string
		current  int
		permute  func(int, func(i, j int))
		differs  bool
		wantSame []string // the exact result when the order may not change
	}{
		{"no pending", []string{"a", "b"}, 1, seeded, false, []string{"a", "b"}},
		{"one pending", []string{"a", "b", "c"}, 1, seeded, false, []string{"a", "b", "c"}},
		{"empty queue", nil, 0, seeded, false, []string{}},
		{"two pending", []string{"a", "b", "c"}, 0, seeded, true, nil},
		{"many pending", []string{"p", "a", "b", "c", "d", "e", "f", "g"}, 1, seeded, true, nil},
		{"a permute that never changes anything still differs", []string{"a", "b", "c", "d"}, 0, identity, true, nil},
		{"all pending alike", []string{"a", "b", "b", "b"}, 0, seeded, false, []string{"a", "b", "b", "b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows := withCovers(rowsOf(tc.rows...))
			before := slices.Clone(rows)
			got := shufflePending(rows, tc.current, tc.permute)
			if !slices.Equal(rows, before) {
				t.Error("input queue modified")
			}
			if tc.wantSame != nil {
				if !slices.Equal(namesOf(got), tc.wantSame) {
					t.Fatalf("got %v, want %v", namesOf(got), tc.wantSame)
				}
				return
			}
			if !slices.Equal(got[:tc.current+1], rows[:tc.current+1]) {
				t.Errorf("current or played items changed: %v", namesOf(got))
			}
			if slices.Equal(got, rows) {
				t.Errorf("order unchanged: %v", namesOf(got))
			}
			if !slices.Equal(slices.Sorted(slices.Values(namesOf(got))), slices.Sorted(slices.Values(namesOf(rows)))) {
				t.Errorf("set changed: %v", namesOf(got))
			}
			for _, r := range got {
				if r.coverRef != "cover-"+r.itemRef {
					t.Errorf("row %s lost its cover: %q", r.itemRef, r.coverRef)
				}
			}
		})
	}
	// The same item with different covers is alike: nothing to reorder.
	alike := rowsOf("c", "x", "x")
	alike[1].coverRef, alike[2].coverRef = "cover-1", "cover-2"
	if got := shufflePending(alike, 0, rand.Shuffle); !slices.Equal(got, alike) {
		t.Errorf("same item, different covers reordered: %v", got)
	}
	// A mixed queue (two rows of one item, one other) still changes order.
	mixed := rowsOf("c", "x", "x", "y")
	mixed[1].coverRef, mixed[2].coverRef = "cover-1", "cover-2"
	for range 50 {
		got := shufflePending(mixed, 0, rand.Shuffle)
		if slices.EqualFunc(got, mixed, sameItem) {
			t.Fatalf("mixed queue kept its order: %v", namesOf(got))
		}
	}
	// Repeated draws always differ (the re-draw), with the production source.
	rows := rowsOf("c", "x", "y")
	for range 200 {
		if got := shufflePending(rows, 0, rand.Shuffle); !slices.Equal(namesOf(got), []string{"c", "y", "x"}) {
			t.Fatalf("two pending items shuffled to %v", namesOf(got))
		}
	}
}

// Verifies: FR-AUDIO-014 (the four edit operations are told apart)
func TestParseQueueEdit(t *testing.T) {
	for body, want := range map[string]string{
		`{"op":"append","libraryId":"0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b","itemId":"YQ"}`: "append",
		`{"op":"move","fromPosition":2,"toPosition":1}`:                                    "move",
		`{"op":"remove","position":3}`:                                                     "remove",
		`{"op":"shuffle"}`:                                                                 "shuffle",
		`{"op":"shuffle","enabled":false}`:                                                 "shuffle",
		`{"op":"shuffle","enabled":null}`:                                                  "/edit/enabled invalid_format",
		`{"op":"shuffle","enabled":"yes"}`:                                                 "/edit invalid_format",
		`{"op":"shuffle","position":1}`:                                                    "/edit/position unknown_member",
		`{"op":"append","libraryId":"0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b","itemId":"YQ","sort":"bogus"}`:  "/edit/sort unknown_value",
		`{"op":"append","libraryId":"0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b","itemId":"YQ","sort":"newest"}`: "append",
		`{"op":"sort"}`:                          "/edit/op unknown_value",
		`{"op":"move","fromPosition":2}`:         "/edit/toPosition required",
		`{"op":"append","itemId":"YQ"}`:          "/edit/libraryId required",
		`{"op":"remove","position":3,"extra":1}`: "/edit/extra unknown_member",
	} {
		var e appapi.QueueEdit_Edit
		if err := e.UnmarshalJSON([]byte(body)); err != nil {
			t.Fatal(err)
		}
		op, refusal := parseQueueEdit(e)
		if refusal != nil {
			if len(refusal.fields) != 1 || refusal.fields[0].Field+" "+refusal.fields[0].Problem != want {
				t.Errorf("%s: refusal %+v, want %s", body, refusal.fields, want)
			}
		} else if op.kind != want {
			t.Errorf("%s: kind %q, want %s", body, op.kind, want)
		}
	}
}
