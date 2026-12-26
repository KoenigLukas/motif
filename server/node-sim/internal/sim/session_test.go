package sim

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	sidA = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a01"
	sidB = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a02"
	rtA  = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a0a"
	rtB  = "0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a0b"
)

func bindJSON(sid, rt string, inc int) string {
	return fmt.Sprintf(`{"sessionId":%q,"runtimeId":%q,"incarnation":%d}`, sid, rt, inc)
}

func transportJSON(sid, rt string, inc int) string {
	return fmt.Sprintf(`{"engine":"snapcast","engineVersion":"0.31.0","host":"192.168.10.5","port":1704,"mediaClientId":"0123456789abcdef0123456789abcdef","session":%s}`, bindJSON(sid, rt, inc))
}

const captureJSON = `{"sourceWaitMs":120000,"reconnectGraceMs":60000,"deviceName":"Kitchen"}`

func prepareBody(sid, rt string, inc int, role string) string {
	capture := ""
	if role == "capture" {
		capture = `,"capture":` + captureJSON
	}
	return fmt.Sprintf(`{"session":%s,"role":%q,"sourceKind":"file","outputId":"hdmi","volume":30,"transport":%s%s}`, bindJSON(sid, rt, inc), role, transportJSON(sid, rt, inc), capture)
}

func volBody(v int, sid, rt string, inc int) string {
	if sid == "" {
		return fmt.Sprintf(`{"volume":%d}`, v)
	}
	return fmt.Sprintf(`{"volume":%d,"session":%s}`, v, bindJSON(sid, rt, inc))
}

func adoptedBT(t *testing.T, bluetooth bool) (*Node, *tls.Certificate) {
	t.Helper()
	f := newFakeServer(t)
	f.set(func() { f.adoption = "adopted" })
	m := newTestManager(t, f, "")
	n, err := m.Create(NodeOptions{Bluetooth: bluetooth})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, n, simclient.StateOnline)
	return n, f.cert.Load()
}

func stopPath(sid string) string { return "/sessions/" + sid + "/stop" }

// Verifies: NFR-PLAY-001, FR-AUDIO-008, IR-PLAY-002, FR-SEC-001
func TestPrepareNodeSession(t *testing.T) {
	n, key := adoptedBT(t, false)

	r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 3, "output"))
	if r.status != 200 || r.body["state"] != "prepared" || r.body["role"] != "output" || r.body["authorityRemainingMs"] != nil {
		t.Fatalf("prepare: %d %s", r.status, r.raw)
	}
	st := n.State()
	ls := st.LocalSession
	if ls == nil || ls.SessionID != sidA || ls.RuntimeID != rtA || ls.Incarnation != 3 || ls.Role != "output" || !ls.Muted || !ls.AuthorityDeadline.IsZero() {
		t.Fatalf("local session: %+v", ls)
	}
	if st.SelectedOutput != "hdmi" {
		t.Fatalf("output not applied: %s", st.SelectedOutput)
	}
	if r := apiCall(t, n, key, "GET", "/volume", ""); r.body["volume"] != float64(30) {
		t.Fatalf("initial volume not applied: %s", r.raw)
	}
	if r := apiCall(t, n, key, "GET", "/status", ""); r.status != 200 || !strings.Contains(r.raw, `"localSession":{`) || !strings.Contains(r.raw, sidA) {
		t.Fatalf("status: %s", r.raw)
	}
	if j := receivedWith(n, "prepareNodeSession"); len(j) != 1 || j[0].Session == nil || j[0].Session.SessionID != sidA || j[0].Session.Incarnation == nil || *j[0].Session.Incarnation != 3 {
		t.Fatalf("journal binding: %+v", j)
	}

	cases := []struct {
		name, body string
		status     int
		code       string
		field      string
		incAfter   int64
	}{
		{"same binding repeats", prepareBody(sidA, rtA, 3, "output"), 200, "", "", 3},
		{"higher incarnation accepted", prepareBody(sidA, rtA, 5, "output"), 200, "", "", 5},
		{"lower incarnation is stale", prepareBody(sidA, rtA, 4, "output"), 409, "stale_incarnation", "", 5},
		{"another session is busy", prepareBody(sidB, rtA, 1, "output"), 409, "speaker_busy", "", 5},
		{"other runtime is busy", prepareBody(sidA, rtB, 9, "output"), 409, "speaker_busy", "", 5},
		{"capture without bluetooth", prepareBody(sidB, rtA, 1, "capture"), 400, "role_unsupported", "", 5},
		{"unknown output", strings.Replace(prepareBody(sidB, rtA, 1, "output"), `"hdmi"`, `"nope"`, 1), 400, "output_unknown", "", 5},
		{"missing members", `{}`, 400, "validation_failed", "/session:required", 5},
		{"bad role", strings.Replace(prepareBody(sidA, rtA, 5, "output"), `"output"`, `"both"`, 1), 400, "validation_failed", "/role:invalid_value", 5},
		{"bad volume", strings.Replace(prepareBody(sidA, rtA, 5, "output"), `"volume":30`, `"volume":101`, 1), 400, "validation_failed", "/volume:out_of_range", 5},
		{"transport not an object", strings.Replace(prepareBody(sidA, rtA, 5, "output"), transportJSON(sidA, rtA, 5), `[]`, 1), 400, "validation_failed", "/transport:invalid_type", 5},
		{"unknown member", strings.Replace(prepareBody(sidA, rtA, 5, "output"), `"role"`, `"extra":1,"role"`, 1), 400, "validation_failed", "/extra:unknown_member", 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			call := apiCall
			if c.code == "validation_failed" {
				call = apiCallBad // the body breaks node-api.yaml on purpose
			}
			r := call(t, n, key, "POST", "/sessions", c.body)
			if r.status != c.status || r.errCode() != c.code {
				t.Fatalf("%d %s", r.status, r.raw)
			}
			if c.field != "" && !strings.Contains(strings.Join(r.fields(), ","), c.field) {
				t.Fatalf("fields %v lack %s", r.fields(), c.field)
			}
			if c.status >= 400 && !strings.Contains(r.raw, "speakerIds") {
				t.Fatalf("error does not name the speaker: %s", r.raw)
			}
			if ls := n.State().LocalSession; ls == nil || ls.SessionID != sidA || ls.Incarnation != c.incAfter {
				t.Fatalf("a refused or repeated prepare changed the session: %+v", ls)
			}
		})
	}
}

// Verifies: FR-AUDIO-008, NFR-PLAY-001
func TestStopNodeSession(t *testing.T) {
	n, key := adoptedBT(t, false)
	apiCall(t, n, key, "POST", "/volume", volBody(55, "", "", 0))

	// Stopping an unknown session answers cleared and changes nothing.
	if r := apiCall(t, n, key, "POST", stopPath(sidA), ""); r.status != 200 || r.body["result"] != "cleared" || r.body["sessionId"] != sidA {
		t.Fatalf("stop idle: %d %s", r.status, r.raw)
	}
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 2, "output"))
	if r := apiCall(t, n, key, "POST", stopPath(sidB), `{}`); r.status != 200 || n.State().LocalSession == nil {
		t.Fatalf("stop of another session touched this one: %d %s", r.status, r.raw)
	}
	if r := apiCallBad(t, n, key, "POST", stopPath("x"), `{}`); r.status != 400 || r.errCode() != "invalid_request" {
		t.Fatalf("bad id: %d %s", r.status, r.raw)
	}
	if r := apiCallBad(t, n, key, "POST", stopPath(sidA), `{"idleVolume":101}`); r.status != 400 || n.State().LocalSession == nil {
		t.Fatalf("bad idleVolume: %d %s", r.status, r.raw)
	}
	// Any incarnation; the saved volume comes back without idleVolume.
	if r := apiCall(t, n, key, "POST", stopPath(sidA), ""); r.status != 200 || r.body["result"] != "cleared" {
		t.Fatalf("stop: %d %s", r.status, r.raw)
	}
	if n.State().LocalSession != nil {
		t.Fatal("session not cleared")
	}
	if r := apiCall(t, n, key, "GET", "/volume", ""); r.body["volume"] != float64(55) {
		t.Fatalf("saved volume not restored: %s", r.raw)
	}
	if r := apiCall(t, n, key, "POST", stopPath(sidA), `{}`); r.status != 200 {
		t.Fatalf("second stop: %d", r.status)
	}
	if j := receivedWith(n, "stopNodeSession"); len(j) == 0 || j[len(j)-1].Session == nil || j[len(j)-1].Session.SessionID != sidA {
		t.Fatalf("journal binding: %+v", j)
	}

	// idleVolume sets the level once cleared; a new session can be prepared.
	apiCall(t, n, key, "POST", "/sessions", prepareBody(sidB, rtA, 1, "output"))
	if r := apiCall(t, n, key, "POST", stopPath(sidB), `{"idleVolume":12}`); r.status != 200 {
		t.Fatalf("stop with idleVolume: %d %s", r.status, r.raw)
	}
	if r := apiCall(t, n, key, "GET", "/volume", ""); r.body["volume"] != float64(12) {
		t.Fatalf("idleVolume not applied: %s", r.raw)
	}
	if r := apiCall(t, n, key, "POST", "/sessions", prepareBody(sidA, rtA, 1, "output")); r.status != 200 {
		t.Fatalf("prepare after stop: %d %s", r.status, r.raw)
	}
}

// Verifies: FR-AUDIO-024 (the state shows the phones of the prepare, also
// empty ones; a repeat with other phones is another request)
func TestPrepareRemembersPhones(t *testing.T) {
	n, key := adoptedBT(t, true)
	prepare := func(phones string) int {
		t.Helper()
		body := strings.Replace(prepareBody(sidA, rtA, 3, "capture"), `"deviceName"`, phones+`"deviceName"`, 1)
		return apiCall(t, n, key, "POST", "/sessions", body).status
	}
	const both = `"phones":{"known":["` + sidA + `","` + rtA + `"],"starter":["` + rtA + `"]},`
	if got := prepare(both); got != 200 {
		t.Fatalf("prepare with phones = %d", got)
	}
	want := &simclient.CapturePhones{Known: []string{sidA, rtA}, Starter: []string{rtA}}
	if got := n.State().LocalSession.Capture.Phones; !reflect.DeepEqual(got, want) {
		t.Errorf("phones = %+v, want %+v", got, want)
	}
	for name, tc := range map[string]struct {
		phones string
		want   int
	}{
		"same phones":    {both, 200},
		"without phones": {"", 409},
		"none known":     {`"phones":{"known":[],"starter":[]},`, 409},
	} {
		if got := prepare(tc.phones); got != tc.want {
			t.Errorf("repeat, %s = %d, want %d", name, got, tc.want)
		}
	}

	apiCall(t, n, key, "POST", "/sessions/"+sidA+"/stop", `{}`)
	if got := prepare(`"phones":{"known":[],"starter":[]},`); got != 200 {
		t.Fatalf("prepare with empty phones = %d", got)
	}
	raw, err := json.Marshal(n.State().LocalSession.Capture.Phones)
	if err != nil || string(raw) != `{"known":[],"starter":[]}` {
		t.Errorf("empty phones in the state = %s %v", raw, err)
	}
}
