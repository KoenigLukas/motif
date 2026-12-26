package discovery

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/brutella/dnssd"
)

// seen browses for the test's instance until ctx ends and sends each entry
// found. Other announcers on the network are ignored by name.
func seen(ctx context.Context, instance string) (<-chan dnssd.BrowseEntry, <-chan error) {
	found := make(chan dnssd.BrowseEntry, 16)
	errc := make(chan error, 1)
	go func() {
		errc <- dnssd.LookupType(ctx, ServiceType+".local.",
			func(e dnssd.BrowseEntry) {
				if e.Name == instance {
					found <- e
				}
			},
			func(dnssd.BrowseEntry) {})
	}()
	return found, errc
}

// A browser on the same host finds the announcement with its port while the
// announcer runs, and finds nothing once Stop has returned. On one link it
// finds exactly the link's IPv4 address and the host motif.local. The test skips
// where the host has no working multicast.
//
// Verifies: FR-DISC-006 (announced while running, withdrawn on shutdown)
func TestAnnouncedAndWithdrawn(t *testing.T) {
	t.Run("every interface", func(t *testing.T) { announceAndBrowse(t, Options{}) })
	t.Run("one link", func(t *testing.T) {
		link, err := CurrentLink("")
		if err != nil {
			t.Skipf("no link: %v", err)
		}
		announceAndBrowse(t, Options{Host: HostName, Link: link})
	})
}

func announceAndBrowse(t *testing.T, o Options) {
	instance := fmt.Sprintf("motif test %d", time.Now().UnixNano())
	o.Port, o.InstanceName = 9443, instance
	a := New(o)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	found, errc := seen(ctx, instance)
	select {
	case err := <-errc:
		t.Skipf("no multicast browsing here: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-found:
		if e.Port != 9443 || e.Type != ServiceType {
			t.Errorf("entry = port %d type %q", e.Port, e.Type)
		}
		if o.Link != (Link{}) {
			checkOneAddress(t, o.Link, e, found)
		}
	case <-time.After(8 * time.Second):
		a.Stop()
		t.Skip("announcement not seen: no multicast loop on this host")
	}
	a.Stop()

	// A new browser asks again; nobody may answer for the instance.
	after, errc2 := seen(ctx, instance)
	select {
	case e := <-after:
		t.Errorf("instance %q still answers after Stop (port %d)", e.Name, e.Port)
	case err := <-errc2:
		t.Errorf("second browse failed: %v", err)
	case <-time.After(3 * time.Second):
	}
}

// checkOneAddress expects one entry, first, on the interface of link with its
// address; the second announcement, a second later, may add nothing.
func checkOneAddress(t *testing.T, link Link, first dnssd.BrowseEntry, more <-chan dnssd.BrowseEntry) {
	t.Helper()
	if first.Host+"."+first.Domain != "motif.local" || first.IfaceName != link.Interface {
		t.Errorf("host %s.%s on %s, want motif.local on %s", first.Host, first.Domain, first.IfaceName, link.Interface)
	}
	if len(first.IPs) != 1 || first.IPs[0].String() != link.Addr.String() {
		t.Errorf("addresses = %v, want only %s", first.IPs, link.Addr)
	}
	select {
	case e := <-more:
		t.Errorf("a second entry: %v on %s", e.IPs, e.IfaceName)
	case <-time.After(1500 * time.Millisecond):
	}
}
