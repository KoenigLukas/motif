package discovery

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// Link is the interface and the IPv4 address of an announcement.
type Link struct {
	Interface string
	Addr      netip.Addr
}

// routeFile is the kernel's IPv4 routing table of this network namespace.
const routeFile = "/proc/net/route"

// Route flags (linux/route.h).
const (
	routeUp     = 0x1
	routeReject = 0x200
)

// ErrNoDefaultRoute means that no interface leads to the LAN (yet).
var ErrNoDefaultRoute = errors.New("no IPv4 default route")

// CurrentLink returns the named interface, or the one of the IPv4 default
// route when name is empty, with its IPv4 address.
func CurrentLink(name string) (Link, error) {
	if name == "" {
		f, err := os.Open(routeFile)
		if err != nil {
			return Link{}, err
		}
		defer func() { _ = f.Close() }()
		if name, err = defaultInterface(f); err != nil {
			return Link{}, err
		}
	}
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return Link{}, fmt.Errorf("interface %s: %w", name, err)
	}
	if ifi.Flags&net.FlagUp == 0 {
		return Link{}, fmt.Errorf("interface %s is down", name)
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return Link{}, fmt.Errorf("interface %s: %w", name, err)
	}
	addr, ok := pickIPv4(addrs)
	if !ok {
		return Link{}, fmt.Errorf("interface %s has no IPv4 address", name)
	}
	return Link{Interface: name, Addr: addr}, nil
}

// defaultInterface returns the interface of the usable default route with the
// lowest metric in a table of the form of /proc/net/route.
func defaultInterface(table io.Reader) (string, error) {
	best, bestMetric := "", uint64(0)
	sc := bufio.NewScanner(table)
	for sc.Scan() {
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&routeUp == 0 || flags&routeReject != 0 {
			continue
		}
		metric, err := strconv.ParseUint(f[6], 10, 32)
		if err != nil {
			continue
		}
		if best == "" || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if best == "" {
		return "", ErrNoDefaultRoute
	}
	return best, nil
}

// pickIPv4 returns the first IPv4 address, which is the interface's primary
// one, and a self-assigned address (169.254.0.0/16) only when it has no other.
func pickIPv4(addrs []net.Addr) (netip.Addr, bool) {
	var fallback netip.Addr
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil {
			continue
		}
		ip, _ := netip.AddrFromSlice(n.IP.To4())
		if !ip.IsLinkLocalUnicast() {
			return ip, true
		}
		if !fallback.IsValid() {
			fallback = ip
		}
	}
	return fallback, fallback.IsValid()
}
