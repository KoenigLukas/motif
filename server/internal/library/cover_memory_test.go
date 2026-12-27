package library

import (
	"strconv"
	"testing"
	"time"
)

// Verifies: FR-AUDIO-021, ADR 0158 (a picture and a folder's cover are
// remembered until the size or time changes, "none" of a folder for 10
// minutes, nothing changed within 3 s, and only a bounded number)
func TestCoverMemory(t *testing.T) {
	m := NewCoverMemory()
	now := time.Now()
	m.Now = func() time.Time { return now }
	r := newRoot(t, KindServerFolder, t.TempDir(), "", Options{Covers: m})
	old := now.Add(-time.Hour)
	song := Entry{Rel: "a/s.flac", Size: 10, ModifiedAt: old}
	covered := Entry{Rel: "a", ModifiedAt: old}
	bare := Entry{Rel: "b", ModifiedAt: old}

	r.RememberPicture(song, false)
	r.RememberFolderCover(covered, "id")
	r.RememberFolderCover(bare, "")
	if has, known := r.RememberedPicture(song); has || !known {
		t.Errorf("song = %v, %v; want no picture, known", has, known)
	}
	for _, changed := range []Entry{{Rel: song.Rel, Size: 11, ModifiedAt: old}, {Rel: song.Rel, Size: 10, ModifiedAt: old.Add(time.Second)}, {Rel: song.Rel, Size: 10}} {
		if _, known := r.RememberedPicture(changed); known {
			t.Errorf("changed song %+v is known", changed)
		}
	}
	if _, known := r.RememberedFolderCover(Entry{Rel: "a", ModifiedAt: old.Add(time.Second)}); known {
		t.Error("changed folder is known")
	}

	now = now.Add(noCoverAge - time.Second)
	if id, known := r.RememberedFolderCover(bare); id != "" || !known {
		t.Errorf("none before it expires = %q, %v", id, known)
	}
	if r.ExpiredNoCover(bare) {
		t.Error("none expired early")
	}
	now = now.Add(time.Second)
	if _, known := r.RememberedFolderCover(bare); known {
		t.Error("none did not expire")
	}
	if !r.ExpiredNoCover(bare) || r.ExpiredNoCover(covered) || r.ExpiredNoCover(Entry{Rel: "c", ModifiedAt: old}) {
		t.Error("only an expired none is ExpiredNoCover")
	}
	if id, known := r.RememberedFolderCover(covered); id != "id" || !known {
		t.Errorf("found cover = %q, %v; want it to stay", id, known)
	}

	young := Entry{Rel: "young", ModifiedAt: now.Add(-settledAge + time.Second)}
	if r.RememberPicture(young, true) || !r.RememberPicture(song, false) {
		t.Error("RememberPicture does not say what it kept")
	}
	r.RememberFolderCover(young, "id")
	if _, known := r.RememberedPicture(young); known {
		t.Error("young file remembered")
	}
	if _, known := r.RememberedFolderCover(young); known {
		t.Error("young folder remembered")
	}

	// Two readings at once, and a bounded number of entries.
	m.songs.limit = 10
	done := make(chan struct{})
	fill := func() {
		for i := range 100 {
			e := Entry{Rel: strconv.Itoa(i), ModifiedAt: old}
			r.RememberPicture(e, true)
			r.RememberedPicture(e)
		}
		done <- struct{}{}
	}
	go fill()
	go fill()
	<-done
	<-done
	if n := len(m.songs.recent) + len(m.songs.older); n > 2*m.songs.limit {
		t.Errorf("%d songs held, want at most %d", n, 2*m.songs.limit)
	}
}
