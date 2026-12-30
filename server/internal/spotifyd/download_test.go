package spotifyd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

const day = 24 * time.Hour

// wallClock is a clock whose Sleep passes the time at once.
type wallClock struct {
	mu  sync.Mutex
	now time.Time
	// set corrects the clock during the next Sleep.
	set time.Duration
}

func (c *wallClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *wallClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now, c.set = c.now.Add(d+c.set), 0
	return ctx.Err()
}

// shiftedClock is the real clock, which a test can put forward.
type shiftedClock struct {
	clock.Real
	shift  atomic.Int64
	sleeps atomic.Int32 // begun
}

func (c *shiftedClock) Now() time.Time { return time.Now().Add(time.Duration(c.shift.Load())) }

func (c *shiftedClock) Sleep(ctx context.Context, d time.Duration) error {
	c.sleeps.Add(1)
	return c.Real.Sleep(ctx, d)
}

// request is one the fake Spotify got.
type request struct {
	at   time.Time
	host string
	text string // the whole request
}

// depot is Spotify's server and a downloader that reaches it under its real
// name. Its Downloader has no goroutine: pass moves the time.
type depot struct {
	t         *testing.T
	dir       string
	clk       *wallClock
	logs      *syncBuffer
	d         *Downloader
	transport *http.Transport

	mu       sync.Mutex
	answer   http.HandlerFunc
	requests []request
}

// certificate makes one for a host, signed by itself.
func certificate(t *testing.T, host string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func newDepot(t *testing.T) *depot {
	t.Helper()
	s := &depot{t: t, dir: filepath.Join(t.TempDir(), "soloist"), logs: &syncBuffer{}, clk: &wallClock{now: time.Now().UTC().Truncate(time.Second)}}
	s.serve(archiveOf(t, soloistScript(1, s.clk.now, "exit 1")))
	cert, pool := certificate(t, soloistHost)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, request{s.clk.Now(), r.Host, fmt.Sprint(r.Method, r.URL, r.Header)})
		answer := s.answer
		s.mu.Unlock()
		answer(w, r)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelDebug)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s.transport = archiveTransport()
	s.transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	s.transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	s.open()
	return s
}

// open starts the downloader, as after a restart of the service.
func (s *depot) open() { s.d = s.opened(s.clk) }

func (s *depot) opened(clk clock.Clock) *Downloader {
	s.t.Helper()
	d, err := openDownloader(s.dir, slog.New(slog.NewTextHandler(s.logs, nil)), clk, s.transport)
	if err != nil {
		s.t.Fatal(err)
	}
	return d
}

func (s *depot) answerWith(h http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = h
}

// serve offers an archive. Asked again for the same one, the server answers
// 304 every other time and otherwise 200 with the same ETag, as Spotify's does.
func (s *depot) serve(archive []byte) {
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(archive))
	s.answerWith(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Last-Modified", "Fri, 25 Dec 2026 18:25:11 GMT")
		if r.Header.Get("If-None-Match") == etag && len(s.asked())%2 == 0 {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
		_, _ = w.Write(archive)
	})
}

func (s *depot) offer(n int, built time.Time) {
	s.t.Helper()
	s.serve(archiveOf(s.t, soloistScript(n, built, "exit 1")))
}

func (s *depot) asked() []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// pass lets the downloader work for a time, at least once.
func (s *depot) pass(d time.Duration) {
	s.t.Helper()
	end := s.clk.Now().Add(d)
	for {
		s.d.step(s.t.Context())
		if !s.clk.Now().Before(end) {
			return
		}
		s.d.pause(s.t.Context())
	}
}

// want checks what the downloader says: the state and the build 2.1.<n>.
func (s *depot) want(when string, state spotify.SoloistState, n int) Build {
	s.t.Helper()
	got, b, _ := s.d.Current()
	version := ""
	if n > 0 {
		version = fmt.Sprintf("2.1.%d", n)
	}
	if got != state || b.Version != version {
		s.t.Fatalf("%s: %s %q, want %s %q\n%s", when, got, b.Version, state, version, s.logs)
	}
	return b
}

// folders are the builds on the disk.
func (s *depot) folders() int {
	s.t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		s.t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			s.t.Errorf("%s is left", e.Name())
		}
		if e.IsDir() {
			n++
		}
	}
	return n
}

// soloistScript is a Soloist that says its version and otherwise does what
// the shell command says.
func soloistScript(n int, built time.Time, otherwise string) tarEntry {
	return file(soloistProgram, fmt.Sprintf(`#!/bin/sh
if [ "$1" = --version ]; then echo "soloist 2.1.%d build %d (20261225) (gf827bc67b2) (linux/x86_64)"; exit 0; fi
%s
`, n, built.Unix(), otherwise))
}

type tarEntry struct {
	tar.Header
	content string
}

func file(name, content string) tarEntry {
	return tarEntry{tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o777, Size: int64(len(content))}, content}
}

func archiveOf(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, e := range entries {
		if err := w.WriteHeader(&e.Header); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The first download waits for the key. A build is then left alone until
// fewer than 30 days are left, from when motif asks once a day.
//
// Verifies: FR-AUDIO-004
func TestFirstDownloadAndDailyLook(t *testing.T) {
	t.Parallel()
	s := newDepot(t)
	built := s.clk.Now().Add(-2 * day)
	s.serve(archiveOf(t, file("CHANGELOG.md", "changes"), file("NEW.txt", "not ours"), soloistScript(1, built, "exit 1")))
	s.pass(2 * day)
	s.want("without a key", spotify.SoloistNone, 0)
	if n := len(s.asked()); n != 0 {
		t.Fatalf("%d requests without a key", n)
	}
	s.d.setKey(true)
	s.want("with a key", spotify.SoloistDownloading, 0)
	s.pass(0)
	b := s.want("after the download", spotify.SoloistReady, 1)
	if !b.ExpiresAt.Equal(built.Add(90 * day)) {
		t.Errorf("expires at %s", b.ExpiresAt)
	}
	names := map[string]os.FileMode{}
	entries, _ := os.ReadDir(filepath.Dir(b.Path))
	for _, e := range entries {
		fi, _ := e.Info()
		names[e.Name()] = fi.Mode()
	}
	if len(names) != 2 || names["soloist"] != 0o500 || names["CHANGELOG.md"] != 0o400 {
		t.Errorf("files %v", names)
	}
	for _, text := range []string{"sha256=", "etag=", "last_modified=", "version=2.1.1"} {
		if !strings.Contains(s.logs.String(), text) {
			t.Errorf("no %s in the log", text)
		}
	}
	if r := s.asked()[0]; r.host != soloistHost || strings.Contains(r.text, "If-None-Match") || s.transport.Proxy != nil {
		t.Errorf("first request %+v", r)
	}

	// It is there after a restart, too, and no request comes too early.
	s.open()
	s.want("after a restart", spotify.SoloistReady, 1)
	s.d.setKey(true)
	s.pass(55 * day)
	if n := len(s.asked()); n != 1 {
		t.Fatalf("%d requests with more than 30 days left", n-1)
	}
	s.pass(6 * day)
	asked := s.asked()[1:]
	if len(asked) < 3 || len(asked) > 7 || !strings.Contains(asked[0].text, "If-None-Match") {
		t.Errorf("requests in the last 30 days: %+v", asked)
	}
	s.want("with nothing new", spotify.SoloistReady, 1)
	if n := strings.Count(s.logs.String(), "soloist downloaded"); n != 1 {
		t.Errorf("downloaded %d times", n)
	}

	// A key that is deleted ends the looking; the build stays.
	s.d.setKey(false)
	n := len(s.asked())
	s.pass(3 * day)
	s.want("without the key", spotify.SoloistReady, 1)
	if len(s.asked()) != n {
		t.Error("requests after the key was deleted")
	}
}

// Nothing of a bad answer is installed, and a build that works stays.
//
// Verifies: FR-AUDIO-004, FR-OPS-002
func TestRefusedDownloads(t *testing.T) {
	t.Parallel()
	good := func(t *testing.T, s *depot) []byte {
		return archiveOf(t, soloistScript(2, s.clk.Now(), "exit 1"))
	}
	entry := func(e tar.Header) func(*testing.T, *depot) {
		return func(t *testing.T, s *depot) {
			s.serve(archiveOf(t, soloistScript(2, s.clk.Now(), "exit 1"), tarEntry{Header: e}))
		}
	}
	program := func(content string) func(*testing.T, *depot) {
		return func(t *testing.T, s *depot) { s.serve(archiveOf(t, file(soloistProgram, content))) }
	}
	otherCertificate := func(host string, trusted bool) func(*testing.T, *depot) {
		return func(t *testing.T, s *depot) {
			cert, pool := certificate(t, host)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(good(t, s)) }))
			srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
			srv.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelDebug)
			srv.StartTLS()
			t.Cleanup(srv.Close)
			s.transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
			if trusted {
				s.transport.TLSClientConfig.RootCAs = pool
			}
		}
	}
	redirect := func(to string) func(*testing.T, *depot) {
		return func(t *testing.T, s *depot) {
			archive := good(t, s)
			s.answerWith(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/elsewhere" {
					http.Redirect(w, r, to+"/elsewhere", http.StatusFound)
					return
				}
				_, _ = w.Write(archive)
			})
		}
	}
	for name, c := range map[string]struct {
		prepare func(*testing.T, *depot)
		reason  string
	}{
		"another host":        {redirect("https://example.com"), "only https://" + soloistHost},
		"no HTTPS":            {redirect("http://" + soloistHost), "only https://" + soloistHost},
		"unknown certificate": {otherCertificate(soloistHost, false), "certificate"},
		"another's certificate": {
			otherCertificate("example.com", true), "certificate",
		},
		"server error": {func(_ *testing.T, s *depot) {
			s.answerWith(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
		}, "status 403"},
		"too large": {func(t *testing.T, s *depot) { s.d.maxArchive = 100; s.serve(good(t, s)) }, "too large"},
		"too large without a length": {func(t *testing.T, s *depot) {
			s.d.maxArchive = 100
			archive := good(t, s)
			s.answerWith(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(archive[:50])
				_ = http.NewResponseController(w).Flush()
				_, _ = w.Write(archive[50:])
			})
		}, "too large"},
		"too large unpacked": {func(t *testing.T, s *depot) {
			s.d.maxUnpacked = 1 << 20
			s.serve(archiveOf(t, soloistScript(2, s.clk.Now(), "exit 1"), file("NEW.txt", strings.Repeat("0", 1<<20))))
		}, "too large"},
		"connection lost": {func(t *testing.T, s *depot) {
			archive := good(t, s)
			s.answerWith(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
				_, _ = w.Write(archive[:len(archive)-20])
			})
		}, "unexpected EOF"},
		"truncated": {func(t *testing.T, s *depot) { a := good(t, s); s.serve(a[:len(a)-4]) }, "unexpected EOF"},
		"damaged":   {func(t *testing.T, s *depot) { a := good(t, s); a[len(a)-6] ^= 1; s.serve(a) }, "checksum"},
		"a link":    {entry(tar.Header{Name: "CHANGELOG.md", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}), "unexpected entry"},
		"a hard link": {
			entry(tar.Header{Name: "CHANGELOG.md", Typeflag: tar.TypeLink, Linkname: "soloist"}), "unexpected entry",
		},
		"a path":        {entry(tar.Header{Name: "../CHANGELOG.md", Typeflag: tar.TypeReg}), "unexpected entry"},
		"a device":      {entry(tar.Header{Name: "CHANGELOG.md", Typeflag: tar.TypeChar}), "unexpected entry"},
		"a second one":  {entry(tar.Header{Name: soloistProgram, Typeflag: tar.TypeReg}), "file exists"},
		"no program":    {func(t *testing.T, s *depot) { s.serve(archiveOf(t, file("CHANGELOG.md", "x"))) }, "no program"},
		"does not run":  {program("\x7fELF of another machine"), "does not say its version"},
		"no version":    {program("#!/bin/sh\necho soloist\n"), "does not say its version"},
		"ends in error": {program("#!/bin/sh\necho 'soloist 2.1.2 build 1798221707 (20261225)'\nexit 1\n"), "does not say its version"},
		"expired":       {func(_ *testing.T, s *depot) { s.offer(2, s.clk.Now().Add(-90*day)) }, "has expired"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newDepot(t)
			c.prepare(t, s)
			s.d.setKey(true)
			s.pass(0)
			s.want("without a build", spotify.SoloistError, 0)
			if n := s.folders(); n != 0 {
				t.Errorf("%d folders left", n)
			}
			if !strings.Contains(s.logs.String(), c.reason) {
				t.Errorf("the log does not say %q: %s", c.reason, s.logs)
			}
			for _, r := range s.asked() {
				if r.host != soloistHost {
					t.Errorf("asked %s", r.host)
				}
			}

			// The same with a build that works.
			s = newDepot(t)
			s.offer(1, s.clk.Now().Add(-61*day))
			s.d.setKey(true)
			s.pass(0)
			b := s.want("first build", spotify.SoloistReady, 1)
			c.prepare(t, s)
			s.pass(2 * day)
			if got := s.want("after the bad one", spotify.SoloistReady, 1); got != b || s.folders() != 1 {
				t.Errorf("build %+v, was %+v; %d folders", got, b, s.folders())
			}
		})
	}
}

// Verifies: FR-OPS-002
func TestDownloadRetries(t *testing.T) {
	t.Parallel()
	s := newDepot(t)
	s.answerWith(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	s.d.setKey(true)
	s.pass(day)
	var waits []time.Duration
	asked := s.asked()
	for i := range asked[1:] {
		waits = append(waits, asked[i+1].at.Sub(asked[i].at))
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, 64 * time.Minute, 128 * time.Minute, 256 * time.Minute, maxRetry}
	if len(waits) < len(want) || !slices.Equal(waits[:len(want)], want) {
		t.Errorf("waits %v", waits)
	}
	// The administrator enters the key again: at once.
	s.offer(1, s.clk.Now())
	s.d.setKey(true)
	s.pass(0)
	s.want("after the key", spotify.SoloistReady, 1)
}

// A new build waits for silence, but not beyond the last day of the old one.
//
// Verifies: FR-AUDIO-004
func TestRenewalWaitsForSilence(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		music time.Duration // from the 61st day on
		want  func(left time.Duration) bool
	}{
		"silence":              {0, func(left time.Duration) bool { return left > 28*day }},
		"music for three days": {3 * day, func(left time.Duration) bool { return left > 27*day && left <= 28*day }},
		"music without an end": {90 * day, func(left time.Duration) bool { return left <= day && left > day-time.Hour }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newDepot(t)
			built := s.clk.Now()
			s.offer(1, built)
			s.d.setKey(true)
			s.pass(59 * day)
			first := s.want("first build", spotify.SoloistReady, 1)
			s.d.observe(false, []string{first.Path})
			s.offer(2, built.Add(50*day))
			s.d.observe(c.music > 0, nil)
			from := s.clk.Now()
			for {
				if c.music > 0 && s.clk.Now().Sub(from) >= c.music {
					s.d.observe(false, nil)
				}
				if _, b, _ := s.d.Current(); b.Version == "2.1.2" {
					break
				}
				if s.clk.Now().After(first.ExpiresAt) {
					t.Fatal("no new build")
				}
				s.pass(time.Hour)
			}
			if left := first.ExpiresAt.Sub(s.clk.Now()); !c.want(left) {
				t.Errorf("switched with %s left", left)
			}
			if !exists(first.Path) || s.folders() != 2 {
				t.Error("the previous build is not kept")
			}
			// An older build is not taken, whatever Spotify offers.
			s.offer(3, built.Add(40*day))
			s.d.observe(false, nil)
			s.pass(first.ExpiresAt.Add(45 * day).Sub(s.clk.Now()))
			s.want("with an older build", spotify.SoloistReady, 2)
		})
	}
}

// A change of account or a reconnect leaves the receiver unused for a moment,
// which a waiting build does not take.
//
// Verifies: FR-AUDIO-004
func TestRenewalWaitsForAQuietMinute(t *testing.T) {
	t.Parallel()
	s := newDepot(t)
	built := s.clk.Now()
	s.d.setKey(true)
	s.pass(59 * day)
	first := s.want("first build", spotify.SoloistReady, 1)
	s.d.observe(true, []string{first.Path})
	s.offer(2, built.Add(50*day))
	s.pass(3 * day)
	if s.d.builds.Pending.Dir == "" {
		t.Fatal("no build waits")
	}
	for range 20 {
		s.d.observe(false, nil)
		s.d.step(t.Context())
		_ = s.clk.Sleep(t.Context(), 5*time.Second)
		s.d.step(t.Context())
		s.want("another account takes over", spotify.SoloistReady, 1)
		s.d.observe(true, nil)
		s.pass(time.Hour)
		s.want("music again", spotify.SoloistReady, 1)
	}
	s.d.observe(false, nil)
	free := s.clk.Now()
	s.pass(quietTime)
	s.want("quiet", spotify.SoloistReady, 2)
	if took := s.clk.Now().Sub(free); took != quietTime {
		t.Errorf("switched after %s, want %s", took, quietTime)
	}
}

// A new build that starts no receiver makes way for the old one, once. It is
// tried again only when the old one has expired.
//
// Verifies: FR-AUDIO-004, FR-OPS-002
func TestBackToPreviousBuild(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(*Downloader, Build){
		"exits at once": func(d *Downloader, b Build) {
			for range maxFailures {
				d.reportFailure(b)
			}
		},
		"calls itself expired": func(d *Downloader, b Build) { d.reportEnded(b) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newDepot(t)
			start := s.clk.Now()
			s.offer(1, start.Add(-61*day))
			s.d.setKey(true)
			s.pass(0)
			first := s.want("first build", spotify.SoloistReady, 1)
			s.d.observe(false, []string{first.Path})
			fail(s.d, Build{Path: "of another build"})
			s.offer(2, start)
			s.pass(2 * day)
			second := s.want("new build", spotify.SoloistReady, 2)
			fail(s.d, second)
			s.pass(0)
			s.want("after the failures", spotify.SoloistReady, 1)
			// The old one may fail as often as it likes: it has worked before.
			for range 5 * maxFailures {
				s.d.reportFailure(first)
			}
			asked := len(s.asked())
			s.pass(10 * day)
			s.open()
			s.d.setKey(true)
			s.pass(10 * day)
			s.want("later", spotify.SoloistReady, 1)
			for _, r := range s.asked()[asked:] {
				if !strings.Contains(r.text, "If-None-Match") {
					t.Error("the bad build is downloaded again")
				}
			}
			// The old one has expired: rather the bad one than none.
			s.pass(9 * day)
			s.want("the last resort", spotify.SoloistReady, 2)
			fail(s.d, second)
			s.pass(day)
			if _, b, _ := s.d.Current(); b.Version != "2.1.2" {
				t.Error("back to an expired build")
			}
			// Any newer build ends that.
			s.offer(3, start.Add(day))
			s.pass(2 * day)
			s.want("a newer build", spotify.SoloistReady, 3)
		})
	}
}

// Soloist is replaced at once when it has expired, also when it says so
// itself, and at the start.
//
// Verifies: FR-AUDIO-004
func TestExpiredBuild(t *testing.T) {
	t.Parallel()
	s := newDepot(t)
	start := s.clk.Now()
	s.offer(1, start)
	s.d.setKey(true)
	s.pass(0)
	first := s.want("first build", spotify.SoloistReady, 1)
	s.d.observe(true, []string{first.Path})
	s.answerWith(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	s.d.reportEnded(first)
	s.want("exit code 10", spotify.SoloistExpired, 1)
	s.pass(0)
	if len(s.asked()) != 2 {
		t.Error("no look at once")
	}
	s.want("no new one", spotify.SoloistExpired, 1)
	s.offer(2, start.Add(time.Minute))
	s.pass(time.Minute)
	s.want("new build", spotify.SoloistReady, 2)

	// Months without power.
	s.clk.now = s.clk.now.Add(100 * day)
	s.open()
	s.want("at the start", spotify.SoloistExpired, 2)
	s.offer(3, s.clk.now)
	s.d.setKey(true)
	s.want("with the key", spotify.SoloistExpired, 2)
	s.pass(0)
	s.want("after the start", spotify.SoloistReady, 3)
}

// What a stopped download left goes away, and a damaged build is replaced.
//
// Verifies: FR-OPS-002
func TestInterruptedDownload(t *testing.T) {
	t.Parallel()
	s := newDepot(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.answerWith(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_ = http.NewResponseController(w).Flush()
		state, _, _ := s.d.Current()
		if entries, _ := os.ReadDir(s.dir); state != spotify.SoloistDownloading || len(entries) == 0 {
			t.Errorf("state %s, %d entries during the download", state, len(entries))
		}
		s.d.setKey(false)
		<-r.Context().Done()
	})
	s.d.setKey(true)
	s.pass(0) // ends because the key goes
	s.want("a deleted key", spotify.SoloistNone, 0)
	if s.folders() != 0 {
		t.Error("the stopped download is left")
	}
	s.answerWith(func(_ http.ResponseWriter, r *http.Request) { cancel(); <-r.Context().Done() })
	s.d.setKey(true)
	s.d.run(ctx) // ends with the service
	if s.folders() != 0 {
		t.Error("the download of a stopped service is left")
	}

	// A loss of power leaves more.
	for _, name := range []string{".new-1", "2.1.0-abc"} {
		if err := os.MkdirAll(filepath.Join(s.dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.dir, name, "soloist"), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.offer(1, s.clk.Now().Add(-61*day))
	s.open()
	if s.folders() != 0 {
		t.Error("the interrupted download is left")
	}
	s.d.setKey(true)
	s.pass(0)
	s.offer(2, s.clk.Now())
	s.pass(2 * day)
	second := s.want("two builds", spotify.SoloistReady, 2)
	if err := os.Chmod(second.Path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(second.Path, 10); err != nil {
		t.Fatal(err)
	}
	s.open()
	s.d.setKey(true)
	s.pass(0)
	s.want("a damaged build", spotify.SoloistReady, 1)
	s.pass(day)
	s.want("a day later", spotify.SoloistReady, 2)
	if err := os.WriteFile(filepath.Join(s.dir, stateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.open()
	s.d.setKey(true)
	s.pass(0)
	s.want("a damaged state file", spotify.SoloistReady, 2)
}

// The clock of a Pi can be wrong until it has a network. That throws no build
// away, and motif looks again at once when the clock is right.
//
// Verifies: FR-OPS-002
func TestWrongClock(t *testing.T) {
	t.Parallel()
	for name, off := range map[string]time.Duration{"years behind": -20 * 365 * day, "a year ahead": 365 * day} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newDepot(t)
			s.offer(1, s.clk.Now().Add(-day))
			s.d.setKey(true)
			s.pass(0)
			first := s.want("a build", spotify.SoloistReady, 1)
			offered := s.answer
			s.answerWith(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })

			s.clk.now = s.clk.now.Add(off)
			s.open()
			s.d.setKey(true)
			if off > 0 {
				s.want("a wrong clock", spotify.SoloistExpired, 1)
				s.d.reportEnded(first)
			}
			s.pass(3 * time.Hour)
			s.answerWith(offered)
			s.clk.set = -off
			s.d.pause(t.Context())
			s.pass(tick)
			if got := s.want("the right clock", spotify.SoloistReady, 1); got != first || !exists(first.Path) {
				t.Errorf("build %+v, was %+v", got, first)
			}
		})
	}

	// Without a build, too, the wait of up to 6 hours ends.
	s := newDepot(t)
	offered := s.answer
	s.answerWith(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	s.d.setKey(true)
	s.pass(day)
	s.answerWith(offered)
	s.clk.set = 30 * day
	s.d.pause(t.Context())
	s.pass(0)
	s.want("after the clock was set", spotify.SoloistReady, 1)
}

// The whole service: the key starts the download, the receivers run the build,
// a new one waits for the song to end, and one that fails makes way again.
//
// Verifies: FR-AUDIO-004
func TestServiceDownloadsSoloist(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	s := newDepot(t)
	s.dir = filepath.Join(root, "data", "soloist")
	run := "exec " + filepath.Join(root, "soloist") + ` "$@"`
	now := time.Now()
	s.serve(archiveOf(t, soloistScript(1, now.Add(-63*day), "echo 'client expires in 5 days'\n"+run)))
	clk := &shiftedClock{}
	loader := s.opened(clk)
	w := newWorld(t, root, func(c *Config) { c.Binary, c.clk = loader, clk })
	kitchen := wanted("Kitchen")
	w.want(kitchen)
	w.must(w.client.PutKey(t.Context(), testKey))
	runs := func(version string) {
		t.Helper()
		w.await("receiver with "+version, func(s spotify.Snapshot) bool {
			return s.Soloist.State == spotify.SoloistReady && s.Soloist.Version == version && allRun(1)(s)
		})
	}
	runs("2.1.1")
	if !strings.Contains(w.logs.String(), "expires at another time") {
		t.Error("no warning about the days Soloist counts")
	}
	look := func() {
		loader.mu.Lock()
		defer loader.mu.Unlock()
		loader.lookNow()
	}

	w.signIn(kitchen.ID, true)
	w.phone(kitchen.ID, sending(map[string]any{"type": "device_changed", "is_active": true},
		map[string]any{"type": "playback_changed", "status": "playing"})...)
	w.awaitReceiver(kitchen.ID, "music", func(r spotify.Receiver) bool { return r.Status == spotify.StatusPlaying })
	s.serve(archiveOf(t, soloistScript(2, now.Add(-62*day), run)))
	look()
	pending := func() bool { loader.mu.Lock(); defer loader.mu.Unlock(); return loader.builds.Pending.Dir != "" }
	eventually(t, "second build", pending)
	runs("2.1.1")
	// later lets time pass and the loader work.
	later := func(d time.Duration) {
		clk.shift.Add(int64(d))
		before := clk.sleeps.Load()
		loader.poke()
		eventually(t, "work of the loader", func() bool { return clk.sleeps.Load() > before })
	}
	w.phone(kitchen.ID, sending(map[string]any{"type": "playback_changed", "status": "idle"})...)
	w.awaitReceiver(kitchen.ID, "silence", func(r spotify.Receiver) bool { return r.Active && r.Status == spotify.StatusIdle })
	for range 12 {
		later(5 * time.Minute)
	}
	runs("2.1.1") // chosen and idle for an hour
	w.phone(kitchen.ID, sending(map[string]any{"type": "device_changed", "is_active": false})...)
	w.awaitReceiver(kitchen.ID, "nobody", func(r spotify.Receiver) bool { return !r.Active })
	later(5 * time.Second)
	runs("2.1.1")
	later(quietTime)
	runs("2.1.2")
	w.awaitReceiver(kitchen.ID, "kept sign-in", func(r spotify.Receiver) bool { return r.LoggedIn })

	// The third one cannot start.
	s.serve(archiveOf(t, soloistScript(3, now, "exit 1")))
	look()
	eventually(t, "third build", func() bool { return strings.Contains(s.logs.String(), "the new build starts no receiver") })
	runs("2.1.2")

	w.must(w.client.DeleteKey(t.Context()))
	w.await("no key", func(s spotify.Snapshot) bool { return !s.Soloist.KeySet && s.Soloist.State == spotify.SoloistReady })
	for _, r := range s.asked() {
		if holdsKey(r.text) {
			t.Error("the key is in a request")
		}
	}
	if holdsKey(s.logs.String()) {
		t.Error("the key is in the downloader's log")
	}
}
