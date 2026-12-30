package library

import "slices"

// Sort is the order a folder is listed in (FR-AUDIO-020), as the contract's
// LibrarySort.
type Sort string

// The sorts.
const (
	SortDefault Sort = "default"
	SortName    Sort = "name"
	SortNewest  Sort = "newest"
)

// Valid reports whether s is one of the sorts.
func (s Sort) Valid() bool { return s == SortDefault || s == SortName || s == SortNewest }

// SortEntries returns entries in the order of sort, folders before files in
// every sort (FR-AUDIO-020). entries come in name order, as List returns
// them; for SortName in any order. saved is the folder's saved order as item
// IDs; it applies to SortDefault only. Entries the saved order does not name
// follow in name order, and names in it that are no entry are ignored, so a
// renamed or removed item drops out. The input is not modified.
func SortEntries(entries []Entry, sort Sort, saved []string) []Entry {
	// The place of each entry in the saved order, behind it for the others.
	rank := func(Entry) int { return 0 }
	if sort == SortDefault && len(saved) > 0 {
		at := make(map[string]int, len(saved))
		for i, id := range saved {
			if _, dup := at[id]; !dup {
				at[id] = i
			}
		}
		rank = func(e Entry) int {
			if r, ok := at[e.ItemID]; ok {
				return r
			}
			return len(saved)
		}
	}
	// Stable: what this order does not tell apart stays in name order.
	out := slices.Clone(entries)
	if sort == SortName {
		sortByName(out, func(e Entry) string { return e.Name })
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		if a.Type != b.Type {
			if a.Type == EntryFolder {
				return -1
			}
			return 1
		}
		if sort == SortNewest {
			return b.ModifiedAt.Compare(a.ModifiedAt)
		}
		return rank(a) - rank(b)
	})
	return out
}
