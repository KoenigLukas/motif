package library

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// collators hand out the collator of nameKeys, which is not safe for
// concurrent use.
var collators = sync.Pool{New: func() any { return collate.New(language.Und, collate.Numeric, collate.IgnoreCase) }}

// nameKeys returns a key for each name: comparing two of them by their bytes is
// the displayed order (ADR 0179, FR-AUDIO-014): letters in the order of the
// alphabet with ä beside a, upper and lower case together, and numbers by
// their value. Names that differ in less than that may share a key.
func nameKeys(names []string) [][]byte {
	c := collators.Get().(*collate.Collator)
	defer collators.Put(c)
	var buf collate.Buffer
	keys := make([][]byte, len(names))
	for i, name := range names {
		keys[i] = c.KeyFromString(&buf, noZero(name))
	}
	return keys
}

// noZero returns name with every number raised by one, which keeps their
// order: the collator sorts a zero with text behind it after every other
// number, so "00 Intro" would come last.
func noZero(name string) string {
	digit := func(c byte) bool { return '0' <= c && c <= '9' }
	out := make([]byte, 0, len(name)+8)
	for i := 0; i < len(name); {
		if !digit(name[i]) {
			out = append(out, name[i])
			i++
			continue
		}
		start := len(out)
		for ; i < len(name) && digit(name[i]); i++ {
			out = append(out, name[i])
		}
		at := len(out) - 1
		for ; at >= start && out[at] == '9'; at-- {
			out[at] = '0'
		}
		if at >= start {
			out[at]++
		} else {
			out = slices.Insert(out, start, '1')
		}
	}
	return string(out)
}

// sortByName sorts s by the displayed order of its names, the name itself
// breaking ties.
func sortByName[T any](s []T, name func(T) string) {
	names := make([]string, len(s))
	order := make([]int, len(s))
	for i, v := range s {
		names[i], order[i] = name(v), i
	}
	keys := nameKeys(names)
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(bytes.Compare(keys[a], keys[b]), strings.Compare(names[a], names[b]), a-b)
	})
	from := slices.Clone(s)
	for i, at := range order {
		s[i] = from[at]
	}
}

// compareNames compares two names in the displayed order. Use sortByName for
// more than a few.
func compareNames(a, b string) int {
	k := nameKeys([]string{a, b})
	return cmp.Or(bytes.Compare(k[0], k[1]), strings.Compare(a, b))
}
