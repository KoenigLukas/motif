package controlclient

import (
	"net/http"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
)

// Verifies: FR-AUDIO-024 (source_connected carries the phone when there is
// one, without a name that is empty; a phone on another event and a name
// outside the limits are not sent, and no error or log text names it).
func TestReportConnectedPhone(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	ts.handle(reply(http.StatusNoContent, ""))
	id := mustID(t, rtID)
	report := func(typ SessionEventType, p *Phone) error {
		return c.ReportSessionEvent(t.Context(), credential, binding(t), SessionEvent{EventID: mustID(t, evID), Type: typ, Phone: p})
	}
	for _, x := range []struct {
		phone *Phone
		want  string // "" for no phone member
	}{
		{&Phone{PhoneID: id, Name: "Lea"}, `"phone":{"name":"Lea","phoneId":"` + rtID + `"}`},
		{&Phone{PhoneID: id}, `"phone":{"phoneId":"` + rtID + `"}`},
		{nil, ""},
	} {
		if err := report(EventSourceConnected, x.phone); err != nil {
			t.Fatal(err)
		}
		if body := ts.seen().body; !strings.Contains(body, x.want) || (x.want == "") == strings.Contains(body, `"phone"`) {
			t.Errorf("body %s, want %s", body, x.want)
		}
	}
	before := ts.hits.Load()
	for _, x := range []struct {
		typ  SessionEventType
		name string
	}{
		{EventSourceDisconnected, "Secret"},
		{EventSourceConnected, "Secret\xff"},
		{EventSourceConnected, "Secret" + strings.Repeat("x", clientapi.RuleSessionEventPhoneNameMaxLength)},
	} {
		if err := report(x.typ, &Phone{PhoneID: id, Name: x.name}); err == nil || strings.Contains(err.Error(), "Secret") {
			t.Errorf("%s: error %v", x.typ, err)
		}
	}
	if n := ts.hits.Load(); n != before {
		t.Errorf("%d calls sent", n-before)
	}
	if s := (Phone{Name: "Secret"}).String(); strings.Contains(s, "Secret") {
		t.Errorf("String() is %q", s)
	}
}
