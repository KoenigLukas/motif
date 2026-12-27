package discovery

import (
	"net"
	"net/netip"
	"testing"

	"github.com/brutella/dnssd"
)

// The service type, port and TXT record of the announcement.
//
// Verifies: FR-DISC-006
func TestServiceTypePortAndTXT(t *testing.T) {
	srv, err := Service(Options{Port: 9443, Origin: "https://motif.local", InstanceName: "motif test", Hostname: func() (string, error) { return "h", nil }})
	if err != nil {
		t.Fatal(err)
	}
	if srv.Type != "_motif-client._tcp" || srv.Port != 9443 || srv.Name != "motif test" {
		t.Errorf("service = %q %q %d", srv.Name, srv.Type, srv.Port)
	}
	want := map[string]string{"path": "/client/v1", "api": "1"}
	if len(srv.Text) != len(want) {
		t.Fatalf("TXT = %v, want exactly %v (no secrets)", srv.Text, want)
	}
	for k, v := range want {
		if srv.Text[k] != v {
			t.Errorf("TXT %s = %q, want %q", k, srv.Text[k], v)
		}
	}
}

// Verifies: FR-DISC-006 (one interface, its IPv4 address and the host name motif.local)
func TestServiceOnOneLink(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) == 0 {
		t.Skipf("no network interfaces: %v", err)
	}
	ifi := &ifaces[0]
	srv, err := Service(Options{
		Port: 9443, Host: HostName, Hostname: func() (string, error) { return "raspberrypi", nil },
		Link: Link{Interface: ifi.Name, Addr: netip.MustParseAddr("192.168.1.20")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if srv.Hostname() != "motif.local." || srv.Name != "motif raspberrypi" {
		t.Errorf("host %q, instance %q", srv.Hostname(), srv.Name)
	}
	if on := srv.Interfaces(); len(on) != 1 || on[0].Name != ifi.Name {
		t.Errorf("interfaces = %v, want only %s", on, ifi.Name)
	}
	if a := dnssd.A(srv, ifi); len(a) != 1 || a[0].A.String() != "192.168.1.20" {
		t.Errorf("A records = %v, want only 192.168.1.20", a)
	}
	if aaaa := dnssd.AAAA(srv, ifi); len(aaaa) != 0 {
		t.Errorf("AAAA records = %v, want none", aaaa)
	}
}
