// Package discovery finds the central server on the LAN by DNS-SD over
// multicast DNS (ADR 0022, ADR 0042, FR-DISC-006, CON-DISC-002): it browses
// for _motif-client._tcp and keeps the instances whose TXT record names the
// Client API this agent speaks. Node setup uses a server only when exactly
// one compatible instance answers.
package discovery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/brutella/dnssd"
)

// ServiceType is the DNS-SD service type of the Client API (ADR 0022).
const ServiceType = "_motif-client._tcp"

// The TXT values of a compatible server (ADR 0022): the Client API's base
// path and major version.
const (
	TXTPath = "/client/v1"
	TXTAPI  = "1"
)

// Entry is one announced instance as a browse saw it.
type Entry struct {
	// Instance is the DNS-SD instance name, for example "motif on host".
	Instance string
	// Host is the target host name without the trailing dot.
	Host string
	Port int
	// Addrs are the instance's addresses, the best first (order).
	Addrs []netip.Addr
	// Text is the TXT record.
	Text map[string]string
}

// Compatible reports whether the entry announces the Client API this
// agent speaks.
func (e Entry) Compatible() bool {
	return e.Text["path"] == TXTPath && e.Text["api"] == TXTAPI && e.Port > 0 && e.Port <= 65535
}

// URL is the server address setup saves: https with the first address
// (Browse puts the best first), else the host name, and the port. An
// address keeps the node independent of mDNS name resolution later. An IPv6
// link-local address needs a zone, which a URL cannot carry here, so the host
// name stands in for it.
func (e Entry) URL() string {
	host := e.Host
	if len(e.Addrs) > 0 && (host == "" || !e.Addrs[0].Is6() || !e.Addrs[0].IsLinkLocalUnicast()) {
		host = e.Addrs[0].String()
	}
	return "https://" + net.JoinHostPort(host, strconv.Itoa(e.Port))
}

// Browser browses for window and returns every instance seen and not
// withdrawn in that time.
type Browser func(ctx context.Context, window time.Duration) ([]Entry, error)

// Browse is the Browser on the host's multicast interfaces.
func Browse(ctx context.Context, window time.Duration) ([]Entry, error) {
	bctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	seen := map[seenKey]Entry{}
	key := func(e dnssd.BrowseEntry) seenKey { return seenKey{e.Name, e.IfaceName} }
	err := dnssd.LookupType(bctx, ServiceType+".local.",
		func(e dnssd.BrowseEntry) {
			// The library reports an instance once, with what it knew then. A
			// server that is just probing its name has sent no TXT record yet:
			// the next round sees it whole.
			if len(e.Text) == 0 {
				return
			}
			en := Entry{Instance: e.Name, Host: strings.TrimSuffix(e.Host, "."), Port: e.Port, Text: e.Text}
			for _, ip := range e.IPs {
				if a, ok := netip.AddrFromSlice(ip); ok {
					en.Addrs = append(en.Addrs, a.Unmap())
				}
			}
			seen[key(e)] = en
		},
		func(e dnssd.BrowseEntry) { delete(seen, key(e)) })
	if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return nil, fmt.Errorf("browse %s: %w", ServiceType, err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return merge(seen, localNets), nil
}

// seenKey is one instance as one interface heard it.
type seenKey struct{ instance, iface string }

// merge keeps one entry per instance name (an instance answers on every
// interface), with the addresses of all, ordered by name. nets gives the
// networks of the interface an answer came in on. The result does not
// depend on the order of seen. The addresses are those of an instance's first
// answer per interface: dnssd reports none that arrive in a later packet.
func merge(seen map[seenKey]Entry, nets func(iface string) []netip.Prefix) []Entry {
	keys := slices.SortedFunc(maps.Keys(seen), func(a, b seenKey) int {
		return cmp.Or(strings.Compare(a.instance, b.instance), strings.Compare(a.iface, b.iface))
	})
	var out []Entry
	near := map[netip.Addr]bool{} // of the instance being merged
	finish := func() {
		if len(out) > 0 {
			order(out[len(out)-1].Addrs, near)
		}
		clear(near)
	}
	for _, k := range keys {
		e := seen[k]
		if len(out) == 0 || out[len(out)-1].Instance != e.Instance {
			finish()
			first := e
			first.Addrs = nil
			out = append(out, first)
		}
		local := nets(k.iface)
		last := &out[len(out)-1]
		for _, a := range e.Addrs {
			if slices.ContainsFunc(local, func(p netip.Prefix) bool { return p.Contains(a) }) {
				near[a] = true
			}
			if !slices.Contains(last.Addrs, a) {
				last.Addrs = append(last.Addrs, a)
			}
		}
	}
	finish()
	return out
}

// order sorts the addresses of an instance, the best first: link-local
// addresses last (every interface has that network, and a URL cannot say
// which one is meant), before them the addresses inside a network of an
// interface that heard them (near), and then numerically, IPv4 before
// IPv6. So a server's container bridges lose against its LAN address.
func order(addrs []netip.Addr, near map[netip.Addr]bool) {
	rank := func(a netip.Addr) int {
		switch {
		case a.IsLinkLocalUnicast():
			return 2
		case near[a]:
			return 0
		}
		return 1
	}
	slices.SortFunc(addrs, func(a, b netip.Addr) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.Compare(b))
	})
}

// localNets returns the networks of the named interface, or of every
// interface when the name is unknown.
func localNets(iface string) []netip.Prefix {
	var addrs []net.Addr
	i, err := net.InterfaceByName(iface)
	if err == nil {
		addrs, err = i.Addrs()
	}
	if err != nil {
		// Without the interfaces' networks the order is still deterministic.
		addrs, _ = net.InterfaceAddrs()
	}
	var out []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

// Timing of Find: each round browses for Window, and a new round starts
// Every after the start of the last (ADR 0022: at least every 30 s).
const (
	Window = 5 * time.Second
	Every  = 10 * time.Second
)

// Result is what Find settled on: the one compatible server, or, when
// several answered, all instances seen in that round.
type Result struct {
	Server Entry
	// Several is set when more than one compatible instance answered; it
	// lists every instance of that round, compatible or not.
	Several []Entry
}

// Find browses in rounds until exactly one compatible instance or several
// answer, or ctx ends. waiting is called after each round that found no
// compatible instance, with the instances seen (incompatible ones); a
// failed browse counts as such a round and is passed as err.
func Find(ctx context.Context, browse Browser, after func(time.Duration) <-chan time.Time,
	now func() time.Time, waiting func(seen []Entry, err error)) (Result, error) {
	for {
		start := now()
		seen, err := browse(ctx, Window)
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		var ok []Entry
		for _, e := range seen {
			if e.Compatible() {
				ok = append(ok, e)
			}
		}
		switch {
		case err == nil && len(ok) == 1:
			return Result{Server: ok[0]}, nil
		case err == nil && len(ok) > 1:
			return Result{Several: seen}, nil
		}
		waiting(seen, err)
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-after(max(start.Add(Every).Sub(now()), 0)):
		}
	}
}
