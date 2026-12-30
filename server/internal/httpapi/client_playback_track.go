package httpapi

import (
	"context"
	"strconv"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// The song, state and controls of a Bluetooth phone (bluetooth_track_changed,
// bluetooth_playback_changed; FR-PLAY-007, IR-PLAY-003, D-237, D-243); the
// cover is in playback_cover.go. Title and artist are personal data: they
// never reach a log line or an error text.

// validateTrack checks the track member of a session event: required for
// bluetooth_track_changed, refused on every other type, and each value within
// the contract's length.
func validateTrack(ev *clientapi.SessionEvent) []FieldProblem {
	switch isTrack := ev.Type == clientapi.BluetoothTrackChanged; {
	case isTrack && ev.Track == nil:
		return []FieldProblem{{Field: "/track", Problem: ProblemRequired}}
	case !isTrack && ev.Track != nil:
		return []FieldProblem{{Field: "/track", Problem: ProblemNotAllowed}}
	case !isTrack:
		return nil
	}
	return append(
		lengthProblem("/track/title", ev.Track.Title, clientapi.RuleSessionEventTrackTitleMinLength, clientapi.RuleSessionEventTrackTitleMaxLength),
		lengthProblem("/track/artist", ev.Track.Artist, clientapi.RuleSessionEventTrackArtistMinLength, clientapi.RuleSessionEventTrackArtistMaxLength)...)
}

// lengthProblem checks an optional text of a session event against the
// contract's length in characters; nil when it is absent or fits.
func lengthProblem(field string, v *string, minLen, maxLen int) []FieldProblem {
	if v == nil {
		return nil
	}
	switch n := utf8.RuneCountInString(*v); {
	case n < minLen:
		return []FieldProblem{{Field: field, Problem: ProblemTooShort}}
	case n > maxLen:
		return []FieldProblem{{Field: field, Problem: ProblemTooLong}}
	}
	return nil
}

// phoneStatus reports whether a source status of a Bluetooth session says
// that the phone is connected: it plays (connected) or not (paused).
func phoneStatus(st appapi.PlaybackSessionSourceStatus) bool {
	return st == appapi.PlaybackSessionSourceStatusConnected || st == appapi.PlaybackSessionSourceStatusPaused
}

// phoneConnected reports whether p is a Bluetooth session with its phone
// connected, the only time the phone's song, cover and controls count.
func phoneConnected(p db.PlaybackSession) bool {
	return p.Source == string(appapi.SourceKindBluetooth) && phoneStatus(appapi.PlaybackSessionSourceStatus(p.SourceStatus))
}

// sourceTakesControls reports whether p plays from a phone or from Spotify,
// which take the controls themselves, and is connected to it.
func sourceTakesControls(p db.PlaybackSession) bool {
	return p.Source != string(appapi.SourceKindFile) && phoneStatus(appapi.PlaybackSessionSourceStatus(p.SourceStatus))
}

// trackChanged keeps the song the capture node reports while the phone of a
// Bluetooth session is connected; anything else has no effect. The text is
// cleaned again here, and a value with nothing left counts as absent. A song
// without a title and an artist is no song.
func (s *clientServer) trackChanged(p db.PlaybackSession, capture bool, ev *clientapi.SessionEvent) eventEffect {
	if !capture || !phoneConnected(p) {
		return eventEffect{}
	}
	track := playback.BluetoothTrack{Title: library.TagText(storedText(ev.Track.Title)), Artist: library.TagText(storedText(ev.Track.Artist))}
	if track != (playback.BluetoothTrack{}) && ev.Track.TrackId != nil {
		track.ID = *ev.Track.TrackId
	}
	changed, undo := s.sessions.SetBluetoothTrack(store.UUIDOf(p.ID), track)
	return eventEffect{changed: changed, undo: undo}
}

// validatePlaybackState checks the playback member of a session event: required
// for bluetooth_playback_changed, refused on every other type, its state and
// controls of the contract, each control once.
func validatePlaybackState(ev *clientapi.SessionEvent) []FieldProblem {
	switch isPlayback := ev.Type == clientapi.BluetoothPlaybackChanged; {
	case isPlayback && ev.Playback == nil:
		return []FieldProblem{{Field: "/playback", Problem: ProblemRequired}}
	case !isPlayback && ev.Playback != nil:
		return []FieldProblem{{Field: "/playback", Problem: ProblemNotAllowed}}
	case !isPlayback:
		return nil
	}
	var problems []FieldProblem
	if !ev.Playback.State.Valid() {
		problems = append(problems, FieldProblem{Field: "/playback/state", Problem: ProblemUnknownValue})
	}
	if ev.Playback.Controls == nil {
		return append(problems, FieldProblem{Field: "/playback/controls", Problem: ProblemRequired})
	}
	seen := map[clientapi.SessionEventPlaybackControls]bool{}
	for i, c := range ev.Playback.Controls {
		field := "/playback/controls/" + strconv.Itoa(i)
		switch {
		case !c.Valid():
			return append(problems, FieldProblem{Field: field, Problem: ProblemUnknownValue})
		case seen[c]:
			return append(problems, FieldProblem{Field: field, Problem: ProblemDuplicate})
		}
		seen[c] = true
	}
	return problems
}

// playbackChanged takes the phone's state and controls while it is connected
// (bluetooth_playback_changed; IR-PLAY-003, FR-AUDIO-023). Only a changed
// state is written, which raises the incarnation; the song, the cover and the
// members stay. Changed controls alone are published without one.
func (s *clientServer) playbackChanged(ctx context.Context, q *db.Queries, p db.PlaybackSession, capture bool, ev *clientapi.SessionEvent) (eventEffect, error) {
	if !capture || !phoneConnected(p) {
		return eventEffect{}, nil
	}
	var controls playback.PhoneControls
	for _, c := range ev.Playback.Controls {
		switch c {
		case clientapi.Pause:
			controls.Pause = true
		case clientapi.Resume:
			controls.Resume = true
		case clientapi.Next:
			controls.Next = true
		case clientapi.Previous:
			controls.Previous = true
		}
	}
	status := appapi.PlaybackSessionSourceStatusConnected
	if ev.Playback.State == clientapi.Paused {
		status = appapi.PlaybackSessionSourceStatusPaused
	}
	changed, undo := s.sessions.SetPhoneControls(store.UUIDOf(p.ID), controls)
	effect := eventEffect{changed: changed, undo: undo}
	if p.SourceStatus == string(status) {
		return effect, nil
	}
	effect.changed = true
	_, err := q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{ID: p.ID, SourceStatus: string(status)})
	return effect, err
}

// bluetoothTrackView is PlaybackSession.bluetoothTrack: nil without a song.
// Only a live session with a connected phone shows one, so a source that
// ended without an event of its node (authority lapse, node offline, stop)
// never keeps an old song.
func bluetoothTrackView(r *playback.Registry, p db.PlaybackSession) *appapi.BluetoothTrack {
	if !phoneStatus(appapi.PlaybackSessionSourceStatus(p.SourceStatus)) || !playback.LiveLifecycle(p.Lifecycle) {
		return nil
	}
	sid := store.UUIDOf(p.ID)
	t := r.BluetoothTrack(sid)
	if t == (playback.BluetoothTrack{}) {
		return nil
	}
	out := &appapi.BluetoothTrack{Title: optionalText(t.Title), Artist: optionalText(t.Artist)}
	if c, ok := r.Cover(sid); ok {
		out.CoverId = &c.ID
	}
	return out
}

// controlsView is PlaybackSession.controls, never nil: all four for an active
// file session that plays or is paused, those the phone or Spotify takes for
// one of their sessions that does, none otherwise.
func controlsView(r *playback.Registry, p db.PlaybackSession) *[]appapi.PlaybackSessionControls {
	var c playback.PhoneControls
	switch {
	case p.Source == string(appapi.SourceKindFile):
		if p.Lifecycle == string(appapi.PlaybackSessionLifecycleActive) && phoneStatus(appapi.PlaybackSessionSourceStatus(p.SourceStatus)) {
			c = playback.PhoneControls{Pause: true, Resume: true, Next: true, Previous: true}
		}
	case sourceTakesControls(p) && p.Lifecycle == string(appapi.PlaybackSessionLifecycleActive):
		c = r.PhoneControls(store.UUIDOf(p.ID))
	}
	out := []appapi.PlaybackSessionControls{}
	for _, v := range []struct {
		on      bool
		control appapi.PlaybackSessionControls
	}{{c.Pause, appapi.Pause}, {c.Resume, appapi.Resume}, {c.Next, appapi.Next}, {c.Previous, appapi.Previous}} {
		if v.on {
			out = append(out, v.control)
		}
	}
	return &out
}
