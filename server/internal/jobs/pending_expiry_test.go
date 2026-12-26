package jobs

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// fakeStaleDeleter returns ids and records the arguments of its call.
type fakeStaleDeleter struct {
	ids []pgtype.UUID
	got []db.DeleteStalePendingSpeakersParams
}

func (f *fakeStaleDeleter) DeleteStalePendingSpeakers(_ context.Context, arg db.DeleteStalePendingSpeakersParams) ([]pgtype.UUID, error) {
	f.got = append(f.got, arg)
	return f.ids, nil
}

// adminWatch subscribes to hub as an administrator.
func adminWatch(t *testing.T, hub *events.Hub) *events.Subscription {
	t.Helper()
	sub, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New(), Admin: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	return sub
}

// deletedPending drains sub and returns the IDs of the pendingSpeaker
// resource_deleted events, in order; any other event fails the test.
func deletedPending(t *testing.T, sub *events.Subscription) []uuid.UUID {
	t.Helper()
	var out []uuid.UUID
	for {
		select {
		case ev := <-sub.Events():
			c := ev.Change
			if c.Type != events.TypeResourceDeleted || c.ResourceType == nil || *c.ResourceType != events.ResourcePendingSpeaker || c.ResourceId == nil {
				t.Errorf("unexpected event %+v", c)
				continue
			}
			out = append(out, *c.ResourceId)
		default:
			return out
		}
	}
}

// Verifies: NFR-SEC-001 (the expiry sweep deletes pending speakers whose
// last contact is older than nodes.pending_expiry, in a bounded batch, and
// tells administrators about each one)
func TestPendingExpirySweep(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	first, second := uuid.New(), uuid.New()
	fake := &fakeStaleDeleter{ids: []pgtype.UUID{{Bytes: first, Valid: true}, {Bytes: second, Valid: true}}}
	hub := events.New(events.Options{})
	sub := adminWatch(t, hub)
	p := NewPendingExpiry(PendingExpiryOptions{Events: hub, Expiry: 48 * time.Hour, Now: func() time.Time { return now }})
	p.queries = fake

	deleted, err := p.Sweep(t.Context())
	if err != nil || deleted != 2 {
		t.Fatalf("Sweep() = %d, %v; want 2, nil", deleted, err)
	}
	want := db.DeleteStalePendingSpeakersParams{Cutoff: now.Add(-48 * time.Hour), MaxRows: pendingExpiryBatch}
	if len(fake.got) != 1 || fake.got[0] != want {
		t.Errorf("query arguments = %+v, want %+v", fake.got, want)
	}
	if got := deletedPending(t, sub); !slices.Equal(got, []uuid.UUID{first, second}) {
		t.Errorf("deleted events = %v, want %s, %s", got, first, second)
	}

	// No expiry configured never means "now": the default week applies.
	if d := NewPendingExpiry(PendingExpiryOptions{}); d.expiry != 7*24*time.Hour {
		t.Errorf("default expiry = %s, want 168h", d.expiry)
	}
}
