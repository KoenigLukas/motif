package library

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Verifies: FR-AUDIO-014, FR-AUDIO-020 (the displayed order of names, ADR 0179)
func TestDisplayedOrderOfNames(t *testing.T) {
	for _, want := range [][]string{
		{"Arzt", "Ärzte", "Ärzte, Die", "Ast", "Beatles", "Ünal", "Zappa", "ZZ Top"},
		{"A\u0308rzte 1", "Ärzte 2", "A\u0308rzte 3"}, // a name from a Mac is the same name
		{"album", "Album 2", "album 9", "Album 10"},
		{"A.mp3", "a.mp3", "B.mp3", "b.mp3"},
		{"Emil", "Émile", "Emilio"},
		{"Straßa", "Strasse", "Straße", "Strassf"},
		{"00 - Intro.mp3", "1 - A.mp3", "2 - B.mp3", "9 - C.mp3", "10 - D.mp3", "99 - E.mp3", "100 - F.mp3"},
		{"01 - A.mp3", "1 - A.mp3", "02 - B.mp3", "2 - B.mp3"},
		{"1-09 x", "1-10 x", "2-01 x", "10-01 x"},
		{"99999999999999999999 x", "100000000000000000000 x", "A"},
		{"(What) 1", "1", "A", "Жук", "東京"},
	} {
		got := slices.Clone(want)
		slices.Reverse(got)
		sortByName(got, func(s string) string { return s })
		if !slices.Equal(got, want) {
			t.Errorf("order %q, want %q", got, want)
		}
		for i := 1; i < len(want); i++ {
			if compareNames(want[i-1], want[i]) >= 0 || compareNames(want[i], want[i-1]) <= 0 {
				t.Errorf("compareNames does not put %q before %q", want[i-1], want[i])
			}
		}
	}
}

// FuzzNames: the numbers of two names order them by value, whatever stands
// around them, and no name panics.
func FuzzNames(f *testing.F) {
	f.Add("Disc ", uint32(0), uint32(9), " x")
	f.Add("", uint32(99), uint32(100), "")
	f.Add("\xff1", uint32(1), uint32(2), "\u0308")
	f.Fuzz(func(t *testing.T, before string, a, b uint32, after string) {
		x, y := fmt.Sprintf("%s%d%s", before, a, after), fmt.Sprintf("%s%d%s", before, b, after)
		got := compareNames(x, y)
		if got != -compareNames(y, x) {
			t.Fatalf("%q and %q compare differently the other way round", x, y)
		}
		if strings.ContainsFunc(before+after, func(r rune) bool { return r > '~' }) {
			return // digits of other scripts may continue the number
		}
		if (a < b) != (got < 0) {
			t.Fatalf("%q against %q = %d", x, y, got)
		}
	})
}
