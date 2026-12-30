package playback

import (
	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// What the phone of a Bluetooth session gave: its song, the song's cover and
// the controls its player takes (FR-PLAY-007, FR-AUDIO-023). All of it is
// kept in memory only. The song and the cover are personal data: never log
// them, the cover's size included (D-237, D-243).

// BluetoothTrack is the song the phone of a Bluetooth session plays, as the
// phone names it (PlaybackSession bluetoothTrack). "" is a value the phone
// does not give; the zero value is no song.
type BluetoothTrack struct {
	Title  string
	Artist string
	// ID names the song for uploadBluetoothCover; uuid.Nil when the node
	// gave none, so the song takes no cover.
	ID uuid.UUID
}

// PhoneControls are the commands the phone's player takes now; the zero value
// is none.
type PhoneControls struct {
	Pause, Resume, Next, Previous bool
}

// Cover is the picture of the current song. It is never changed once stored.
type Cover struct {
	// ID is new for every picture, so its URL never shows another one.
	ID uuid.UUID
	// Media is library.MediaJPEG or library.MediaPNG.
	Media string
	Data  []byte
}

// phoneState is what the source of a session told about what it plays: a phone,
// or Spotify (spotifytrack.go). An end clears all of it (ClearPhone).
type phoneState struct {
	track    BluetoothTrack
	cover    *Cover // of track; nil when none
	controls PhoneControls
	spotify  spotify.Track // of a Spotify session; zero when none
}

// phone returns the phone state of a session, zero when there is none. Call
// with mu held.
func (r *Registry) phone(sessionID uuid.UUID) phoneState {
	if s, ok := r.sessions[sessionID]; ok {
		return s.phone
	}
	return phoneState{}
}

// SetBluetoothTrack records the song of a session's phone, the zero value for
// none, and reports whether that changed it. Another song drops the cover.
// The undo func restores the earlier song and its cover for a change that was
// not committed, unless another song replaced this one meanwhile; it is never
// nil. Clearing creates no state.
func (r *Registry) SetBluetoothTrack(sessionID uuid.UUID, t BluetoothTrack) (bool, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.phone(sessionID)
	if prev.track == t {
		return false, func() {}
	}
	s := r.state(sessionID)
	s.phone.track, s.phone.cover = t, nil
	return true, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.phone.track == t {
			s.phone.track, s.phone.cover = prev.track, prev.cover
		}
	}
}

// BluetoothTrack returns the song of a session's phone, the zero value when
// there is none. It never creates state.
func (r *Registry) BluetoothTrack(sessionID uuid.UUID) BluetoothTrack {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.phone(sessionID).track
}

// SetCover stores the cover of the song named trackID and reports whether
// that song is the current one; otherwise the picture is dropped.
func (r *Registry) SetCover(sessionID, trackID uuid.UUID, c Cover) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if trackID == uuid.Nil || r.phone(sessionID).track.ID != trackID {
		return false
	}
	r.sessions[sessionID].phone.cover = &c
	return true
}

// Cover returns the cover of the current song; false when there is none.
func (r *Registry) Cover(sessionID uuid.UUID) (Cover, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.phone(sessionID).cover; c != nil {
		return *c, true
	}
	return Cover{}, false
}

// SetPhoneControls records the controls the phone takes and reports whether
// that changed them. The undo func is as SetBluetoothTrack's.
func (r *Registry) SetPhoneControls(sessionID uuid.UUID, c PhoneControls) (bool, func()) {
	return setGiven(r, sessionID, func(p *phoneState) *PhoneControls { return &p.controls }, c)
}

// setGiven stores v in one field of the session's phone state and reports
// whether that changed it, with the undo func of SetBluetoothTrack. The zero
// value creates no state.
func setGiven[V comparable](r *Registry, sessionID uuid.UUID, field func(*phoneState) *V, v V) (bool, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.phone(sessionID)
	prev := *field(&p)
	if prev == v {
		return false, func() {}
	}
	*field(&r.state(sessionID).phone) = v
	return true, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && *field(&s.phone) == v {
			*field(&s.phone) = prev
		}
	}
}

// PhoneControls returns the controls the phone takes, none when there is no
// phone. It never creates state.
func (r *Registry) PhoneControls(sessionID uuid.UUID) PhoneControls {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.phone(sessionID).controls
}

// ClearPhone drops the song, the cover and the controls of a session, and the
// track of a Spotify session. The undo func puts them back for a change that
// was not committed, unless something new came meanwhile; it is never nil. It
// creates no state.
func (r *Registry) ClearPhone(sessionID uuid.UUID) (undo func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.phone(sessionID)
	if prev == (phoneState{}) {
		return func() {}
	}
	r.sessions[sessionID].phone = phoneState{}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if s, ok := r.sessions[sessionID]; ok && s.phone == (phoneState{}) {
			s.phone = prev
		}
	}
}
