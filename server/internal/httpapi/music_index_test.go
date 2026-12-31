package httpapi

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// A new library is told as being read until its first look, not as empty.
//
// Verifies: FR-AUDIO-003
func TestMusicIndexTellsOfTheFirstLook(t *testing.T) {
	t.Parallel()
	m := NewMusicIndex(MusicIndexOptions{})
	if reading, _ := m.progress(); reading {
		t.Fatal("reading without a library")
	}
	id := uuid.New()
	m.ask([]db.AudioLibrary{{ID: pgtype.UUID{Bytes: id, Valid: true}, RootPath: "/music"}}, false)
	if reading, _ := m.progress(); !reading {
		t.Fatal("a library that waits for its first look is not told")
	}
	if next, wait := m.next(); next != id || wait != 0 {
		t.Fatalf("next = %v in %v, want %v now", next, wait, id)
	}
	m.libs[id].fresh = time.Now().Add(musicAge)
	if reading, _ := m.progress(); reading {
		t.Fatal("still reading after the look")
	}
}
