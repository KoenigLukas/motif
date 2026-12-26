package nodes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// selfSigned makes a self-signed ECDSA P-256 certificate, as nodes and the
// server control key use (ADR 0015).
func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// fakeNode is a TLS 1.3 server with its own node key that requests a client
// certificate, records what it received and answers with handler. Every
// request the caller sends it must pass node-api.yaml; its answers break the
// contract on purpose in many tests, so they are not checked.
type fakeNode struct {
	srv      *httptest.Server
	cert     tls.Certificate
	requests atomic.Int32
	// client is the fingerprint of the last client certificate.
	client atomic.Value
}

func newFakeNode(t *testing.T, handler http.HandlerFunc) *fakeNode {
	t.Helper()
	n := &fakeNode{cert: selfSigned(t)}
	checked := contracttest.Load(t, "node-api.yaml").Handler(t, handler, contracttest.Requests)
	n.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.requests.Add(1)
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			n.client.Store(keys.SPKIFingerprint(r.TLS.PeerCertificates[0]))
		}
		checked.ServeHTTP(w, r)
	}))
	n.srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{n.cert}, ClientAuth: tls.RequestClientCert}
	n.srv.StartTLS()
	t.Cleanup(n.srv.Close)
	return n
}

func (n *fakeNode) target(t *testing.T) Target {
	t.Helper()
	ap := netip.MustParseAddrPort(n.srv.Listener.Addr().String())
	return Target{SpeakerID: uuid.New(), Address: ap.Addr(), Port: int(ap.Port()), Identity: keys.SPKIFingerprint(n.cert.Leaf)}
}

func jsonAnswer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

const outputsBody = `{"outputs":[{"id":"analog","label":"Analog jack"},{"id":"hdmi","label":"HDMI"}],"selectedOutputId":"analog"}`

func callKind(t *testing.T, err error) FailureKind {
	t.Helper()
	var ce *CallError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a *CallError", err)
	}
	return ce.Kind
}

// Verifies: FR-SEC-002 (the call goes to the recorded address and port),
// ADR 0015 (the control key is presented; the node is accepted by its
// pinned key), IR-PLAY-001 (the outputs and the selection are read)
func TestCallerListOutputs(t *testing.T) {
	control := selfSigned(t)
	var path string
	n := newFakeNode(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		jsonAnswer(200, outputsBody)(w, r)
	})
	c := NewCaller(CallerOptions{Certificate: control, Timeout: 2 * time.Second})
	out, err := c.ListOutputs(t.Context(), n.target(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 || out.Items[1] != (Output{ID: "hdmi", Label: "HDMI"}) || out.Selected == nil || *out.Selected != "analog" {
		t.Errorf("outputs = %+v", out)
	}
	if path != "GET /node/v1/outputs" {
		t.Errorf("request = %q", path)
	}
	if got, _ := n.client.Load().(string); got != keys.SPKIFingerprint(control.Leaf) {
		t.Errorf("client certificate %q, want the control key", got)
	}
}

// Verifies: ADR 0015 (a node presenting another key is refused in the
// handshake, before any request is sent), FR-SEC-002
func TestCallerRefusesWrongKey(t *testing.T) {
	n := newFakeNode(t, jsonAnswer(200, outputsBody))
	tg := n.target(t)
	tg.Identity = keys.SPKIFingerprint(selfSigned(t).Leaf)
	_, err := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second}).ListOutputs(t.Context(), tg)
	if k := callKind(t, err); k != FailWrongKey {
		t.Errorf("kind = %v, want wrong_key (%v)", k, err)
	}
	if r := n.requests.Load(); r != 0 {
		t.Errorf("node received %d requests, want none", r)
	}
}

// Verifies: FR-SEC-002 (a redirect is not followed: the server calls only
// the recorded address), IR-PLAY-002 (a redirect is no documented answer)
func TestCallerDoesNotFollowRedirects(t *testing.T) {
	var other atomic.Int32
	n := newFakeNode(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/node/v1/outputs" {
			other.Add(1)
			jsonAnswer(200, outputsBody)(w, r)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})
	_, err := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second}).ListOutputs(t.Context(), n.target(t))
	if k := callKind(t, err); k != FailContractViolation {
		t.Errorf("kind = %v, want contract_violation (%v)", k, err)
	}
	if other.Load() != 0 {
		t.Error("the redirect was followed")
	}
}

// Verifies: FR-SEC-002 (a recorded address that does not answer fails the
// call; no other address is tried)
func TestCallerUnreachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ap := netip.MustParseAddrPort(ln.Addr().String())
	_ = ln.Close()
	c := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second})
	_, err = c.ListOutputs(t.Context(), Target{Address: ap.Addr(), Port: int(ap.Port()), Identity: keys.SPKIFingerprint(selfSigned(t).Leaf)})
	if k := callKind(t, err); k != FailUnreachable {
		t.Errorf("kind = %v, want unreachable (%v)", k, err)
	}
	if _, err := c.ListOutputs(t.Context(), Target{}); callKind(t, err) != FailUnreachable {
		t.Errorf("no address: %v", err)
	}
}

// Verifies: NFR-PLAY-002 (an answer read only after the node-call limit is a
// timeout, not the answer: Go's transport may still return what a node sent
// as the call was given up, here an empty 200 or a refusal; BUG-079)
func TestCallerAnswerAfterTheLimitIsTimeout(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"empty 200":  func(http.ResponseWriter, *http.Request) {},
		"node error": jsonAnswer(409, `{"error":{"code":"session_not_active","message":"refused"}}`),
	} {
		t.Run(name, func(t *testing.T) {
			n := newFakeNode(t, h)
			c := NewCaller(CallerOptions{Certificate: selfSigned(t), Timeout: 2 * time.Second})
			c.now = func() time.Time { return time.Now().Add(time.Hour) } // the answer is read after the deadline
			_, err := c.ListOutputs(t.Context(), n.target(t))
			if k := callKind(t, err); k != FailTimeout {
				t.Errorf("kind = %v, want timeout (%v)", k, err)
			}
			// In time, the same answer keeps its kind.
			c.now = nil
			_, err = c.ListOutputs(t.Context(), n.target(t))
			if k := callKind(t, err); k == FailTimeout {
				t.Errorf("an answer in time is a timeout (%v)", err)
			}
		})
	}
}
