package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutella/dnssd"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/discovery"
	"github.com/KoenigLukas/motif/server/internal/keys"
)

// announcePair returns the browser certificate file of a new installation and
// what its server presents.
func announcePair(t *testing.T) (certPEM []byte, presented tls.Certificate) {
	t.Helper()
	dir := t.TempDir()
	if _, err := keys.Init(keys.InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, keys.BrowserCertFile)
	cfg := &config.Config{PublicOrigin: "https://motif.local", Keys: config.Keys{BrowserCertFile: certPath, BrowserKeyFile: filepath.Join(dir, keys.BrowserKeyFile)}}
	pair, err := keys.LoadBrowser(cfg)
	if err != nil {
		t.Fatal(err)
	}
	certs, err := keys.NewBrowserCertificates(cfg, pair, nil)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := certs.Current()
	if err != nil {
		t.Fatal(err)
	}
	if certPEM, err = os.ReadFile(certPath); err != nil {
		t.Fatal(err)
	}
	return certPEM, *leaf
}

// readinessServer answers readiness checks with *status until the test ends.
func readinessServer(t *testing.T, pair tls.Certificate, status *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != readinessPath {
			t.Errorf("request for %s", r.URL.Path)
		}
		w.WriteHeader(*status)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// Verifies: FR-DISC-006 (the announcer accepts the certificate that the home CA of the file signed, no other,
// and a file that a reinstall replaced needs no restart)
func TestAnnounceReadsTheCertificateAgain(t *testing.T) {
	oldPEM, _ := announcePair(t)
	newPEM, pair := announcePair(t)
	status := http.StatusOK
	srv := readinessServer(t, pair, &status)
	file := filepath.Join(t.TempDir(), "browser.crt")
	ready := readyWithCertificate(srv.Listener.Addr().String(), file)
	for _, step := range []struct {
		name    string
		content []byte // nil leaves the file as it is
		status  int
		want    string // "" is ready
	}{
		{"no file yet", nil, http.StatusOK, "does not exist"},
		{"the certificate before the reinstall", oldPEM, http.StatusOK, "other than the pinned"},
		{"the server's certificate", newPEM, http.StatusOK, ""},
		{"not ready", nil, http.StatusServiceUnavailable, "503"},
	} {
		if step.content != nil {
			if err := os.WriteFile(file, step.content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		status = step.status
		err := ready(t.Context())
		if (err == nil) != (step.want == "") || (err != nil && !strings.Contains(err.Error(), step.want)) {
			t.Errorf("%s: ready = %v, want %q", step.name, err, step.want)
		}
	}
}

// Verifies: FR-DISC-006 (wrong usage is refused before anything is opened)
func TestAnnounceExitStatus(t *testing.T) {
	valid := []string{"announce", "--server", "127.0.0.1:1", "--cert", "missing.crt", "--port", "9443"}
	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"no arguments":          {valid[:1], ExitUsage},
		"no port":               {valid[:5], ExitUsage},
		"a port out of range":   {append(valid[:6:6], "70000"), ExitUsage},
		"a server without port": {append(valid[:7:7], "--server", "127.0.0.1"), ExitUsage},
		"an origin not https":   {append(valid[:7:7], "--origin", "http://motif.local"), ExitUsage},
		"a name too long":       {append(valid[:7:7], "--name", strings.Repeat("x", 64)), ExitUsage},
		"an extra argument":     {append(valid[:7:7], "extra"), ExitUsage},
	} {
		t.Run(name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := Run(t.Context(), tc.args, Env{Stdout: &out, Stderr: &errOut}); code != tc.want {
				t.Errorf("exit %d, want %d; stderr: %s", code, tc.want, &errOut)
			}
		})
	}
}

// The command announces a ready server for real; a browser on the same host
// must see the goodbye once it is stopped. The test skips where the host has no
// default route or no working multicast.
//
// Verifies: FR-DISC-006 (a stopped announcer withdraws its announcement and exits 0)
func TestAnnounceWithdrawsWhenStopped(t *testing.T) {
	if _, err := discovery.CurrentLink(""); err != nil {
		t.Skipf("no link: %v", err)
	}
	certPEM, pair := announcePair(t)
	status := http.StatusOK
	srv := readinessServer(t, pair, &status)
	file := filepath.Join(t.TempDir(), "browser.crt")
	if err := os.WriteFile(file, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	instance := fmt.Sprintf("motif announce test %d", time.Now().UnixNano())

	browse, endBrowse := context.WithTimeout(t.Context(), 40*time.Second)
	defer endBrowse()
	added, removed, failed := make(chan int, 16), make(chan int, 16), make(chan error, 1)
	report := func(c chan int) func(dnssd.BrowseEntry) {
		return func(e dnssd.BrowseEntry) {
			if e.Name == instance {
				c <- e.Port
			}
		}
	}
	go func() {
		failed <- dnssd.LookupType(browse, discovery.ServiceType+".local.", report(added), report(removed))
	}()

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var out bytes.Buffer // read after the command has ended
	exit := make(chan int, 1)
	go func() {
		exit <- Run(ctx, []string{"announce", "--server", srv.Listener.Addr().String(), "--cert", file, "--port", "9443", "--name", instance}, Env{Stdout: &out, Stderr: &out})
	}()
	var skip string
	select {
	case port := <-added:
		if port != 9443 {
			t.Errorf("announced port %d, want 9443", port)
		}
	case err := <-failed:
		skip = fmt.Sprintf("no multicast browsing here: %v", err)
	case <-time.After(10 * time.Second):
		skip = "announcement not seen: no multicast loop on this host"
	}
	if skip == "" {
		// The browser hears the probes already; a goodbye needs the
		// announcement, about two seconds later.
		select {
		case <-removed:
			t.Error("withdrawn before the stop")
		case <-time.After(3 * time.Second):
		}
	}
	stop()
	if code := <-exit; code != ExitOK {
		t.Errorf("exit %d, want %d", code, ExitOK)
	}
	if skip != "" {
		t.Skip(skip)
	}
	select {
	case <-removed:
	case <-time.After(5 * time.Second):
		t.Errorf("no goodbye after the stop; log:\n%s", &out)
	}
}
