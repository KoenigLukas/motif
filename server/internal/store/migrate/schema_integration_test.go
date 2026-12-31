//go:build integration

package migrate_test

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// symbolCheck is the CHECK of the symbol of rooms, speaker groups and
// libraries: the
// values of EntitySymbol in app-api.yaml, taken from the generated rule, so a
// symbol added to the contract without a migration, or to a migration
// without the contract, fails the schema comparison (D-236, ADR 0118).
var symbolCheck = "symbol IN ('" + strings.Join(appapi.RuleEntitySymbolEnum, "','") + "')"

// The migration-versus-model suite (ADR 0019, CON-SYS-003): the expected
// schema below is written from contracts/data-model.md, table by table and in
// the model's notation, so a reviewer can compare it line by line with the
// model. The test reads the migrated schema from pg_catalog and compares.
// CHECK and index definitions are normalized by PostgreSQL itself: the test
// adds the expected ones to a scratch copy of the table and compares
// PostgreSQL's rendering of both.

const (
	uuidT  = "uuid"
	textT  = "text"
	byteaT = "bytea"
	boolT  = "boolean"
	tstz   = "timestamp with time zone"
	inetT  = "inet"
	intT   = "integer"
	smallT = "smallint"
	bigT   = "bigint"
	jsonbT = "jsonb"
	realT  = "real"
)

type col struct {
	name     string
	typ      string
	nullable bool
	def      string // as PostgreSQL renders it, "" for none
}

type fk struct {
	cols     string // comma-separated
	ref      string // table(columns)
	onDelete string // CASCADE, SET NULL, RESTRICT or NO ACTION
}

type idx struct {
	unique bool
	on     string // key columns or expressions
	where  string // partial-index predicate, "" for none
}

type tableSpec struct {
	name    string
	cols    []col
	pk      string // comma-separated
	fks     []fk
	checks  []string // the expression inside CHECK (...)
	indexes []idx    // every index except the primary key, including UNIQUE constraints
}

// Helpers keep the column list close to the model's tables.
func notNull(name, typ string) col         { return col{name: name, typ: typ} }
func notNullDef(name, typ, def string) col { return col{name: name, typ: typ, def: def} }
func null(name, typ string) col            { return col{name: name, typ: typ, nullable: true} }
func unique(on string) idx                 { return idx{unique: true, on: on} }
func uniqueWhere(on, where string) idx     { return idx{unique: true, on: on, where: where} }
func index(on string) idx                  { return idx{on: on} }
func ref(cols, refTable, onDelete string) fk {
	return fk{cols: cols, ref: refTable, onDelete: onDelete}
}

var expectedSchema = []tableSpec{
	// 2. Accounts and sign-in
	{
		name: "users",
		cols: []col{
			notNull("id", uuidT),
			notNull("username", textT),
			notNull("password_hash", textT),
			null("reset_code_hmac", byteaT),
			notNullDef("is_admin", boolT, "false"),
			null("avatar", textT),
			notNullDef("created_at", tstz, "now()"),
			notNullDef("updated_at", tstz, "now()"),
		},
		pk:      "id",
		checks:  []string{`username ~ '^[A-Za-z0-9._-]{3,32}$'`, `avatar ~ '^[a-z0-9-]{1,32}$'`},
		indexes: []idx{unique("lower(username)")},
	},
	{
		name: "auth_sessions",
		cols: []col{
			notNull("id", uuidT),
			notNull("user_id", uuidT),
			notNull("access_hmac", byteaT),
			notNull("access_expires_at", tstz),
			notNull("refresh_hmac", byteaT),
			null("previous_refresh_hmac", byteaT),
			notNull("refresh_idle_expires_at", tstz),
			null("device_label", textT),
			notNull("created_at", tstz),
			notNull("last_refreshed_at", tstz),
		},
		pk:      "id",
		fks:     []fk{ref("user_id", "users(id)", "CASCADE")},
		checks:  []string{`length(device_label) <= 100`},
		indexes: []idx{unique("access_hmac"), unique("refresh_hmac"), unique("previous_refresh_hmac"), index("user_id")},
	},
	{
		name: "device_tokens", // D-272
		cols: []col{
			notNull("id", uuidT),
			notNull("user_id", uuidT),
			notNull("token_hmac", byteaT),
			notNull("name", textT),
			notNull("created_at", tstz),
			notNull("last_used_at", tstz),
		},
		pk:      "id",
		fks:     []fk{ref("user_id", "users(id)", "CASCADE")},
		checks:  []string{`length(name) BETWEEN 1 AND 100`},
		indexes: []idx{unique("token_hmac"), index("user_id")},
	},
	{
		name: "invitations",
		cols: []col{
			notNull("id", uuidT),
			notNull("token_hmac", byteaT),
			null("created_by", uuidT),
			notNull("created_at", tstz),
			notNull("expires_at", tstz),
			null("revoked_at", tstz),
			null("redeemed_at", tstz),
			null("redeemed_user_id", uuidT),
			null("note", textT), // migration 0012 (D-271)
		},
		pk: "id",
		fks: []fk{
			ref("created_by", "users(id)", "SET NULL"),
			ref("redeemed_user_id", "users(id)", "SET NULL"),
		},
		checks:  []string{`redeemed_at IS NULL OR revoked_at IS NULL`, `length(note) BETWEEN 1 AND 100`},
		indexes: []idx{unique("token_hmac")},
	},
	{
		name: "recovery_links",
		cols: []col{
			notNull("id", uuidT),
			notNull("user_id", uuidT),
			notNull("token_hmac", byteaT),
			null("created_by", uuidT),
			notNull("created_at", tstz),
			notNull("expires_at", tstz),
			null("consumed_at", tstz),
			null("revoked_at", tstz),
		},
		pk: "id",
		fks: []fk{
			ref("user_id", "users(id)", "CASCADE"),
			ref("created_by", "users(id)", "SET NULL"),
		},
		indexes: []idx{unique("token_hmac")},
	},

	// 3. Permissions and user groups
	{
		name: "user_groups",
		cols: []col{
			notNull("id", uuidT),
			notNull("name", textT),
			notNullDef("is_default", boolT, "false"),
			notNullDef("created_at", tstz, "now()"),
			notNullDef("updated_at", tstz, "now()"),
		},
		pk:      "id",
		checks:  []string{`length(name) BETWEEN 1 AND 100`},
		indexes: []idx{unique("lower(name)"), uniqueWhere("is_default", "is_default")},
	},
	{
		name: "user_group_members",
		cols: []col{notNull("group_id", uuidT), notNull("user_id", uuidT)},
		pk:   "group_id,user_id",
		fks: []fk{
			ref("group_id", "user_groups(id)", "CASCADE"),
			ref("user_id", "users(id)", "CASCADE"),
		},
		indexes: []idx{index("user_id")},
	},
	{
		name: "permission_sets",
		cols: []col{notNull("id", uuidT), null("user_id", uuidT), null("group_id", uuidT)},
		pk:   "id",
		fks: []fk{
			ref("user_id", "users(id)", "CASCADE"),
			ref("group_id", "user_groups(id)", "CASCADE"),
		},
		checks:  []string{`num_nonnulls(user_id, group_id) = 1`},
		indexes: []idx{unique("user_id"), unique("group_id")},
	},
	{
		name: "speaker_grants",
		cols: []col{notNull("permission_set_id", uuidT), notNull("speaker_id", uuidT), notNullDef("can_manage", boolT, "false")},
		pk:   "permission_set_id,speaker_id",
		fks: []fk{
			ref("permission_set_id", "permission_sets(id)", "CASCADE"),
			ref("speaker_id", "speakers(id)", "CASCADE"),
		},
		indexes: []idx{index("speaker_id")},
	},
	{
		name: "room_grants",
		cols: []col{notNull("permission_set_id", uuidT), notNull("room_id", uuidT), notNullDef("can_manage", boolT, "false")},
		pk:   "permission_set_id,room_id",
		fks: []fk{
			ref("permission_set_id", "permission_sets(id)", "CASCADE"),
			ref("room_id", "rooms(id)", "CASCADE"),
		},
		indexes: []idx{index("room_id")},
	},
	{
		name: "speaker_group_grants",
		cols: []col{notNull("permission_set_id", uuidT), notNull("speaker_group_id", uuidT), notNullDef("can_manage", boolT, "false")},
		pk:   "permission_set_id,speaker_group_id",
		fks: []fk{
			ref("permission_set_id", "permission_sets(id)", "CASCADE"),
			ref("speaker_group_id", "speaker_groups(id)", "CASCADE"),
		},
		indexes: []idx{index("speaker_group_id")},
	},
	{
		name: "library_grants", // D-176, migration 0002
		cols: []col{notNull("permission_set_id", uuidT), notNull("library_id", uuidT), notNullDef("can_manage", boolT, "false")},
		pk:   "permission_set_id,library_id",
		fks: []fk{
			ref("permission_set_id", "permission_sets(id)", "CASCADE"),
			ref("library_id", "audio_libraries(id)", "CASCADE"),
		},
		indexes: []idx{index("library_id")},
	},

	// 4. Speakers, rooms and speaker groups
	{
		name: "speakers",
		cols: []col{
			notNull("id", uuidT),
			notNull("node_identity", textT),
			notNullDef("adoption_state", textT, "'pending'::text"),
			notNull("address", inetT),
			null("pairing_code_hmac", byteaT),
			null("pairing_code_expires_at", tstz),
			null("credential_hmac", byteaT),
			null("credential_first_used_at", tstz),
			notNull("node_api_port", intT),
			notNull("name", textT),
			null("description", textT),
			null("room_id", uuidT),
			null("output_method", textT),
			notNullDef("saved_volume", smallT, "100"),
			notNullDef("first_seen_at", tstz, "now()"),
			null("last_heartbeat_at", tstz),
			null("adopted_at", tstz),
			notNull("updated_at", tstz),
			null("identity_conflict_at", tstz),       // migration 0006 (D-227)
			null("identity_conflict_address", inetT), // migration 0006 (D-227)
		},
		pk:  "id",
		fks: []fk{ref("room_id", "rooms(id)", "SET NULL")},
		checks: []string{
			`node_identity ~ '^sha256:[0-9a-f]{64}$'`,
			`adoption_state IN ('pending','adopted','rejected')`,
			`node_api_port BETWEEN 1 AND 65535`,
			`length(name) BETWEEN 1 AND 100`,
			`length(description) <= 1000`,
			`saved_volume BETWEEN 0 AND 100`,
			`adoption_state = 'adopted' OR credential_hmac IS NULL`,
			`credential_first_used_at IS NULL OR credential_hmac IS NOT NULL`,
			`adoption_state = 'pending' OR pairing_code_hmac IS NULL`,
			`adoption_state = 'adopted' OR room_id IS NULL`,
			`(identity_conflict_at IS NULL) = (identity_conflict_address IS NULL)`,
		},
		indexes: []idx{
			unique("node_identity"),
			uniqueWhere("lower(name)", "adoption_state = 'adopted'"),
			index("room_id"),
		},
	},
	{
		name: "rooms",
		cols: []col{
			notNull("id", uuidT),
			notNull("name", textT),
			null("description", textT),
			notNull("created_at", tstz),
			notNull("updated_at", tstz),
			null("symbol", textT),   // migration 0008 (D-236)
			null("floor_id", uuidT), // migration 0023 (D-288)
			null("place_x", intT),   // migration 0023 (D-288)
			null("place_z", intT),   // migration 0023 (D-288)
		},
		pk:  "id",
		fks: []fk{ref("floor_id", "floors(id)", "SET NULL")},
		checks: []string{
			`length(name) BETWEEN 1 AND 100`, `length(description) <= 1000`, symbolCheck,
			`place_x BETWEEN -10000 AND 10000`, `place_z BETWEEN -10000 AND 10000`, `(place_x IS NULL) = (place_z IS NULL)`,
		},
		indexes: []idx{unique("lower(name)"), index("floor_id")},
	},
	{
		name: "floors", // migration 0023 (D-288)
		cols: []col{
			notNull("id", uuidT), notNull("name", textT), notNull("position", intT),
			notNull("created_at", tstz), notNull("updated_at", tstz),
		},
		pk:      "id",
		checks:  []string{`length(name) BETWEEN 1 AND 100`, `"position" >= 0`},
		indexes: []idx{unique("lower(name)"), unique("position")},
	},
	{
		name: "remembered_phones", // migration 0010 (D-253)
		cols: []col{
			notNull("id", uuidT),
			notNull("user_id", uuidT),
			notNull("speaker_id", uuidT),
			notNull("node_phone_id", uuidT),
			null("name", textT),
			notNull("paired_at", tstz),
			notNull("last_used_at", tstz),
		},
		pk:      "id",
		fks:     []fk{ref("user_id", "users(id)", "CASCADE"), ref("speaker_id", "speakers(id)", "CASCADE")},
		checks:  []string{`length(name) BETWEEN 1 AND 100`},
		indexes: []idx{unique("speaker_id, node_phone_id"), index("user_id, speaker_id")},
	},
	{
		name: "room_plans",
		cols: []col{
			notNull("room_id", uuidT),
			notNull("width", intT),
			notNull("height", intT),
			notNull("updated_at", tstz),
		},
		pk:     "room_id",
		fks:    []fk{ref("room_id", "rooms(id)", "CASCADE")},
		checks: []string{`width BETWEEN 1 AND 10000`, `height BETWEEN 1 AND 10000`},
	},
	{
		name: "speaker_positions",
		cols: []col{
			notNull("speaker_id", uuidT),
			notNull("room_id", uuidT),
			notNull("x", intT),
			notNull("y", intT),
		},
		pk: "speaker_id",
		fks: []fk{
			ref("speaker_id", "speakers(id)", "CASCADE"),
			ref("room_id", "room_plans(room_id)", "CASCADE"),
		},
		checks: []string{`x >= 0 AND y >= 0`},
	},
	{
		name: "speaker_groups",
		cols: []col{
			notNull("id", uuidT),
			notNull("name", textT),
			null("description", textT),
			notNull("created_at", tstz),
			notNull("updated_at", tstz),
			null("symbol", textT), // migration 0008 (D-236)
		},
		pk:      "id",
		checks:  []string{`length(name) BETWEEN 1 AND 100`, `length(description) <= 1000`, symbolCheck},
		indexes: []idx{unique("lower(name)")},
	},
	{
		name: "speaker_group_members",
		cols: []col{notNull("group_id", uuidT), notNull("speaker_id", uuidT)},
		pk:   "group_id,speaker_id",
		fks: []fk{
			ref("group_id", "speaker_groups(id)", "CASCADE"),
			ref("speaker_id", "speakers(id)", "CASCADE"),
		},
		indexes: []idx{index("speaker_id")},
	},

	// 5. Audio libraries
	{
		name: "audio_libraries",
		cols: []col{
			notNull("id", uuidT),
			notNull("name", textT),
			notNull("kind", textT),
			notNull("root_path", textT),
			null("expected_mount_source", textT),
			notNullDef("enabled", boolT, "true"),
			notNullDef("published", boolT, "false"),
			notNullDef("availability", textT, "'unknown'::text"),
			null("availability_checked_at", tstz),
			notNull("created_at", tstz),
			notNull("updated_at", tstz),
			// Added by migration 0002 (D-176). ALTER TABLE appends, so they
			// follow updated_at here; the model lists them after root_path.
			notNullDef("server_created", boolT, "false"),
			notNullDef("writable", boolT, "false"),
			null("symbol", textT), // migration 0011 (D-269)
		},
		pk: "id",
		checks: []string{
			`length(name) BETWEEN 1 AND 100`,
			`kind IN ('server_folder','nas_mount')`,
			`availability IN ('unknown','available','unavailable')`,
			`kind <> 'nas_mount' OR expected_mount_source IS NOT NULL`,
			`NOT server_created OR kind = 'server_folder'`,
			symbolCheck,
		},
		indexes: []idx{unique("lower(name)")},
	},
	{
		name: "library_folder_order", // D-176, migration 0002
		cols: []col{
			notNull("library_id", uuidT),
			notNull("folder_ref", textT),
			notNull("position", intT),
			notNull("item_ref", textT),
		},
		pk:      "library_id,folder_ref,position",
		fks:     []fk{ref("library_id", "audio_libraries(id)", "CASCADE")},
		indexes: []idx{unique("library_id, folder_ref, item_ref")},
	},

	// Music, migration 0015 (ADR 0182)
	{
		name: "music_tracks",
		cols: []col{
			notNull("library_id", uuidT), notNull("item_id", textT), notNull("folder", textT), notNull("file_name", textT),
			notNull("title", textT), notNull("tagged", boolT), notNull("artist", textT), notNull("artist_name", textT),
			notNull("artist_id", textT), notNull("album", textT), notNull("album_artist", textT), notNull("album_artist_id", textT),
			notNull("album_id", textT), notNull("genre", textT), notNull("year", intT), notNull("track_number", intT),
			notNull("disc_number", intT), notNull("duration_ms", bigT), notNull("size_bytes", bigT), notNull("modified_at", tstz),
			notNull("added_at", tstz), notNull("cover_item_id", textT), notNull("playable", boolT), notNull("artist_key", textT),
			notNull("sort_title", textT), notNull("sort_artist", textT), notNull("sort_album", textT), notNull("search", textT),
			null("loudness", realT), null("peak", realT), null("gone_at", tstz), null("copy_of", textT),
		},
		pk:      "library_id,item_id",
		fks:     []fk{ref("library_id", "audio_libraries(id)", "CASCADE"), ref("library_id,copy_of", "music_tracks(library_id,item_id)", "SET NULL")},
		indexes: []idx{index("album_id"), index("artist_id"), {on: "library_id,copy_of", where: "copy_of IS NOT NULL"}},
	},
	{
		name:   "music_settings",
		cols:   []col{notNullDef("only_row", boolT, "true"), notNullDef("even_loudness", boolT, "true"), notNullDef("online_lyrics", boolT, "false")},
		pk:     "only_row",
		checks: []string{"only_row"},
	},
	{
		name: "music_edits",
		cols: []col{
			notNull("library_id", uuidT), notNull("item_id", textT), null("title", textT), null("artist", textT), null("album", textT),
			null("album_artist", textT), null("genre", textT), null("year", intT), null("track_number", intT), notNull("edited_at", tstz),
		},
		pk:  "library_id,item_id",
		fks: []fk{ref("library_id,item_id", "music_tracks(library_id,item_id)", "CASCADE")},
	},
	{
		name: "music_favourites",
		cols: []col{notNull("user_id", uuidT), notNull("library_id", uuidT), notNull("item_id", textT), notNull("created_at", tstz)},
		pk:   "user_id,library_id,item_id",
		fks: []fk{
			ref("user_id", "users(id)", "CASCADE"),
			ref("library_id,item_id", "music_tracks(library_id,item_id)", "CASCADE"),
		},
		indexes: []idx{index("library_id, item_id")},
	},
	{
		name: "music_plays",
		cols: []col{notNull("id", uuidT), notNull("user_id", uuidT), notNull("library_id", uuidT), notNull("item_id", textT), notNull("played_at", tstz)},
		pk:   "id",
		fks: []fk{
			ref("user_id", "users(id)", "CASCADE"),
			ref("library_id,item_id", "music_tracks(library_id,item_id)", "CASCADE"),
		},
		indexes: []idx{index("user_id, library_id, item_id, played_at"), index("library_id, item_id")},
	},
	{
		name: "alarms",
		cols: []col{
			notNull("id", uuidT), notNull("user_id", uuidT), null("speaker_id", uuidT), null("room_id", uuidT), null("group_id", uuidT),
			notNull("at_time", textT), notNull("time_zone", textT), notNull("days", smallT), notNull("volume", smallT), notNull("selection", jsonbT),
			notNull("shuffle", boolT), notNull("music_name", textT), null("next_at", tstz), notNullDef("problem", textT, "''::text"),
		},
		pk: "id",
		fks: []fk{
			ref("user_id", "users(id)", "CASCADE"), ref("speaker_id", "speakers(id)", "CASCADE"), ref("room_id", "rooms(id)", "CASCADE"),
			ref("group_id", "speaker_groups(id)", "CASCADE"),
		},
		checks:  []string{`num_nonnulls(speaker_id, room_id, group_id) = 1`},
		indexes: []idx{index("user_id"), index("next_at")},
	},
	{
		name: "music_undo",
		cols: []col{notNull("user_id", uuidT), notNull("made_at", tstz), notNull("songs", jsonbT), notNullDef("rules", jsonbT, "'[]'::jsonb")},
		pk:   "user_id",
		fks:  []fk{ref("user_id", "users(id)", "CASCADE")},
	},
	{
		name: "playlists",
		cols: []col{
			notNull("id", uuidT), notNull("user_id", uuidT), notNull("name", textT), notNullDef("shared", boolT, "false"),
			notNull("created_at", tstz), notNull("updated_at", tstz), null("rules", jsonbT),
		},
		pk:      "id",
		fks:     []fk{ref("user_id", "users(id)", "CASCADE")},
		checks:  []string{`length(name) BETWEEN 1 AND 100`},
		indexes: []idx{index("user_id")},
	},
	{
		name: "playlist_items",
		cols: []col{notNull("playlist_id", uuidT), notNull("position", intT), notNull("library_id", uuidT), notNull("item_id", textT)},
		pk:   "playlist_id,position",
		fks: []fk{
			ref("playlist_id", "playlists(id)", "CASCADE"),
			ref("library_id,item_id", "music_tracks(library_id,item_id)", "CASCADE"),
		},
		indexes: []idx{index("library_id, item_id")},
	},

	// 6. Playback sessions
	{
		name: "spotify_targets", // migration 0014 (D-279)
		cols: []col{
			notNull("id", uuidT),
			null("speaker_id", uuidT),
			null("room_id", uuidT),
		},
		pk:      "id",
		fks:     []fk{ref("speaker_id", "speakers(id)", "CASCADE"), ref("room_id", "rooms(id)", "CASCADE")},
		checks:  []string{`num_nonnulls(speaker_id, room_id) = 1`},
		indexes: []idx{unique("speaker_id"), unique("room_id")},
	},
	{
		name: "playback_sessions",
		cols: []col{
			notNull("id", uuidT),
			notNull("runtime_id", uuidT),
			notNull("incarnation", bigT),
			null("origin_speaker_id", uuidT),
			null("origin_room_id", uuidT),
			null("origin_group_id", uuidT),
			notNull("source", textT),
			notNull("display_name", textT),
			notNull("lifecycle", textT),
			notNull("source_status", textT),
			null("source_deadline_at", tstz),
			notNull("coordinator", textT),
			null("capture_speaker_id", uuidT),
			null("master_volume", smallT),
			null("transport", jsonbT),
			null("started_by", uuidT),
			notNull("started_at", tstz),
			null("queue_revision", bigT),
			null("queue_current_position", intT),
			null("media_position_ms", bigT),
			null("media_duration_ms", bigT), // migration 0003 (D-177)
			null("repeat_mode", textT),      // migration 0003 (D-177)
			null("shuffle", boolT),          // migration 0004 (D-179)
			null("end_reason", textT),       // migration 0005 (D-207)
		},
		pk: "id",
		fks: []fk{
			ref("origin_speaker_id", "speakers(id)", "RESTRICT"),
			ref("origin_room_id", "rooms(id)", "RESTRICT"),
			ref("origin_group_id", "speaker_groups(id)", "RESTRICT"),
			ref("capture_speaker_id", "speakers(id)", "NO ACTION"), // the model names no action
			ref("started_by", "users(id)", "SET NULL"),
		},
		checks: []string{
			`source IN ('bluetooth','file','spotify')`,
			`lifecycle IN ('starting','active','stopping','ending')`,
			`master_volume BETWEEN 0 AND 100`,
			`media_duration_ms >= 1000`,
			`repeat_mode IN ('off','all','one')`,
			`end_reason IN ('stopped','queue_finished','source_error','source_lost','wait_expired')`,
			`num_nonnulls(origin_speaker_id, origin_room_id, origin_group_id) = 1`,
			`origin_speaker_id IS NOT NULL OR master_volume IS NOT NULL`, // migration 0009 (D-245)
		},
		indexes: []idx{unique("origin_room_id"), unique("origin_group_id"), unique("origin_speaker_id")},
	},
	{
		name: "session_members",
		cols: []col{
			notNull("session_id", uuidT),
			notNull("speaker_id", uuidT),
			notNull("member_status", textT),
			notNull("individual_volume", smallT),
			notNull("joined_kind", textT), // migration 0009 (D-245)
			notNull("joined_id", uuidT),   // migration 0009 (D-245)
			notNull("joined_at", tstz),    // migration 0009 (D-245)
		},
		pk: "session_id,speaker_id",
		fks: []fk{
			ref("session_id", "playback_sessions(id)", "CASCADE"),
			ref("speaker_id", "speakers(id)", "RESTRICT"),
		},
		checks: []string{
			`individual_volume BETWEEN 0 AND 100`,
			`joined_kind IN ('speaker','room','speakerGroup')`,
		},
		indexes: []idx{unique("speaker_id")},
	},
	{
		name: "queue_items",
		cols: []col{
			notNull("session_id", uuidT),
			notNull("position", intT),
			notNull("library_id", uuidT),
			notNull("item_ref", textT),
			notNull("file_name", textT),
			null("cover_ref", textT),           // migration 0002 (D-176)
			notNull("original_position", intT), // migration 0004 (D-179)
			null("item_error", textT),          // migration 0005 (D-207)
			null("title", textT),               // migration 0007 (D-228)
			null("artist", textT),              // migration 0007 (D-228)
		},
		pk: "session_id,position",
		fks: []fk{
			ref("session_id", "playback_sessions(id)", "CASCADE"),
			ref("library_id", "audio_libraries(id)", "RESTRICT"),
		},
		checks: []string{
			`item_error IN ('unreadable','unsupported','corrupt')`,
			`length(title) <= 200`,
			`length(artist) <= 200`,
		},
	},
}

// expectedViews and expectedTriggers are the other database objects the model
// names: the effective_speaker_use view (section 3), the deferred
// permission-set constraint triggers (section 3, extended to permission_sets
// by the owner decision of 2026-11-19) and the triggers that clear a speaker's
// position when its room changes and a room's place when its floor changes
// (section 4). Each trigger is described as
// "<table>.<name>: <timing> <events> <level>" followed by whether it is a
// constraint trigger, DEFERRABLE and INITIALLY DEFERRED, decoded from
// pg_trigger.tgtype, tgattr, tgconstraint, tgdeferrable and tginitdeferred.
var (
	expectedViews    = []string{"effective_speaker_use"}
	expectedTriggers = []string{
		"permission_sets.permission_sets_owner_keeps_set: AFTER DELETE OR UPDATE OF user_id,group_id ROW constraint deferrable initially-deferred",
		"rooms.rooms_floor_change_clears_place: BEFORE UPDATE OF floor_id ROW plain not-deferrable initially-immediate",
		"speakers.speakers_room_change_clears_position: AFTER UPDATE OF room_id ROW plain not-deferrable initially-immediate",
		"user_groups.user_groups_permission_set_required: AFTER INSERT ROW constraint deferrable initially-deferred",
		"users.users_permission_set_required: AFTER INSERT ROW constraint deferrable initially-deferred",
	}
)

// triggerQuery describes every user trigger in the format of expectedTriggers.
const triggerQuery = `
SELECT tgrelid::regclass::text || '.' || tgname || ': '
    || CASE WHEN tgtype & 2 <> 0 THEN 'BEFORE' WHEN tgtype & 64 <> 0 THEN 'INSTEAD OF' ELSE 'AFTER' END || ' '
    || array_to_string(array_remove(ARRAY[
           CASE WHEN tgtype & 4 <> 0 THEN 'INSERT' END,
           CASE WHEN tgtype & 8 <> 0 THEN 'DELETE' END,
           CASE WHEN tgtype & 16 <> 0 THEN 'UPDATE' || CASE WHEN array_length(tgattr::int2[], 1) > 0 THEN ' OF '
               || array_to_string(array(
                      SELECT a.attname FROM unnest(tgattr::int2[]) WITH ORDINALITY k(attnum, ord)
                      JOIN pg_attribute a ON a.attrelid = tgrelid AND a.attnum = k.attnum ORDER BY k.ord), ',')
               ELSE '' END END,
           CASE WHEN tgtype & 32 <> 0 THEN 'TRUNCATE' END], NULL), ' OR ') || ' '
    || CASE WHEN tgtype & 1 <> 0 THEN 'ROW' ELSE 'STATEMENT' END || ' '
    || CASE WHEN tgconstraint <> 0 THEN 'constraint' ELSE 'plain' END || ' '
    || CASE WHEN tgdeferrable THEN 'deferrable' ELSE 'not-deferrable' END || ' '
    || CASE WHEN tginitdeferred THEN 'initially-deferred' ELSE 'initially-immediate' END
FROM pg_trigger
WHERE NOT tgisinternal`

// Verifies: CON-SYS-003 (migrations reproduce the accepted model), DR-SYS-001,
// DR-ROOM-001 and DR-GRP-001 (the symbol CHECKs hold exactly EntitySymbol), DR-ROOM-002, DR-AUDIO-002
func TestSchemaMatchesDataModel(t *testing.T) {
	t.Parallel()
	db := storetest.MigratedDB(t)

	wantTables := []string{"goose_db_version"} // created by goose itself (D-138)
	for _, ts := range expectedSchema {
		wantTables = append(wantTables, ts.name)
	}
	slices.Sort(wantTables)
	compareSets(t, "tables in schema public", wantTables,
		queryStrings(t, db, `SELECT tablename FROM pg_tables WHERE schemaname = 'public'`))
	compareSets(t, "views in schema public", expectedViews,
		queryStrings(t, db, `SELECT viewname FROM pg_views WHERE schemaname = 'public'`))
	compareSets(t, "triggers", expectedTriggers, queryStrings(t, db, triggerQuery))

	for _, ts := range expectedSchema {
		t.Run(ts.name, func(t *testing.T) {
			checkTable(t, db, ts)
		})
	}
}

func checkTable(t *testing.T, db *sql.DB, ts tableSpec) {
	t.Helper()
	rel := "public." + ts.name

	// Columns, in order: name, type, nullability, default.
	var gotCols []string
	rows, err := db.QueryContext(t.Context(), `
		SELECT a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
		       coalesce(pg_get_expr(d.adbin, d.adrelid), '')
		FROM pg_attribute a
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = $1::regclass AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, rel)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.name, &c.typ, &c.nullable, &c.def); err != nil {
			t.Fatal(err)
		}
		gotCols = append(gotCols, describeCol(c))
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantCols := make([]string, 0, len(ts.cols))
	for _, c := range ts.cols {
		wantCols = append(wantCols, describeCol(c))
	}
	if !slices.Equal(gotCols, wantCols) {
		t.Errorf("columns\n got: %s\nwant: %s", strings.Join(gotCols, "\n      "), strings.Join(wantCols, "\n      "))
	}

	// Primary key.
	gotPK := queryStrings(t, db, `
		SELECT array_to_string(array(
			SELECT a.attname FROM unnest(c.conkey) WITH ORDINALITY k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
			ORDER BY k.ord), ',')
		FROM pg_constraint c WHERE c.conrelid = $1::regclass AND c.contype = 'p'`, rel)
	if len(gotPK) != 1 || gotPK[0] != ts.pk {
		t.Errorf("primary key = %v, want (%s)", gotPK, ts.pk)
	}

	// Foreign keys with their ON DELETE action.
	gotFKs := queryStrings(t, db, `
		SELECT array_to_string(array(
			SELECT a.attname FROM unnest(c.conkey) WITH ORDINALITY k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum ORDER BY k.ord), ',')
		|| ' -> ' || c.confrelid::regclass::text || '(' || array_to_string(array(
			SELECT a.attname FROM unnest(c.confkey) WITH ORDINALITY k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = c.confrelid AND a.attnum = k.attnum ORDER BY k.ord), ',')
		|| ') ON DELETE ' || CASE c.confdeltype
			WHEN 'a' THEN 'NO ACTION' WHEN 'r' THEN 'RESTRICT' WHEN 'c' THEN 'CASCADE'
			WHEN 'n' THEN 'SET NULL' WHEN 'd' THEN 'SET DEFAULT' END
		FROM pg_constraint c WHERE c.conrelid = $1::regclass AND c.contype = 'f'`, rel)
	wantFKs := make([]string, 0, len(ts.fks))
	for _, f := range ts.fks {
		wantFKs = append(wantFKs, fmt.Sprintf("%s -> %s ON DELETE %s", f.cols, f.ref, f.onDelete))
	}
	compareSets(t, "foreign keys", wantFKs, gotFKs)

	// CHECK constraints and indexes, normalized by PostgreSQL on a scratch copy.
	gotChecks := queryStrings(t, db,
		`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = $1::regclass AND contype = 'c'`, rel)
	gotIndexes := normalizeIndexes(queryStrings(t, db,
		`SELECT pg_get_indexdef(indexrelid) FROM pg_index WHERE indrelid = $1::regclass AND NOT indisprimary`, rel))
	wantChecks, wantIndexes := normalizeExpected(t, db, ts)
	compareSets(t, "CHECK constraints", wantChecks, gotChecks)
	compareSets(t, "indexes and UNIQUE constraints", wantIndexes, gotIndexes)
}

func describeCol(c col) string {
	nullity := "NOT NULL"
	if c.nullable {
		nullity = "NULL"
	}
	s := c.name + " " + c.typ + " " + nullity
	if c.def != "" {
		s += " DEFAULT " + c.def
	}
	return s
}

// normalizeExpected lets PostgreSQL render the expected CHECKs and indexes of
// ts on a temporary copy of its table.
func normalizeExpected(t *testing.T, db *sql.DB, ts tableSpec) (checks, indexes []string) {
	t.Helper()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	probe := "probe_" + ts.name
	stmts := []string{fmt.Sprintf(`CREATE TEMP TABLE %s (LIKE public.%s)`, probe, ts.name)}
	for _, c := range ts.checks {
		stmts = append(stmts, fmt.Sprintf(`ALTER TABLE %s ADD CHECK (%s)`, probe, c))
	}
	for _, i := range ts.indexes {
		s := "CREATE INDEX ON "
		if i.unique {
			s = "CREATE UNIQUE INDEX ON "
		}
		s += probe + " (" + i.on + ")"
		if i.where != "" {
			s += " WHERE " + i.where
		}
		stmts = append(stmts, s)
	}
	for _, s := range stmts {
		if _, err := conn.ExecContext(t.Context(), s); err != nil {
			t.Fatalf("expected definition does not compile: %s: %v", s, err)
		}
	}
	defer func() { _, _ = conn.ExecContext(t.Context(), "DROP TABLE "+probe) }()
	rows, err := conn.QueryContext(t.Context(),
		`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = $1::regclass AND contype = 'c'`, probe)
	if err != nil {
		t.Fatal(err)
	}
	checks = scanStrings(t, rows)
	rows, err = conn.QueryContext(t.Context(),
		`SELECT pg_get_indexdef(indexrelid) FROM pg_index WHERE indrelid = $1::regclass`, probe)
	if err != nil {
		t.Fatal(err)
	}
	return checks, normalizeIndexes(scanStrings(t, rows))
}

var indexDef = regexp.MustCompile(`^CREATE (UNIQUE )?INDEX \S+ ON \S+ USING (.*)$`)

// normalizeIndexes drops index and table names from pg_get_indexdef output:
// "CREATE UNIQUE INDEX x ON public.users USING btree (lower(username))"
// becomes "UNIQUE btree (lower(username))".
func normalizeIndexes(defs []string) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		m := indexDef.FindStringSubmatch(d)
		if m == nil {
			out = append(out, d)
			continue
		}
		out = append(out, m[1]+m[2])
	}
	return out
}

func queryStrings(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return scanStrings(t, rows)
}

func scanStrings(t *testing.T, rows *sql.Rows) []string {
	t.Helper()
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// compareSets reports entries missing from got and entries not expected.
func compareSets(t *testing.T, what string, want, got []string) {
	t.Helper()
	w := slices.Sorted(slices.Values(want))
	g := slices.Sorted(slices.Values(got))
	var missing, extra []string
	for _, s := range w {
		if !slices.Contains(g, s) {
			missing = append(missing, s)
		}
	}
	for _, s := range g {
		if !slices.Contains(w, s) {
			extra = append(extra, s)
		}
	}
	if len(missing) > 0 || len(extra) > 0 || len(w) != len(g) {
		t.Errorf("%s differ from the model\nmissing:    %q\nunexpected: %q", what, missing, extra)
	}
}
