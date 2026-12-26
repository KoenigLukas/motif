//go:build integration

package migrate_test

import (
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
	"github.com/KoenigLukas/motif/server/migrations"
)

// Verifies: DR-PLAY-001, FR-PLAY-013 (migration 0009: a live member gets its
// session's origin and start time as the place it joined through; a speaker
// session may have a master volume, a room session must)
func TestMigration0009BackfillsLiveMembers(t *testing.T) {
	t.Parallel()
	db, _ := storetest.EmptyDB(t)
	old := fstest.MapFS{}
	for _, name := range embeddedFiles(t) {
		if name >= "0009" {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	if _, err := migrate.Up(t.Context(), db, migrate.Options{FS: old}); err != nil {
		t.Fatalf("Up to 0008: %v", err)
	}
	f := fixture{t: t, db: db}
	room := f.room("Patio")
	group := f.id(`INSERT INTO speaker_groups (id, name, created_at, updated_at) VALUES (uuidv7(), 'Party', now(), now()) RETURNING id`)
	deck, grill, porch, hall := f.speaker("Deck", ""), f.speaker("Grill", room), f.speaker("Porch", room), f.speaker("Hall", "")
	began := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	session := func(column, origin string, master any, started time.Time, members ...string) string {
		id := f.id(`INSERT INTO playback_sessions (id, runtime_id, incarnation, `+column+`, source, display_name,
			lifecycle, source_status, coordinator, master_volume, started_at)
			VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'X', 'active', 'connected', 'server', $2, $3) RETURNING id`, origin, master, started)
		for _, m := range members {
			f.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume) VALUES ($1, $2, 'playing', 40)`, id, m)
		}
		return id
	}
	onSpeaker := session("origin_speaker_id", deck, nil, began, deck)
	onRoom := session("origin_room_id", room, 70, began.Add(time.Hour), grill, porch)
	session("origin_group_id", group, 100, began.Add(2*time.Hour), hall)

	res, err := migrate.Up(t.Context(), db, migrate.Options{})
	if err != nil {
		t.Fatalf("Up to newest: %v", err)
	}
	if res.From != 8 || len(res.Applied) == 0 || res.Applied[0] != "0009_session_member_origin.sql" {
		t.Fatalf("result = %+v, want 0009 applied first from version 8", res)
	}
	for _, want := range []struct {
		speaker, kind, id string
		at                time.Time
	}{
		{deck, "speaker", deck, began},
		{grill, "room", room, began.Add(time.Hour)},
		{porch, "room", room, began.Add(time.Hour)},
		{hall, "speakerGroup", group, began.Add(2 * time.Hour)},
	} {
		var kind, id string
		var at time.Time
		if err := db.QueryRowContext(t.Context(), `SELECT joined_kind, joined_id, joined_at FROM session_members WHERE speaker_id = $1`,
			want.speaker).Scan(&kind, &id, &at); err != nil {
			t.Fatal(err)
		}
		if kind != want.kind || id != want.id || !at.Equal(want.at) {
			t.Errorf("speaker %s joined through %s %s at %v, want %+v", want.speaker, kind, id, at, want)
		}
	}

	f.exec(`UPDATE playback_sessions SET master_volume = 100 WHERE id = $1`, onSpeaker)
	_, err = db.ExecContext(t.Context(), `UPDATE playback_sessions SET master_volume = NULL WHERE id = $1`, onRoom)
	wantSQLState(t, "room session without a master volume", err, "23514")
	_, err = db.ExecContext(t.Context(), `UPDATE session_members SET joined_kind = 'house' WHERE speaker_id = $1`, deck)
	wantSQLState(t, "unknown kind of place", err, "23514")
}
