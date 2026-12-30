package httpapi

import (
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: IR-PLAY-003 (D-237: the song event hands on its undo, so a song
// whose transaction fails is not kept and the node's retry is a change again)
func TestTrackChangedUndo(t *testing.T) {
	s := &clientServer{sessions: playback.NewRegistry(0)}
	sid, title := uuid.New(), "Glass Harbour"
	var p db.PlaybackSession
	p.ID.Bytes, p.ID.Valid = sid, true
	p.Source = string(appapi.SourceKindBluetooth)
	p.SourceStatus = string(appapi.PlaybackSessionSourceStatusConnected)
	ev := &clientapi.SessionEvent{Type: clientapi.BluetoothTrackChanged}
	ev.Track = &struct {
		Artist  *string    `json:"artist,omitempty"`
		Title   *string    `json:"title,omitempty"`
		TrackId *common.Id `json:"trackId,omitempty"` //nolint:revive // the generated type's field name
	}{Title: &title}

	for _, attempt := range []string{"first", "retry"} {
		eff := s.trackChanged(p, true, ev)
		if !eff.changed || eff.undo == nil || s.sessions.BluetoothTrack(sid).Title != title {
			t.Fatalf("%s: changed %v, undo %v, track %+v", attempt, eff.changed, eff.undo != nil, s.sessions.BluetoothTrack(sid))
		}
		eff.undo()
		if got := s.sessions.BluetoothTrack(sid); got != (playback.BluetoothTrack{}) {
			t.Fatalf("%s: the undo left %+v", attempt, got)
		}
	}
}

// Verifies: FR-AUDIO-023, FR-AUDIO-004 (PlaybackSession.controls names all four for a file
// session that plays or is paused, the source's for a Bluetooth session with a
// connected phone and for a Spotify session, and none otherwise, always as an
// array)
func TestControlsViewPerSource(t *testing.T) {
	r := playback.NewRegistry(0)
	var p db.PlaybackSession
	p.ID.Bytes, p.ID.Valid = uuid.New(), true
	r.SetPhoneControls(p.ID.Bytes, playback.PhoneControls{Resume: true, Next: true})
	all := []appapi.PlaybackSessionControls{appapi.Pause, appapi.Resume, appapi.Next, appapi.Previous}
	phone := []appapi.PlaybackSessionControls{appapi.Resume, appapi.Next}
	none := []appapi.PlaybackSessionControls{}
	for _, tc := range []struct {
		source, lifecycle, status string
		want                      []appapi.PlaybackSessionControls
	}{
		{"file", "active", "connected", all},
		{"file", "active", "paused", all},
		{"file", "active", "source_error", none},
		{"file", "stopping", "connected", none},
		{"bluetooth", "active", "connected", phone},
		{"bluetooth", "active", "paused", phone},
		{"bluetooth", "starting", "connected", none}, // a control needs active
		{"bluetooth", "active", "waiting", none},
		{"bluetooth", "active", "reconnect_wait", none},
		{"bluetooth", "stopping", "paused", none},
		{"spotify", "active", "connected", phone},
		{"spotify", "active", "paused", phone},
		{"spotify", "starting", "connected", none},
		{"spotify", "active", "source_error", none},
	} {
		p.Source, p.Lifecycle, p.SourceStatus = tc.source, tc.lifecycle, tc.status
		if got := controlsView(r, p); got == nil || !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%s/%s/%s: controls = %v, want %v", tc.source, tc.lifecycle, tc.status, got, tc.want)
		}
	}
}
