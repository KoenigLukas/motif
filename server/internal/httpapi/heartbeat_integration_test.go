//go:build integration

package httpapi

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audience"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

type heartbeatClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *heartbeatClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *heartbeatClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type speakerRow struct {
	address     string
	lastBeat    *time.Time
	adoptedName string
}

func readSpeaker(t *testing.T, d speakerDB, id pgtype.UUID) speakerRow {
	t.Helper()
	var r speakerRow
	if err := d.pool.QueryRow(t.Context(), `SELECT host(address), last_heartbeat_at, name FROM speakers WHERE id = $1`, id).Scan(&r.address, &r.lastBeat, &r.adoptedName); err != nil {
		t.Fatal(err)
	}
	return r
}

// sendHeartbeat through the real TLS stack with contract validation, against
// real PostgreSQL, and the online and offline events of the tracker.
//
// Verifies: FR-DISC-003 (new address stored, configuration kept; an
// unauthenticated claim leaves the address unchanged), FR-DISC-004 (online on
// a heartbeat, offline after the timeout, pending speaker's heartbeat
// discarded), IR-DISC-001 (unknown identity 404, no registry change),
// NFR-DISC-001, NFR-DISC-002, NFR-DISC-003, NFR-DISC-005 (bounded writes),
// NFR-PERM-001 (denial cases)
func TestSendHeartbeatWithPostgreSQL(t *testing.T) {
	t.Parallel()
	pool := storetest.MigratedPool(t)
	keyed := testKeyed(t)
	d := speakerDB{t: t, pool: pool, keyed: keyed}
	certs := newNodeCerts(t)
	adopted := d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	pending := d.speaker(certs.pending, "pending", "Pending 1", "")
	adoptedID := uuid.UUID(adopted.Bytes)

	hub := events.New(events.Options{})
	t.Cleanup(hub.Close)
	queries := db.New(pool)
	clock := &heartbeatClock{t: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)}
	liveness := nodes.NewLiveness(nodes.Options{
		Timeout: 3 * time.Minute,
		Now:     clock.Now,
		Changed: nodes.Publisher(hub, func(ctx context.Context, id uuid.UUID) (events.Audience, error) {
			return audience.Speaker(ctx, queries, pgtype.UUID{Bytes: id, Valid: true})
		}, discard()),
	})
	sub, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New(), Admin: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	stranger, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New()}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stranger.Close)

	f := &nodeFixture{}
	f.handler = NewClient(ClientOptions{Pool: pool, Keyed: keyed, Liveness: liveness, Now: clock.Now})
	f.srv, f.c = tlsServer(t, f.handler, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	heartbeats := f.srv.URL + "/client/v1/heartbeats"

	nextEvent := func() (events.ChangeEvent, bool) {
		select {
		case ev := <-sub.Events():
			return ev.Change, true
		default:
			return events.ChangeEvent{}, false
		}
	}
	wantSpeakerEvent := func(step string) {
		t.Helper()
		ev, ok := nextEvent()
		if !ok || ev.Type != events.TypeResourceChanged || ev.ResourceType == nil || *ev.ResourceType != events.ResourceSpeaker || ev.ResourceId == nil || *ev.ResourceId != adoptedID {
			t.Fatalf("%s: event = %+v, %v; want speaker resource_changed for the speaker", step, ev, ok)
		}
	}

	// After a start every speaker is offline.
	if liveness.Online(adoptedID) {
		t.Fatal("online before the first heartbeat")
	}

	// Denial cases: nothing is recorded, nothing changes (NFR-PERM-001).
	checkAnswer(t, do(t, f.c, http.MethodPost, heartbeats, "", bearer(testCredential)), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer("wrong")), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.pending), http.MethodPost, heartbeats, "", bearer(testCredential)), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.unknown), http.MethodPost, heartbeats, "", bearer(testCredential)), 404, errcode.NotFound)
	if r := readSpeaker(t, d, adopted); r.address != "192.0.2.10" || r.lastBeat != nil {
		t.Errorf("after denied heartbeats the speaker row = %+v, want the original address and no heartbeat", r)
	}
	if r := readSpeaker(t, d, pending); r.lastBeat != nil || r.address != "192.0.2.10" {
		t.Errorf("pending speaker row = %+v, want unchanged", r)
	}
	if liveness.Online(adoptedID) || liveness.Online(uuid.UUID(pending.Bytes)) {
		t.Fatal("a refused heartbeat marked a speaker online")
	}
	if _, ok := nextEvent(); ok {
		t.Fatal("a refused heartbeat published an event")
	}

	// A valid heartbeat: online, answer per the contract, address and
	// last_heartbeat_at stored, one event.
	resp := do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential))
	checkAnswer(t, resp, 200, "")
	if !liveness.Online(adoptedID) {
		t.Fatal("not online after a valid heartbeat")
	}
	wantSpeakerEvent("coming online")
	row := readSpeaker(t, d, adopted)
	if row.address != "127.0.0.1" || row.lastBeat == nil || !row.lastBeat.Equal(clock.Now()) {
		t.Fatalf("speaker row = %+v, want address 127.0.0.1 (the new address) and last_heartbeat_at = now", row)
	}
	if row.adoptedName != "Kitchen" {
		t.Errorf("name = %q after an address change, want Kitchen", row.adoptedName)
	}
	if got := liveness.NeedsPersist(adoptedID, netip.MustParseAddr("127.0.0.1")); got {
		t.Error("an unchanged heartbeat right after a write wants another write")
	}

	// An unchanged heartbeat 10 s later writes nothing (bounded writes) but
	// still counts as liveness; it publishes nothing.
	clock.Advance(10 * time.Second)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	if again := readSpeaker(t, d, adopted); !again.lastBeat.Equal(*row.lastBeat) {
		t.Errorf("last_heartbeat_at moved to %s on an unchanged heartbeat within the persist interval", again.lastBeat)
	}
	if _, ok := nextEvent(); ok {
		t.Error("an unchanged heartbeat published an event")
	}

	// A later heartbeat past the persist interval refreshes the display time.
	clock.Advance(nodes.PersistInterval)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	if later := readSpeaker(t, d, adopted); !later.lastBeat.Equal(clock.Now()) {
		t.Errorf("last_heartbeat_at = %s, want %s", later.lastBeat, clock.Now())
	}

	// Silence for the offline timeout: offline, one event.
	clock.Advance(3*time.Minute - time.Second)
	liveness.Sweep()
	if !liveness.Online(adoptedID) {
		t.Fatal("offline before the timeout")
	}
	clock.Advance(time.Second)
	liveness.Sweep()
	if liveness.Online(adoptedID) {
		t.Fatal("still online after the timeout")
	}
	wantSpeakerEvent("going offline")
	if _, ok := nextEvent(); ok {
		t.Error("more than one event for going offline")
	}
	select {
	case ev := <-stranger.Events():
		t.Errorf("a standard user without use rights received %+v", ev)
	default:
	}

	// Returning: online again and the row refreshed at once.
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	wantSpeakerEvent("coming back online")
	if !liveness.Online(adoptedID) {
		t.Fatal("not online after returning")
	}

	// Removal: the identity is unknown, the registry stays unchanged.
	if _, err := pool.Exec(t.Context(), `DELETE FROM speakers WHERE id = $1`, adopted); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 404, errcode.NotFound)
}
