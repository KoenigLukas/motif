//go:build integration

package migrate_test

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
	"github.com/KoenigLukas/motif/server/migrations"
)

// only0001 is the embedded migration set cut back to 0001, so a test can build
// a database as it was before migration 0002.
func only0001(t *testing.T) fs.FS {
	t.Helper()
	data, err := fs.ReadFile(migrations.FS, "0001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"0001_initial.sql": &fstest.MapFile{Data: data}}
}

// wantSQLState fails unless err is a PostgreSQL error with the given code.
func wantSQLState(t *testing.T, what string, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Errorf("%s: error = %v, want SQLSTATE %s", what, err, code)
	}
}

// Verifies: DR-AUDIO-002, DR-AUDIO-003, DR-AUDIO-004, DR-PERM-002 (migration
// 0002 upgrades a filled 0001 database: existing rows take the defaults, the
// new constraints hold and deleting a library cascades to its grants and
// saved order), FR-AUDIO-018, FR-AUDIO-020, FR-AUDIO-021, FR-PERM-002
func TestMigration0002UpgradesFilled0001(t *testing.T) {
	t.Parallel()
	db, _ := storetest.EmptyDB(t)
	if _, err := migrate.Up(t.Context(), db, migrate.Options{FS: only0001(t)}); err != nil {
		t.Fatalf("Up to 0001: %v", err)
	}
	if got := recordedVersion(t, db); got != 1 {
		t.Fatalf("recorded version = %d, want 1", got)
	}
	f := fixture{t: t, db: db}

	// Data at version 1: a user with grants, two libraries, a live session
	// with one queued item from the first library.
	_, setID := f.user("alice", false)
	speakerID := f.speaker("Kitchen", "")
	f.exec(`INSERT INTO speaker_grants (permission_set_id, speaker_id) VALUES ($1, $2)`, setID, speakerID)
	libA := f.id(`INSERT INTO audio_libraries (id, name, kind, root_path, created_at, updated_at)
		VALUES (uuidv7(), 'Music', 'server_folder', '/music', now(), now()) RETURNING id`)
	libB := f.id(`INSERT INTO audio_libraries (id, name, kind, root_path, expected_mount_source, created_at, updated_at)
		VALUES (uuidv7(), 'NAS', 'nas_mount', '/mnt/nas', '//nas/music', now(), now()) RETURNING id`)
	sessionID := f.id(`INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_speaker_id, source, display_name,
		lifecycle, source_status, coordinator, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Kitchen', 'active', 'playing', 'server', now()) RETURNING id`, speakerID)
	f.exec(`INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name)
		VALUES ($1, 0, $2, 'ref-a', 'a.mp3')`, sessionID, libA)

	res, err := migrate.Up(t.Context(), db, migrate.Options{})
	if err != nil {
		t.Fatalf("Up to newest: %v", err)
	}
	if res.From != 1 || len(res.Applied) == 0 || res.Applied[0] != "0002_library_upload_order_covers_grants.sql" {
		t.Fatalf("result = %+v, want 0002 applied first from version 1", res)
	}

	// Existing rows take the defaults.
	var libs, serverCreated, writable int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*), count(*) FILTER (WHERE server_created),
		count(*) FILTER (WHERE writable) FROM audio_libraries`).Scan(&libs, &serverCreated, &writable); err != nil {
		t.Fatal(err)
	}
	if libs != 2 || serverCreated != 0 || writable != 0 {
		t.Errorf("libraries = %d, server_created = %d, writable = %d, want 2 0 0", libs, serverCreated, writable)
	}
	var cover *string
	var fileName string
	if err := db.QueryRowContext(t.Context(), `SELECT file_name, cover_ref FROM queue_items WHERE session_id = $1`,
		sessionID).Scan(&fileName, &cover); err != nil {
		t.Fatal(err)
	}
	if fileName != "a.mp3" || cover != nil {
		t.Errorf("queue item = %q cover %v, want a.mp3 with no cover", fileName, cover)
	}
	var speakerGrants int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM speaker_grants WHERE permission_set_id = $1`,
		setID).Scan(&speakerGrants); err != nil {
		t.Fatal(err)
	}
	if speakerGrants != 1 {
		t.Errorf("speaker grants = %d, want 1", speakerGrants)
	}

	// The new columns are usable.
	f.exec(`UPDATE queue_items SET cover_ref = 'cover-a' WHERE session_id = $1`, sessionID)
	f.exec(`UPDATE audio_libraries SET server_created = true, writable = true WHERE id = $1`, libA)

	// CHECK (NOT server_created OR kind = 'server_folder').
	_, err = db.ExecContext(t.Context(), `UPDATE audio_libraries SET server_created = true WHERE id = $1`, libB)
	wantSQLState(t, "server_created nas_mount", err, "23514")

	// library_grants: key, FKs, default.
	f.exec(`INSERT INTO library_grants (permission_set_id, library_id) VALUES ($1, $2), ($1, $3)`, setID, libA, libB)
	_, err = db.ExecContext(t.Context(), `INSERT INTO library_grants (permission_set_id, library_id, can_manage)
		VALUES ($1, $2, true)`, setID, libA)
	wantSQLState(t, "duplicate library grant", err, "23505")
	_, err = db.ExecContext(t.Context(), `INSERT INTO library_grants (permission_set_id, library_id)
		VALUES ($1, uuidv7())`, setID)
	wantSQLState(t, "grant on unknown library", err, "23503")
	_, err = db.ExecContext(t.Context(), `INSERT INTO library_grants (permission_set_id, library_id)
		VALUES (uuidv7(), $1)`, libA)
	wantSQLState(t, "grant in unknown permission set", err, "23503")
	var manage bool
	if err := db.QueryRowContext(t.Context(), `SELECT can_manage FROM library_grants WHERE library_id = $1`,
		libA).Scan(&manage); err != nil {
		t.Fatal(err)
	}
	if manage {
		t.Error("can_manage defaults to true, want false")
	}

	// library_folder_order: positions unique per folder, an entry once per
	// folder, the same entry and position allowed in another folder.
	f.exec(`INSERT INTO library_folder_order (library_id, folder_ref, position, item_ref)
		VALUES ($1, '', 0, 'x'), ($1, '', 1, 'y'), ($1, 'sub', 0, 'x'), ($2, '', 0, 'x')`, libA, libB)
	_, err = db.ExecContext(t.Context(), `INSERT INTO library_folder_order (library_id, folder_ref, position, item_ref)
		VALUES ($1, '', 1, 'z')`, libA)
	wantSQLState(t, "duplicate position", err, "23505")
	_, err = db.ExecContext(t.Context(), `INSERT INTO library_folder_order (library_id, folder_ref, position, item_ref)
		VALUES ($1, '', 2, 'y')`, libA)
	wantSQLState(t, "duplicate entry", err, "23505")
	_, err = db.ExecContext(t.Context(), `INSERT INTO library_folder_order (library_id, folder_ref, position, item_ref)
		VALUES (uuidv7(), '', 0, 'x')`)
	wantSQLState(t, "order in unknown library", err, "23503")

	// A queued library still cannot be deleted (queue_items RESTRICT).
	_, err = db.ExecContext(t.Context(), `DELETE FROM audio_libraries WHERE id = $1`, libA)
	wantSQLState(t, "delete queued library", err, "23001")

	// Deleting a library cascades to its grants and its saved order only.
	f.exec(`DELETE FROM audio_libraries WHERE id = $1`, libB)
	var grantsB, orderB, grantsA, orderA int
	if err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM library_grants WHERE library_id = $1),
		(SELECT count(*) FROM library_folder_order WHERE library_id = $1),
		(SELECT count(*) FROM library_grants WHERE library_id = $2),
		(SELECT count(*) FROM library_folder_order WHERE library_id = $2)`, libB, libA).
		Scan(&grantsB, &orderB, &grantsA, &orderA); err != nil {
		t.Fatal(err)
	}
	if grantsB != 0 || orderB != 0 || grantsA != 1 || orderA != 3 {
		t.Errorf("after deleting NAS: grants/order of NAS = %d/%d, of Music = %d/%d, want 0/0 and 1/3",
			grantsB, orderB, grantsA, orderA)
	}

	// Deleting a permission set's owner cascades to its library grants.
	f.exec(`DELETE FROM users WHERE username = 'alice'`)
	var grantsLeft int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM library_grants`).Scan(&grantsLeft); err != nil {
		t.Fatal(err)
	}
	if grantsLeft != 0 {
		t.Errorf("library grants after deleting the user = %d, want 0", grantsLeft)
	}
}
