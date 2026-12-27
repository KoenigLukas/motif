//go:build integration

package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// regServer is the real Client API with a stand-in heartbeat, so these tests
// can use a credential on another operation (its first use) whether or not
// sendHeartbeat is implemented yet.
type regServer struct{ *clientServer }

func (s regServer) SendHeartbeat(ctx context.Context, _ clientapi.SendHeartbeatRequestObject) (clientapi.SendHeartbeatResponseObject, error) {
	n, _ := NodeFrom(ctx)
	return clientapi.SendHeartbeat200JSONResponse{SpeakerId: openapi_types.UUID(n.SpeakerID.Bytes), AdoptionState: clientapi.HeartbeatResultAdoptionStateAdopted, HeartbeatIntervalSeconds: s.heartbeatSeconds()}, nil
}

// regFixture serves the real registration handlers over TLS 1.3 against a
// migrated database.
type regFixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	keyed *auth.KeyedHash
	hub   *events.Hub
	clock *testClock
	srv   *httptest.Server
	c     *http.Client // no certificate
	d     speakerDB
}

func newRegFixture(t *testing.T, nodes config.Nodes, opts ClientOptions) *regFixture {
	t.Helper()
	f := &regFixture{t: t, pool: storetest.MigratedPool(t), keyed: testKeyed(t), hub: events.New(events.Options{}), clock: newTestClock()}
	f.d = speakerDB{t: t, pool: f.pool, keyed: f.keyed}
	opts.Pool, opts.Keyed, opts.Events, opts.Now, opts.Nodes = f.pool, f.keyed, f.hub, f.clock.Now, nodes
	if opts.Logger == nil {
		opts.Logger = discard()
	}
	implemented := map[string]bool{"sendHeartbeat": true}
	for id := range clientImplemented {
		implemented[id] = true
	}
	h := buildClient(opts, implemented, func(s *clientServer) clientapi.StrictServerInterface { return regServer{s} })
	f.srv, f.c = tlsServer(t, h, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	return f
}

func (f *regFixture) as(cert tls.Certificate) *http.Client {
	return newClient(f.t, f.srv, "client-api.yaml", cert)
}

// loose presents cert without request validation, for requests that break
// the contract on purpose.
func (f *regFixture) loose(cert tls.Certificate) *http.Client {
	c := newClient(f.t, f.srv, "", cert)
	c.Transport = contracttest.Load(f.t, "client-api.yaml").Transport(f.t, c.Transport, contracttest.Answers)
	return c
}

func (f *regFixture) url(path string) string { return f.srv.URL + "/client/v1" + path }

// watch subscribes to the hub as an administrator or a regular user.
func (f *regFixture) watch(admin bool) *events.Subscription {
	f.t.Helper()
	sub, err := f.hub.Subscribe(events.Identity{UserID: uuid.New(), SessionID: uuid.New(), Admin: admin}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(sub.Close)
	return sub
}

// registeredSpeakerRow is the part of a speakers row the tests compare.
type registeredSpeakerRow struct {
	id        pgtype.UUID
	state     string
	address   netip.Addr
	port      int32
	name      string
	codeHMAC  []byte
	codeUntil *time.Time
	credHMAC  []byte
	firstSeen time.Time
	updated   time.Time
}

// rows returns the speakers of the node key cert.
func (f *regFixture) rows(cert tls.Certificate) []registeredSpeakerRow {
	f.t.Helper()
	rs, err := f.pool.Query(f.t.Context(), `
		SELECT id, adoption_state, address, node_api_port, name, pairing_code_hmac, pairing_code_expires_at, credential_hmac, first_seen_at, updated_at
		FROM speakers WHERE node_identity = $1`, identityOf(f.t, cert))
	if err != nil {
		f.t.Fatal(err)
	}
	defer rs.Close()
	var out []registeredSpeakerRow
	for rs.Next() {
		var r registeredSpeakerRow
		if err := rs.Scan(&r.id, &r.state, &r.address, &r.port, &r.name, &r.codeHMAC, &r.codeUntil, &r.credHMAC, &r.firstSeen, &r.updated); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// row returns the one speaker of cert.
func (f *regFixture) row(cert tls.Certificate) registeredSpeakerRow {
	f.t.Helper()
	rs := f.rows(cert)
	if len(rs) != 1 {
		f.t.Fatalf("%d speakers for the node key, want 1", len(rs))
	}
	return rs[0]
}

func decodeAs[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (f *regFixture) register(c *http.Client, port int, header map[string]string) clientapi.RegistrationResult {
	f.t.Helper()
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range header {
		h[k] = v
	}
	resp := do(f.t, c, http.MethodPost, f.url("/registrations"), `{"nodeApiPort":`+itoa(port)+`}`, h)
	checkAnswer(f.t, resp, 200, "")
	return decodeAs[clientapi.RegistrationResult](f.t, resp)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// Verifies: FR-DISC-001 (first contact creates one pending speaker with a
// placeholder name, announced to administrators only), FR-DISC-002 (a
// rejected identity creates no pending speaker), FR-DISC-003 (a registration
// claiming an adopted identity changes nothing, the address included),
// IR-DISC-001 (registration returns speaker ID and state, never a
// credential), NFR-DISC-004 (address from the TCP peer, X-Forwarded-For
// ignored), DR-DISC-001 (first-seen time in UTC), NFR-DISC-005 (the answer
// carries the configured heartbeat period), ADR 0015, NFR-PERM-001 (denial
// cases)
func TestRegisterNodeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRegFixture(t, config.Nodes{HeartbeatInterval: config.Duration(7 * time.Second)}, ClientOptions{})
	certs := newNodeCerts(t)
	admin, user := f.watch(true), f.watch(false)

	// No certificate.
	checkAnswer(t, do(t, f.c, http.MethodPost, f.url("/registrations"), `{"nodeApiPort":8445}`, map[string]string{"Content-Type": "application/json"}), 401, errcode.Unauthenticated)

	// First contact, with a forged forwarding header.
	got := f.register(f.as(certs.unknown), 8445, map[string]string{"X-Forwarded-For": "203.0.113.9"})
	if got.AdoptionState != clientapi.AdoptionStatePending || got.HeartbeatIntervalSeconds != 7 || got.PairingComplete != nil {
		t.Errorf("first registration = %+v", got)
	}
	r := f.row(certs.unknown)
	if uuid.UUID(r.id.Bytes) != got.SpeakerId || r.state != "pending" || r.port != 8445 ||
		r.address != netip.MustParseAddr("127.0.0.1") || r.name != placeholderName(identityOf(t, certs.unknown)) {
		t.Errorf("stored speaker = %+v", r)
	}
	if !strings.HasPrefix(r.name, "New speaker ") || len(r.name) != len("New speaker ")+8 {
		t.Errorf("placeholder name = %q", r.name)
	}
	if !r.firstSeen.Equal(f.clock.Now()) { // timestamptz: a UTC instant
		t.Errorf("first_seen_at = %s, want %s", r.firstSeen, f.clock.Now())
	}
	expect(t, "administrator", admin, changed(events.ResourcePendingSpeaker, r.id))
	expect(t, "regular user", user)

	// Repeated registration: the same speaker, nothing changed, no event.
	f.clock.Advance(time.Second)
	if again := f.register(f.as(certs.unknown), 8445, nil); again.SpeakerId != got.SpeakerId || again.AdoptionState != clientapi.AdoptionStatePending {
		t.Errorf("repeated registration = %+v, want speaker %s", again, got.SpeakerId)
	}
	if again := f.row(certs.unknown); !again.updated.Equal(r.updated) {
		t.Errorf("updated_at changed by an unchanged registration")
	}
	expect(t, "administrator", admin)

	// A new Node API port of a pending speaker is stored and announced.
	f.register(f.as(certs.unknown), 9000, nil)
	if r := f.row(certs.unknown); r.port != 9000 {
		t.Errorf("node_api_port = %d, want 9000", r.port)
	}
	expect(t, "administrator", admin, changed(events.ResourcePendingSpeaker, r.id))

	// A pending speaker seen at another address takes this call's address.
	pending := f.d.speaker(certs.pending, "pending", "Pending 1", "")
	f.register(f.as(certs.pending), 8445, nil)
	if r := f.row(certs.pending); r.address != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("pending address = %s, want the TCP peer", r.address)
	}
	expect(t, "administrator", admin, changed(events.ResourcePendingSpeaker, pending))

	// Adopted: state and pairing progress, nothing changed (FR-DISC-003).
	adopted := f.d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	before := f.row(certs.adopted)
	res := f.register(f.as(certs.adopted), 9999, nil)
	if res.AdoptionState != clientapi.AdoptionStateAdopted || res.SpeakerId != uuid.UUID(adopted.Bytes) || res.PairingComplete == nil || *res.PairingComplete {
		t.Errorf("adopted registration = %+v", res)
	}
	if after := f.row(certs.adopted); after.address != before.address || after.port != before.port || !after.updated.Equal(before.updated) || string(after.credHMAC) != string(before.credHMAC) {
		t.Errorf("adopted speaker changed: %+v, was %+v", after, before)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE speakers SET credential_first_used_at = now() WHERE id = $1`, adopted); err != nil {
		t.Fatal(err)
	}
	if res := f.register(f.as(certs.adopted), 8445, nil); res.PairingComplete == nil || !*res.PairingComplete {
		t.Errorf("pairingComplete after first use = %v, want true", res.PairingComplete)
	}

	// Rejected: nothing changed, no pending speaker.
	rejected := f.d.speaker(certs.rejected, "rejected", "Rejected 1", "")
	before = f.row(certs.rejected)
	if res := f.register(f.as(certs.rejected), 8445, nil); res.AdoptionState != clientapi.AdoptionStateRejected || res.SpeakerId != uuid.UUID(rejected.Bytes) {
		t.Errorf("rejected registration = %+v", res)
	}
	if after := f.row(certs.rejected); after.state != "rejected" || after.address != before.address || !after.updated.Equal(before.updated) {
		t.Errorf("rejected speaker changed: %+v", after)
	}
	expect(t, "administrator", admin)

	// A removed speaker registers as a new pending speaker (D-028).
	if _, err := f.pool.Exec(t.Context(), `DELETE FROM speakers WHERE id = $1`, adopted); err != nil {
		t.Fatal(err)
	}
	if res := f.register(f.as(certs.adopted), 8445, nil); res.AdoptionState != clientapi.AdoptionStatePending || res.SpeakerId == uuid.UUID(adopted.Bytes) {
		t.Errorf("registration after removal = %+v", res)
	}

	// Request rules and body checks (client-api.yaml "Request rules").
	loose := f.loose(certs.other)
	for _, tc := range []struct {
		name, body, contentType string
		wantCode                errcode.Code
	}{
		{"wrong content type", `{"nodeApiPort":8445}`, "text/plain", errcode.InvalidContentType},
		{"no content type", `{"nodeApiPort":8445}`, "", errcode.InvalidContentType},
		{"unknown member", `{"nodeApiPort":8445,"identity":"sha256:00"}`, "application/json", errcode.ValidationFailed},
		{"missing nodeApiPort", `{}`, "application/json", errcode.ValidationFailed},
		{"port 0", `{"nodeApiPort":0}`, "application/json", errcode.ValidationFailed},
		{"port 65536", `{"nodeApiPort":65536}`, "application/json", errcode.ValidationFailed},
		{"not JSON", `{"nodeApiPort":`, "application/json", errcode.InvalidRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := map[string]string{}
			if tc.contentType != "" {
				h["Content-Type"] = tc.contentType
			}
			checkAnswer(t, do(t, loose, http.MethodPost, f.url("/registrations"), tc.body, h), 400, tc.wantCode)
		})
	}
	if rs := f.rows(certs.other); len(rs) != 0 {
		t.Errorf("a refused registration created a speaker: %+v", rs)
	}
}

var pairingCodePattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)

// Verifies: FR-DISC-002 (one-time pairing code with a configurable expiry,
// a new code replaces the old), D-019, D-044 (10 minutes by default,
// configurable), IR-DISC-001, ADR 0015 point 4 (Crockford Base32, only the
// keyed hash stored), NFR-OPS-002 (the code is never logged), NFR-PERM-001
// (denial cases)
func TestRequestPairingCodeWithPostgreSQL(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	var mu sync.Mutex
	f := newRegFixture(t, config.Nodes{PairingCodeValidity: config.Duration(5 * time.Minute)}, ClientOptions{Logger: lockedTextLogger(&mu, &buf)})
	certs := newNodeCerts(t)
	admin := f.watch(true)
	pending := f.d.speaker(certs.pending, "pending", "Pending 1", "")
	f.d.speaker(certs.rejected, "rejected", "Rejected 1", "")
	f.d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	codes := f.url("/pairing-codes")

	checkAnswer(t, do(t, f.c, http.MethodPost, codes, "", nil), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(certs.unknown), http.MethodPost, codes, "", nil), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.as(certs.rejected), http.MethodPost, codes, "", nil), 409, errcode.SpeakerNotPending)
	checkAnswer(t, do(t, f.as(certs.adopted), http.MethodPost, codes, "", nil), 409, errcode.SpeakerNotPending)
	if r := f.row(certs.adopted); r.codeHMAC != nil {
		t.Error("an adopted speaker got a pairing code")
	}
	checkAnswer(t, do(t, f.loose(certs.pending), http.MethodPost, codes, `{}`, map[string]string{"Content-Type": "application/json"}), 400, errcode.ValidationFailed)
	expect(t, "administrator", admin)

	get := func() clientapi.PairingCode {
		t.Helper()
		resp := do(t, f.as(certs.pending), http.MethodPost, codes, "", nil)
		checkAnswer(t, resp, 201, "")
		return decodeAs[clientapi.PairingCode](t, resp)
	}
	first := get()
	if !pairingCodePattern.MatchString(first.Code) {
		t.Errorf("code %q does not match the contract pattern", first.Code)
	}
	wantUntil := f.clock.Now().Add(5 * time.Minute)
	if !first.ExpiresAt.Equal(wantUntil) {
		t.Errorf("expiresAt = %s, want %s", first.ExpiresAt, wantUntil)
	}
	r := f.row(certs.pending)
	if !f.keyed.Equal(first.Code, r.codeHMAC) || r.codeUntil == nil || !r.codeUntil.Equal(wantUntil) {
		t.Errorf("stored code: hmac matches = %v, expires %v, want %s", f.keyed.Equal(first.Code, r.codeHMAC), r.codeUntil, wantUntil)
	}
	expect(t, "administrator", admin, changed(events.ResourcePendingSpeaker, pending))

	// A new request replaces the code and restarts the expiry.
	f.clock.Advance(4 * time.Minute)
	second := get()
	if second.Code == first.Code {
		t.Fatalf("second code equals the first")
	}
	r = f.row(certs.pending)
	if f.keyed.Equal(first.Code, r.codeHMAC) || !f.keyed.Equal(second.Code, r.codeHMAC) {
		t.Error("the stored code is not the replacement")
	}
	if want := f.clock.Now().Add(5 * time.Minute); r.codeUntil == nil || !r.codeUntil.Equal(want) || !second.ExpiresAt.Equal(want) {
		t.Errorf("replacement expires %v (answer %s), want %s", r.codeUntil, second.ExpiresAt, want)
	}
	expect(t, "administrator", admin, changed(events.ResourcePendingSpeaker, pending))

	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if strings.Contains(out, first.Code) || strings.Contains(out, second.Code) {
		t.Errorf("log contains a pairing code: %s", out)
	}
}

// Verifies: IR-DISC-001 (the credential is delivered only through the
// pairing exchange of the adopted key), NFR-DISC-003 (only the issued
// credential is accepted; a replaced one is refused), DR-DISC-001 (only its
// keyed hash is stored), ADR 0015 point 5 (a repeated exchange before first
// use replaces the credential, after first use 409
// credential_already_claimed), NFR-OPS-002 (never logged), NFR-PERM-001
// (denial cases)
func TestIssueNodeCredentialWithPostgreSQL(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	var mu sync.Mutex
	f := newRegFixture(t, config.Nodes{HeartbeatInterval: config.Duration(12 * time.Second)}, ClientOptions{Logger: lockedTextLogger(&mu, &buf)})
	certs := newNodeCerts(t)
	f.d.speaker(certs.pending, "pending", "Pending 1", "")
	f.d.speaker(certs.rejected, "rejected", "Rejected 1", "")
	unpaired := f.d.speaker(certs.unpaired, "adopted", "Hall", "")
	exchange := f.url("/pairing/credential")
	heartbeats := f.url("/heartbeats")

	checkAnswer(t, do(t, f.c, http.MethodPost, exchange, "", nil), 401, errcode.Unauthenticated)
	checkAnswer(t, do(t, f.as(certs.unknown), http.MethodPost, exchange, "", nil), 404, errcode.NotFound)
	checkAnswer(t, do(t, f.as(certs.pending), http.MethodPost, exchange, "", nil), 409, errcode.SpeakerNotAdopted)
	checkAnswer(t, do(t, f.as(certs.rejected), http.MethodPost, exchange, "", nil), 409, errcode.SpeakerNotAdopted)
	for _, c := range []tls.Certificate{certs.pending, certs.rejected} {
		if r := f.row(c); r.credHMAC != nil {
			t.Errorf("speaker %s got a credential while not adopted", r.id)
		}
	}

	issue := func() clientapi.IssuedCredential {
		t.Helper()
		resp := do(t, f.as(certs.unpaired), http.MethodPost, exchange, "", nil)
		checkAnswer(t, resp, 201, "")
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		return decodeAs[clientapi.IssuedCredential](t, resp)
	}
	first := issue()
	if first.SpeakerId != uuid.UUID(unpaired.Bytes) || len(first.Credential) != auth.TokenLength || first.HeartbeatIntervalSeconds != 12 {
		t.Errorf("issued = speaker %s, credential length %d, interval %d", first.SpeakerId, len(first.Credential), first.HeartbeatIntervalSeconds)
	}
	if r := f.row(certs.unpaired); !f.keyed.Equal(first.Credential, r.credHMAC) {
		t.Error("the stored credential_hmac is not the keyed hash of the issued credential")
	}

	// A repeated exchange before first use replaces the credential.
	second := issue()
	if second.Credential == first.Credential {
		t.Fatal("the repeated exchange returned the same credential")
	}
	if r := f.row(certs.unpaired); f.keyed.Equal(first.Credential, r.credHMAC) || !f.keyed.Equal(second.Credential, r.credHMAC) {
		t.Error("the stored credential is not the replacement")
	}
	checkAnswer(t, do(t, f.as(certs.unpaired), http.MethodPost, heartbeats, "", bearer(first.Credential)), 401, errcode.Unauthenticated)
	if at := f.d.firstUsed(unpaired); at != nil {
		t.Errorf("credential_first_used_at = %s after a refused credential", at)
	}

	// First use closes the exchange; the credential stays as it is.
	checkAnswer(t, do(t, f.as(certs.unpaired), http.MethodPost, heartbeats, "", bearer(second.Credential)), 200, "")
	if f.d.firstUsed(unpaired) == nil {
		t.Fatal("first use not recorded")
	}
	// The replaced credential's refusal recorded an identity conflict; a
	// repeated exchange after first use records one too (D-227).
	if at, _ := f.d.conflict(unpaired); at == nil || !at.Equal(f.clock.Now()) {
		t.Errorf("identity conflict at %v after the replaced credential, want %s", at, f.clock.Now())
	}
	f.clock.Advance(2 * time.Minute)
	checkAnswer(t, do(t, f.as(certs.unpaired), http.MethodPost, exchange, "", nil), 409, errcode.CredentialAlreadyClaimed)
	if at, addr := f.d.conflict(unpaired); at == nil || !at.Equal(f.clock.Now()) || addr == nil || !addr.IsLoopback() {
		t.Errorf("identity conflict %v from %v after the repeated exchange, want %s from the loopback address", at, addr, f.clock.Now())
	}
	if r := f.row(certs.unpaired); !f.keyed.Equal(second.Credential, r.credHMAC) {
		t.Error("a refused exchange changed the credential")
	}
	checkAnswer(t, do(t, f.as(certs.unpaired), http.MethodPost, heartbeats, "", bearer(second.Credential)), 200, "")
	if res := f.register(f.as(certs.unpaired), 8445, nil); res.PairingComplete == nil || !*res.PairingComplete {
		t.Errorf("registration after first use: pairingComplete = %v, want true", res.PairingComplete)
	}

	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if strings.Contains(out, first.Credential) || strings.Contains(out, second.Credential) {
		t.Errorf("log contains a credential: %s", out)
	}
	if !strings.Contains(out, "node credential issued") {
		t.Errorf("log lacks the issue record: %s", out)
	}
}

// The full lifecycle of IR-DISC-001 with the database: register, pairing
// code, adoption (simulated in SQL until adoptSpeaker exists), pairing
// exchange, heartbeat.
//
// Verifies: IR-DISC-001 (node learns its id and state, obtains its
// credential through the pairing exchange, and a heartbeat with it answers
// adopted), FR-DISC-002
func TestNodeLifecycleWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newRegFixture(t, config.Nodes{}, ClientOptions{})
	cert := clientCert(t)
	node := f.as(cert)
	reg := f.register(node, 8445, nil)
	if reg.AdoptionState != clientapi.AdoptionStatePending {
		t.Fatalf("state = %s, want pending", reg.AdoptionState)
	}
	resp := do(t, node, http.MethodPost, f.url("/pairing-codes"), "", nil)
	checkAnswer(t, resp, 201, "")
	code := decodeAs[clientapi.PairingCode](t, resp)
	// The adoption verifies the code against the stored keyed hash.
	if tag, err := f.pool.Exec(t.Context(), `
		UPDATE speakers SET adoption_state = 'adopted', name = 'Kitchen left', pairing_code_hmac = NULL, pairing_code_expires_at = NULL, adopted_at = now()
		WHERE id = $1 AND pairing_code_hmac = $2 AND pairing_code_expires_at > $3`,
		reg.SpeakerId, pairingCodeHMAC(f.keyed, code.Code), f.clock.Now()); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("adoption with the code: %v, %d rows", err, tag.RowsAffected())
	}
	if reg := f.register(node, 8445, nil); reg.AdoptionState != clientapi.AdoptionStateAdopted || reg.PairingComplete == nil || *reg.PairingComplete {
		t.Errorf("registration after adoption = %+v", reg)
	}
	resp = do(t, node, http.MethodPost, f.url("/pairing/credential"), "", nil)
	checkAnswer(t, resp, 201, "")
	cred := decodeAs[clientapi.IssuedCredential](t, resp)
	resp = do(t, node, http.MethodPost, f.url("/heartbeats"), "", bearer(cred.Credential))
	checkAnswer(t, resp, 200, "")
	if hb := decodeAs[clientapi.HeartbeatResult](t, resp); hb.AdoptionState != clientapi.HeartbeatResultAdoptionStateAdopted || hb.SpeakerId != reg.SpeakerId {
		t.Errorf("heartbeat = %+v", hb)
	}
}

// registerAtOnce sends one registration per client concurrently and returns
// the status codes, 0 for a failed request.
func (f *regFixture) registerAtOnce(clients []*http.Client) []int {
	statuses := make([]int, len(clients))
	var wg sync.WaitGroup
	for i, c := range clients {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(f.t.Context(), http.MethodPost, f.url("/registrations"), strings.NewReader(`{"nodeApiPort":8445}`))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := c.Do(req)
			if err != nil {
				return
			}
			_ = resp.Body.Close()
			statuses[i] = resp.StatusCode
		})
	}
	wg.Wait()
	return statuses
}

// pendingCount is the number of pending speakers.
func (f *regFixture) pendingCount() int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM speakers WHERE adoption_state = 'pending'`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// Verifies: NFR-SEC-001 (a server-wide cap on pending speakers: one more new
// identity answers 429 rate_limited with Retry-After, concurrent first
// contacts never overshoot it, refusals are logged at most once a minute;
// the expiry keeps a pending speaker whose contact was written within it),
// FR-DISC-001 (a known pending, adopted or rejected node, or a concurrent
// first contact of the same key, is never refused by the cap)
func TestRegisterNodePendingCapWithPostgreSQL(t *testing.T) {
	t.Parallel()
	const pendingMax = 3
	var buf strings.Builder
	var mu sync.Mutex
	f := newRegFixture(t, config.Nodes{PendingMax: pendingMax}, ClientOptions{Logger: lockedTextLogger(&mu, &buf)})
	certs := newNodeCerts(t)
	adopted := f.d.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	rejected := f.d.speaker(certs.rejected, "rejected", "Rejected 1", "")

	// Adopted and rejected speakers do not count: pendingMax new keys fit.
	fresh := make([]tls.Certificate, pendingMax+2)
	for i := range fresh {
		fresh[i] = clientCert(t)
	}
	for _, c := range fresh[:pendingMax] {
		f.register(f.as(c), 8445, nil)
	}
	// The rest are refused, and the refusal is logged once.
	for _, c := range fresh[pendingMax:] {
		resp := do(t, f.as(c), http.MethodPost, f.url("/registrations"), `{"nodeApiPort":8445}`, map[string]string{"Content-Type": "application/json"})
		if got := resp.Header.Get("Retry-After"); got != "3600" {
			t.Errorf("Retry-After = %q, want 3600 (the oldest pending speaker expires in 7 days; at most an hour)", got)
		}
		checkAnswer(t, resp, 429, errcode.RateLimited)
		if rs := f.rows(c); len(rs) != 0 {
			t.Errorf("a refused registration created a speaker: %+v", rs)
		}
	}
	if n := f.pendingCount(); n != pendingMax {
		t.Fatalf("pending speakers = %d, want %d", n, pendingMax)
	}
	mu.Lock()
	logged := strings.Count(buf.String(), "pending speaker cap reached")
	mu.Unlock()
	if logged != 1 {
		t.Errorf("cap refusal logged %d times, want once a minute", logged)
	}

	// Known identities at the cap: pending (unchanged and with a new port),
	// adopted and rejected are all answered.
	if r := f.register(f.as(fresh[0]), 8445, nil); r.AdoptionState != clientapi.AdoptionStatePending {
		t.Errorf("known pending at the cap = %+v", r)
	}
	f.register(f.as(fresh[1]), 9000, nil)
	if r := f.row(fresh[1]); r.port != 9000 {
		t.Errorf("node_api_port of a known pending speaker at the cap = %d, want 9000", r.port)
	}
	if r := f.register(f.as(certs.adopted), 8445, nil); r.SpeakerId != uuid.UUID(adopted.Bytes) {
		t.Errorf("adopted at the cap = %+v", r)
	}
	if r := f.register(f.as(certs.rejected), 8445, nil); r.SpeakerId != uuid.UUID(rejected.Bytes) || r.AdoptionState != clientapi.AdoptionStateRejected {
		t.Errorf("rejected at the cap = %+v", r)
	}

	// One place freed, five new identities at once: exactly one gets it.
	if _, err := f.pool.Exec(t.Context(), `UPDATE speakers SET adoption_state = 'rejected' WHERE node_identity = $1`, identityOf(t, fresh[2])); err != nil {
		t.Fatal(err)
	}
	racers := make([]*http.Client, 5)
	for i := range racers {
		racers[i] = f.as(clientCert(t))
	}
	statuses := f.registerAtOnce(racers)
	won := 0
	for _, s := range statuses {
		switch s {
		case 200:
			won++
		case 429:
		default:
			t.Errorf("concurrent registration answered %d, want 200 or 429", s)
		}
	}
	if won != 1 || f.pendingCount() != pendingMax {
		t.Errorf("concurrent registrations: %d admitted, %d pending; want 1 and %d", won, f.pendingCount(), pendingMax)
	}

	// A minute later the next refusal is logged again.
	f.clock.Advance(time.Minute)
	checkAnswer(t, do(t, f.as(clientCert(t)), http.MethodPost, f.url("/registrations"), `{"nodeApiPort":8445}`, map[string]string{"Content-Type": "application/json"}), 429, errcode.RateLimited)
	mu.Lock()
	logged = strings.Count(buf.String(), "pending speaker cap reached")
	mu.Unlock()
	if logged != 2 {
		t.Errorf("cap refusal logged %d times after a minute, want 2", logged)
	}

	// One place free, two first contacts of the same new key at once: one
	// inserts, the other finds it known and is not refused.
	if _, err := f.pool.Exec(t.Context(), `UPDATE speakers SET adoption_state = 'rejected' WHERE node_identity = $1`, identityOf(t, fresh[1])); err != nil {
		t.Fatal(err)
	}
	twin := clientCert(t)
	if got := f.registerAtOnce([]*http.Client{f.as(twin), f.as(twin)}); got[0] != 200 || got[1] != 200 {
		t.Errorf("same new key twice at cap-1 answered %v, want 200 and 200", got)
	}
	if n := len(f.rows(twin)); n != 1 || f.pendingCount() != pendingMax {
		t.Errorf("same new key twice: %d rows, %d pending; want 1 and %d", n, f.pendingCount(), pendingMax)
	}

	// The contact of an unchanged registration is written once an hour, and
	// a speaker seen within the expiry survives the sweep.
	before := f.row(fresh[0]).updated
	f.clock.Advance(pendingTouchEvery + time.Hour)
	f.register(f.as(fresh[0]), 8445, nil)
	if got := f.row(fresh[0]).updated; !got.Equal(f.clock.Now()) {
		t.Errorf("updated_at after an unchanged registration past %s = %s, want %s (was %s)", pendingTouchEvery, got, f.clock.Now(), before)
	}
	sweep := jobs.NewPendingExpiry(jobs.PendingExpiryOptions{Pool: f.pool, Expiry: pendingTouchEvery, Now: f.clock.Now})
	if _, err := sweep.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r := f.rows(fresh[0]); len(r) != 1 || f.pendingCount() != 1 {
		t.Errorf("after the sweep: %d rows of the recently seen speaker, %d pending; want 1 and 1 (only it)", len(r), f.pendingCount())
	}
}
