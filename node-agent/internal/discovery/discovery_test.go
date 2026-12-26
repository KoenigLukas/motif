package discovery

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"testing"
	"time"
)

func compatible(name string, port int, addrs ...string) Entry {
	e := Entry{Instance: name, Host: name + ".local", Port: port, Text: map[string]string{"path": TXTPath, "api": TXTAPI}}
	for _, a := range addrs {
		e.Addrs = append(e.Addrs, netip.MustParseAddr(a))
	}
	return e
}

// Verifies: CON-DISC-002 (only an instance announcing path /client/v1 and
// api 1 is a server this agent can use; its URL takes the first address)
func TestCompatibleAndURL(t *testing.T) {
	e := compatible("motif", 8443, "192.168.0.10", "fd00::2")
	if !e.Compatible() || e.URL() != "https://192.168.0.10:8443" {
		t.Errorf("compatible %v, URL %s", e.Compatible(), e.URL())
	}
	if u := compatible("motif", 8443, "fd00::2").URL(); u != "https://[fd00::2]:8443" {
		t.Errorf("IPv6 URL %s", u)
	}
	if u := compatible("motif", 8443, "fe80::2").URL(); u != "https://motif.local:8443" {
		t.Errorf("URL of an instance with a link-local address only: %s", u)
	}
	if u := compatible("motif", 8443).URL(); u != "https://motif.local:8443" {
		t.Errorf("host URL %s", u)
	}
	for name, mutate := range map[string]func(*Entry){
		"api 2":       func(e *Entry) { e.Text["api"] = "2" },
		"other path":  func(e *Entry) { e.Text["path"] = "/x" },
		"no TXT":      func(e *Entry) { e.Text = nil },
		"no port":     func(e *Entry) { e.Port = 0 },
		"port beyond": func(e *Entry) { e.Port = 70000 },
	} {
		e := compatible("motif", 8443, "192.168.0.10")
		mutate(&e)
		if e.Compatible() {
			t.Errorf("%s: compatible", name)
		}
	}
}

// Verifies: CON-DISC-002 (one instance answering on several interfaces is
// one server with the addresses of all)
func TestMergeByInstance(t *testing.T) {
	got := merge(map[seenKey]Entry{
		{"b", "eth0"}:  compatible("b", 1, "10.0.0.2"),
		{"a", "eth0"}:  compatible("a", 1, "10.0.0.1"),
		{"a", "wlan0"}: compatible("a", 1, "192.168.0.1", "10.0.0.1"),
	}, func(string) []netip.Prefix { return nil })
	if len(got) != 2 || got[0].Instance != "a" || got[1].Instance != "b" || len(got[0].Addrs) != 2 {
		t.Fatalf("merged %+v", got)
	}
}

// Verifies: FR-DISC-006, CON-DISC-002 (of an announcement's several
// addresses the agent always saves the same one: one in the network of the
// interface that heard it, never a link-local one before another)
func TestAddressOrder(t *testing.T) {
	// The networks of another host, which runs containers of its own.
	nets := map[string][]netip.Prefix{
		"wlan0":   {netip.MustParsePrefix("192.168.0.0/24"), netip.MustParsePrefix("fe80::/64")},
		"eth0":    {netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("fd00::/64")},
		"docker0": {netip.MustParsePrefix("172.17.0.0/16")},
	}
	for _, tc := range []struct {
		name string
		seen map[string][]string // addresses by interface
		want []string
	}{
		{"container bridges beside the LAN", map[string][]string{"wlan0": {"172.18.0.1", "fe80::1", "172.17.0.1", "192.168.0.23"}},
			[]string{"192.168.0.23", "172.17.0.1", "172.18.0.1", "fe80::1"}},
		{"a LAN IPv6 beats an IPv4 elsewhere", map[string][]string{"eth0": {"172.17.0.1", "fd00::2"}},
			[]string{"fd00::2", "172.17.0.1"}},
		{"IPv4 first, then numeric", map[string][]string{"eth0": {"fd00::2", "10.0.0.10", "10.0.0.9"}},
			[]string{"10.0.0.9", "10.0.0.10", "fd00::2"}},
		{"IPv4 before IPv6 link-local, 169.254 too", map[string][]string{"wlan0": {"169.254.1.1", "fe80::1", "203.0.113.5"}},
			[]string{"203.0.113.5", "169.254.1.1", "fe80::1"}},
		{"near on the second interface", map[string][]string{"eth0": {"192.168.0.5"}, "wlan0": {"192.168.0.9", "172.17.0.1"}},
			[]string{"192.168.0.9", "172.17.0.1", "192.168.0.5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := map[seenKey]Entry{}
			for iface, addrs := range tc.seen {
				seen[seenKey{"motif", iface}] = compatible("motif", 8443, addrs...)
			}
			var want []netip.Addr
			for _, a := range tc.want {
				want = append(want, netip.MustParseAddr(a))
			}
			for range 50 { // map iteration differs from run to run
				got := merge(seen, func(i string) []netip.Prefix { return nets[i] })
				if len(got) != 1 || !slices.Equal(got[0].Addrs, want) {
					t.Fatalf("addresses %v, want %v", got, want)
				}
			}
		})
	}
}

type fakeTime struct{ t time.Time }

func (f *fakeTime) now() time.Time { return f.t }
func (f *fakeTime) after(d time.Duration) <-chan time.Time {
	f.t = f.t.Add(d)
	c := make(chan time.Time, 1)
	c <- f.t
	return c
}

// Verifies: FR-DISC-006, CON-DISC-002 (browse rounds repeat until exactly
// one compatible server answers, which is used; several compatible ones
// end the search with the list; incompatible instances and browse errors
// keep it going; rounds start every 10 s)
func TestFind(t *testing.T) {
	old := Entry{Instance: "old", Port: 1, Text: map[string]string{"path": TXTPath, "api": "0"}}
	one, two := compatible("one", 8443, "192.168.0.10"), compatible("two", 8443, "192.168.0.11")
	type round struct {
		seen []Entry
		err  error
	}
	for _, tc := range []struct {
		name    string
		rounds  []round
		want    Result
		waits   int
		elapsed time.Duration
	}{
		{"one at once", []round{{seen: []Entry{one}}}, Result{Server: one}, 0, Window},
		{"one beside an old server", []round{{seen: []Entry{old, one}}}, Result{Server: one}, 0, Window},
		{"none, an error, then one", []round{{}, {err: errors.New("no multicast")}, {seen: []Entry{old}}, {seen: []Entry{one}}},
			Result{Server: one}, 3, 3*Every + Window},
		{"several", []round{{seen: []Entry{old, one, two}}}, Result{Several: []Entry{old, one, two}}, 0, Window},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ft := &fakeTime{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
			start := ft.t
			n, waits := 0, 0
			browse := func(_ context.Context, w time.Duration) ([]Entry, error) {
				r := tc.rounds[n]
				n++
				ft.t = ft.t.Add(w)
				return r.seen, r.err
			}
			got, err := Find(context.Background(), browse, ft.after, ft.now, func([]Entry, error) { waits++ })
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) || waits != tc.waits || ft.t.Sub(start) != tc.elapsed {
				t.Errorf("got %+v after %d waits in %v, want %+v, %d, %v", got, waits, ft.t.Sub(start), tc.want, tc.waits, tc.elapsed)
			}
		})
	}
}

// Verifies: FR-DISC-006 (setup can be interrupted while no server answers)
func TestFindEndsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ft := &fakeTime{}
	_, err := Find(ctx, func(context.Context, time.Duration) ([]Entry, error) { return nil, nil }, ft.after, ft.now,
		func([]Entry, error) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err %v, want canceled", err)
	}
}
