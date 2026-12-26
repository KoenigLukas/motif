package controlclient

import (
	"net/http"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
)

// Verifies: FR-PLAY-007, IR-PLAY-003 (bluetooth_track_changed carries its
// song with absent members left out and {} for none; a song on another
// event, none on this one and a text outside the limits are not sent, and
// the error does not name it).
func TestReportTrackChanged(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	ts.handle(reply(http.StatusNoContent, ""))
	const limit = clientapi.RuleSessionEventTrackTitleMaxLength
	report := func(typ SessionEventType, tr *Track) error {
		return c.ReportSessionEvent(t.Context(), credential, binding(t), SessionEvent{EventID: mustID(t, evID), Type: typ, Track: tr})
	}
	for _, x := range []struct {
		track Track
		want  string
	}{
		{Track{Title: "One", Artist: "A"}, `"track":{"artist":"A","title":"One"}`},
		{Track{Title: "One"}, `"track":{"title":"One"}`},
		{Track{Artist: "A"}, `"track":{"artist":"A"}`},
		{Track{}, `"track":{}`},
		{Track{Title: strings.Repeat("ü", limit)}, `"track":{"title":"` + strings.Repeat("ü", limit) + `"}`},
	} {
		if err := report(EventBluetoothTrackChanged, &x.track); err != nil {
			t.Fatal(err)
		}
		if body := ts.seen().body; !strings.Contains(body, x.want) || !strings.Contains(body, `"type":"bluetooth_track_changed"`) {
			t.Errorf("body %s, want %s", body, x.want)
		}
	}
	before := ts.hits.Load()
	for _, x := range []struct {
		typ   SessionEventType
		track *Track
	}{
		{EventBluetoothTrackChanged, nil},
		{EventSourceConnected, &Track{Title: "Secret"}},
		{EventBluetoothTrackChanged, &Track{Title: "Secret" + strings.Repeat("x", limit)}},
		{EventBluetoothTrackChanged, &Track{Artist: "Secret\xff"}},
	} {
		if err := report(x.typ, x.track); err == nil || strings.Contains(err.Error(), "Secret") {
			t.Errorf("%s: error %v", x.typ, err)
		}
	}
	if n := ts.hits.Load(); n != before {
		t.Errorf("%d calls sent", n-before)
	}
}
