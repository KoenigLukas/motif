package publiccert

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/acme"
)

const day = 24 * time.Hour

// stopped is a clock that a test moves; sleeping moves it too.
type stopped struct{ now time.Time }

func (c *stopped) Now() time.Time { return c.now }

func (c *stopped) Sleep(ctx context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return ctx.Err()
}

// keep stores a certificate of host that is valid from start for lifetime.
func keep(t *testing.T, directory, host string, start time.Time, lifetime time.Duration) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{host}, NotBefore: start, NotAfter: start.Add(lifetime)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := store(directory, [][]byte{der}, key); err != nil {
		t.Fatal(err)
	}
}

// duck is a DuckDNS that answers with answer and keeps the queries.
func duck(t *testing.T, answer *string, queries *[]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*queries = append(*queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(*answer))
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// noACME answers every request like a Let's Encrypt that is down.
func noACME(t *testing.T, asked *int) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*asked++
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// Verifies: NFR-SEC-008 (ADR 0191: the certificate is renewed when a third of its own lifetime is left, however long
// that is, and the address at DuckDNS is set at the start and once a day)
func TestRenewalFollowsTheLifetime(t *testing.T) {
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, lifetime := range []time.Duration{90 * day, 64 * day, 45 * day, 6 * day} {
		clk := &stopped{now: start}
		answer, queries, asked := "OK", []string{}, 0
		dir := t.TempDir()
		keep(t, dir, "my-motif.duckdns.org", start, lifetime)
		m := New(Options{
			Host: "my-motif.duckdns.org", DuckDNSName: "my-motif", Address: "192.168.1.20", Directory: dir,
			Token: func() (string, error) { return "secret", nil }, Logger: slog.New(slog.DiscardHandler), Clock: clk,
			DuckDNSURL: duck(t, &answer, &queries), ACMEURL: noACME(t, &asked),
		})
		for asked == 0 && clk.now.Before(start.Add(lifetime)) {
			_ = clk.Sleep(t.Context(), m.step(t.Context()))
		}
		// The failed attempt has moved the clock by the first retry.
		if got, want := clk.now.Sub(start), lifetime-lifetime/3+firstRetry; got != want {
			t.Errorf("%s: asked for a new certificate after %s, want %s", lifetime, got, want)
		}
		if days := int(clk.now.Sub(start) / day); len(queries) < days || len(queries) > days+1 {
			t.Errorf("%s: the address was set %d times in %d days", lifetime, len(queries), days)
		}
		if queries[0] != "domains=my-motif&ip=192.168.1.20&token=secret" {
			t.Errorf("query %q", queries[0])
		}
		if m.Certificate("My-Motif.duckdns.org") == nil {
			t.Errorf("%s: the old certificate is gone after a failed renewal", lifetime)
		}
	}
}

// Verifies: NFR-SEC-004 (a failure names its reason and never the DuckDNS token, in the log and in the file that the
// command reads; attempts get rarer, and the next success forgets the reason)
func TestFailureNamesTheReasonNotTheToken(t *testing.T) {
	const token = "00000000-1111-2222-3333-444444444444"
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	answer, queries := "KO", []string{}
	var log bytes.Buffer
	dir := t.TempDir()
	keep(t, dir, "my-motif.duckdns.org", start, 90*day)
	options := Options{
		Host: "my-motif.duckdns.org", DuckDNSName: "my-motif", Address: "192.168.1.20", Directory: dir,
		Token: func() (string, error) { return token, nil }, Logger: slog.New(slog.NewTextHandler(&log, nil)),
		Clock: &stopped{now: start}, DuckDNSURL: duck(t, &answer, &queries),
	}
	m := New(options)
	var waits []time.Duration
	for range 7 {
		waits = append(waits, m.step(t.Context()))
	}
	for i, want := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 6 * time.Hour, 6 * time.Hour} {
		if waits[i] != want {
			t.Errorf("wait %d = %s, want %s", i, waits[i], want)
		}
	}
	if got := Status(dir, options.Host); got.Certificate == nil || !got.Checked || !strings.Contains(got.Problem, "the name or its token is wrong") {
		t.Errorf("status %+v", got)
	}

	// Nobody listens there: the error of net/http holds the whole address.
	m.dns.url = "http://127.0.0.1:1/update"
	m.step(t.Context())
	problem := Status(dir, options.Host).Problem
	if !strings.Contains(problem, "DuckDNS does not answer") {
		t.Errorf("problem %q", problem)
	}
	if strings.Contains(problem+log.String(), token) {
		t.Errorf("the token is in the problem or the log:\n%s\n%s", problem, log.String())
	}

	answer, m.dns.url = "OK", options.DuckDNSURL
	m.step(t.Context())
	if got := Status(dir, options.Host); !got.Checked || got.Problem != "" {
		t.Errorf("status %+v after a success", got)
	}
	answer = "KO"
	m.addressSet = time.Time{}
	if wait := m.step(t.Context()); wait != firstRetry {
		t.Errorf("wait %s after a success and a failure, want %s", wait, firstRetry)
	}
	New(options)
	if got := Status(dir, options.Host); got.Checked || got.Problem != "" {
		t.Errorf("status %+v of an earlier run", got)
	}
}

// Verifies: NFR-SEC-008 (ADR 0191: an own domain without its CNAME record says what is missing, and Let's Encrypt,
// which counts failed attempts, is not asked)
func TestMissingRecordOfAnOwnDomain(t *testing.T) {
	for host, want := range map[string]string{
		"music.example.org":    "_acme-challenge.music.example.org is missing: it must be a CNAME to my-motif.duckdns.org",
		"my-motif.duckdns.org": "did not appear in the DNS of DuckDNS",
	} {
		m := New(Options{
			Host: host, DuckDNSName: "my-motif", Directory: t.TempDir(), Logger: slog.New(slog.DiscardHandler), Clock: &stopped{},
			LookupTXT: func(context.Context, string) ([]string, error) {
				return []string{"of an earlier attempt"}, errors.New("no such host")
			},
		})
		if err := m.visible(t.Context(), "text"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", host, err, want)
		}
	}
}

// Verifies: NFR-SEC-008 (ADR 0191: Let's Encrypt says how long to wait when motif asked too often, and motif does)
func TestWaitsAsLongAsLetsEncryptSays(t *testing.T) {
	limited := authorityError(&acme.Error{
		StatusCode: http.StatusTooManyRequests, ProblemType: "urn:ietf:params:acme:error:rateLimited",
		Header: http.Header{"Retry-After": {"90000"}},
	})
	if got := retryAfter(limited); got != 25*time.Hour {
		t.Errorf("wait %s, want 25h", got)
	}
	if got := retryAfter(errors.New("something else")); got != 0 {
		t.Errorf("wait %s for another error, want 0", got)
	}
	if got := retryRequest(1, nil, &http.Response{StatusCode: http.StatusTooManyRequests}); got >= 0 {
		t.Errorf("a refused request is repeated after %s", got)
	}
}

// Verifies: NFR-SEC-008 (ADR 0191: only the public name gets the public certificate; a stored one of an earlier name
// or a broken file counts as none, and the key is readable by the server only)
func TestStoredCertificate(t *testing.T) {
	dir := t.TempDir()
	keep(t, dir, "my-motif.duckdns.org", time.Now(), 90*day)
	manager := func(host string) *Manager {
		return New(Options{Host: host, DuckDNSName: "my-motif", Directory: dir, Logger: slog.New(slog.DiscardHandler)})
	}
	m := manager("my-motif.duckdns.org")
	for name, want := range map[string]bool{"my-motif.duckdns.org": true, "MY-motif.duckdns.org.": true, "": false, "motif.local": false, "x.my-motif.duckdns.org": false} {
		if got := m.Certificate(name) != nil; got != want {
			t.Errorf("certificate for %q: %v, want %v", name, got, want)
		}
	}
	if manager("other.duckdns.org").Certificate("other.duckdns.org") != nil {
		t.Error("the certificate of an earlier name is presented")
	}
	path := filepath.Join(dir, certificateFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	if err := os.WriteFile(path, []byte("cut off"), 0o600); err != nil {
		t.Fatal(err)
	}
	if manager("my-motif.duckdns.org").Certificate("my-motif.duckdns.org") != nil {
		t.Error("a broken file gives a certificate")
	}
	var none *Manager
	if none.Host() != "" || none.Certificate("") != nil {
		t.Error("a server without a public name has one")
	}
}
