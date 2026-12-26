package main

import (
	"testing"
)

// Verifies: NFR-SYS-003 (D-083 scale: 20 accounts, 32 adopted speakers, 8 sessions, one of 16 receivers).
func TestPlanSeedCounts(t *testing.T) {
	p := planSeed()
	if len(p.Users) != 19 {
		t.Fatalf("%d invited users, want 19 (20 accounts with the administrator)", len(p.Users))
	}
	if len(p.Speakers) != 32 {
		t.Fatalf("%d adopted speakers, want 32", len(p.Speakers))
	}
	if seedNodes != 33 {
		t.Fatalf("%d nodes, want 33", seedNodes)
	}
	var sizes []int
	for _, g := range p.Groups {
		sizes = append(sizes, len(g.Speakers))
	}
	want := []int{16, 2, 2, 2, 2, 2, 3, 3}
	if len(sizes) != len(want) {
		t.Fatalf("group sizes %v, want %v", sizes, want)
	}
	for i := range want {
		if sizes[i] != want[i] {
			t.Fatalf("group sizes %v, want %v", sizes, want)
		}
	}
}
