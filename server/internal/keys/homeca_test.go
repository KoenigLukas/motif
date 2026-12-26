package keys

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
)

const day = 24 * time.Hour

// certificatesAt returns the certificates of the key folder dir for a server
// with the origin, at the time *now.
func certificatesAt(t *testing.T, dir, origin, mediaHost string, now *time.Time) *BrowserCertificates {
	t.Helper()
	cfg := cfgFor(t, dir)
	cfg.PublicOrigin, cfg.Audio.MediaHost = origin, mediaHost
	pair, err := LoadBrowser(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewBrowserCertificates(cfg, pair, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func currentLeaf(t *testing.T, b *BrowserCertificates) *x509.Certificate {
	t.Helper()
	c, err := b.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Certificate) != 2 || !bytes.Equal(c.Certificate[1], b.CA().Raw) {
		t.Errorf("the handshake presents %d certificates, want the leaf and the CA", len(c.Certificate))
	}
	return c.Leaf
}

// Verifies: NFR-SEC-008 (Trusted once: a device that trusts the CA accepts the server by name and by address, also
// after a renewal, after a restart and with a clock that is seven months off)
func TestServerCertificateChain(t *testing.T) {
	dir := initDir(t)
	now := fixedNow
	b := certificatesAt(t, dir, "https://192.168.1.10", "", &now)
	roots := x509.NewCertPool()
	roots.AddCert(b.CA())
	verify := func(leaf *x509.Certificate, at time.Time) {
		t.Helper()
		for _, name := range []string{"192.168.1.10", "motif.local", "localhost", "::1"} {
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name, CurrentTime: at}); err != nil {
				t.Errorf("%s at %s: %v", name, at.Format(time.DateOnly), err)
			}
		}
	}

	first := currentLeaf(t, b)
	if span := first.NotAfter.Sub(first.NotBefore); span != 820*day {
		t.Errorf("valid for %s, want 820 days", span)
	}
	for _, at := range []time.Duration{0, -210 * day, 364*day + 210*day} {
		verify(first, fixedNow.Add(at)) // the device's clock is off by up to seven months
	}

	for _, tc := range []struct {
		name  string
		clock time.Duration // of the server, since the CA was made
		same  bool          // as the first certificate
	}{
		{"a clock before the CA was made", -400 * day, true},
		{"the end of the first period", 365*day - time.Second, true},
		{"the second period", 365 * day, false},
		{"the last year of the CA", 19*365*day + day, false},
		{"back in the first period", day, true},
	} {
		now = fixedNow.Add(tc.clock)
		leaf := currentLeaf(t, b)
		if bytes.Equal(leaf.Raw, first.Raw) != tc.same || (leaf.SerialNumber.Cmp(first.SerialNumber) == 0) != tc.same {
			t.Errorf("%s: same certificate = %v, want %v", tc.name, !tc.same, tc.same)
		}
		if tc.clock >= 0 {
			verify(leaf, now)
		}
		if again := currentLeaf(t, certificatesAt(t, dir, "https://192.168.1.10", "", &now)); !bytes.Equal(again.Raw, leaf.Raw) {
			t.Errorf("%s: another certificate after a restart", tc.name)
		}
	}

	// Handshakes on both sides of a renewal at the same time (run with -race).
	var calls sync.Mutex
	b.now = func() time.Time {
		calls.Lock()
		defer calls.Unlock()
		now = now.Add(100 * day)
		return now
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := b.GetCertificate(nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

// Verifies: NFR-SEC-008 (Authority limited to the home: what a stolen CA key signs for elsewhere is refused)
func TestHomeCALimits(t *testing.T) {
	b := certificatesAt(t, initDir(t), "https://motif.local", "", &fixedNow)
	roots := x509.NewCertPool()
	roots.AddCert(b.CA())
	for name, permitted := range map[string]bool{
		"player.home.arpa": true, "10.1.2.3": true, "fd00::1": true, "169.254.7.7": true,
		"www.example.org": false, "local.example.org": false, "notlocal": false,
		"8.8.8.8": false, "172.32.0.1": false, "2001:db8::1": false,
	} {
		tmpl := &x509.Certificate{
			SerialNumber: b.CA().SerialNumber, NotBefore: fixedNow.Add(-day), NotAfter: fixedNow.Add(day),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		if ip := net.ParseIP(name); ip != nil {
			tmpl.IPAddresses = []net.IP{ip}
		} else {
			tmpl.DNSNames = []string{name}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, b.CA(), b.key.Public(), b.key)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		_, err = cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: name, CurrentTime: fixedNow})
		if (err == nil) != permitted {
			t.Errorf("a certificate for %s: %v, want permitted %v", name, err, permitted)
		}
		if permits(b.CA(), name) != permitted {
			t.Errorf("permits(%s) = %v", name, !permitted)
		}
	}
}

// Verifies: CON-SEC-001 (Certificate covers the server addresses, and follows them after a restart)
func TestServerCertificateNames(t *testing.T) {
	dir := initDir(t)
	for _, tc := range []struct {
		origin, media string
		names, ips    []string
		outside       string
	}{
		{"https://motif.local", "192.168.1.10", []string{"motif.local", "localhost"}, []string{"192.168.1.10", "127.0.0.1", "::1"}, ""},
		{"https://Music.Lan:8443", "music.lan", []string{"music.lan", "motif.local", "localhost"}, []string{"127.0.0.1", "::1"}, ""},
		{"https://192.168.1.10", "192.168.1.10", []string{"motif.local", "localhost"}, []string{"192.168.1.10", "127.0.0.1", "::1"}, ""},
		{"https://[fd00::5]", "192.168.1.10", []string{"motif.local", "localhost"}, []string{"fd00::5", "192.168.1.10", "127.0.0.1", "::1"}, ""},
		{"https://music.example.org", "203.0.113.9", []string{"motif.local", "localhost"}, []string{"127.0.0.1", "::1"}, "music.example.org"},
		{"https://bad..local", "", []string{"motif.local", "localhost"}, []string{"127.0.0.1", "::1"}, "bad..local"},
	} {
		b := certificatesAt(t, dir, tc.origin, tc.media, &fixedNow)
		leaf := currentLeaf(t, b)
		ips := make([]string, 0, len(leaf.IPAddresses))
		for _, ip := range leaf.IPAddresses {
			ips = append(ips, ip.String())
		}
		if !slices.Equal(leaf.DNSNames, tc.names) || !slices.Equal(ips, tc.ips) {
			t.Errorf("%s: names %v %v, want %v %v", tc.origin, leaf.DNSNames, ips, tc.names, tc.ips)
		}
		if got := b.OriginOutsideHome(&config.Config{PublicOrigin: tc.origin}); got != tc.outside {
			t.Errorf("%s: outside the home = %q, want %q", tc.origin, got, tc.outside)
		}
	}
}

// writePair writes a self-signed browser pair as versions before ADR 0149 made
// it, with the given organisation and unit.
func writePair(t *testing.T, dir, organization string, unit ...string) {
	t.Helper()
	cert, key, err := selfSigned(&x509.Certificate{
		Subject:  pkix.Name{CommonName: "motif", Organization: []string{organization}, OrganizationalUnit: unit},
		DNSNames: []string{"motif", "motif.local"}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, fixedNow, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, BrowserCertFile), string(cert))
	mustWrite(t, filepath.Join(dir, BrowserKeyFile), string(key))
}

// Verifies: CON-SEC-001 (a pair from elsewhere is served as it is, and is no authority to install)
func TestForeignPairIsServedUnchanged(t *testing.T) {
	dir := initDir(t)
	writePair(t, dir, "Example Hosting")
	b := certificatesAt(t, dir, "https://music.example.org", "", &fixedNow)
	c, err := b.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := ReadCertificate("", filepath.Join(dir, BrowserCertFile)); len(c.Certificate) != 1 || !bytes.Equal(c.Certificate[0], want.Raw) {
		t.Error("the foreign certificate was changed")
	}
	if b.CA() != nil || b.OriginOutsideHome(&config.Config{PublicOrigin: "https://music.example.org"}) != "" {
		t.Error("the foreign pair counts as a home CA")
	}
}

// Verifies: FR-OPS-002 (init replaces only motif's own old browser pair, once, survives an interruption and keeps
// every other secret), ADR 0149
func TestInitReplacesOnlyTheOldBrowserPair(t *testing.T) {
	browserFiles := []string{BrowserCertFile, BrowserKeyFile}
	for _, tc := range []struct {
		name     string
		prepare  func(t *testing.T, dir string)
		replaced bool
		dev      bool
	}{
		{name: "motif's own old pair", prepare: func(t *testing.T, dir string) { writePair(t, dir, "motif") }, replaced: true},
		{name: "a development pair stays marked", prepare: func(t *testing.T, dir string) {
			writePair(t, dir, "motif", DevelopmentOrganizationalUnit)
		}, replaced: true, dev: true},
		{name: "a pair from elsewhere", prepare: func(t *testing.T, dir string) { writePair(t, dir, "Example Hosting") }},
		{name: "an old certificate with a key from elsewhere", prepare: func(t *testing.T, dir string) {
			writePair(t, dir, "motif")
			moveFile(t, filepath.Join(dir, ControlKeyFile), filepath.Join(dir, BrowserKeyFile), true)
		}},
		{name: "a home CA", prepare: func(*testing.T, string) {}},
		{name: "a file that is no certificate", prepare: func(t *testing.T, dir string) {
			mustWrite(t, filepath.Join(dir, BrowserCertFile), "garbage")
		}},
		{name: "interrupted before the first rename", prepare: func(t *testing.T, dir string) {
			writePair(t, dir, "motif")
			mustWrite(t, filepath.Join(dir, BrowserKeyFile+newSuffix), "half a k")
		}, replaced: true},
		{name: "interrupted between the renames", prepare: func(t *testing.T, dir string) {
			// browser.crt.new and the new key of a home CA, and the old certificate.
			moveFile(t, filepath.Join(dir, BrowserCertFile), filepath.Join(dir, BrowserCertFile+newSuffix), false)
			moveFile(t, filepath.Join(dir, BrowserKeyFile), filepath.Join(dir, "kept"), false)
			writePair(t, dir, "motif")
			moveFile(t, filepath.Join(dir, "kept"), filepath.Join(dir, BrowserKeyFile), false)
		}, replaced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := initDir(t)
			tc.prepare(t, dir)
			before := readDir(t, dir)
			res, err := Init(InitOptions{Dir: dir, Hostname: "motif"})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Created) != 0 || (len(res.Replaced) == 2) != tc.replaced {
				t.Errorf("Init() = %+v, want replaced %v", res, tc.replaced)
			}
			after := readDir(t, dir)
			for name := range after {
				if want := !tc.replaced || !slices.Contains(browserFiles, name); want && after[name] != before[name] {
					t.Errorf("%s was changed", name)
				}
			}
			if !tc.replaced {
				return
			}
			if len(after) != 5 {
				t.Errorf("%d files left, want the five of an installation", len(after))
			}
			pair, err := LoadBrowser(cfgFor(t, dir))
			if err != nil {
				t.Fatal(err)
			}
			if !IsHomeCA(pair.Leaf) || IsDevelopmentCertificate(pair.Leaf) != tc.dev {
				t.Errorf("replaced by %v (CA %v)", pair.Leaf.Subject, pair.Leaf.IsCA)
			}
			if again, err := Init(InitOptions{Dir: dir}); err != nil || len(again.Replaced)+len(again.Created) != 0 {
				t.Errorf("second Init() = %+v, %v", again, err)
			}
		})
	}
}

// moveFile renames from to to, or copies it when keep is set.
func moveFile(t *testing.T, from, to string, keep bool) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, to, string(data))
	if !keep {
		mustRemove(t, from)
	}
}

func readDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(data)
	}
	return files
}
