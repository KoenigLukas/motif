-- Grants and effective rights (FR-PERM-001, FR-PERM-002, FR-PERM-003,
-- FR-PERM-007, FR-PERM-010, D-014). A grant row means Use, can_manage adds
-- Manage. replaceUserGrants and replaceUserGroupGrants replace the grants of
-- one item kind of one permission set under the set's row lock; getUserRights
-- reads a user's own set and the sources of the user's effective rights.
-- The grants of a user group's set are read by UserGroupSpeakerGrants,
-- UserGroupRoomGrants, UserGroupSpeakerGroupGrants and UserGroupLibraryGrants
-- (user_groups.sql). Library grants (D-176) follow the speaker-group pattern.

-- name: ReadUserAdminFlag :one
-- A user's administrator flag; no row when no account has the ID.
SELECT is_admin FROM users WHERE id = sqlc.arg(id);

-- name: LockUserPermissionSet :one
-- Locks a user's permission set, so concurrent grant replacements of it run
-- one at a time. No row when no account has the ID.
SELECT id FROM permission_sets WHERE user_id = sqlc.arg(user_id) FOR UPDATE;

-- name: LockUserGroupPermissionSet :one
-- Locks a user group's permission set, as LockUserPermissionSet. No row
-- when no user group has the ID.
SELECT id FROM permission_sets WHERE group_id = sqlc.arg(group_id) FOR UPDATE;

-- name: UserSpeakerGrants :many
-- The speaker grants of a user's own permission set, ordered by speaker ID.
SELECT g.speaker_id AS item_id, g.can_manage
FROM speaker_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.user_id = sqlc.arg(user_id)
ORDER BY g.speaker_id;

-- name: UserRoomGrants :many
-- The room grants of a user's own permission set, ordered by room ID.
SELECT g.room_id AS item_id, g.can_manage
FROM room_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.user_id = sqlc.arg(user_id)
ORDER BY g.room_id;

-- name: UserSpeakerGroupGrants :many
-- The speaker-group grants of a user's own permission set, ordered by ID.
SELECT g.speaker_group_id AS item_id, g.can_manage
FROM speaker_group_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.user_id = sqlc.arg(user_id)
ORDER BY g.speaker_group_id;

-- name: UserLibraryGrants :many
-- The library grants of a user's own permission set, ordered by library ID.
SELECT g.library_id AS item_id, g.can_manage
FROM library_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.user_id = sqlc.arg(user_id)
ORDER BY g.library_id;

-- name: SetSpeakerGrantsOfSet :many
-- A permission set's speaker grants, ordered by speaker ID: the stored set
-- a replacement answers with.
SELECT speaker_id AS item_id, can_manage
FROM speaker_grants
WHERE permission_set_id = sqlc.arg(permission_set_id)
ORDER BY speaker_id;

-- name: SetRoomGrantsOfSet :many
-- A permission set's room grants, ordered by room ID.
SELECT room_id AS item_id, can_manage
FROM room_grants
WHERE permission_set_id = sqlc.arg(permission_set_id)
ORDER BY room_id;

-- name: SetSpeakerGroupGrantsOfSet :many
-- A permission set's speaker-group grants, ordered by speaker group ID.
SELECT speaker_group_id AS item_id, can_manage
FROM speaker_group_grants
WHERE permission_set_id = sqlc.arg(permission_set_id)
ORDER BY speaker_group_id;

-- name: SetLibraryGrantsOfSet :many
-- A permission set's library grants, ordered by library ID.
SELECT library_id AS item_id, can_manage
FROM library_grants
WHERE permission_set_id = sqlc.arg(permission_set_id)
ORDER BY library_id;

-- name: ExistingAdoptedSpeakerIDs :many
-- Of the listed IDs, those of adopted speakers: only adopted speakers can be
-- granted (pending and rejected nodes are no items yet).
SELECT id FROM speakers
WHERE id = ANY (sqlc.arg(ids)::uuid[]) AND adoption_state = 'adopted';

-- name: ExistingRoomIDs :many
-- Of the listed IDs, those of rooms.
SELECT id FROM rooms WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ExistingSpeakerGroupIDs :many
-- Of the listed IDs, those of speaker groups.
SELECT id FROM speaker_groups WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ExistingLibraryIDs :many
-- Of the listed IDs, those of audio libraries (any state: a disabled,
-- unpublished or unavailable library can be granted).
SELECT id FROM audio_libraries WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: DeleteSpeakerGrantsOfSet :exec
-- Removes every speaker grant of one permission set.
DELETE FROM speaker_grants WHERE permission_set_id = sqlc.arg(permission_set_id);

-- name: DeleteRoomGrantsOfSet :exec
-- Removes every room grant of one permission set.
DELETE FROM room_grants WHERE permission_set_id = sqlc.arg(permission_set_id);

-- name: DeleteSpeakerGroupGrantsOfSet :exec
-- Removes every speaker-group grant of one permission set.
DELETE FROM speaker_group_grants WHERE permission_set_id = sqlc.arg(permission_set_id);

-- name: DeleteLibraryGrantsOfSet :exec
-- Removes every library grant of one permission set.
DELETE FROM library_grants WHERE permission_set_id = sqlc.arg(permission_set_id);

-- name: InsertSpeakerGrants :exec
-- Inserts one speaker grant per listed speaker, item_ids and manage pairwise.
-- An item deleted meanwhile breaks the foreign key (23503).
INSERT INTO speaker_grants (permission_set_id, speaker_id, can_manage)
SELECT sqlc.arg(permission_set_id)::uuid, unnest(sqlc.arg(item_ids)::uuid[]), unnest(sqlc.arg(manage)::boolean[]);

-- name: InsertRoomGrants :exec
-- Inserts one room grant per listed room, as InsertSpeakerGrants.
INSERT INTO room_grants (permission_set_id, room_id, can_manage)
SELECT sqlc.arg(permission_set_id)::uuid, unnest(sqlc.arg(item_ids)::uuid[]), unnest(sqlc.arg(manage)::boolean[]);

-- name: InsertSpeakerGroupGrants :exec
-- Inserts one speaker-group grant per listed group, as InsertSpeakerGrants.
INSERT INTO speaker_group_grants (permission_set_id, speaker_group_id, can_manage)
SELECT sqlc.arg(permission_set_id)::uuid, unnest(sqlc.arg(item_ids)::uuid[]), unnest(sqlc.arg(manage)::boolean[]);

-- name: InsertLibraryGrants :exec
-- Inserts one library grant per listed library, as InsertSpeakerGrants.
INSERT INTO library_grants (permission_set_id, library_id, can_manage)
SELECT sqlc.arg(permission_set_id)::uuid, unnest(sqlc.arg(item_ids)::uuid[]), unnest(sqlc.arg(manage)::boolean[]);

-- name: SpeakerRightSourcesOfUser :many
-- The sources of a user's effective rights on adopted speakers (FR-PERM-003,
-- FR-PERM-007): one row per source. source is 'administrator' (both rights
-- on every adopted speaker, FR-PERM-011), 'direct' (the user's own set),
-- 'userGroup' (a group's set, source_id the user group), 'room' (Use through
-- a room grant on the speaker's room, source_id the room) or 'speakerGroup'
-- (Use through a speaker-group grant, source_id the speaker group). Manage
-- comes only from the speaker grant rows. The same logic as the view
-- effective_speaker_use, with the provenance kept. Ordered by speaker ID.
WITH user_sets AS (
    SELECT ps.id, NULL::uuid AS user_group_id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT ps.id, m.group_id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
),
sources AS (
    SELECT s.id AS item_id, s.name, 'administrator'::text AS source, NULL::uuid AS source_id, true AS can_manage
    FROM speakers s
    JOIN users u ON u.id = sqlc.arg(user_id) AND u.is_admin
    WHERE s.adoption_state = 'adopted'
    UNION ALL
    SELECT s.id, s.name,
           CASE WHEN us.user_group_id IS NULL THEN 'direct' ELSE 'userGroup' END,
           us.user_group_id, g.can_manage
    FROM user_sets us
    JOIN speaker_grants g ON g.permission_set_id = us.id
    JOIN speakers s ON s.id = g.speaker_id
    WHERE s.adoption_state = 'adopted'
    UNION
    SELECT s.id, s.name, 'room', s.room_id, false
    FROM user_sets us
    JOIN room_grants g ON g.permission_set_id = us.id
    JOIN speakers s ON s.room_id = g.room_id
    WHERE s.adoption_state = 'adopted'
    UNION
    SELECT s.id, s.name, 'speakerGroup', m.group_id, false
    FROM user_sets us
    JOIN speaker_group_grants g ON g.permission_set_id = us.id
    JOIN speaker_group_members m ON m.group_id = g.speaker_group_id
    JOIN speakers s ON s.id = m.speaker_id
    WHERE s.adoption_state = 'adopted'
)
SELECT item_id::uuid AS item_id, name::text AS name, source::text AS source,
       source_id, can_manage::boolean AS can_manage
FROM sources
ORDER BY item_id, source, source_id;

-- name: RoomRightSourcesOfUser :many
-- The sources of a user's rights on rooms: 'administrator' (every room),
-- 'direct' or 'userGroup' (source_id the user group), as for speakers.
-- Ordered by room ID.
WITH user_sets AS (
    SELECT ps.id, NULL::uuid AS user_group_id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT ps.id, m.group_id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
),
sources AS (
    SELECT r.id AS item_id, r.name, 'administrator'::text AS source, NULL::uuid AS source_id, true AS can_manage
    FROM rooms r
    JOIN users u ON u.id = sqlc.arg(user_id) AND u.is_admin
    UNION ALL
    SELECT r.id, r.name,
           CASE WHEN us.user_group_id IS NULL THEN 'direct' ELSE 'userGroup' END,
           us.user_group_id, g.can_manage
    FROM user_sets us
    JOIN room_grants g ON g.permission_set_id = us.id
    JOIN rooms r ON r.id = g.room_id
)
SELECT item_id::uuid AS item_id, name::text AS name, source::text AS source,
       source_id, can_manage::boolean AS can_manage
FROM sources
ORDER BY item_id, source, source_id;

-- name: SpeakerGroupRightSourcesOfUser :many
-- The sources of a user's rights on speaker groups, as for rooms. Ordered by
-- speaker group ID.
WITH user_sets AS (
    SELECT ps.id, NULL::uuid AS user_group_id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT ps.id, m.group_id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
),
sources AS (
    SELECT sg.id AS item_id, sg.name, 'administrator'::text AS source, NULL::uuid AS source_id, true AS can_manage
    FROM speaker_groups sg
    JOIN users u ON u.id = sqlc.arg(user_id) AND u.is_admin
    UNION ALL
    SELECT sg.id, sg.name,
           CASE WHEN us.user_group_id IS NULL THEN 'direct' ELSE 'userGroup' END,
           us.user_group_id, g.can_manage
    FROM user_sets us
    JOIN speaker_group_grants g ON g.permission_set_id = us.id
    JOIN speaker_groups sg ON sg.id = g.speaker_group_id
)
SELECT item_id::uuid AS item_id, name::text AS name, source::text AS source,
       source_id, can_manage::boolean AS can_manage
FROM sources
ORDER BY item_id, source, source_id;

-- name: LibraryRightSourcesOfUser :many
-- The sources of a user's rights on audio libraries from grants only, as for
-- rooms (D-176, FR-PERM-010): 'administrator' (every library), 'direct' or
-- 'userGroup' (source_id the user group). Use that comes only from
-- publication (D-075) is not a source here. Ordered by library ID.
WITH user_sets AS (
    SELECT ps.id, NULL::uuid AS user_group_id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT ps.id, m.group_id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
),
sources AS (
    SELECT l.id AS item_id, l.name, 'administrator'::text AS source, NULL::uuid AS source_id, true AS can_manage
    FROM audio_libraries l
    JOIN users u ON u.id = sqlc.arg(user_id) AND u.is_admin
    UNION ALL
    SELECT l.id, l.name,
           CASE WHEN us.user_group_id IS NULL THEN 'direct' ELSE 'userGroup' END,
           us.user_group_id, g.can_manage
    FROM user_sets us
    JOIN library_grants g ON g.permission_set_id = us.id
    JOIN audio_libraries l ON l.id = g.library_id
)
SELECT item_id::uuid AS item_id, name::text AS name, source::text AS source,
       source_id, can_manage::boolean AS can_manage
FROM sources
ORDER BY item_id, source, source_id;
