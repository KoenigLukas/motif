package httpapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// testCredential is a node credential in the issued form (43 base64url
// characters, client-api.yaml IssuedCredential).
const testCredential = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// fakeNodeStore is a NodeStore in memory.
type fakeNodeStore struct {
	mu       sync.Mutex
	speakers map[string]NodeSpeaker // by node identity
	stamps   int
	// stampMiss makes the stamp find the credential replaced.
	stampMiss bool
	err       error
	// conflicts are the speakers of the recorded identity conflicts, in
	// order; conflictErr makes the record fail.
	conflicts   []pgtype.UUID
	conflictErr error
}

func (f *fakeNodeStore) RecordIdentityConflict(_ context.Context, id pgtype.UUID, _ netip.Addr, _ time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conflictErr != nil {
		return false, f.conflictErr
	}
	f.conflicts = append(f.conflicts, id)
	return true, nil
}

func (f *fakeNodeStore) recorded() []pgtype.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]pgtype.UUID(nil), f.conflicts...)
}

func (f *fakeNodeStore) SpeakerByIdentity(_ context.Context, identity string) (NodeSpeaker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return NodeSpeaker{}, f.err
	}
	s, ok := f.speakers[identity]
	if !ok {
		return NodeSpeaker{}, ErrNoSpeaker
	}
	return s, nil
}

func (f *fakeNodeStore) StampCredentialFirstUse(_ context.Context, id pgtype.UUID, credentialHMAC []byte, at time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stampMiss {
		return false, nil
	}
	for k, s := range f.speakers {
		if s.ID == id && string(s.CredentialHMAC) == string(credentialHMAC) {
			if s.CredentialFirstUsedAt == nil {
				s.CredentialFirstUsedAt = &at
				f.speakers[k] = s
			}
			f.stamps++
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeNodeStore) stampCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stamps
}

// fakeClient serves the Client API operations the node tests call and
// records the admitted node.
type fakeClient struct {
	*clientServer
	mu   sync.Mutex
	seen []Node
	// captured is the length of the last capture stream read.
	captured int64
}

func (f *fakeClient) record(ctx context.Context) {
	n, ok := NodeFrom(ctx)
	if !ok {
		panic("no node in the context")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, n)
}

func (f *fakeClient) last() Node {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) == 0 {
		return Node{}
	}
	return f.seen[len(f.seen)-1]
}

func (f *fakeClient) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.seen)
}

func (f *fakeClient) interval() int { return int(f.nodes.HeartbeatInterval.Std() / time.Second) }

func (f *fakeClient) RequestPairingCode(ctx context.Context, _ clientapi.RequestPairingCodeRequestObject) (clientapi.RequestPairingCodeResponseObject, error) {
	f.record(ctx)
	return clientapi.RequestPairingCode201JSONResponse{Code: "7KQ2-M9XD", ExpiresAt: f.now().Add(f.nodes.PairingCodeValidity.Std())}, nil
}

func (f *fakeClient) IssueNodeCredential(ctx context.Context, _ clientapi.IssueNodeCredentialRequestObject) (clientapi.IssueNodeCredentialResponseObject, error) {
	f.record(ctx)
	n, _ := NodeFrom(ctx)
	noStore := "no-store"
	return clientapi.IssueNodeCredential201JSONResponse{
		Body:    clientapi.IssuedCredential{SpeakerId: openapi_types.UUID(n.SpeakerID.Bytes), Credential: testCredential, HeartbeatIntervalSeconds: f.interval()},
		Headers: clientapi.IssueNodeCredential201ResponseHeaders{CacheControl: &noStore},
	}, nil
}

func (f *fakeClient) SendHeartbeat(ctx context.Context, _ clientapi.SendHeartbeatRequestObject) (clientapi.SendHeartbeatResponseObject, error) {
	f.record(ctx)
	n, _ := NodeFrom(ctx)
	return clientapi.SendHeartbeat200JSONResponse{SpeakerId: openapi_types.UUID(n.SpeakerID.Bytes), AdoptionState: clientapi.HeartbeatResultAdoptionStateAdopted, HeartbeatIntervalSeconds: f.interval()}, nil
}

func (f *fakeClient) UploadNodeLogs(ctx context.Context, _ clientapi.UploadNodeLogsRequestObject) (clientapi.UploadNodeLogsResponseObject, error) {
	f.record(ctx)
	return clientapi.UploadNodeLogs204Response{}, nil
}

// UploadCaptureAudio reads the whole stream and records its length in
// captured.
func (f *fakeClient) UploadCaptureAudio(ctx context.Context, req clientapi.UploadCaptureAudioRequestObject) (clientapi.UploadCaptureAudioResponseObject, error) {
	f.record(ctx)
	n, err := io.Copy(io.Discard, req.Body)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.captured = n
	f.mu.Unlock()
	return clientapi.UploadCaptureAudio204Response{}, nil
}

var fakeClientImplemented = map[string]bool{
	"requestPairingCode": true, "issueNodeCredential": true, "sendHeartbeat": true, "uploadNodeLogs": true,
	"uploadCaptureAudio": true,
}

// nodeFixture is the Client API handler with fake operations, served over
// TLS 1.3 with a requested client certificate, as internal/server does.
type nodeFixture struct {
	handler *Mux
	app     *fakeClient
	srv     *httptest.Server
	c       *http.Client // presents no certificate
}

func newNodeFixture(t *testing.T, opts ClientOptions) *nodeFixture {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = discard()
	}
	f := &nodeFixture{}
	f.handler = buildClient(opts, fakeClientImplemented, func(s *clientServer) clientapi.StrictServerInterface {
		f.app = &fakeClient{clientServer: s}
		return f.app
	})
	f.srv, f.c = tlsServer(t, f.handler, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	return f
}

// as returns a client presenting cert.
func (f *nodeFixture) as(t *testing.T, cert tls.Certificate) *http.Client {
	t.Helper()
	return newClient(t, f.srv, "client-api.yaml", cert)
}

// identityOf is the node identity of a client certificate (ADR 0015).
func identityOf(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return keys.SPKIFingerprint(leaf)
}

func bearer(credential string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + credential}
}

func jsonBearer(credential string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + credential, "Content-Type": "application/json"}
}

// nodeCerts are the node keys of the rule-kind tests.
type nodeCerts struct {
	unknown, pending, rejected, adopted, unpaired, other tls.Certificate
}

func newNodeCerts(t *testing.T) nodeCerts {
	t.Helper()
	return nodeCerts{
		unknown: clientCert(t), pending: clientCert(t), rejected: clientCert(t),
		adopted: clientCert(t), unpaired: clientCert(t), other: clientCert(t),
	}
}

// fakeSpeakers holds a pending, a rejected, an adopted speaker with the
// credential testCredential, an adopted one without a credential yet, and
// another adopted one with the credential "other-credential".
func fakeSpeakers(t *testing.T, c nodeCerts) *fakeNodeStore {
	t.Helper()
	k := testKeyed(t)
	return &fakeNodeStore{speakers: map[string]NodeSpeaker{
		identityOf(t, c.pending):  {ID: uuidOf(1), AdoptionState: "pending"},
		identityOf(t, c.rejected): {ID: uuidOf(2), AdoptionState: "rejected"},
		identityOf(t, c.adopted):  {ID: uuidOf(3), AdoptionState: "adopted", CredentialHMAC: k.Sum(testCredential)},
		identityOf(t, c.unpaired): {ID: uuidOf(4), AdoptionState: "adopted"},
		identityOf(t, c.other):    {ID: uuidOf(5), AdoptionState: "adopted", CredentialHMAC: k.Sum("other-credential")},
	}}
}

// The three node rule kinds of client-api.yaml, each admit and deny case.
//
// Verifies: NFR-DISC-003 (a missing or wrong credential, or another
// speaker's, answers 401 and changes nothing), FR-DISC-003 (the identity
// comes from the TLS key only), FR-DISC-004 (a heartbeat of a pending or
// rejected speaker is refused), IR-DISC-001 (unknown identity on a
// heartbeat: 404), NFR-PERM-001 (denial cases), ADR 0015
func TestNodeRuleKinds(t *testing.T) {
	certs := newNodeCerts(t)
	store := fakeSpeakers(t, certs)
	f := newNodeFixture(t, ClientOptions{Speakers: store, Keyed: testKeyed(t)})
	pairingCodes := f.srv.URL + "/client/v1/pairing-codes"
	credential := f.srv.URL + "/client/v1/pairing/credential"
	heartbeats := f.srv.URL + "/client/v1/heartbeats"
	logs := f.srv.URL + "/client/v1/logs"
	logBatch := `{"lines":[{"level":"info","text":"started"}]}`

	tests := []struct {
		name       string
		client     *http.Client
		url, body  string
		header     map[string]string
		wantStatus int
		wantCode   errcode.Code
		wantNode   *Node
	}{
		// node_key: any TLS client key.
		{name: "node_key without certificate", client: f.c, url: pairingCodes, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node_key with an unknown key", client: f.as(t, certs.unknown), url: pairingCodes, wantStatus: 201,
			wantNode: &Node{Identity: identityOf(t, certs.unknown), Address: netip.MustParseAddr("127.0.0.1")}},
		{name: "node_key with an adopted key", client: f.as(t, certs.adopted), url: pairingCodes, wantStatus: 201,
			wantNode: &Node{Identity: identityOf(t, certs.adopted), Address: netip.MustParseAddr("127.0.0.1")}},

		// node_key_adopted: an adopted speaker's key, no credential.
		{name: "node_key_adopted without certificate", client: f.c, url: credential, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node_key_adopted with an unknown key", client: f.as(t, certs.unknown), url: credential, wantStatus: 404, wantCode: errcode.NotFound},
		{name: "node_key_adopted with a pending key", client: f.as(t, certs.pending), url: credential, wantStatus: 409, wantCode: errcode.SpeakerNotAdopted},
		{name: "node_key_adopted with a rejected key", client: f.as(t, certs.rejected), url: credential, wantStatus: 409, wantCode: errcode.SpeakerNotAdopted},
		{name: "node_key_adopted with an adopted key", client: f.as(t, certs.unpaired), url: credential, wantStatus: 201,
			wantNode: &Node{Identity: identityOf(t, certs.unpaired), Address: netip.MustParseAddr("127.0.0.1"), Known: true, SpeakerID: uuidOf(4), AdoptionState: "adopted"}},

		// node: an adopted speaker's key and its credential.
		{name: "node without certificate", client: f.c, url: heartbeats, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with an unknown key, heartbeat", client: f.as(t, certs.unknown), url: heartbeats, header: bearer(testCredential), wantStatus: 404, wantCode: errcode.NotFound},
		{name: "node with an unknown key, logs", client: f.as(t, certs.unknown), url: logs, body: logBatch, header: jsonBearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with a pending key", client: f.as(t, certs.pending), url: heartbeats, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with a rejected key", client: f.as(t, certs.rejected), url: heartbeats, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node without credential", client: f.as(t, certs.adopted), url: heartbeats, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with a wrong credential", client: f.as(t, certs.adopted), url: heartbeats, header: bearer("wrong"), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with another speaker's credential", client: f.as(t, certs.adopted), url: heartbeats, header: bearer("other-credential"), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with its credential on another key", client: f.as(t, certs.other), url: heartbeats, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node before the pairing exchange", client: f.as(t, certs.unpaired), url: heartbeats, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with a basic header", client: f.as(t, certs.adopted), url: heartbeats, header: map[string]string{"Authorization": "Basic " + testCredential}, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "node with its key and credential", client: f.as(t, certs.adopted), url: heartbeats, header: bearer(testCredential), wantStatus: 200,
			wantNode: &Node{Identity: identityOf(t, certs.adopted), Address: netip.MustParseAddr("127.0.0.1"), Known: true, SpeakerID: uuidOf(3), AdoptionState: "adopted", CredentialClaimed: true}},
		{name: "node, scheme case-insensitive", client: f.as(t, certs.adopted), url: logs, body: logBatch, header: map[string]string{"Authorization": "bearer " + testCredential, "Content-Type": "application/json"}, wantStatus: 204},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := f.app.count()
			checkAnswer(t, do(t, tc.client, http.MethodPost, tc.url, tc.body, tc.header), tc.wantStatus, tc.wantCode)
			if tc.wantCode != "" && f.app.count() != before {
				t.Error("a refused request reached the handler")
			}
			if tc.wantNode != nil {
				if got := f.app.last(); got != *tc.wantNode {
					t.Errorf("node = %+v, want %+v", got, *tc.wantNode)
				}
			}
		})
	}
	// Only the admitted credential use was stamped; no refusal changed it.
	if n := store.stampCount(); n != 1 {
		t.Errorf("first-use stamps = %d, want 1", n)
	}
}

// Verifies: ADR 0015 point 5 (the first successful use closes the pairing
// exchange; a credential replaced by a concurrent exchange is refused),
// NFR-AUTH-006 (an unreachable store answers 503)
func TestNodeCredentialFirstUse(t *testing.T) {
	certs := newNodeCerts(t)
	store := fakeSpeakers(t, certs)
	f := newNodeFixture(t, ClientOptions{Speakers: store, Keyed: testKeyed(t)})
	heartbeats := f.srv.URL + "/client/v1/heartbeats"
	c := f.as(t, certs.adopted)

	checkAnswer(t, do(t, c, http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	checkAnswer(t, do(t, c, http.MethodPost, heartbeats, "", bearer(testCredential)), 200, "")
	if n := store.stampCount(); n != 1 {
		t.Errorf("stamps after two uses = %d, want 1 (only the first use is stamped)", n)
	}
	if s, _ := store.SpeakerByIdentity(t.Context(), identityOf(t, certs.adopted)); s.CredentialFirstUsedAt == nil {
		t.Error("credential_first_used_at not set")
	}

	// The pairing exchange of another node replaced its credential between
	// the lookup and the stamp: the old credential is refused.
	store.mu.Lock()
	store.stampMiss = true
	store.mu.Unlock()
	checkAnswer(t, do(t, f.as(t, certs.other), http.MethodPost, heartbeats, "", bearer("other-credential")), 401, errcode.Unauthenticated)
	if s, _ := store.SpeakerByIdentity(t.Context(), identityOf(t, certs.other)); s.CredentialFirstUsedAt != nil {
		t.Error("the refused use changed the speaker")
	}

	store.mu.Lock()
	store.err = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	store.mu.Unlock()
	checkAnswer(t, do(t, c, http.MethodPost, heartbeats, "", bearer(testCredential)), 503, errcode.DatabaseUnavailable)
	store.mu.Lock()
	store.err = errors.New("boom")
	store.mu.Unlock()
	checkAnswer(t, do(t, c, http.MethodPost, heartbeats, "", bearer(testCredential)), 500, errcode.InternalError)
}

// lockedWriter serializes the writes of a logger with the test's read.
type lockedWriter struct {
	mu  *sync.Mutex
	out *strings.Builder
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func lockedTextLogger(mu *sync.Mutex, out *strings.Builder) *slog.Logger {
	return slog.New(slog.NewTextHandler(lockedWriter{mu: mu, out: out}, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// Verifies: NFR-OPS-002 (a refused credential is logged without the
// credential), NFR-DISC-003 (conflicting identity claims are logged),
// FR-DISC-003 and D-227 (a wrong, missing or malformed credential with an
// adopted speaker's key records a conflicting claim; unknown, pending and
// rejected keys record nothing; a failed record or lookup never changes the
// answer)
func TestRefusedNodeCredentialIsLoggedWithoutSecret(t *testing.T) {
	certs := newNodeCerts(t)
	var buf strings.Builder
	var mu sync.Mutex
	store := fakeSpeakers(t, certs)
	f := newNodeFixture(t, ClientOptions{Speakers: store, Keyed: testKeyed(t), Logger: lockedTextLogger(&mu, &buf)})
	heartbeats := f.srv.URL + "/client/v1/heartbeats"
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer("other-credential")), 401, errcode.Unauthenticated)
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if !strings.Contains(out, "node credential refused") || !strings.Contains(out, uuidOf(3).String()) {
		t.Errorf("log lacks the refusal with the speaker ID: %s", out)
	}
	if strings.Contains(out, "other-credential") || strings.Contains(out, testCredential) {
		t.Errorf("log contains a credential: %s", out)
	}

	// Which refusals record a conflicting identity claim (D-227).
	basic := map[string]string{"Authorization": "Basic " + testCredential}
	claims := []struct {
		name       string
		cert       tls.Certificate
		header     map[string]string
		wantStatus int
		wantCode   errcode.Code
		want       *pgtype.UUID // the speaker recorded, nil for none
	}{
		{name: "adopted, wrong credential", cert: certs.adopted, header: bearer("wrong"), wantStatus: 401, wantCode: errcode.Unauthenticated, want: new(uuidOf(3))},
		{name: "adopted, no credential", cert: certs.adopted, wantStatus: 401, wantCode: errcode.Unauthenticated, want: new(uuidOf(3))},
		{name: "adopted, malformed credential", cert: certs.adopted, header: basic, wantStatus: 401, wantCode: errcode.Unauthenticated, want: new(uuidOf(3))},
		{name: "adopted, none stored yet", cert: certs.unpaired, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated, want: new(uuidOf(4))},
		{name: "adopted, its credential", cert: certs.adopted, header: bearer(testCredential), wantStatus: 200},
		{name: "unknown, no credential", cert: certs.unknown, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "unknown, a credential", cert: certs.unknown, header: bearer(testCredential), wantStatus: 404, wantCode: errcode.NotFound},
		{name: "pending, no credential", cert: certs.pending, wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "pending, a credential", cert: certs.pending, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
		{name: "rejected, a credential", cert: certs.rejected, header: bearer(testCredential), wantStatus: 401, wantCode: errcode.Unauthenticated},
	}
	for _, tc := range claims {
		t.Run(tc.name, func(t *testing.T) {
			before := len(store.recorded())
			checkAnswer(t, do(t, f.as(t, tc.cert), http.MethodPost, heartbeats, "", tc.header), tc.wantStatus, tc.wantCode)
			got := store.recorded()[before:]
			switch {
			case tc.want == nil && len(got) != 0:
				t.Errorf("recorded %v, want nothing", got)
			case tc.want != nil && (len(got) != 1 || got[0] != *tc.want):
				t.Errorf("recorded %v, want [%v]", got, *tc.want)
			}
		})
	}

	// A failed record, and a failed lookup without a credential, keep 401.
	store.mu.Lock()
	store.conflictErr = errors.New("boom")
	store.mu.Unlock()
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", bearer("wrong")), 401, errcode.Unauthenticated)
	store.mu.Lock()
	store.err = errors.New("boom")
	store.mu.Unlock()
	checkAnswer(t, do(t, f.as(t, certs.adopted), http.MethodPost, heartbeats, "", nil), 401, errcode.Unauthenticated)
	mu.Lock()
	out = buf.String()
	mu.Unlock()
	if !strings.Contains(out, "identity conflict not recorded") {
		t.Errorf("log lacks the failed record: %s", out)
	}
}
