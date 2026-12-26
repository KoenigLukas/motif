package playback

import (
	"bytes"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// Verifies: FR-AUDIO-023 (a cover is taken only for the current song and goes
// with it; dropping the phone releases song, cover and controls, and a change
// that was not stored is undone)
func TestPhoneStateCoverFollowsItsSong(t *testing.T) {
	r, sid := NewRegistry(0), uuid.New()
	first, second := BluetoothTrack{Title: "One", ID: uuid.New()}, BluetoothTrack{Title: "Two", ID: uuid.New()}
	cover := Cover{ID: uuid.New(), Media: "image/png", Data: []byte{1}}
	held := func() bool { _, ok := r.Cover(sid); return ok }

	if r.SetCover(sid, first.ID, cover) || r.Len() != 0 {
		t.Fatal("a cover without a song was taken or created state")
	}
	r.SetBluetoothTrack(sid, BluetoothTrack{Title: "Nameless"})
	if r.SetCover(sid, uuid.Nil, cover) || held() {
		t.Error("a song without a track ID took a cover")
	}
	r.SetBluetoothTrack(sid, first)
	if r.SetCover(sid, second.ID, cover) || !r.SetCover(sid, first.ID, cover) || !held() {
		t.Fatal("the cover does not follow the current track ID")
	}
	if changed, _ := r.SetBluetoothTrack(sid, first); changed || !held() {
		t.Error("the same song again changed something")
	}
	_, undo := r.SetBluetoothTrack(sid, second)
	if held() {
		t.Error("the next song kept the cover")
	}
	undo()
	if !held() || r.BluetoothTrack(sid) != first {
		t.Error("the undo did not restore song and cover")
	}
	r.SetPhoneControls(sid, PhoneControls{Pause: true})
	undo = r.ClearPhone(sid)
	if held() || r.BluetoothTrack(sid) != (BluetoothTrack{}) || r.PhoneControls(sid) != (PhoneControls{}) {
		t.Error("clearing left something of the phone")
	}
	undo()
	if !held() || r.PhoneControls(sid) != (PhoneControls{Pause: true}) {
		t.Error("the undo of clearing restored nothing")
	}
}

// Verifies: FR-AUDIO-023 (songs, covers and disconnects at the same time
// never leave a cover on another song)
func TestPhoneStateConcurrentCovers(t *testing.T) {
	r, sid := NewRegistry(0), uuid.New()
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := range 500 {
				id := ids[(i+w)%len(ids)]
				switch w {
				case 0:
					r.SetBluetoothTrack(sid, BluetoothTrack{Title: id.String(), ID: id})
				case 1:
					if i%7 == 0 {
						r.ClearPhone(sid)
					}
				default:
					r.SetCover(sid, id, Cover{ID: uuid.New(), Data: id[:]})
				}
				r.mu.Lock()
				p := r.phone(sid)
				r.mu.Unlock()
				if p.cover != nil && !bytes.Equal(p.cover.Data, p.track.ID[:]) {
					t.Error("a cover sits on another song")
					return
				}
			}
		})
	}
	wg.Wait()
}
