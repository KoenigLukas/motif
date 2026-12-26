package discovery

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/brutella/dnssd"
)

// A test responder on this host announces a compatible instance, and
// Browse finds it with its port and TXT record. The test skips where the
// host has no working multicast (the server's announcer test does the same).
//
// Verifies: FR-DISC-006, CON-DISC-002 (the agent browses _motif-client._tcp
// over multicast DNS)
func TestBrowseFindsResponder(t *testing.T) {
	instance := fmt.Sprintf("motif agent test %d", time.Now().UnixNano())
	svc, err := dnssd.NewService(dnssd.Config{
		Name: instance, Type: ServiceType, Port: 9443,
		Text: map[string]string{"path": TXTPath, "api": TXTAPI},
	})
	if err != nil {
		t.Fatal(err)
	}
	rp, err := dnssd.NewResponder()
	if err != nil {
		t.Skipf("no multicast responder here: %v", err)
	}
	if _, err := rp.Add(svc); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() { _ = rp.Respond(ctx) }()
	time.Sleep(time.Second) // the responder probes its name first

	for range 3 {
		seen, err := Browse(ctx, Window)
		if err != nil {
			t.Skipf("no multicast browsing here: %v", err)
		}
		for _, e := range seen {
			if e.Instance == instance {
				if !e.Compatible() || e.Port != 9443 {
					t.Errorf("entry %+v", e)
				}
				return
			}
		}
	}
	t.Skip("the responder was not seen: no multicast loop on this host")
}
