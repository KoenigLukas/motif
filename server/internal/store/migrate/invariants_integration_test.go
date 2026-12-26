//go:build integration

package migrate_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// Behaviour of the database-enforced invariants the model lists beyond plain
// constraints: the seeded default group, the deferred permission-set
// triggers, the position-clearing trigger and the effective_speaker_use view.

type fixture struct {
	t  *testing.T
	db *sql.DB
}

func (f fixture) id(query string, args ...any) string {
	f.t.Helper()
	var id string
	if err := f.db.QueryRowContext(f.t.Context(), query, args...).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return id
}

func (f fixture) exec(query string, args ...any) {
	f.t.Helper()
	exec(f.t, f.db, query, args...)
}

// user creates a user with its permission set in one transaction and returns
// the user id and the set id.
func (f fixture) user(name string, admin bool) (userID, setID string) {
	f.t.Helper()
	var u, s string
	err := f.db.QueryRowContext(f.t.Context(), `
		WITH u AS (INSERT INTO users (id, username, password_hash, is_admin)
		           VALUES (uuidv7(), $1, 'x', $2) RETURNING id),
		     s AS (INSERT INTO permission_sets (id, user_id) SELECT uuidv7(), id FROM u RETURNING id, user_id)
		SELECT user_id, id FROM s`, name, admin).Scan(&u, &s)
	if err != nil {
		f.t.Fatalf("create user %s: %v", name, err)
	}
	return u, s
}

// group creates a user group with its permission set and returns both ids.
func (f fixture) group(name string) (groupID, setID string) {
	f.t.Helper()
	var g, s string
	err := f.db.QueryRowContext(f.t.Context(), `
		WITH g AS (INSERT INTO user_groups (id, name) VALUES (uuidv7(), $1) RETURNING id),
		     s AS (INSERT INTO permission_sets (id, group_id) SELECT uuidv7(), id FROM g RETURNING id, group_id)
		SELECT group_id, id FROM s`, name).Scan(&g, &s)
	if err != nil {
		f.t.Fatalf("create group %s: %v", name, err)
	}
	return g, s
}

func (f fixture) room(name string) string {
	f.t.Helper()
	return f.id(`INSERT INTO rooms (id, name, created_at, updated_at) VALUES (uuidv7(), $1, now(), now()) RETURNING id`, name)
}

// speaker creates an adopted speaker, optionally in a room ("" for none).
func (f fixture) speaker(name, roomID string) string {
	f.t.Helper()
	return f.speakerIn(name, roomID, "adopted")
}

// speakerIn creates a speaker in the given adoption state.
func (f fixture) speakerIn(name, roomID, state string) string {
	f.t.Helper()
	sum := sha256.Sum256([]byte(name))
	identity := "sha256:" + hex.EncodeToString(sum[:])
	var room any
	if roomID != "" {
		room = roomID
	}
	return f.id(`INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, room_id, updated_at)
		VALUES (uuidv7(), $1, $2, '192.0.2.1', 8443, $3, $4, now()) RETURNING id`, identity, state, name, room)
}

// Verifies: FR-PERM-009 (exactly one default group, created by the first migration), DR-PERM-001
func TestDefaultGroupIsSeeded(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	var groups, sets int
	if err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM user_groups WHERE is_default),
		(SELECT count(*) FROM permission_sets p JOIN user_groups g ON g.id = p.group_id WHERE g.is_default)`).Scan(&groups, &sets); err != nil {
		t.Fatal(err)
	}
	if groups != 1 || sets != 1 {
		t.Errorf("default groups = %d with %d permission sets, want 1 and 1", groups, sets)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_groups (id, name, is_default) VALUES (uuidv7(), 'Second', true)`); err == nil {
		t.Error("a second default group was accepted")
	}
}

// Verifies: DR-PERM-001 (every user and user group has its permission set, checked at commit)
func TestPermissionSetRequiredAtCommit(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	tests := []struct {
		name string
		// setup creates committed rows before the transaction and returns
		// the arguments $1, $2, … of stmts.
		setup   func(f fixture) []any
		stmts   []string
		wantErr bool
	}{
		// Owners losing their set (trigger on permission_sets).
		{
			name: "user's set deleted alone",
			setup: func(f fixture) []any {
				_, set := f.user("lose_set", false)
				return []any{set}
			},
			stmts:   []string{`DELETE FROM permission_sets WHERE id = $1`},
			wantErr: true,
		},
		{
			name: "user deleted, set cascades",
			setup: func(f fixture) []any {
				u, _ := f.user("cascade_user", false)
				return []any{u}
			},
			stmts: []string{`DELETE FROM users WHERE id = $1`},
		},
		{
			name: "user's set and user deleted together",
			setup: func(f fixture) []any {
				u, _ := f.user("delete_both", false)
				return []any{u}
			},
			stmts: []string{`DELETE FROM permission_sets WHERE user_id = $1`, `DELETE FROM users WHERE id = $1`},
		},
		{
			name: "user's set moved to another owner",
			setup: func(f fixture) []any {
				_, set := f.user("moved_set", false)
				return []any{set}
			},
			stmts: []string{
				`INSERT INTO user_groups (id, name) VALUES ('00000000-0000-7000-8000-0000000000c1', 'Takes set')`,
				`UPDATE permission_sets SET user_id = NULL, group_id = '00000000-0000-7000-8000-0000000000c1' WHERE id = $1`,
			},
			wantErr: true,
		},
		{
			name: "group's set deleted alone",
			setup: func(f fixture) []any {
				_, set := f.group("Lose set")
				return []any{set}
			},
			stmts:   []string{`DELETE FROM permission_sets WHERE id = $1`},
			wantErr: true,
		},
		{
			name: "group deleted, set cascades",
			setup: func(f fixture) []any {
				g, _ := f.group("Cascade group")
				return []any{g}
			},
			stmts: []string{`DELETE FROM user_groups WHERE id = $1`},
		},
		// New owners without a set (triggers on users and user_groups).
		{
			name:    "user without set",
			stmts:   []string{`INSERT INTO users (id, username, password_hash) VALUES ('00000000-0000-7000-8000-0000000000a1', 'noset', 'x')`},
			wantErr: true,
		},
		{
			name: "user with set inserted later in the transaction",
			stmts: []string{
				`INSERT INTO users (id, username, password_hash) VALUES ('00000000-0000-7000-8000-0000000000a2', 'withset', 'x')`,
				`INSERT INTO permission_sets (id, user_id) VALUES (uuidv7(), '00000000-0000-7000-8000-0000000000a2')`,
			},
		},
		{
			name: "user inserted and deleted again",
			stmts: []string{
				`INSERT INTO users (id, username, password_hash) VALUES ('00000000-0000-7000-8000-0000000000a3', 'gone', 'x')`,
				`DELETE FROM users WHERE id = '00000000-0000-7000-8000-0000000000a3'`,
			},
		},
		{
			name:    "group without set",
			stmts:   []string{`INSERT INTO user_groups (id, name) VALUES ('00000000-0000-7000-8000-0000000000b1', 'No set')`},
			wantErr: true,
		},
		{
			name: "group with set",
			stmts: []string{
				`INSERT INTO user_groups (id, name) VALUES ('00000000-0000-7000-8000-0000000000b2', 'With set')`,
				`INSERT INTO permission_sets (id, group_id) VALUES (uuidv7(), '00000000-0000-7000-8000-0000000000b2')`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var args []any
			if tt.setup != nil {
				args = tt.setup(fixture{t, db})
			}
			tx, err := db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range tt.stmts {
				if _, err := tx.ExecContext(t.Context(), s, argsFor(s, args)...); err != nil {
					_ = tx.Rollback()
					t.Fatalf("%s: %v", s, err)
				}
			}
			err = tx.Commit()
			if (err != nil) != tt.wantErr {
				t.Errorf("commit error = %v, want error %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "has no permission set") {
				t.Errorf("commit error = %v, want the permission-set trigger's message", err)
			}
		})
	}
}

// argsFor passes only as many arguments as the statement's highest $n uses.
func argsFor(stmt string, args []any) []any {
	n := 0
	for i := len(args); i > 0; i-- {
		if strings.Contains(stmt, "$"+strconv.Itoa(i)) {
			n = i
			break
		}
	}
	return args[:n]
}

// Verifies: FR-SPKR-009 (a move clears the old placement)
func TestRoomChangeClearsPosition(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	f := fixture{t, db}
	kitchen, hall, attic := f.room("Kitchen"), f.room("Hall"), f.room("Attic")
	f.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 500, 400, now()), ($2, 300, 300, now())`, kitchen, hall)
	moved, renamed := f.speaker("moved", kitchen), f.speaker("renamed", kitchen)
	unassigned := f.speaker("unassigned", kitchen)
	// orphan sits in the attic (no plan) but has a position on the kitchen
	// plan, so only the trigger, not the room_plans cascade, can clear it when
	// the attic is deleted and ON DELETE SET NULL clears the speaker's room.
	orphan := f.speaker("orphan", attic)
	f.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y)
		VALUES ($1, $5, 10, 20), ($2, $5, 30, 40), ($3, $5, 50, 60), ($4, $5, 70, 80)`,
		moved, renamed, unassigned, orphan, kitchen)

	tests := []struct {
		name   string
		change func()
		gone   string
	}{
		{name: "moved to another room", gone: moved, change: func() {
			f.exec(`UPDATE speakers SET room_id = $1 WHERE id = $2`, hall, moved)
		}},
		{name: "room_id set to NULL", gone: unassigned, change: func() {
			f.exec(`UPDATE speakers SET room_id = NULL WHERE id = $1`, unassigned)
		}},
		{name: "room deleted, ON DELETE SET NULL", gone: orphan, change: func() {
			f.exec(`DELETE FROM rooms WHERE id = $1`, attic)
		}},
		{name: "other column updated, room_id unchanged", change: func() {
			f.exec(`UPDATE speakers SET name = 'renamed again', room_id = room_id WHERE id = $1`, renamed)
		}},
	}
	for _, tt := range tests {
		before := queryStrings(t, db, `SELECT speaker_id::text FROM speaker_positions`)
		tt.change()
		after := queryStrings(t, db, `SELECT speaker_id::text FROM speaker_positions`)
		want := slices.DeleteFunc(slices.Clone(before), func(s string) bool { return s == tt.gone })
		if !slices.Equal(slices.Sorted(slices.Values(after)), slices.Sorted(slices.Values(want))) {
			t.Errorf("%s: positions = %v, want %v", tt.name, after, want)
		}
	}
	if got := queryStrings(t, db, `SELECT speaker_id::text FROM speaker_positions`); !slices.Equal(got, []string{renamed}) {
		t.Errorf("remaining positions = %v, want only %s", got, renamed)
	}
}

// Verifies: FR-PERM-003, FR-PERM-007, FR-PERM-011 (effective Use covers adopted speakers only, owner decision of 2026-11-19)
func TestEffectiveSpeakerUseOnlyAdopted(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	f := fixture{t, db}
	user, set := f.user("dora", false)
	admin, _ := f.user("root", true)
	group, groupSet := f.group("G")
	f.exec(`INSERT INTO user_group_members (group_id, user_id) VALUES ($1, $2)`, group, user)

	adopted := f.speaker("adopted", "")
	pending, rejected := f.speakerIn("pending", "", "pending"), f.speakerIn("rejected", "", "rejected")
	sg := f.id(`INSERT INTO speaker_groups (id, name, created_at, updated_at) VALUES (uuidv7(), 'Mixed', now(), now()) RETURNING id`)
	// Every grant path names the non-adopted speakers: own set, group set and
	// speaker-group membership. A room cannot hold them (CHECK on speakers).
	f.exec(`INSERT INTO speaker_grants (permission_set_id, speaker_id) VALUES ($1, $3), ($1, $4), ($2, $3), ($2, $4), ($1, $5)`,
		set, groupSet, pending, rejected, adopted)
	f.exec(`INSERT INTO speaker_group_members (group_id, speaker_id) VALUES ($1, $2), ($1, $3)`, sg, pending, rejected)
	f.exec(`INSERT INTO speaker_group_grants (permission_set_id, speaker_group_id) VALUES ($1, $2)`, set, sg)

	for _, who := range []struct{ name, id string }{{"user", user}, {"admin", admin}} {
		got := queryStrings(t, db, `SELECT speaker_id::text FROM effective_speaker_use WHERE user_id = $1`, who.id)
		if !slices.Equal(got, []string{adopted}) {
			t.Errorf("%s: %v, want only the adopted speaker %s (pending %s, rejected %s must not appear)", who.name, got, adopted, pending, rejected)
		}
	}
}

// Verifies: FR-PERM-003 (grants from groups add up, overlaps appear once), FR-PERM-007 (Use derived from room and speaker group), FR-PERM-011
func TestEffectiveSpeakerUse(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)
	f := fixture{t, db}

	bert, _ := f.user("bert", false)
	carol, carolSet := f.user("carol", false)
	admin, _ := f.user("admin", true)
	groupA, setA := f.group("A")
	groupB, setB := f.group("B")
	f.exec(`INSERT INTO user_group_members (group_id, user_id) VALUES ($1, $3), ($2, $3)`, groupA, groupB, bert)

	living := f.room("Living")
	s1, s2, s3 := f.speaker("s1", ""), f.speaker("s2", ""), f.speaker("s3", living)
	s4, s5 := f.speaker("s4", living), f.speaker("s5", "")
	sg := f.id(`INSERT INTO speaker_groups (id, name, created_at, updated_at) VALUES (uuidv7(), 'Upstairs', now(), now()) RETURNING id`)
	f.exec(`INSERT INTO speaker_group_members (group_id, speaker_id) VALUES ($1, $2)`, sg, s5)

	// Bert: speaker 1 via group A, speaker 2 via group B, speaker 1 again via B.
	f.exec(`INSERT INTO speaker_grants (permission_set_id, speaker_id) VALUES ($1, $3), ($2, $4), ($2, $3)`, setA, setB, s1, s2)
	// Carol: the room (s3, s4), the speaker group (s5) and s4 directly.
	f.exec(`INSERT INTO room_grants (permission_set_id, room_id) VALUES ($1, $2)`, carolSet, living)
	f.exec(`INSERT INTO speaker_group_grants (permission_set_id, speaker_group_id) VALUES ($1, $2)`, carolSet, sg)
	f.exec(`INSERT INTO speaker_grants (permission_set_id, speaker_id) VALUES ($1, $2)`, carolSet, s4)

	use := func(user string) []string {
		return slices.Sorted(slices.Values(queryStrings(t, db,
			`SELECT speaker_id::text FROM effective_speaker_use WHERE user_id = $1`, user)))
	}
	sorted := func(ids ...string) []string { return slices.Sorted(slices.Values(ids)) }

	if got, want := use(bert), sorted(s1, s2); !slices.Equal(got, want) {
		t.Errorf("bert: %v, want %v (each once)", got, want)
	}
	if got, want := use(carol), sorted(s3, s4, s5); !slices.Equal(got, want) {
		t.Errorf("carol: %v, want %v", got, want)
	}
	if got, want := use(admin), sorted(s1, s2, s3, s4, s5); !slices.Equal(got, want) {
		t.Errorf("admin: %v, want every speaker %v", got, want)
	}

	// FR-PERM-007: removing both speakers from the room keeps only the direct grant.
	f.exec(`UPDATE speakers SET room_id = NULL WHERE room_id = $1`, living)
	if got, want := use(carol), sorted(s4, s5); !slices.Equal(got, want) {
		t.Errorf("carol after the room was emptied: %v, want %v", got, want)
	}
}
