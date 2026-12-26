-- motif initial schema: the whole accepted database model of
-- contracts/data-model.md (D-105, amended by D-108, D-111 and D-138).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- goose creates and writes its own table goose_db_version; no migration
-- touches it (data-model.md section 1).
--
-- Invariants marked "App" in the model are enforced by the server and are not
-- expressed here. Comments marked "Model:" note where the model leaves a
-- detail open and which reading this file takes.

-- +goose Up

-- 2. Accounts and sign-in ---------------------------------------------------

-- DR-AUTH-001, FR-AUTH-001..015, FR-PERM-011, FR-PERM-012, NFR-AUTH-001.
CREATE TABLE users (
    id              uuid        NOT NULL,
    username        text        NOT NULL CHECK (username ~ '^[A-Za-z0-9._-]{3,32}$'),
    password_hash   text        NOT NULL,
    reset_code_hmac bytea,
    is_admin        boolean     NOT NULL DEFAULT false,
    -- Model: the avatar format is an accepted open point (open point 1, D-105).
    -- This takes the proposed key format from a fixed built-in set.
    avatar          text        CHECK (avatar ~ '^[a-z0-9-]{1,32}$'),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX users_username_lower_key ON users (lower(username));

-- FR-AUTH-003..005, FR-AUTH-007, FR-AUTH-016, NFR-AUTH-004, NFR-AUTH-007,
-- IR-AUTH-002, ADR 0011. last_refreshed_at added by D-108.
CREATE TABLE auth_sessions (
    id                      uuid        NOT NULL,
    user_id                 uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    access_hmac             bytea       NOT NULL UNIQUE,
    access_expires_at       timestamptz NOT NULL,
    refresh_hmac            bytea       NOT NULL UNIQUE,
    previous_refresh_hmac   bytea       UNIQUE,
    refresh_idle_expires_at timestamptz NOT NULL,
    device_label            text        CHECK (length(device_label) <= 100),
    created_at              timestamptz NOT NULL,
    last_refreshed_at       timestamptz NOT NULL,
    CONSTRAINT auth_sessions_pkey PRIMARY KEY (id)
);
CREATE INDEX auth_sessions_user_id_idx ON auth_sessions (user_id);

-- FR-AUTH-011, FR-AUTH-014.
CREATE TABLE invitations (
    id               uuid        NOT NULL,
    token_hmac       bytea       NOT NULL UNIQUE,
    created_by       uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL,
    -- Model: "default lifetime 7 days, configurable" is set by the server, not
    -- as a column default.
    expires_at       timestamptz NOT NULL,
    revoked_at       timestamptz,
    redeemed_at      timestamptz,
    redeemed_user_id uuid        REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT invitations_pkey PRIMARY KEY (id),
    CHECK (redeemed_at IS NULL OR revoked_at IS NULL)
);

-- FR-AUTH-015.
CREATE TABLE recovery_links (
    id          uuid        NOT NULL,
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hmac  bytea       NOT NULL UNIQUE,
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL,
    -- Model: "default 24 hours, configurable" is set by the server.
    expires_at  timestamptz NOT NULL,
    consumed_at timestamptz,
    revoked_at  timestamptz,
    CONSTRAINT recovery_links_pkey PRIMARY KEY (id)
);

-- 3. Permissions and user groups ---------------------------------------------

-- DR-PERM-003, FR-PERM-008, FR-PERM-009.
CREATE TABLE user_groups (
    id         uuid        NOT NULL,
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    is_default boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT user_groups_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX user_groups_name_lower_key ON user_groups (lower(name));
-- At most one default group.
CREATE UNIQUE INDEX user_groups_is_default_key ON user_groups (is_default) WHERE is_default;

-- FR-PERM-008, FR-AUTH-011.
CREATE TABLE user_group_members (
    group_id uuid NOT NULL REFERENCES user_groups (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT user_group_members_pkey PRIMARY KEY (group_id, user_id)
);
CREATE INDEX user_group_members_user_id_idx ON user_group_members (user_id);

-- DR-PERM-001. One owner per set; the UNIQUE constraints mean no owner has two
-- sets and no set is shared.
CREATE TABLE permission_sets (
    id       uuid NOT NULL,
    user_id  uuid UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    group_id uuid UNIQUE REFERENCES user_groups (id) ON DELETE CASCADE,
    CONSTRAINT permission_sets_pkey PRIMARY KEY (id),
    CHECK (num_nonnulls(user_id, group_id) = 1)
);

-- Every user and user group has its permission set: checked at commit by
-- DEFERRABLE INITIALLY DEFERRED constraint triggers. The model names the
-- triggers on users and user_groups (new owners); the owner decision of
-- 2026-11-19 adds one on permission_sets, so deleting a set or moving it to
-- another owner fails at commit when its former owner still exists. A row
-- deleted again before commit passes, so deleting an owner together with its
-- set (or through the cascade) works.

-- +goose StatementBegin
CREATE FUNCTION users_require_permission_set() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM users WHERE id = NEW.id)
       AND NOT EXISTS (SELECT 1 FROM permission_sets WHERE user_id = NEW.id) THEN
        RAISE EXCEPTION 'user % has no permission set', NEW.id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER users_permission_set_required
    AFTER INSERT ON users
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION users_require_permission_set();

-- +goose StatementBegin
CREATE FUNCTION user_groups_require_permission_set() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM user_groups WHERE id = NEW.id)
       AND NOT EXISTS (SELECT 1 FROM permission_sets WHERE group_id = NEW.id) THEN
        RAISE EXCEPTION 'user group % has no permission set', NEW.id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER user_groups_permission_set_required
    AFTER INSERT ON user_groups
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION user_groups_require_permission_set();

-- +goose StatementBegin
CREATE FUNCTION permission_sets_keep_owner_set() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.user_id IS NOT NULL
       AND EXISTS (SELECT 1 FROM users WHERE id = OLD.user_id)
       AND NOT EXISTS (SELECT 1 FROM permission_sets WHERE user_id = OLD.user_id) THEN
        RAISE EXCEPTION 'user % has no permission set', OLD.user_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.group_id IS NOT NULL
       AND EXISTS (SELECT 1 FROM user_groups WHERE id = OLD.group_id)
       AND NOT EXISTS (SELECT 1 FROM permission_sets WHERE group_id = OLD.group_id) THEN
        RAISE EXCEPTION 'user group % has no permission set', OLD.group_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER permission_sets_owner_keeps_set
    AFTER DELETE OR UPDATE OF user_id, group_id ON permission_sets
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION permission_sets_keep_owner_set();

-- 4. Speakers, rooms and speaker groups -------------------------------------

-- DR-ROOM-001, FR-ROOM-001..003.
CREATE TABLE rooms (
    id          uuid        NOT NULL,
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description text        CHECK (length(description) <= 1000),
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    CONSTRAINT rooms_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX rooms_name_lower_key ON rooms (lower(name));

-- One row per speaker node, from first contact onward. DR-DISC-001,
-- DR-SPKR-001, FR-DISC-001..005, FR-SPKR-002..004, FR-PLAY-008, DR-AUDIO-001,
-- FR-SEC-002. Identity and credential columns settled by D-111 (ADR 0015).
CREATE TABLE speakers (
    id                       uuid        NOT NULL,
    node_identity            text        NOT NULL UNIQUE CHECK (node_identity ~ '^sha256:[0-9a-f]{64}$'),
    adoption_state           text        NOT NULL DEFAULT 'pending' CHECK (adoption_state IN ('pending', 'adopted', 'rejected')),
    address                  inet        NOT NULL,
    pairing_code_hmac        bytea,
    pairing_code_expires_at  timestamptz,
    credential_hmac          bytea,
    credential_first_used_at timestamptz,
    node_api_port            integer     NOT NULL CHECK (node_api_port BETWEEN 1 AND 65535),
    name                     text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description              text        CHECK (length(description) <= 1000),
    room_id                  uuid        REFERENCES rooms (id) ON DELETE SET NULL,
    -- Model: no CHECK is listed; the valid values are the outputs the node reports.
    output_method            text,
    -- Model: the column and its default follow DR-AUDIO-001, still PROPOSED
    -- (open point 3, accepted with the proposed default by D-105).
    saved_volume             smallint    NOT NULL DEFAULT 100 CHECK (saved_volume BETWEEN 0 AND 100),
    first_seen_at            timestamptz NOT NULL DEFAULT now(),
    last_heartbeat_at        timestamptz,
    adopted_at               timestamptz,
    updated_at               timestamptz NOT NULL,
    CONSTRAINT speakers_pkey PRIMARY KEY (id),
    CHECK (adoption_state = 'adopted' OR credential_hmac IS NULL),
    CHECK (credential_first_used_at IS NULL OR credential_hmac IS NOT NULL),
    CHECK (adoption_state = 'pending' OR pairing_code_hmac IS NULL),
    CHECK (adoption_state = 'adopted' OR room_id IS NULL)
);
CREATE UNIQUE INDEX speakers_name_lower_adopted_key ON speakers (lower(name)) WHERE adoption_state = 'adopted';
CREATE INDEX speakers_room_id_idx ON speakers (room_id);

-- FR-ROOM-010. Model: room-plan geometry is an accepted open point (open
-- point 2, D-105): a plain rectangle in schematic units.
CREATE TABLE room_plans (
    room_id    uuid        NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    width      integer     NOT NULL CHECK (width BETWEEN 1 AND 10000),
    height     integer     NOT NULL CHECK (height BETWEEN 1 AND 10000),
    updated_at timestamptz NOT NULL,
    CONSTRAINT room_plans_pkey PRIMARY KEY (room_id)
);

-- FR-SPKR-009. App rule: x <= width and y <= height of the plan.
CREATE TABLE speaker_positions (
    speaker_id uuid    NOT NULL REFERENCES speakers (id) ON DELETE CASCADE,
    room_id    uuid    NOT NULL REFERENCES room_plans (room_id) ON DELETE CASCADE,
    x          integer NOT NULL,
    y          integer NOT NULL,
    CONSTRAINT speaker_positions_pkey PRIMARY KEY (speaker_id),
    CHECK (x >= 0 AND y >= 0)
);

-- A move clears the old placement: a trigger on speakers deletes the position
-- when room_id changes. Model: "when room_id changes" is read as any change,
-- including to and from NULL.

-- +goose StatementBegin
CREATE FUNCTION speakers_clear_position() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM speaker_positions WHERE speaker_id = NEW.id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER speakers_room_change_clears_position
    AFTER UPDATE OF room_id ON speakers
    FOR EACH ROW
    WHEN (OLD.room_id IS DISTINCT FROM NEW.room_id)
    EXECUTE FUNCTION speakers_clear_position();

-- DR-GRP-001, FR-GRP-001..003.
CREATE TABLE speaker_groups (
    id          uuid        NOT NULL,
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description text        CHECK (length(description) <= 1000),
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    CONSTRAINT speaker_groups_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX speaker_groups_name_lower_key ON speaker_groups (lower(name));

-- DR-GRP-001, FR-GRP-005.
CREATE TABLE speaker_group_members (
    group_id   uuid NOT NULL REFERENCES speaker_groups (id) ON DELETE CASCADE,
    speaker_id uuid NOT NULL REFERENCES speakers (id) ON DELETE CASCADE,
    CONSTRAINT speaker_group_members_pkey PRIMARY KEY (group_id, speaker_id)
);
CREATE INDEX speaker_group_members_speaker_id_idx ON speaker_group_members (speaker_id);

-- Grants. FR-PERM-002, FR-PERM-003, FR-PERM-006, DR-PERM-002. A row means
-- Use; can_manage adds Manage (D-014: Manage implies Use).
CREATE TABLE speaker_grants (
    permission_set_id uuid    NOT NULL REFERENCES permission_sets (id) ON DELETE CASCADE,
    speaker_id        uuid    NOT NULL REFERENCES speakers (id) ON DELETE CASCADE,
    can_manage        boolean NOT NULL DEFAULT false,
    CONSTRAINT speaker_grants_pkey PRIMARY KEY (permission_set_id, speaker_id)
);
CREATE INDEX speaker_grants_speaker_id_idx ON speaker_grants (speaker_id);

CREATE TABLE room_grants (
    permission_set_id uuid    NOT NULL REFERENCES permission_sets (id) ON DELETE CASCADE,
    room_id           uuid    NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    can_manage        boolean NOT NULL DEFAULT false,
    CONSTRAINT room_grants_pkey PRIMARY KEY (permission_set_id, room_id)
);
CREATE INDEX room_grants_room_id_idx ON room_grants (room_id);

CREATE TABLE speaker_group_grants (
    permission_set_id uuid    NOT NULL REFERENCES permission_sets (id) ON DELETE CASCADE,
    speaker_group_id  uuid    NOT NULL REFERENCES speaker_groups (id) ON DELETE CASCADE,
    can_manage        boolean NOT NULL DEFAULT false,
    CONSTRAINT speaker_group_grants_pkey PRIMARY KEY (permission_set_id, speaker_group_id)
);
CREATE INDEX speaker_group_grants_speaker_group_id_idx ON speaker_group_grants (speaker_group_id);

-- Effective speaker Use (FR-PERM-003, FR-PERM-007, FR-PERM-011): the union of
-- the user's own set and the sets of all the user's groups; speaker Use also
-- comes from Use on a room that contains the speaker or on a speaker group it
-- belongs to; administrators have every right. Every branch, administrators
-- included, yields only adopted speakers (owner decision of 2026-11-19).
CREATE VIEW effective_speaker_use AS
WITH user_sets AS (
    SELECT ps.user_id, ps.id AS permission_set_id
    FROM permission_sets ps
    WHERE ps.user_id IS NOT NULL
    UNION
    SELECT m.user_id, ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
)
SELECT us.user_id, s.id AS speaker_id
FROM user_sets us
JOIN speaker_grants g ON g.permission_set_id = us.permission_set_id
JOIN speakers s ON s.id = g.speaker_id
WHERE s.adoption_state = 'adopted'
UNION
SELECT us.user_id, s.id AS speaker_id
FROM user_sets us
JOIN room_grants g ON g.permission_set_id = us.permission_set_id
JOIN speakers s ON s.room_id = g.room_id
WHERE s.adoption_state = 'adopted'
UNION
SELECT us.user_id, s.id AS speaker_id
FROM user_sets us
JOIN speaker_group_grants g ON g.permission_set_id = us.permission_set_id
JOIN speaker_group_members m ON m.group_id = g.speaker_group_id
JOIN speakers s ON s.id = m.speaker_id
WHERE s.adoption_state = 'adopted'
UNION
SELECT u.id AS user_id, s.id AS speaker_id
FROM users u
CROSS JOIN speakers s
WHERE u.is_admin AND s.adoption_state = 'adopted';

-- 5. Audio libraries ----------------------------------------------------------

-- DR-AUDIO-002, FR-AUDIO-012, FR-AUDIO-013, FR-AUDIO-015. No credential column.
CREATE TABLE audio_libraries (
    id                      uuid        NOT NULL,
    name                    text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    kind                    text        NOT NULL CHECK (kind IN ('server_folder', 'nas_mount')),
    root_path               text        NOT NULL,
    expected_mount_source   text,
    enabled                 boolean     NOT NULL DEFAULT true,
    published               boolean     NOT NULL DEFAULT false,
    availability            text        NOT NULL DEFAULT 'unknown' CHECK (availability IN ('unknown', 'available', 'unavailable')),
    availability_checked_at timestamptz,
    created_at              timestamptz NOT NULL,
    updated_at              timestamptz NOT NULL,
    CONSTRAINT audio_libraries_pkey PRIMARY KEY (id),
    CHECK (kind <> 'nas_mount' OR expected_mount_source IS NOT NULL)
);
CREATE UNIQUE INDEX audio_libraries_name_lower_key ON audio_libraries (lower(name));

-- 6. Playback sessions (operational state) ------------------------------------

-- DR-PLAY-001, DR-AUDIO-003, FR-PLAY-001..012, FR-AUDIO-009/010/014/016/017.
-- Current sessions only (D-048). ON DELETE RESTRICT makes the database refuse
-- to delete a target that a live session row still names.
CREATE TABLE playback_sessions (
    id                     uuid        NOT NULL,
    runtime_id             uuid        NOT NULL,
    incarnation            bigint      NOT NULL,
    origin_speaker_id      uuid        UNIQUE REFERENCES speakers (id) ON DELETE RESTRICT,
    origin_room_id         uuid        UNIQUE REFERENCES rooms (id) ON DELETE RESTRICT,
    origin_group_id        uuid        UNIQUE REFERENCES speaker_groups (id) ON DELETE RESTRICT,
    source                 text        NOT NULL CHECK (source IN ('bluetooth', 'file', 'spotify')),
    display_name           text        NOT NULL,
    lifecycle              text        NOT NULL CHECK (lifecycle IN ('starting', 'active', 'stopping', 'ending')),
    -- Model: the value list is fixed in the App API contract; the model lists
    -- no CHECK, so none is added here.
    source_status          text        NOT NULL,
    source_deadline_at     timestamptz,
    -- Model: `server` or a speaker node ID; no CHECK is listed.
    coordinator            text        NOT NULL,
    -- Model: no ON DELETE action is listed, so the PostgreSQL default
    -- (NO ACTION) applies.
    capture_speaker_id     uuid        REFERENCES speakers (id),
    master_volume          smallint    CHECK (master_volume BETWEEN 0 AND 100),
    -- Model: shape pending ADR 0004 (open point 4); stays a nullable jsonb.
    transport              jsonb,
    started_by             uuid        REFERENCES users (id) ON DELETE SET NULL,
    started_at             timestamptz NOT NULL,
    queue_revision         bigint,
    queue_current_position integer,
    media_position_ms      bigint,
    CONSTRAINT playback_sessions_pkey PRIMARY KEY (id),
    CHECK (num_nonnulls(origin_speaker_id, origin_room_id, origin_group_id) = 1),
    CHECK ((origin_speaker_id IS NULL) = (master_volume IS NOT NULL))
);

CREATE TABLE session_members (
    session_id        uuid     NOT NULL REFERENCES playback_sessions (id) ON DELETE CASCADE,
    speaker_id        uuid     NOT NULL REFERENCES speakers (id) ON DELETE RESTRICT,
    -- Model: the value list is fixed in the App API contract; no CHECK listed.
    member_status     text     NOT NULL,
    individual_volume smallint NOT NULL CHECK (individual_volume BETWEEN 0 AND 100),
    CONSTRAINT session_members_pkey PRIMARY KEY (session_id, speaker_id)
);
-- Each speaker is in at most one live session (FR-PLAY-005).
CREATE UNIQUE INDEX session_members_speaker_id_key ON session_members (speaker_id);

-- DR-AUDIO-003, FR-AUDIO-014.
CREATE TABLE queue_items (
    session_id uuid    NOT NULL REFERENCES playback_sessions (id) ON DELETE CASCADE,
    -- Model: 0-based order; no CHECK is listed.
    position   integer NOT NULL,
    library_id uuid    NOT NULL REFERENCES audio_libraries (id) ON DELETE RESTRICT,
    item_ref   text    NOT NULL,
    file_name  text    NOT NULL,
    CONSTRAINT queue_items_pkey PRIMARY KEY (session_id, position)
);

-- Seed data -------------------------------------------------------------------

-- The first migration creates the default group and its permission set, so
-- exactly one exists (FR-PERM-009). IDs are UUIDv7 like every other key
-- (uuidv7() needs PostgreSQL 18 or newer).
-- Model: the model does not name the default group. It is created as
-- "Default"; administrators may rename it (FR-PERM-009).
WITH default_group AS (
    INSERT INTO user_groups (id, name, is_default)
    VALUES (uuidv7(), 'Default', true)
    RETURNING id
)
INSERT INTO permission_sets (id, group_id)
SELECT uuidv7(), id FROM default_group;
