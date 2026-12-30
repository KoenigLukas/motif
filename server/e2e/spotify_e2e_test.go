//go:build e2e

package e2e

// Spotify through the whole of motif (FEAT-066.11): the phones and Spotify
// Soloist are the fake of deploy/fakesoloist, inside the real image
// motif-spotify; its PipeWire, the pipe, the server, snapserver and the
// receiver are the real ones. The name does not begin with TestSpotify, which
// `task test:spotify` runs.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/fakesoloist/soloistfake"
)

const (
	// spotifyPauseLimit is long enough for two calls in a row on a busy host.
	spotifyPauseLimit = 5 * time.Second
	// spotifyWithin bounds what takes a start of a receiver.
	spotifyWithin = 30 * time.Second
	// What the accounts of the fake play.
	toneOfA, toneOfB = 523.0, 659.0
)

// spotifyStack is a playback stack with the Spotify service. Its phones
// speak to the control of the fake (deploy/fakesoloist/phone.go).
type spotifyStack struct {
	*playbackFixture
	phones string
}

func newSpotifyStack(t *testing.T) *spotifyStack {
	t.Helper()
	docker(t, "image", "inspect", spotifyImage)
	port := strconv.Itoa(freePort(t))
	f := newPlaybackFixtureFrom(t, []string{"compose.yaml", "compose.sim.yaml", "compose.spotify.yaml", "compose.fakespotify.yaml"}, 0, 0,
		"MOTIF_SPOTIFY_IMAGE="+spotifyImage, "MOTIF_FAKE_SPOTIFY_PORT="+port, "MOTIF_FAKE_SPOTIFY_PAUSE_LIMIT="+spotifyPauseLimit.String())
	return &spotifyStack{playbackFixture: f, phones: "http://127.0.0.1:" + port + "/devices"}
}

// devices is what a Spotify app offers.
func (f *spotifyStack) devices() []soloistfake.State {
	f.t.Helper()
	var list []soloistfake.State
	f.fake(http.MethodGet, "", nil, &list)
	return list
}

// phone does something on the phone with a device.
func (f *spotifyStack) phone(device, call string, body map[string]any) {
	f.t.Helper()
	f.fake(http.MethodPost, "/"+url.PathEscape(device)+"/"+call, body, nil)
}

func (f *spotifyStack) fake(method, path string, body map[string]any, into any) {
	f.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(f.t.Context(), method, f.phones+path, bytes.NewReader(b))
	if err != nil {
		f.t.Fatal(err)
	}
	resp, err := f.receiver.http.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("phone: %s %s answered %d %s", method, path, resp.StatusCode, got)
	}
	if into != nil {
		if err := json.Unmarshal(got, into); err != nil {
			f.t.Fatal(err)
		}
	}
}

// waitDevice waits until the device is offered and in the wanted state.
func (f *spotifyStack) waitDevice(name, what string, want func(soloistfake.State) bool) {
	f.t.Helper()
	waitFor(f.t, spotifyWithin, "device "+name+" "+what, func() bool {
		return slices.ContainsFunc(f.devices(), func(d soloistfake.State) bool { return d.Name == name && want(d) })
	})
}

// waitFresh waits until the device is offered with nobody signed in.
func (f *spotifyStack) waitFresh(name string) {
	f.t.Helper()
	f.waitDevice(name, "for anyone", func(d soloistfake.State) bool { return !d.SignedIn && !d.Active })
}

func (f *spotifyStack) waitNoDevice(name string) {
	f.t.Helper()
	waitFor(f.t, spotifyWithin, "end of device "+name, func() bool {
		return !slices.ContainsFunc(f.devices(), func(d soloistfake.State) bool { return d.Name == name })
	})
}

func (f *spotifyStack) waitDeviceVolume(name string, volume int) {
	f.t.Helper()
	f.waitDevice(name, "at volume "+strconv.Itoa(volume), func(d soloistfake.State) bool { return d.Volume == volume })
}

func (f *spotifyStack) show(collection, id string, visible bool) {
	f.t.Helper()
	f.admin.want(f.admin.send("PUT", "/"+collection+"/"+id+"/spotify-visibility", map[string]any{"visible": visible}, nil), 200, "", "Spotify visibility of "+collection)
}

// waitTarget waits for the state of a visible target in the settings.
func (f *spotifyStack) waitTarget(name, state string) {
	f.t.Helper()
	waitFor(f.t, stateWithin, name+" "+state+" in the Spotify settings", func() bool {
		targets, _ := f.admin.send("GET", "/spotify", nil, nil).body["targets"].([]any)
		return slices.ContainsFunc(targets, func(v any) bool {
			m, _ := v.(map[string]any)
			return m["name"] == name && m["state"] == state
		})
	})
}

func (f *spotifyStack) sessions() []map[string]any {
	f.t.Helper()
	return items(f.admin.send("GET", "/playback/sessions", nil, nil))
}

// play lets an account choose the device and play, and returns the session
// that opens for it.
func (f *spotifyStack) play(device, account string, members int) string {
	f.t.Helper()
	f.phone(device, "connect", map[string]any{"account": account})
	f.phone(device, "play", nil)
	var sid string
	waitFor(f.t, stateWithin, "session of "+device, func() bool {
		for _, s := range f.sessions() {
			if s["originName"] == device {
				sid, _ = s["id"].(string)
			}
		}
		return sid != ""
	})
	f.waitPlaying(sid, members)
	return sid
}

func (f *spotifyStack) waitGone(sid string) {
	f.t.Helper()
	waitFor(f.t, stateWithin, "end of session "+sid, func() bool { return f.session(sid).status == http.StatusNotFound })
}

// waitTone waits until the tone lasts for so many windows of 100 ms in a row,
// whatever was heard before it.
func (f *spotifyStack) waitTone(sp simSpeaker, freq float64, windows int) []byte {
	f.t.Helper()
	return f.awaitCapture(f.waitJoined(sp), heardWithin, "lasting tone of "+strconv.Itoa(int(freq))+" Hz", func(pcm []byte) bool {
		return slices.ContainsFunc(toneRuns(pcm, windows), func(r toneRun) bool { return r.freq == freq })
	})
}

// hearClean waits for 3 s of the tone in one piece, from an empty capture, and
// requires that nothing else is in it.
func (f *spotifyStack) hearClean(sp simSpeaker, freq float64) {
	f.t.Helper()
	f.receiver.truncate(f.waitJoined(sp))
	const windows = 30
	if err := checkTone(f.waitTone(sp, freq, windows), freq, windows-2); err != nil {
		f.t.Errorf("the sound of Spotify is not clean: %v", err)
	}
}

func spotifyTrackOf(a answer) (title, cover string) {
	track, _ := a.body["spotifyTrack"].(map[string]any)
	title, _ = track["title"].(string)
	cover, _ = track["coverId"].(string)
	return title, cover
}

// waitSong waits until the session shows the song with a cover, and returns
// the picture.
func (f *spotifyStack) waitSong(sid, title string) []byte {
	f.t.Helper()
	var cover string
	waitFor(f.t, stateWithin, "song "+title+" with its cover", func() bool {
		var got string
		got, cover = spotifyTrackOf(f.session(sid))
		return got == title && cover != ""
	})
	req, err := http.NewRequestWithContext(f.t.Context(), http.MethodGet, "https://localhost/api/v1/playback/sessions/"+sid+"/covers/"+cover, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	resp, err := f.admin.client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	picture, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !bytes.HasPrefix(picture, []byte("\x89PNG")) {
		f.t.Fatalf("getSessionCover answered %d %q with %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(picture))
	}
	return picture
}

// Verifies: FR-AUDIO-004, FR-PLAY-005, FR-PLAY-009 (a visible speaker is offered, playing to it opens a
// session without a starter whose tone arrives clean, with song, cover, both volumes and motif's keys; the pause limit
// and a stop free the speaker, and it does not start again by itself; a file on it hides it; a room plays
// on both speakers; a second account keeps the session; after a crash of Soloist it plays again)
func TestPlaybackFromSpotify(t *testing.T) {
	t.Parallel()
	f := newSpotifyStack(t)
	const kitchenName, loungeName = "Kitchen", "Lounge / east"
	kitchen := f.addSpeaker(kitchenName)
	left, right := f.addSpeaker("Left"), f.addSpeaker("Right")

	// The key, and nothing offered yet.
	settings := f.admin.send("GET", "/spotify", nil, nil)
	if settings.body["enabled"] != true || settings.body["keySet"] != false {
		t.Fatalf("getSpotifySettings = %v, want enabled without a key", settings.body)
	}
	settings = f.admin.send("PUT", "/spotify/key", map[string]any{"key": "fake-key-0123456789", "acceptTerms": true}, nil)
	f.admin.want(settings, 200, "", "setSpotifyKey")
	if state := settings.body["receiver"].(map[string]any)["state"]; settings.body["keySet"] != true || state != "ready" { //nolint:forcetypeassert // contract shape
		t.Errorf("setSpotifyKey answered %v, want the key set and the receiver ready", settings.body)
	}
	if d := f.devices(); len(d) != 0 {
		t.Errorf("devices before any speaker is visible: %+v", d)
	}

	// A visible speaker: who plays to it opens a session that nobody started.
	f.show("speakers", kitchen.speakerID, true)
	f.waitFresh(kitchenName)
	f.waitTarget(kitchenName, "visible")
	sid := f.play(kitchenName, "A", 1)
	s := f.session(sid)
	if src, _ := s.body["source"].(map[string]any); src["kind"] != "spotify" || s.body["startedBy"] != nil || s.str("sourceStatus") != "connected" {
		t.Errorf("session = %v, want a connected spotify session without a starter", s.body)
	}
	f.waitTarget(kitchenName, "playing")
	f.hearClean(kitchen, toneOfA)

	// The song and its cover, then the next song.
	first := f.waitSong(sid, "Song of A")
	f.phone(kitchenName, "song", map[string]any{"title": "Another song", "artist": "Artist A", "album": "Other album", "toneHz": toneOfA})
	if second := f.waitSong(sid, "Another song"); bytes.Equal(first, second) {
		t.Error("the next song still has the cover of the one before")
	}

	// The volume: motif's level at the start, then the slider, then motif.
	level := func() any { return s.body["members"].([]any)[0].(map[string]any)["individualVolume"] } //nolint:forcetypeassert // contract shape
	f.waitDeviceVolume(kitchenName, int(level().(float64)))                                          //nolint:forcetypeassert // a number
	f.phone(kitchenName, "volume", map[string]any{"volume": 35})
	waitFor(t, stateWithin, "slider's volume in the session", func() bool { s = f.session(sid); return level() == 35.0 })
	f.setIndividualVolume(kitchen, 80)
	f.waitDeviceVolume(kitchenName, 80)

	// The keys of motif go to Spotify, and the song and the state come back.
	press := func(op, what string, done func(answer) bool) {
		t.Helper()
		f.admin.want(f.admin.send("POST", "/playback/sessions/"+sid+"/"+op, map[string]any{"incarnation": f.incarnationOf(sid)}, nil), 200, "", op)
		waitFor(t, stateWithin, what, func() bool { return done(f.session(sid)) })
	}
	press("pause", "pause from motif", func(a answer) bool { return a.str("sourceStatus") == "paused" })
	press("resume", "resume from motif", func(a answer) bool { return a.str("sourceStatus") == "connected" })
	press("next", "next song from motif", func(a answer) bool { title, _ := spotifyTrackOf(a); return title == "Next song" })
	press("previous", "previous song from motif", func(a answer) bool { title, _ := spotifyTrackOf(a); return title == "Previous song" })

	// A pause as long as the limit frees the speaker.
	f.phone(kitchenName, "pause", nil)
	waitFor(t, stateWithin, "paused session", func() bool { s = f.session(sid); return s.str("sourceStatus") == "paused" })
	if s.str("sourceDeadlineAt") == "" {
		t.Error("the paused session names no deadline")
	}
	f.waitGone(sid)
	f.waitLocal(kitchen, "cleared node after the pause limit", stateWithin, cleared)
	f.waitFresh(kitchenName)

	// A stop in motif: silent, the phone is let go, and nothing opens again.
	sid = f.play(kitchenName, "A", 1)
	f.hearClean(kitchen, toneOfA)
	f.admin.want(f.stop(sid), 200, "", "stopPlayback")
	f.waitNotJoined(kitchen)
	f.waitDevice(kitchenName, "for anyone after the stop", func(d soloistfake.State) bool {
		if open := f.sessions(); len(open) > 0 {
			t.Fatalf("a session is open after the stop: %v", open)
		}
		return !d.SignedIn && !d.Playing()
	})

	// A file on the speaker: Spotify offers it again only afterwards.
	lib := f.newLibrary("Beside Spotify")
	file, _ := f.startRepeatingOK(kitchen, lib, f.uploadTone(lib, "", "tone-880hz.opus", "880.opus"))
	f.waitTarget(kitchenName, "busy")
	f.waitNoDevice(kitchenName)
	f.release(kitchen, file)
	f.waitFresh(kitchenName)

	// A room with two speakers, whose master volume is the slider.
	room := mustCreate(f.playbackFixture, "/rooms", map[string]any{"name": loungeName}, "createRoom")
	f.admin.want(f.admin.send("POST", "/rooms/"+room+"/members", map[string]any{"addSpeakerIds": []string{left.speakerID, right.speakerID}}, nil), 200, "", "changeRoomMembers")
	f.show("rooms", room, true)
	f.waitFresh(loungeName)
	sid = f.play(loungeName, "A", 2)
	f.hearClean(left, toneOfA)
	f.hearClean(right, toneOfA)
	f.waitDeviceVolume(loungeName, 100)
	f.phone(loungeName, "volume", map[string]any{"volume": 60})
	waitFor(t, stateWithin, "slider's volume as the master volume", func() bool { return f.session(sid).body["masterVolume"] == 60.0 })
	f.admin.want(f.admin.send("PUT", "/playback/sessions/"+sid+"/master-volume", map[string]any{"incarnation": f.incarnationOf(sid), "volume": 90}, nil), 200, "", "setMasterVolume")
	f.waitDeviceVolume(loungeName, 90)

	// Another account takes over: the same session, with its song and sound.
	if again := f.play(loungeName, "B", 2); again != sid {
		t.Errorf("account B plays in session %s, want A's %s", again, sid)
	}
	f.waitSong(sid, "Song of B")
	waitFor(t, stateWithin, "session connected again", func() bool { return f.session(sid).str("sourceStatus") == "connected" })
	f.waitDeviceVolume(loungeName, 90)
	f.waitTone(left, toneOfB, minToneWindows)
	f.waitTone(right, toneOfB, minToneWindows)
	f.hearClean(right, toneOfB)

	// Soloist crashes. The service starts it again, and the session goes on.
	f.phone(loungeName, "crash", nil)
	f.waitDevice(loungeName, "back after the crash", func(d soloistfake.State) bool { return !d.Active })
	if again := f.play(loungeName, "A", 2); again != sid {
		t.Errorf("after the crash A plays in session %s, want %s", again, sid)
	}
	f.waitSong(sid, "Song of A")
	f.receiver.truncate(f.waitJoined(left)) // the tone of A from before the takeover
	f.waitTone(left, toneOfA, minToneWindows)
	f.hearClean(left, toneOfA)

	// Hidden, the room is free.
	f.show("rooms", room, false)
	f.waitGone(sid)
	f.waitNoDevice(loungeName)
}
