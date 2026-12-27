// Command dnssdwatch prints the servers announced on the local network
// (FR-DISC-006, FR-DISC-008), for the install test: for the Client API one line
// "+ <instance> <port> <addresses>" when one is announced and one line
// "- <instance>" when it says goodbye, for the App API "+app <instance> <port>
// <TXT, sorted>" and "-app <instance>". It runs until it is stopped.
//
// It does not use dnssd.LookupType: that one also reads the records of a probe,
// the question whether a name is still free that a server asks about a second
// before it announces itself. A server stopped in that second was never
// announced and rightly says no goodbye (BUG-102).
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/brutella/dnssd"
	"github.com/miekg/dns"

	"github.com/KoenigLukas/motif/server/internal/discovery"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	r, err := dnssd.NewResponder() // without a service it only listens
	if err != nil {
		fmt.Fprintln(os.Stderr, "dnssdwatch:", err)
		os.Exit(1)
	}
	w := watch{out: os.Stdout, announced: map[string]bool{}}
	r.Debug(ctx, func(req *dnssd.Request) { w.read(req.Raw()) })
}

// watch knows which instances are announced.
type watch struct {
	out       io.Writer
	announced map[string]bool
}

// services maps the watched service types to the mark of their lines.
var services = map[string]string{discovery.ServiceType: "", discovery.AppServiceType: "app"}

// read prints what a message changes. Only a response announces or withdraws.
func (w *watch) read(m *dns.Msg) {
	if !m.Response {
		return
	}
	for _, rr := range m.Answer {
		ptr, ok := rr.(*dns.PTR)
		if !ok {
			continue
		}
		for typ, mark := range services {
			suffix := "." + typ + ".local."
			if "."+ptr.Hdr.Name != suffix {
				continue
			}
			name := strings.ReplaceAll(strings.TrimSuffix(ptr.Ptr, suffix), `\`, "")
			switch {
			case ptr.Hdr.Ttl == 0 && w.announced[ptr.Ptr]:
				delete(w.announced, ptr.Ptr)
				_, _ = fmt.Fprintln(w.out, "-"+mark, name)
			case ptr.Hdr.Ttl > 0 && !w.announced[ptr.Ptr]:
				w.announced[ptr.Ptr] = true
				port, ips := location(m, ptr.Ptr)
				if typ == discovery.AppServiceType {
					_, _ = fmt.Fprintln(w.out, "+"+mark, name, port, txtStrings(m, ptr.Ptr))
				} else {
					_, _ = fmt.Fprintln(w.out, "+"+mark, name, port, ips)
				}
			}
		}
	}
}

// txtStrings returns the sorted TXT strings that m gives for instance.
func txtStrings(m *dns.Msg, instance string) (txt []string) {
	for _, rr := range append(append([]dns.RR{}, m.Answer...), m.Extra...) {
		if rr, ok := rr.(*dns.TXT); ok && rr.Hdr.Name == instance {
			txt = append(txt, rr.Txt...)
		}
	}
	slices.Sort(txt)
	return txt
}

// location returns the port and the addresses that m gives for instance.
func location(m *dns.Msg, instance string) (port uint16, ips []net.IP) {
	for _, rr := range append(append([]dns.RR{}, m.Answer...), m.Extra...) {
		switch rr := rr.(type) {
		case *dns.SRV:
			if rr.Hdr.Name == instance {
				port = rr.Port
			}
		case *dns.A:
			ips = append(ips, rr.A)
		case *dns.AAAA:
			ips = append(ips, rr.AAAA)
		}
	}
	return port, ips
}
