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

// Verifies: DR-AUDIO-003, FR-AUDIO-017, FR-AUDIO-022 (migration 0003 leaves
// the new columns of an existing session null and its CHECKs hold)
func TestMigration0003UpgradesFilled0002(t *testing.T) {
	t.Parallel()
	db, _ := storetest.EmptyDB(t)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_initial.sql", "0002_library_upload_order_covers_grants.sql"} {
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	if _, err := migrate.Up(t.Context(), db, migrate.Options{FS: old}); err != nil {
		t.Fatalf("Up to 0002: %v", err)
	}
	f := fixture{t: t, db: db}
	speakerID := f.speaker("Kitchen", "")
	sessionID := f.id(`INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, source, display_name,
		lifecycle, source_status, coordinator, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Kitchen', 'active', 'connected', 'server', now()) RETURNING id`, speakerID)

	res, err := migrate.Up(t.Context(), db, migrate.Options{})
	if err != nil {
		t.Fatalf("Up to newest: %v", err)
	}
	if res.From != 2 || len(res.Applied) == 0 || res.Applied[0] != "0003_repeat_and_duration.sql" {
		t.Fatalf("result = %+v, want 0003 applied first from version 2", res)
	}
	var duration *int64
	var repeat *string
	if err := db.QueryRowContext(t.Context(), `SELECT media_duration_ms, repeat_mode FROM playback_sessions WHERE id = $1`,
		sessionID).Scan(&duration, &repeat); err != nil {
		t.Fatal(err)
	}
	if duration != nil || repeat != nil {
		t.Errorf("existing session: duration %v, repeat %v, want both null", duration, repeat)
	}

	for _, mode := range []string{"off", "all", "one"} {
		f.exec(`UPDATE playback_sessions SET repeat_mode = $2, media_duration_ms = 1000 WHERE id = $1`, sessionID, mode)
	}
	_, err = db.ExecContext(t.Context(), `UPDATE playback_sessions SET repeat_mode = 'two' WHERE id = $1`, sessionID)
	wantSQLState(t, "unknown repeat mode", err, "23514")
	_, err = db.ExecContext(t.Context(), `UPDATE playback_sessions SET media_duration_ms = 999 WHERE id = $1`, sessionID)
	wantSQLState(t, "duration below one second", err, "23514")
}
