//go:build integration

package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/server"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

// syncBuffer is a log sink the server goroutine and the test share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var roleSeq atomic.Int64

// install prepares what the installer would: key material from `init`, a
// database role with a long password that owns an empty database, and a
// configuration file. The database is reached through proxy.
func install(t *testing.T, proxyUp bool, extra string) (cfgPath string, proxy *storetest.Proxy, db *sql.DB, password string) {
	t.Helper()
	db, dsn := storetest.EmptyDB(t)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	role := fmt.Sprintf("motif_%d_%d", os.Getpid(), roleSeq.Add(1))
	password = "integration-test-password-" + role
	for _, stmt := range []string{
		fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s'", pgx.Identifier{role}.Sanitize(), password),
		fmt.Sprintf("ALTER DATABASE %s OWNER TO %s", pgx.Identifier{dbName}.Sanitize(), pgx.Identifier{role}.Sanitize()),
	} {
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	proxy = storetest.NewProxy(t, dsn, proxyUp)
	host, port, _ := net.SplitHostPort(proxy.Addr())

	dir := t.TempDir()
	if code, out, errOut := runCLI(t, "init", "--dir", filepath.Join(dir, "keys"), "--host", "localhost", "--ip", "127.0.0.1"); code != ExitOK {
		t.Fatalf("init: %d %s %s", code, out, errOut)
	}
	if err := os.WriteFile(filepath.Join(dir, "db-password"), []byte(password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath = writeConfig(t, dir, fmt.Sprintf("  port: %s\n  name: %s\n  user: %s\n  sslmode: disable\nlisten:\n  https: 127.0.0.1:0\n  http: 127.0.0.1:0\n  client_api: 127.0.0.1:0\nspeaker_logs:\n  directory: %s\n%s",
		port, dbName, role, filepath.ToSlash(filepath.Join(dir, "speaker-logs")), extra))
	if host != "127.0.0.1" {
		t.Fatalf("proxy host %s", host)
	}
	return cfgPath, proxy, db, password
}

type running struct {
	addrs  server.Addresses
	logs   *syncBuffer
	cancel context.CancelFunc
	done   chan int
}

func start(t *testing.T, cfgPath string) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	r := &running{logs: &syncBuffer{}, cancel: cancel, done: make(chan int, 1)}
	ready := make(chan server.Addresses, 1)
	go func() {
		r.done <- Run(ctx, []string{"-config", cfgPath}, Env{Stdout: r.logs, Stderr: r.logs, Ready: func(a server.Addresses) { ready <- a }})
	}()
	t.Cleanup(cancel)
	select {
	case r.addrs = <-ready:
	case code := <-r.done:
		t.Fatalf("server exited with %d before serving:\n%s", code, r.logs)
	case <-time.After(90 * time.Second):
		t.Fatalf("server not ready after 90s:\n%s", r.logs)
	}
	return r
}

func (r *running) stop(t *testing.T) int {
	t.Helper()
	r.cancel()
	select {
	case code := <-r.done:
		return code
	case <-time.After(30 * time.Second):
		t.Fatal("server did not shut down")
		return -1
	}
}

// pinnedClient trusts exactly the certificate whose SHA-256 is fingerprint,
// as a user does after comparing it once (ADR 0005).
func pinnedClient(fingerprint string, certs ...tls.Certificate) (*http.Client, *tls.ConnectionState) {
	var state tls.ConnectionState
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // #nosec G402 -- replaced by the fingerprint pin below
			Certificates:       certs,
			VerifyConnection: func(cs tls.ConnectionState) error {
				state = cs
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				if got := "sha256:" + hex.EncodeToString(sum[:]); got != fingerprint {
					return fmt.Errorf("certificate fingerprint %s, want %s", got, fingerprint)
				}
				return nil
			},
		}},
	}, &state
}

func fingerprintLine(t *testing.T, out, prefix string) string {
	t.Helper()
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), prefix); ok {
			return v
		}
	}
	t.Fatalf("no %q in %s", prefix, out)
	return ""
}

func get(t *testing.T, c *http.Client, method, url string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Body = io.NopCloser(strings.NewReader(`{"nodeApiPort":8445}`))
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// The whole start sequence of a fresh installation against real PostgreSQL:
// the database comes up late, the server waits, migrates, opens all three
// listeners, serves, and shuts down on its context.
//
// Verifies: FR-OPS-008 (Database starts late), NFR-SEC-008 (Plain HTTP;
// Fingerprint verifiable), ADR 0015 (Client API: control key, no handshake
// failure without client certificate), ADR 0029 (migrations at start),
// ADR 0028 (JSON logs with component), NFR-OPS-002 (no password in logs)
func TestServerStart(t *testing.T) {
	cfgPath, proxy, db, password := install(t, false, "")
	_, fp, _ := runCLI(t, "fingerprint", "--config", cfgPath)
	browserFP := fingerprintLine(t, fp, "browser certificate SHA-256: ")
	controlFP := fingerprintLine(t, fp, "control key SHA-256 (SPKI): ")

	// The database becomes reachable a few seconds after the server starts.
	time.AfterFunc(3*time.Second, func() { proxy.SetUp(true) })
	began := time.Now()
	r := start(t, cfgPath)
	if waited := time.Since(began); waited < 3*time.Second {
		t.Errorf("server served after %s, before the database was reachable", waited)
	}

	// Migrations ran at start.
	var version int64
	if err := db.QueryRowContext(t.Context(), "SELECT max(version_id) FROM goose_db_version").Scan(&version); err != nil || version < 1 {
		t.Errorf("schema version %d, %v; want the migrations applied", version, err)
	}

	// Browser listener: HTTPS with the certificate the fingerprint command shows.
	browser, state := pinnedClient(browserFP)
	resp, body := get(t, browser, http.MethodGet, "https://"+r.addrs.HTTPS.String()+"/api/v1/health/ready")
	if resp.StatusCode != 200 || strings.TrimSpace(body) != `{"database":"reachable","ready":true}` {
		t.Errorf("readiness = %d %s", resp.StatusCode, body)
	}
	ca, err := keys.ReadCertificate("ca", filepath.Join(filepath.Dir(cfgPath), "keys", keys.BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	if !keys.Presents(ca, state.PeerCertificates[0]) || len(state.PeerCertificates) != 2 {
		t.Errorf("the server presents %d certificates, want its own and the home CA", len(state.PeerCertificates))
	}
	if state.Version != tls.VersionTLS13 {
		t.Errorf("browser TLS version %x, want TLS 1.3 preferred", state.Version)
	}
	resp, body = get(t, browser, http.MethodGet, "https://"+r.addrs.HTTPS.String()+"/")
	if resp.StatusCode != 200 || !strings.Contains(body, "milestone C") {
		t.Errorf("placeholder bundle = %d %s", resp.StatusCode, body)
	}

	// Plain HTTP only redirects to the public origin and serves no data.
	plain := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, body = get(t, plain, http.MethodGet, "http://"+r.addrs.HTTP.String()+"/api/v1/health/ready")
	if resp.StatusCode != http.StatusPermanentRedirect || resp.Header.Get("Location") != "https://motif.local/api/v1/health/ready" || body != "" {
		t.Errorf("plain HTTP = %d Location %q body %q", resp.StatusCode, resp.Header.Get("Location"), body)
	}

	// The setup page and the CA's certificate, on both listeners.
	for _, c := range []struct {
		client *http.Client
		base   string
	}{{plain, "http://" + r.addrs.HTTP.String()}, {browser, "https://" + r.addrs.HTTPS.String()}} {
		if resp, body = get(t, c.client, http.MethodGet, c.base+"/trust"); resp.StatusCode != 200 || !strings.Contains(body, ca.Subject.CommonName) {
			t.Errorf("%s/trust = %d %s", c.base, resp.StatusCode, body)
		}
		if resp, body = get(t, c.client, http.MethodGet, c.base+"/trust/motif.crt"); resp.StatusCode != 200 || body != string(ca.Raw) {
			t.Errorf("%s/trust/motif.crt = %d, %d bytes", c.base, resp.StatusCode, len(body))
		}
	}

	// Client API: the control key, and a JSON 401 rather than a handshake
	// failure for a node without a client certificate.
	var clientState tls.ConnectionState
	node := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, // #nosec G402 -- the SPKI pin is checked below
		VerifyConnection:   func(cs tls.ConnectionState) error { clientState = cs; return nil },
	}}}
	resp, body = get(t, node, http.MethodPost, "https://"+r.addrs.ClientAPI.String()+"/client/v1/registrations")
	var env struct {
		Error struct{ Code string } `json:"error"`
	}
	if resp.StatusCode != 401 || json.Unmarshal([]byte(body), &env) != nil || env.Error.Code != "unauthenticated" {
		t.Errorf("registerNode without client certificate = %d %s", resp.StatusCode, body)
	}
	if got := keys.SPKIFingerprint(clientState.PeerCertificates[0]); got != controlFP {
		t.Errorf("Client API presents key %s, want the control key %s", got, controlFP)
	}
	if clientState.Version != tls.VersionTLS13 {
		t.Errorf("Client API TLS version %x, want 1.3", clientState.Version)
	}

	// Readiness follows the database (FR-OPS-008 Readiness endpoint).
	proxy.SetUp(false)
	resp, body = get(t, browser, http.MethodGet, "https://"+r.addrs.HTTPS.String()+"/api/v1/health/ready")
	if resp.StatusCode != 503 || strings.TrimSpace(body) != `{"database":"unreachable","ready":false}` {
		t.Errorf("readiness with the database down = %d %s", resp.StatusCode, body)
	}
	proxy.SetUp(true)

	if code := r.stop(t); code != ExitOK {
		t.Errorf("exit after shutdown = %d, want 0:\n%s", code, r.logs)
	}
	logs := r.logs.String()
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Errorf("log line is not JSON: %q", line)
			continue
		}
		if _, ok := rec["component"]; !ok {
			t.Errorf("log record without component: %s", line)
		}
	}
	for _, want := range []string{"database not reachable yet, retrying", "migrations applied", `"operationId":"getReadiness"`, "shutting down"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q", want)
		}
	}
	if strings.Contains(logs, password) {
		t.Error("the log contains the database password")
	}
}

// Verifies: DR-SYS-001 (a database newer than the server stops the start)
func TestServerExitsOnNewerDatabase(t *testing.T) {
	cfgPath, _, db, _ := install(t, true, "")
	r := start(t, cfgPath)
	if code := r.stop(t); code != ExitOK {
		t.Fatalf("first start exit %d", code)
	}
	if _, err := db.ExecContext(t.Context(), "INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)"); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	code := Run(t.Context(), []string{"-config", cfgPath}, Env{Stdout: &logs, Stderr: &logs})
	if code != ExitFailure || !strings.Contains(logs.String(), "newer than the newest migration") {
		t.Errorf("exit %d, want %d naming the newer database:\n%s", code, ExitFailure, logs.String())
	}
}
