package discovery

import (
	"bytes"
	"log/slog"
	"maps"
	"strings"
	"testing"
)

// Verifies: NFR-SEC-002 (the configured origin is compared in the form
// browsers send)
func TestNormalizeOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://motif.local":        "https://motif.local",
		"HTTPS://motif.Local:443/":   "https://motif.local",
		"https://motif.local:8443":   "https://motif.local:8443",
		"https://[2001:DB8::1]:443":  "https://[2001:db8::1]",
		"https://192.168.1.10:8443/": "https://192.168.1.10:8443",
		"":                           "",
	} {
		if got := NormalizeOrigin(in); got != want {
			t.Errorf("NormalizeOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

// Verifies: FR-DISC-008 (the port of the public address, TXT with exactly path and origin)
func TestAppService(t *testing.T) {
	long := "https://" + strings.Repeat("a", 241) // "origin=" + 249 bytes = 256
	for name, tc := range map[string]struct {
		origin string
		port   int // 0: refused
		want   string
	}{
		"default port":         {"https://motif.local", 443, "https://motif.local"},
		"as a browser sends":   {"HTTPS://Motif.Local:443/", 443, "https://motif.local"},
		"own port":             {"https://192.168.1.20:8443", 8443, "https://192.168.1.20:8443"},
		"the longest origin":   {long[:len(long)-1], 443, long[:len(long)-1]},
		"too long for TXT":     {long, 0, ""},
		"not https":            {"http://motif.local", 0, ""},
		"with a path":          {"https://motif.local/app", 0, ""},
		"with user data":       {"https://a@motif.local", 0, ""},
		"with a query":         {"https://motif.local?a=b", 0, ""},
		"without a host":       {"https://:8443", 0, ""},
		"a port out of range":  {"https://motif.local:70000", 0, ""},
		"only the host's name": {"motif.local", 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			srv, err := AppService(Options{Port: 9443, InstanceName: "motif test", Origin: tc.origin})
			if tc.port == 0 {
				if err == nil {
					t.Errorf("announced %v", srv.Text)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"path": "/api/v1", "origin": tc.want}
			if srv.Type != "_motif-app._tcp" || srv.Port != tc.port || srv.Name != "motif test" || !maps.Equal(srv.Text, want) {
				t.Errorf("service = %q %q %d %v, want port %d and %v", srv.Name, srv.Type, srv.Port, srv.Text, tc.port, want)
			}
		})
	}
}

// Verifies: FR-DISC-008 (an origin that cannot be announced is logged and leaves the Client API announced)
func TestAppServiceRefusedKeepsClientAPI(t *testing.T) {
	var logs bytes.Buffer
	a := New(Options{Port: 9443, Origin: "https://" + strings.Repeat("a", 300), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	running := a.alive()
	a.Stop()
	if !strings.Contains(logs.String(), "App API not announced") {
		t.Errorf("no log line:\n%s", &logs)
	}
	if !running {
		t.Skipf("no multicast on this host:\n%s", &logs)
	}
	if got := logs.String(); !strings.Contains(got, "service=_motif-client._tcp") || strings.Contains(got, "service=_motif-app._tcp") {
		t.Errorf("announced services:\n%s", got)
	}
}
