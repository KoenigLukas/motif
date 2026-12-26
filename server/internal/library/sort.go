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
// them. saved is the folder's saved order as item IDs; it applies to
// SortDefault only. Entries the saved order does not name follow in name
// order, and names in it that are no entry are ignored, so a renamed or
// removed item drops out. The input is not modified.
func SortEntries(entries []Entry, sort Sort, saved []string) []Entry {
	out := slices.Clone(entries)
	rank := make(map[string]int, len(saved))
	if sort == SortDefault {
		for i, id := range saved {
			if _, dup := rank[id]; !dup {
				rank[id] = i
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		if a.Type != b.Type {
			if a.Type == EntryFolder {
				return -1
			}
			return 1
		}
		switch sort {
		case SortNewest:
			if c := b.ModifiedAt.Compare(a.ModifiedAt); c != 0 {
				return c
			}
		case SortDefault:
			ra, oka := rank[a.ItemID]
			rb, okb := rank[b.ItemID]
			switch {
			case oka && okb:
				return ra - rb
			case oka:
				return -1
			case okb:
				return 1
			}
		}
		return compareNames(a.Name, b.Name)
	})
	return out
}
