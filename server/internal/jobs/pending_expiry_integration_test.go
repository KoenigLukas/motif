//go:build integration

package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// Verifies: NFR-SEC-001 (pending speakers not seen for nodes.pending_expiry
// are deleted; adopted and rejected speakers and fresh rows stay),
// FR-DISC-001 (the administrators' pending list learns of the deletion)
func TestPendingExpirySweepWithPostgreSQL(t *testing.T) {
	pool := storetest.MigratedPool(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	const expiry = 7 * 24 * time.Hour
	insert := func(n int, state string, seen time.Time) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		hex := "abcdef"[n : n+1]
		identity := "sha256:" + strings.Repeat(hex, 64)
		if err := pool.QueryRow(t.Context(), `
			INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, adopted_at, first_seen_at, updated_at)
			VALUES (uuidv7(), $1, $2, '192.0.2.10', 8445, $3, CASE WHEN $2 = 'adopted' THEN $4::timestamptz END, $4, $4)
			RETURNING id`, identity, state, "Speaker "+hex, seen).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := now.Add(-expiry - time.Hour)
	expiredPending := insert(0, "pending", old)
	oldRejected := insert(1, "rejected", old)
	oldAdopted := insert(2, "adopted", old)
	freshPending := insert(3, "pending", now.Add(-expiry+time.Hour))
	freshRejected := insert(4, "rejected", now.Add(-time.Minute))

	hub := events.New(events.Options{})
	sub := adminWatch(t, hub)
	p := NewPendingExpiry(PendingExpiryOptions{Pool: pool, Events: hub, Expiry: expiry, Now: func() time.Time { return now }})
	deleted, err := p.Sweep(t.Context())
	if err != nil || deleted != 1 {
		t.Fatalf("Sweep() = %d, %v; want 1, nil", deleted, err)
	}
	rows, err := pool.Query(t.Context(), `SELECT id FROM speakers ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var left []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{oldRejected, oldAdopted, freshPending, freshRejected}
	slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if !slices.Equal(left, want) {
		t.Errorf("speakers left = %v, want all but the expired pending %s: %v", left, expiredPending, want)
	}
	if got := deletedPending(t, sub); !slices.Equal(got, []uuid.UUID{expiredPending}) {
		t.Errorf("deleted events = %v, want %s", got, expiredPending)
	}

	// A second run finds nothing.
	if deleted, err := p.Sweep(t.Context()); err != nil || deleted != 0 {
		t.Errorf("second Sweep() = %d, %v; want nothing", deleted, err)
	}
}
