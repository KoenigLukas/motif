package discovery

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// Verifies: FR-DISC-006 (the announcement goes out on the LAN interface only)
func TestDefaultInterface(t *testing.T) {
	const (
		header = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"
		docker = "docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
		eth0   = "eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"
		wlan0  = "wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n"
	)
	for name, tc := range map[string]struct{ table, want string }{
		"one default route":            {header + docker + eth0, "eth0"},
		"the lowest metric wins":       {header + wlan0 + eth0, "eth0"},
		"a tie keeps the first":        {header + strings.ReplaceAll(eth0, "eth0", "end0") + eth0, "end0"},
		"half of a VPN is no default":  {header + "tun0\t00000000\t0101080A\t0003\t0\t0\t0\t00000080\t0\t0\t0\n" + wlan0, "wlan0"},
		"a route that is down":         {header + strings.ReplaceAll(eth0, "\t0003\t", "\t0002\t") + wlan0, "wlan0"},
		"an unreachable default":       {header + "*\t00000000\t00000000\t0201\t0\t0\t0\t00000000\t0\t0\t0\n" + wlan0, "wlan0"},
		"no default route":             {header + docker, ""},
		"an empty table":               {"", ""},
		"malformed lines are left out": {header + "eth1\t00000000\n" + "eth2\t00000000\t0\tzz\t0\t0\t0\t00000000\n" + "eth3\t00000000\t0\t0003\t0\t0\tx\t00000000\n" + eth0, "eth0"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := defaultInterface(strings.NewReader(tc.table))
			if got != tc.want || (tc.want == "") != errors.Is(err, ErrNoDefaultRoute) {
				t.Errorf("defaultInterface() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// Verifies: FR-DISC-006 (one IPv4 address is announced, never an IPv6 one)
func TestPickIPv4(t *testing.T) {
	for name, tc := range map[string]struct {
		addrs []string
		want  string
	}{
		"IPv6 is passed over":            {[]string{"fe80::1/64", "192.168.1.20/24", "2001:db8::1/64"}, "192.168.1.20"},
		"the primary address":            {[]string{"192.168.1.20/24", "192.168.1.21/24"}, "192.168.1.20"},
		"self-assigned only as the last": {[]string{"169.254.3.4/16", "192.168.1.20/24"}, "192.168.1.20"},
		"self-assigned alone":            {[]string{"169.254.3.4/16"}, "169.254.3.4"},
		"no IPv4":                        {[]string{"fe80::1/64"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var addrs []net.Addr
			for _, s := range tc.addrs {
				ip, n, err := net.ParseCIDR(s)
				if err != nil {
					t.Fatal(err)
				}
				addrs = append(addrs, &net.IPNet{IP: ip, Mask: n.Mask})
			}
			got, ok := pickIPv4(addrs)
			if ok != (tc.want != "") || (ok && got != netip.MustParseAddr(tc.want)) {
				t.Errorf("pickIPv4() = %v, %v; want %q", got, ok, tc.want)
			}
		})
	}
}
