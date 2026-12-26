package sim

import (
	"strings"
	"testing"
)

// bodyWithTransport is a prepare body for sidA/rtA/incarnation 1 with another transport.
func bodyWithTransport(tr string) string {
	return strings.Replace(prepareBody(sidA, rtA, 1, "output"), transportJSON(sidA, rtA, 1), tr, 1)
}

func transportWith(from, to string) string {
	return strings.Replace(transportJSON(sidA, rtA, 1), from, to, 1)
}

// Verifies: IR-AUDIO-002
func TestPrepareValidatesTransport(t *testing.T) {
	n, key := adoptedBT(t, false)
	cases := []struct{ name, tr, field string }{
		{"unknown member", transportWith(`"port"`, `"extra":1,"port"`), "/transport/extra:unknown_member"},
		{"unknown engine", transportWith(`"snapcast"`, `"mpd"`), "/transport/engine:invalid_value"},
		{"unknown engine version", transportWith(`"0.31.0"`, `"0.30.0"`), "/transport/engineVersion:invalid_value"},
		{"empty host", transportWith(`"192.168.10.5"`, `""`), "/transport/host:invalid_format"},
		{"host with a space", transportWith(`"192.168.10.5"`, `"a b"`), "/transport/host:invalid_format"},
		{"host too long", transportWith(`"192.168.10.5"`, `"`+strings.Repeat("a", 254)+`"`), "/transport/host:invalid_format"},
		{"port zero", transportWith(`1704`, `0`), "/transport/port:out_of_range"},
		{"port too high", transportWith(`1704`, `65536`), "/transport/port:out_of_range"},
		{"port a string", transportWith(`1704`, `"1704"`), "/transport/port:invalid_type"},
		{"short mediaClientId", transportWith(`0123456789abcdef0123456789abcdef`, `0123`), "/transport/mediaClientId:invalid_format"},
		{"uppercase mediaClientId", transportWith(`0123456789abcdef0123456789abcdef`, `0123456789ABCDEF0123456789abcdef`), "/transport/mediaClientId:invalid_format"},
		{"missing session", transportWith(`,"session":`+bindJSON(sidA, rtA, 1), ``), "/transport/session:required"},
		{"missing port", transportWith(`"port":1704,`, ``), "/transport/port:required"},
		{"bad session member", transportWith(`"incarnation":1`, `"incarnation":1,"x":2`), "/transport/session/x:unknown_member"},
		{"other incarnation", strings.Replace(transportJSON(sidA, rtA, 1), bindJSON(sidA, rtA, 1), bindJSON(sidA, rtA, 2), 1), "/transport/session:session_mismatch"},
		{"other session id", strings.Replace(transportJSON(sidA, rtA, 1), bindJSON(sidA, rtA, 1), bindJSON(sidB, rtA, 1), 1), "/transport/session:session_mismatch"},
		{"other runtime id", strings.Replace(transportJSON(sidA, rtA, 1), bindJSON(sidA, rtA, 1), bindJSON(sidA, rtB, 1), 1), "/transport/session:session_mismatch"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			call := apiCall
			if !strings.Contains(c.field, "session_mismatch") {
				call = apiCallBad // the transport breaks node-api.yaml on purpose
			}
			r := call(t, n, key, "POST", "/sessions", bodyWithTransport(c.tr))
			if r.status != 400 || r.errCode() != "validation_failed" || !strings.Contains(strings.Join(r.fields(), ","), c.field) {
				t.Fatalf("%d %s (fields %v)", r.status, r.raw, r.fields())
			}
			if n.State().LocalSession != nil {
				t.Fatal("a refused prepare created a session")
			}
		})
	}
}

// The real node (node-agent nodeserver.checkPrepare with media.ValidHost)
// refuses these media hosts with 400 unsupported_host (node-api.yaml
// SessionTransport.host, D-216); node-sim must refuse them the same way.
//
// Verifies: IR-AUDIO-002
func TestPrepareRefusesUnsupportedHosts(t *testing.T) {
	for _, host := range []string{"fd00::2", "-h", ".example"} {
		t.Run(host, func(t *testing.T) {
			n, key := adoptedBT(t, false)
			call := apiCall
			if host == "fd00::2" {
				call = apiCallBad // breaks the host pattern of node-api.yaml on purpose
			}
			r := call(t, n, key, "POST", "/sessions", bodyWithTransport(transportWith(`"192.168.10.5"`, `"`+host+`"`)))
			if r.status != 400 || r.errCode() != "validation_failed" || !strings.Contains(strings.Join(r.fields(), ","), "/transport/host:unsupported_host") {
				t.Fatalf("host %q: %d %s (fields %v)", host, r.status, r.raw, r.fields())
			}
			if n.State().LocalSession != nil {
				t.Fatal("a refused prepare created a session")
			}
		})
	}
}
