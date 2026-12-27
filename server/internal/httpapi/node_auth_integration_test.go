//go:build integration

package httpapi

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// speakerDB seeds speakers into a migrated database.
type speakerDB struct {
	t     *testing.T
	pool  *pgxpool.Pool
	keyed *auth.KeyedHash
}

// speaker stores a speaker of the node key cert in state, with the keyed
// hash of credential when it is not empty (ADR 0015).
func (d speakerDB) speaker(cert tls.Certificate, state, name, credential string) pgtype.UUID {
	d.t.Helper()
	var hmac []byte
	if credential != "" {
		hmac = d.keyed.Sum(credential)
	}
	var id pgtype.UUID
	if err := d.pool.QueryRow(d.t.Context(), `
		INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, credential_hmac, adopted_at, updated_at)
		VALUES (uuidv7(), $1, $2, '192.0.2.10', 8445, $3, $4, CASE WHEN $2 = 'adopted' THEN now() END, now())
		RETURNING id`, identityOf(d.t, cert), state, name, hmac).Scan(&id); err != nil {
		d.t.Fatal(err)
	}
	return id
}

// firstUsed returns credential_first_used_at of the speaker.
func (d speakerDB) firstUsed(id pgtype.UUID) *time.Time {
	d.t.Helper()
	var at *time.Time
	if err := d.pool.QueryRow(d.t.Context(), `SELECT credential_first_used_at FROM speakers WHERE id = $1`, id).Scan(&at); err != nil {
		d.t.Fatal(err)
	}
	return at
}

// conflict returns identity_conflict_at and identity_conflict_address of the
// speaker (D-227).
func (d speakerDB) conflict(id pgtype.UUID) (*time.Time, *netip.Addr) {
	d.t.Helper()
	var at *time.Time
	var addr *netip.Addr
	if err := d.pool.QueryRow(d.t.Context(), `SELECT identity_conflict_at, identity_conflict_address FROM speakers WHERE id = $1`, id).Scan(&at, &addr); err != nil {
		d.t.Fatal(err)
	}
	return at, addr
}

// drainSpeakerEvents drains sub and returns the IDs of its speaker events.
func drainSpeakerEvents(sub *events.Subscription) []uuid.UUID {
	var ids []uuid.UUID
	for {
		select {
		case ev := <-sub.Events():
			if ev.Change.ResourceType != nil && *ev.Change.ResourceType == events.ResourceSpeaker && ev.Change.ResourceId != nil {
				ids = append(ids, *ev.Change.ResourceId)
			}
		default:
			return ids
		}
	}
}

// The node rule kinds against real PostgreSQL, through the real HTTP stack
// over TLS 1.3 with real self-signed client certificates and contract
// validation of every request and response.
//
// Verifies: NFR-DISC-003 (missing or wrong credential: 401, nothing
// changed), FR-DISC-003 (identity from the TLS key), FR-DISC-004 (pending
// speaker's heartbeat refused), IR-DISC-001 (unknown identity: 404),
// ADR 0015 (first use stamps credential_first_used_at once),
// NFR-PERM-001 (denial cases), FR-DISC-003 and D-227 (a refused claim on an
// adopted speaker is recorded with its time and address, at most once a
// minute, and announced to administrators only)
func TestNodeAuthenticationWithPostgreSQL(t *testing.T) {
	t.Parallel()
	pool := storetest.MigratedPool(t)
	keyed := testKeyed(t)
	d := speakerDB{t: t, pool: pool, keyed: keyed}
	certs := newNodeCerts(t)
	pending := d.speaker(certs.pending, "pending", "Pending 1", "")
	d.speaker(certs.rejected, "rejected", "Rejected 1", "")
	adopted := d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	unpaired := d.speaker(certs.unpaired, "adopted", "Hall", "")
	other := d.speaker(certs.other, "adopted", "Office", "other-credential")

	hub := events.New(events.Options{})
	t.Cleanup(hub.Close)
	admin, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New(), Admin: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	user, err := hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New()}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(user.Close)
	clock := &heartbeatClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}

	f := newNodeFixture(t, ClientOptions{Pool: pool, Keyed: keyed, Events: hub, Now: clock.Now})
	pairingCodes := f.srv.URL + "/client/v1/pairing-codes"
	credential := f.srv.URL + "/client/v1/pairing/credential"
	heartbeats := f.srv.URL + "/client/v1/heartbeats"

	// No certificate: 401 on every kind.
	checkAnswer(t, do(t, f.c, http.MethodPost, pairingCodes, "", nil), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.c, http.MethodPost, credential, "", nil), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.c, http.MethodPost, heartbeats, "", bearer(testCredential)), 401, errcode.Unauthenticated)

	// node_key: any key, nothing looked up.
	checkAnswer(t, do(t, f.as(t, certs.unknown), http.MethodPost, pairingCodes, "", nil), 201, "")
	if n := f.app.last(); n.Identity != identityOf(t, certs.unknown) || n.Known {
		t.Errorf("node_key node = %+v", n)
	}

	// node_key_adopted.
	checkAnswer(t, do(t, f.as(t, certs.unknown), http.MethodPost, credential, "", nil), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.as(t, certs.pending), http.MethodPost, credential, "", nil), 409, errcode.SpeakerNotAdopted)
	checkAnswer(t, do(t, f.as(t, certs.rejected), http.MethodPost, credential, "", nil), 409, errcode.SpeakerNotAdopted)
	checkAnswer(t, do(t, f.as(t, certs.unpaired), http.MethodPost, credential, "", nil), 201, "")
	if n := f.app.last(); n.SpeakerID != unpaired || !n.Known || n.AdoptionState != "adopted" || n.CredentialClaimed {
		t.Errorf("node_key_adopted node = %+v, want speaker %s", n, unpaired)
	}

	// node: denial cases change nothing.
	checkAnswer(t, do(t, f.as(t, certs.unknown), http.MethodPost, heartbeats, "", bearer(testCredential)), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.as(t, certs.pending), http.MethodPost, heartbeats, "", bearer(testCredential)), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", nil), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer("wrong")), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer("other-credential")), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(t, certs.unpaired), http.MethodPost, heartbeats, "", bearer(testCredential)), 401, errcode.Unauthenticated)
	for _, id := range []pgtype.UUID{pending, adopted, unpaired, other} {
		if at := d.firstUsed(id); at != nil {
			t.Errorf("speaker %s: credential_first_used_at = %s after refusals, want NULL", id, at)
		}
	}

	// The refusals of adopted keys recorded a claim each, the adopted
	// speaker's once although it was refused three times within a minute;
	// the pending and the untouched speaker record nothing (D-227).
	loopback := netip.MustParseAddr("127.0.0.1")
	for _, tc := range []struct {
		id   pgtype.UUID
		want bool
	}{{adopted, true}, {unpaired, true}, {pending, false}, {other, false}} {
		at, addr := d.conflict(tc.id)
		switch {
		case !tc.want && (at != nil || addr != nil):
			t.Errorf("speaker %s: identity conflict %v from %v, want none", tc.id, at, addr)
		case tc.want && (at == nil || !at.Equal(clock.Now()) || addr == nil || *addr != loopback):
			t.Errorf("speaker %s: identity conflict %v from %v, want %s from %s", tc.id, at, addr, clock.Now(), loopback)
		}
	}
	if got := drainSpeakerEvents(admin); len(got) != 2 || got[0] != uuid.UUID(adopted.Bytes) || got[1] != uuid.UUID(unpaired.Bytes) {
		t.Errorf("administrator speaker events = %v, want [%s %s]", got, adopted, unpaired)
	}
	if got := drainSpeakerEvents(user); len(got) != 0 {
		t.Errorf("a standard user received speaker events %v", got)
	}
	// A claim more than a minute later replaces the recorded one.
	clock.Advance(61 * time.Second)
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer("wrong")), 401, errcode.Unauthenticated)
	if at, _ := d.conflict(adopted); at == nil || !at.Equal(clock.Now()) {
		t.Errorf("identity conflict at %v after a later claim, want %s", at, clock.Now())
	}
	if got := drainSpeakerEvents(admin); len(got) != 1 {
		t.Errorf("administrator speaker events after a later claim = %v, want one", got)
	}

	// The right key and credential: admitted, first use stamped once.
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	if n := f.app.last(); n.SpeakerID != adopted || !n.CredentialClaimed {
		t.Errorf("node = %+v, want speaker %s", n, adopted)
	}
	first := d.firstUsed(adopted)
	if first == nil {
		t.Fatal("credential_first_used_at not set by the first use")
	}
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	if again := d.firstUsed(adopted); again == nil || !again.Equal(*first) {
		t.Errorf("credential_first_used_at changed from %s to %v", first, again)
	}
	if at := d.firstUsed(other); at != nil {
		t.Errorf("another speaker's credential_first_used_at = %s, want NULL", at)
	}

	// Removal deletes the row: the old key and credential are unknown.
	if _, err := pool.Exec(t.Context(), `DELETE FROM speakers WHERE id = $1`, adopted); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer(testCredential)), 404, errcode.NotFound)
}

// The first-use stamp matches only the credential that was verified, so a
// concurrent pairing exchange that replaced it wins (ADR 0015 point 5).
//
// Verifies: ADR 0015 (re-issue window closed by the first use), NFR-DISC-003
func TestStampCredentialFirstUseWithPostgreSQL(t *testing.T) {
	t.Parallel()
	pool := storetest.MigratedPool(t)
	keyed := testKeyed(t)
	d := speakerDB{t: t, pool: pool, keyed: keyed}
	certs := newNodeCerts(t)
	id := d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	pendingID := d.speaker(certs.pending, "pending", "Pending 1", "")
	store := QueriesNodeStore{Queries: db.New(pool)}

	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if ok, err := store.StampCredentialFirstUse(t.Context(), id, keyed.Sum("replaced"), at); err != nil || ok {
		t.Errorf("stamp with a replaced credential = %v, %v; want false", ok, err)
	}
	if got := d.firstUsed(id); got != nil {
		t.Errorf("credential_first_used_at = %s after a stale stamp, want NULL", got)
	}
	if ok, err := store.StampCredentialFirstUse(t.Context(), pendingID, nil, at); err != nil || ok {
		t.Errorf("stamp of a pending speaker = %v, %v; want false", ok, err)
	}
	if ok, err := store.StampCredentialFirstUse(t.Context(), id, keyed.Sum(testCredential), at); err != nil || !ok {
		t.Fatalf("stamp = %v, %v; want true", ok, err)
	}
	if ok, err := store.StampCredentialFirstUse(t.Context(), id, keyed.Sum(testCredential), at.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("second stamp = %v, %v; want true", ok, err)
	}
	if got := d.firstUsed(id); got == nil || !got.Equal(at) {
		t.Errorf("credential_first_used_at = %v, want the first stamp %s", got, at)
	}

	s, err := store.SpeakerByIdentity(t.Context(), identityOf(t, certs.adopted))
	if err != nil || s.ID != id || s.AdoptionState != "adopted" || s.CredentialFirstUsedAt == nil {
		t.Errorf("SpeakerByIdentity = %+v, %v", s, err)
	}
	if _, err := store.SpeakerByIdentity(t.Context(), identityOf(t, certs.unknown)); !errors.Is(err, ErrNoSpeaker) {
		t.Errorf("unknown identity: err = %v, want ErrNoSpeaker", err)
	}
}
