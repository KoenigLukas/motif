//go:build integration

package publiccert

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Pebble is the test server of Let's Encrypt: the same protocol, with a DNS of
// its own that the test fills. Both are pinned by tag and digest.
const (
	pebbleImage = "ghcr.io/letsencrypt/pebble:2.10.3@sha256:0c81f05db371f436c97fb894bd6d2ab8fc9c8e2ce40f8bef8a8e15941bcd75ef"
	dnsImage    = "ghcr.io/letsencrypt/pebble-challtestsrv:2.10.3@sha256:0152c8cb506e2ecba2900ed47d23932e27e3e6575a7d2c8ef93c7719ee3dea4c"
)

// pebble is a running Pebble with its DNS.
type pebble struct {
	t           *testing.T
	directory   string // address of the ACME directory
	manage, dns string // addresses of the DNS: its control and its answers
}

func startPebble(t *testing.T) *pebble {
	t.Helper()
	ctx := t.Context()
	nw, err := network.New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	testcontainers.CleanupNetwork(t, nw)
	run := func(image, alias string, answers *wait.HTTPStrategy, options ...testcontainers.ContainerCustomizer) *testcontainers.DockerContainer {
		t.Helper()
		// Docker accepts connections at the port before the program listens, so
		// only an answer of any kind says that it is there.
		answers.WithStatusCodeMatcher(func(int) bool { return true }).WithStartupTimeout(time.Minute)
		options = append(options, network.WithNetwork([]string{alias}, nw),
			testcontainers.WithWaitStrategy(answers))
		c, err := testcontainers.Run(ctx, image, options...)
		testcontainers.CleanupContainer(t, c)
		if err != nil {
			t.Fatalf("start %s: %v", image, err)
		}
		return c
	}
	dns := run(dnsImage, "dns", wait.ForHTTP("/").WithPort("8055/tcp"),
		testcontainers.WithExposedPorts("8055/tcp", "8053/tcp"),
		testcontainers.WithCmd("-defaultIPv6", "", "-defaultIPv4", "127.0.0.1", "-http01", "", "-https01", "", "-tlsalpn01", "", "-doh", ""))
	acme := run(pebbleImage, "pebble", wait.ForHTTP("/dir").WithPort("14000/tcp").WithTLS(true).WithAllowInsecure(true),
		testcontainers.WithExposedPorts("14000/tcp"),
		testcontainers.WithEnv(map[string]string{"PEBBLE_VA_NOSLEEP": "1"}),
		testcontainers.WithCmd("-config", "test/config/pebble-config.json", "-dnsserver", "dns:8053"))
	address := func(c *testcontainers.DockerContainer, port string) string {
		t.Helper()
		a, err := c.PortEndpoint(ctx, port, "")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	return &pebble{t: t, directory: "https://" + address(acme, "14000/tcp") + "/dir", manage: "http://" + address(dns, "8055/tcp"), dns: address(dns, "8053/tcp")}
}

func (p *pebble) record(kind string, body map[string]string) error {
	data, _ := json.Marshal(body)
	resp, err := http.Post(p.manage+"/"+kind, "application/json", strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", kind, resp.StatusCode)
	}
	return nil
}

// duckDNS stands for DuckDNS and puts the text into Pebble's DNS, as DuckDNS
// does: at the name and at everything below it.
func (p *pebble) duckDNS() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("token") != "right" {
			_, _ = w.Write([]byte("KO"))
			return
		}
		if q.Has("txt") {
			for _, host := range []string{q.Get("domains") + ".duckdns.org.", "_acme-challenge." + q.Get("domains") + ".duckdns.org."} {
				err := p.record("clear-txt", map[string]string{"host": host})
				if err == nil && q.Get("clear") != "true" {
					err = p.record("set-txt", map[string]string{"host": host, "value": q.Get("txt")})
				}
				if err != nil {
					p.t.Errorf("DNS of Pebble: %v", err)
				}
			}
		}
		_, _ = w.Write([]byte("OK"))
	}))
}

// quick waits no longer than needed; time itself stays real.
type quick struct{}

func (quick) Now() time.Time { return time.Now() }

func (quick) Sleep(ctx context.Context, _ time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Millisecond):
		return nil
	}
}

// Verifies: NFR-SEC-008 (ADR 0191: a certificate for the DuckDNS name, and for an own domain that refers to it, comes
// from the real protocol of Let's Encrypt, and so does its renewal; a second start finds it and asks for none)
func TestCertificateFromPebble(t *testing.T) {
	p := startPebble(t)
	duck := p.duckDNS()
	defer duck.Close()
	if err := p.record("set-cname", map[string]string{"host": "_acme-challenge.music.example.org.", "target": "my-motif.duckdns.org."}); err != nil {
		t.Fatal(err)
	}
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", p.dns)
	}}
	for _, host := range []string{"my-motif.duckdns.org", "music.example.org"} {
		options := Options{
			Host: host, DuckDNSName: "my-motif", Address: "192.168.1.20", Directory: t.TempDir(),
			Token:  func() (string, error) { return "right", nil },
			Logger: slog.New(slog.DiscardHandler), Clock: quick{},
			ACMEURL: p.directory, DuckDNSURL: duck.URL, LookupTXT: resolver.LookupTXT,
			HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}, // #nosec G402 -- Pebble's own test certificate.
		}
		m := New(options)
		if err := m.update(t.Context()); err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		pair := m.Certificate(host)
		if pair == nil {
			t.Fatalf("%s: no certificate", host)
		}
		// The chain comes along: a client knows only the root.
		if err := pair.Leaf.CheckSignatureFrom(mustParse(t, pair.Certificate[1])); err != nil {
			t.Errorf("%s: the certificate is not signed by the next one: %v", host, err)
		}
		if wait := m.step(t.Context()); wait != checkEvery {
			t.Errorf("%s: next step in %s, want %s", host, wait, checkEvery)
		}

		// A renewal: the same account, a new certificate and key.
		if _, err := m.obtain(t.Context()); err != nil {
			t.Fatalf("%s: renewal: %v", host, err)
		}
		renewed := New(options).Certificate(host)
		if renewed == nil || renewed.Leaf.Equal(pair.Leaf) {
			t.Fatalf("%s: the renewal stored no new certificate", host)
		}

		options.ACMEURL = "http://127.0.0.1:1/none"
		again := New(options)
		if err := again.update(t.Context()); err != nil {
			t.Errorf("%s: second start: %v", host, err)
		}
		if got := again.Certificate(host); got == nil || !got.Leaf.Equal(renewed.Leaf) {
			t.Errorf("%s: the second start does not present the stored certificate", host)
		}
	}
}

func mustParse(t *testing.T, der []byte) *x509.Certificate {
	t.Helper()
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
