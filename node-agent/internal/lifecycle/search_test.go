package lifecycle

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/discovery"
)

// urlAPI is the fake API at one address.
type urlAPI struct {
	*fakeAPI
	url  string
	beat func(url string, at time.Time) error
	log  *[]string // the address of every heartbeat
}

func (a urlAPI) Heartbeat(ctx context.Context, credential string) (controlclient.HeartbeatResult, error) {
	n, err := a.record(ctx, "heartbeat", credential)
	if err != nil {
		return controlclient.HeartbeatResult{}, err
	}
	*a.log = append(*a.log, a.url)
	if err := a.beat(a.url, a.clock.Now()); err != nil {
		return controlclient.HeartbeatResult{}, err
	}
	return beatOK(n)
}

func announced(addr, api string) discovery.Entry {
	return discovery.Entry{
		Instance: "motif at " + addr, Host: "motif.local", Port: 8443, Addrs: []netip.Addr{netip.MustParseAddr(addr)},
		Text: map[string]string{"path": discovery.TXTPath, "api": api},
	}
}

// searchHarness runs an adopted node against servers that answer as beat
// says; every browse finds seen. It returns the start of each browse and
// the address of each heartbeat.
func searchHarness(t *testing.T, calls int, seen []discovery.Entry, beat func(url string, at time.Time) error) (h *harness, browses *[]time.Duration, urls *[]string) {
	t.Helper()
	h = newHarness(t, adoptedState())
	h.api.maxCalls = calls
	browses, urls = &[]time.Duration{}, &[]string{}
	h.l.newAPI = func(o controlclient.Options) (API, error) {
		if o.PinnedFingerprint != pinFP {
			t.Errorf("a client for %s pins %q, want the node's server key", o.BaseURL, o.PinnedFingerprint)
		}
		return urlAPI{fakeAPI: h.api, url: o.BaseURL, beat: beat, log: urls}, nil
	}
	h.l.browse = func(_ context.Context, window time.Duration) ([]discovery.Entry, error) {
		*browses = append(*browses, h.clock.Now().Sub(t0))
		h.clock.Advance(window)
		return seen, nil
	}
	if err := h.l.Run(h.ctx); err != nil {
		t.Fatalf("Run = %v, want nil when ctx ends", err)
	}
	return h, browses, urls
}

var (
	errNoRoute  = errors.New("dial tcp: connect: no route to host")
	errOtherKey = errors.New("tls: the server key is not the pinned one")
)

// Verifies: FR-DISC-006, FR-DISC-004 (FEAT-156: a paired node whose server
// answers no more finds it at its new address, among other servers, by the
// pinned key; it saves the address and stays paired without a new code)
func TestRunFindsServerAtNewAddress(t *testing.T) {
	const moved, stranger = "https://192.168.1.20:8443", "https://192.168.1.9:8443"
	beat := func(url string, at time.Time) error {
		switch {
		case url == moved, url == serverURL && at.Equal(t0):
			return nil
		case url == stranger:
			return errOtherKey
		}
		return errNoRoute
	}
	seen := []discovery.Entry{announced("192.168.1.9", "1"), announced("192.168.1.8", "2"), announced("192.168.1.20", "1")}
	before := adoptedState()
	h, browses, urls := searchHarness(t, 20, seen, beat)

	if len(*browses) != 1 || (*browses)[0] < 30*time.Second || (*browses)[0] > 40*time.Second {
		t.Errorf("browses at %v, want one 30 to 40 s after the last answer", *browses)
	}
	first := slices.Index(*urls, stranger)
	if first < 0 || slices.Contains(*urls, "https://192.168.1.8:8443") {
		t.Fatalf("heartbeats went to %v, want both compatible servers tried and no other", *urls)
	}
	for _, u := range (*urls)[first+1:] {
		if u != moved {
			t.Errorf("heartbeats after the search went to %v, want only %s", (*urls)[first:], moved)
			break
		}
	}
	got := h.saved(t)
	if got.ServerURL != moved || !got.Paired || got.Credential != before.Credential || got.ServerFingerprint != before.ServerFingerprint || got.NeedsSetup {
		t.Errorf("saved state = %+v", got)
	}
	if n := h.api.count("register") + h.api.count("code") + h.api.count("issue"); n != 0 {
		t.Errorf("%d pairing calls, want none", n)
	}
}

// Verifies: FR-DISC-006, NFR-DISC-005 (FEAT-156: while no server is found the
// node keeps calling the saved address and searches once a minute; a short
// loss starts no search)
func TestRunKeepsAddressWhileServerIsAway(t *testing.T) {
	const back = 200 * time.Second
	h, browses, urls := searchHarness(t, 40, []discovery.Entry{announced("192.168.1.9", "1")}, func(url string, at time.Time) error {
		switch since := at.Sub(t0); {
		case url != serverURL:
			return errOtherKey
		case since == 0, since >= back:
			return nil
		}
		return errNoRoute
	})
	if len(*browses) != 3 {
		t.Fatalf("browses at %v, want 3 in the 200 s outage", *browses)
	}
	for i := 1; i < len(*browses); i++ {
		if gap := (*browses)[i] - (*browses)[i-1]; gap < time.Minute {
			t.Errorf("browses %v apart, want at least a minute", gap)
		}
	}
	if got := h.saved(t); got.ServerURL != serverURL || !got.Paired {
		t.Errorf("saved state = %+v", got)
	}
	if last := (*urls)[len(*urls)-1]; last != serverURL {
		t.Errorf("last heartbeat went to %s", last)
	}

	_, browses, _ = searchHarness(t, 12, nil, func(_ string, at time.Time) error {
		if s := at.Sub(t0); s > 0 && s < 25*time.Second {
			return errNoRoute
		}
		return nil
	})
	if len(*browses) != 0 {
		t.Errorf("a short loss started searches at %v", *browses)
	}
}
