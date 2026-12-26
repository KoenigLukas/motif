package controlclient

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

// Verifies: FR-AUDIO-023, IR-PLAY-003 (uploadBluetoothCover sends the
// picture as it is with the song's trackId and the credential; 204 is
// success, a refusal keeps its status and names neither picture nor
// credential).
func TestUploadBluetoothCover(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	b := binding(t)
	id := mustID(t, evID)
	var query, got string
	status := http.StatusNoContent
	ts.handleRaw(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		query, got = r.URL.RawQuery, string(raw)
		if r.Header.Get("Content-Type") != "application/octet-stream" || r.Header.Get("Authorization") != "Bearer "+credential {
			t.Error("content type or credential missing")
		}
		w.WriteHeader(status)
	})
	if err := c.UploadBluetoothCover(t.Context(), credential, b.SessionId, b.RuntimeId, id, []byte("Secret")); err != nil {
		t.Fatal(err)
	}
	if got != "Secret" || !strings.Contains(query, "trackId="+evID) {
		t.Fatalf("sent %q with %q", got, query)
	}
	for _, status = range []int{http.StatusNotFound, http.StatusConflict, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		err := c.UploadBluetoothCover(t.Context(), credential, b.SessionId, b.RuntimeId, id, []byte("Secret"))
		if _, s, ok := StatusOf(err); !ok || s != status || strings.Contains(err.Error(), "Secret") || strings.Contains(err.Error(), credential) {
			t.Errorf("status %d: %v", status, err)
		}
	}
	if err := c.UploadBluetoothCover(t.Context(), "", common.Id{}, common.Id{}, id, nil); err == nil {
		t.Error("sent without a credential")
	}
}

// Verifies: FR-AUDIO-023, FR-PLAY-007 (bluetooth_playback_changed carries
// state and controls, an empty list without a player; a song carries its
// trackId; a wrong payload is not sent).
func TestReportPlaybackChanged(t *testing.T) {
	ts := newServer(t, nil)
	c := newClient(t, ts, newKey(t), ts.fingerprint(), nil)
	ts.handle(reply(http.StatusNoContent, ""))
	report := func(ev SessionEvent) error {
		ev.EventID = mustID(t, evID)
		return c.ReportSessionEvent(t.Context(), credential, binding(t), ev)
	}
	for _, x := range []struct {
		ev   SessionEvent
		want string
	}{
		{SessionEvent{Type: EventBluetoothPlaybackChanged, Playback: &Playback{State: "paused"}}, `"playback":{"controls":[],"state":"paused"}`},
		{SessionEvent{Type: EventBluetoothPlaybackChanged, Playback: &Playback{State: "playing", Controls: []string{"pause", "next"}}}, `"controls":["pause","next"]`},
		{SessionEvent{Type: EventBluetoothTrackChanged, Track: &Track{Title: "One", TrackID: mustID(t, evID)}}, `"track":{"title":"One","trackId":"` + evID + `"}`},
	} {
		if err := report(x.ev); err != nil {
			t.Fatal(err)
		}
		if body := ts.seen().body; !strings.Contains(body, x.want) {
			t.Errorf("body %s, want %s", body, x.want)
		}
	}
	for _, ev := range []SessionEvent{
		{Type: EventBluetoothPlaybackChanged},
		{Type: EventSourceConnected, Playback: &Playback{State: "paused"}},
		{Type: EventBluetoothPlaybackChanged, Playback: &Playback{State: "stopped"}},
		{Type: EventBluetoothPlaybackChanged, Playback: &Playback{State: "paused", Controls: []string{"seek"}}},
	} {
		if report(ev) == nil {
			t.Errorf("sent %+v", ev.Playback)
		}
	}
}
