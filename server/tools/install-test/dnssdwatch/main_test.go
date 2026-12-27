package main

import (
	"strings"
	"testing"

	"github.com/miekg/dns"
)

const (
	ptrRecord = `_motif-client._tcp.local. 4500 IN PTR motif\ pi-lounge._motif-client._tcp.local.`
	srvRecord = `motif\ pi-lounge._motif-client._tcp.local. 120 IN SRV 0 0 9443 motif.local.`
	aRecord   = `motif.local. 120 IN A 10.0.0.20`
)

func records(t *testing.T, lines ...string) (rrs []dns.RR) {
	t.Helper()
	for _, line := range lines {
		rr, err := dns.NewRR(line)
		if err != nil {
			t.Fatal(err)
		}
		rrs = append(rrs, rr)
	}
	return rrs
}

// A server first asks whether its name is free, with its own records in the
// question. That is no announcement; the announcement and the goodbye are, each
// once, however often they are sent.
//
// Verifies: FR-DISC-006
func TestOnlyAnnouncementsAndGoodbyesCount(t *testing.T) {
	probe := new(dns.Msg)
	probe.SetQuestion(`motif\ pi-lounge._motif-client._tcp.local.`, dns.TypeANY)
	probe.Ns = records(t, srvRecord, aRecord)
	announcement := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true}, Answer: records(t, srvRecord, ptrRecord, aRecord)}
	goodbye := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true}, Answer: records(t, strings.Replace(ptrRecord, " 4500 ", " 0 ", 1))}
	other := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true}, Answer: records(t, `_http._tcp.local. 4500 IN PTR printer._http._tcp.local.`)}

	var out strings.Builder
	w := watch{out: &out, announced: map[string]bool{}}
	for _, step := range []struct {
		name string
		msg  *dns.Msg
		want string
	}{
		{"a goodbye of a server never announced", goodbye, ""},
		{"a probe", probe, ""},
		{"another service", other, ""},
		{"the announcement", announcement, "+ motif pi-lounge 9443 [10.0.0.20]\n"},
		{"its repetition", announcement, ""},
		{"the goodbye", goodbye, "- motif pi-lounge\n"},
		{"the goodbye again", goodbye, ""},
		{"the next probe", probe, ""},
		{"the next announcement", announcement, "+ motif pi-lounge 9443 [10.0.0.20]\n"},
	} {
		out.Reset()
		w.read(step.msg)
		if out.String() != step.want {
			t.Errorf("%s: printed %q, want %q", step.name, out.String(), step.want)
		}
	}
}
