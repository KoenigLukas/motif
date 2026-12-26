-- App API speaker groups (listSpeakerGroups, createSpeakerGroup,
-- getSpeakerGroup, updateSpeakerGroup, deleteSpeakerGroup; FR-GRP-001..006,
-- DR-GRP-001, NFR-GRP-001).

-- name: ListSpeakerGroupsByID :many
-- The speaker groups among the given IDs, ordered by name
-- (case-insensitive), then ID.
SELECT id, name, description, symbol
FROM speaker_groups
WHERE id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY lower(name), id;

-- name: GetSpeakerGroup :one
SELECT id, name, description, symbol
FROM speaker_groups
WHERE id = sqlc.arg(id);

-- name: LockSpeakerGroup :one
-- Locks one group for a change; no row when none has the ID. Concurrent
-- membership changes of a group take turns here (NFR-GRP-001).
SELECT id
FROM speaker_groups
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: ListSpeakerGroupMembers :many
-- The members of the given groups (adopted speakers), ordered by group,
-- then name (case-insensitive), then ID.
SELECT m.group_id, s.id, s.name
FROM speaker_group_members m
JOIN speakers s ON s.id = m.speaker_id AND s.adoption_state = 'adopted'
WHERE m.group_id = ANY(sqlc.arg(group_ids)::uuid[])
ORDER BY m.group_id, lower(s.name), s.id;

-- name: LockAdoptedSpeakersShared :many
-- Holds the adopted speakers among the given IDs against removal until the
-- transaction ends (FOR SHARE, in ID order), so a membership insert after
-- the rights check cannot meet a speaker that is gone.
SELECT id
FROM speakers
WHERE id = ANY(sqlc.arg(ids)::uuid[]) AND adoption_state = 'adopted'
ORDER BY id
FOR SHARE;

-- name: InsertSpeakerGroup :exec
-- A name taken by another group raises the unique violation of
-- speaker_groups_name_lower_key. The caller generates the UUIDv7 key.
INSERT INTO speaker_groups (id, name, description, symbol, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.narg(description), sqlc.narg(symbol), sqlc.arg(now), sqlc.arg(now));

-- name: UpdateSpeakerGroup :execrows
-- Applies the members the request carried: a set_* flag true writes that
-- column (description and symbol may be NULL), false keeps it.
UPDATE speaker_groups
SET name = CASE WHEN sqlc.arg(set_name)::boolean THEN sqlc.arg(name)::text ELSE name END,
    description = CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description)::text ELSE description END,
    symbol = CASE WHEN sqlc.arg(set_symbol)::boolean THEN sqlc.narg(symbol)::text ELSE symbol END,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id);

-- name: AddSpeakerGroupMembers :execrows
-- Adds adopted speakers; one already a member is left as it is.
INSERT INTO speaker_group_members (group_id, speaker_id)
SELECT sqlc.arg(group_id)::uuid, s.id
FROM speakers s
WHERE s.id = ANY(sqlc.arg(speaker_ids)::uuid[]) AND s.adoption_state = 'adopted'
ON CONFLICT DO NOTHING;

-- name: RemoveSpeakerGroupMembers :execrows
DELETE FROM speaker_group_members
WHERE group_id = sqlc.arg(group_id) AND speaker_id = ANY(sqlc.arg(speaker_ids)::uuid[]);

-- name: GrantSpeakerGroupToUser :exec
-- Direct Use and Manage for the creator of a group (FR-GRP-001).
INSERT INTO speaker_group_grants (permission_set_id, speaker_group_id, can_manage)
SELECT id, sqlc.arg(group_id), true FROM permission_sets WHERE user_id = sqlc.arg(user_id);

-- name: SpeakerGroupActiveSession :one
-- The session that targets the group, no row when none does.
SELECT id FROM playback_sessions WHERE origin_group_id = sqlc.arg(group_id);

-- name: DeleteSpeakerGroup :execrows
-- Memberships and grants cascade; the member speakers stay.
DELETE FROM speaker_groups WHERE id = sqlc.arg(id);
