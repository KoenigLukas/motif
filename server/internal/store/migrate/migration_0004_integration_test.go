//go:build integration

package migrate_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
	"github.com/KoenigLukas/motif/server/migrations"
)

// Verifies: DR-AUDIO-003, FR-AUDIO-014 (migration 0004: an existing queue
// keeps its order as the original one, with shuffle off; a Bluetooth session
// and a file session without a queue stay null; a place is required)
func TestMigration0004UpgradesFilled0003(t *testing.T) {
	t.Parallel()
	db, _ := storetest.EmptyDB(t)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_initial.sql", "0002_library_upload_order_covers_grants.sql", "0003_repeat_and_duration.sql"} {
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	if _, err := migrate.Up(t.Context(), db, migrate.Options{FS: old}); err != nil {
		t.Fatalf("Up to 0003: %v", err)
	}
	f := fixture{t: t, db: db}
	lib := f.id(`INSERT INTO audio_libraries (id, name, kind, root_path, created_at, updated_at)
		VALUES (uuidv7(), 'Music', 'server_folder', '/music', now(), now()) RETURNING id`)
	session := func(speaker, source string) string {
		return f.id(`INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, source, display_name,
			lifecycle, source_status, coordinator, started_at)
			VALUES (uuidv7(), uuidv7(), 1, $1, $2, 'X', 'active', 'connected', 'server', now()) RETURNING id`, f.speaker(speaker, ""), source)
	}
	queued, starting, bluetooth := session("Kitchen", "file"), session("Hall", "file"), session("Deck", "bluetooth")
	f.exec(`UPDATE playback_sessions SET queue_revision = 3, queue_current_position = 1 WHERE id = $1`, queued)
	f.exec(`INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name)
		VALUES ($1, 0, $2, 'a', 'a.mp3'), ($1, 1, $2, 'b', 'b.mp3'), ($1, 2, $2, 'c', 'c.mp3')`, queued, lib)

	res, err := migrate.Up(t.Context(), db, migrate.Options{})
	if err != nil {
		t.Fatalf("Up to newest: %v", err)
	}
	if res.From != 3 || len(res.Applied) == 0 || res.Applied[0] != "0004_shuffle_state.sql" {
		t.Fatalf("result = %+v, want 0004 applied first from version 3", res)
	}
	for id, want := range map[string]*bool{queued: new(bool), starting: nil, bluetooth: nil} {
		var got *bool
		if err := db.QueryRowContext(t.Context(), `SELECT shuffle FROM playback_sessions WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (want == nil) || got != nil && *got {
			t.Errorf("session %s: shuffle %v, want %v", id, got, want)
		}
	}
	var items, same int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*), count(*) FILTER (WHERE original_position = position)
		FROM queue_items WHERE session_id = $1`, queued).Scan(&items, &same); err != nil {
		t.Fatal(err)
	}
	if items != 3 || same != 3 {
		t.Errorf("%d of %d items keep their place as the original one", same, items)
	}

	// Gaps and duplicates are allowed; a place is required.
	f.exec(`UPDATE queue_items SET original_position = 7 WHERE session_id = $1`, queued)
	_, err = db.ExecContext(t.Context(), `INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name)
		VALUES ($1, 3, $2, 'd', 'd.mp3')`, queued, lib)
	wantSQLState(t, "no original position", err, "23502")
}
