-- User groups and their membership (FR-PERM-001, FR-PERM-008, FR-PERM-009,
-- DR-PERM-003, IR-PERM-001). Every user group has a permission set
-- (DR-PERM-001), inserted in the same transaction as the group; deleting the
-- group cascades to its set, its grants and its memberships.

-- name: ListUserGroupsWithCounts :many
-- Every group with its member count, ordered by name.
SELECT g.id, g.name, g.is_default,
       (SELECT count(*) FROM user_group_members m WHERE m.group_id = g.id)::int AS member_count
FROM user_groups g
ORDER BY lower(g.name), g.id;

-- name: ReadUserGroup :one
-- One group with its member count; no row when it does not exist.
SELECT g.id, g.name, g.is_default,
       (SELECT count(*) FROM user_group_members m WHERE m.group_id = g.id)::int AS member_count
FROM user_groups g
WHERE g.id = sqlc.arg(id);

-- name: LockUserGroup :one
-- Locks one group row, so concurrent membership replacements, renames and
-- deletions of it run one at a time. No row when it does not exist.
SELECT id, is_default FROM user_groups WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: InsertUserGroup :one
-- A new group. The caller generates the UUIDv7 key and inserts the group's
-- permission set in the same transaction. A name that exists already, ignoring
-- case, breaks user_groups_name_lower_key (23505).
INSERT INTO user_groups (id, name)
VALUES (sqlc.arg(id), sqlc.arg(name))
RETURNING id, name, is_default;

-- name: InsertUserGroupPermissionSet :exec
-- The permission set every user group has (DR-PERM-001).
INSERT INTO permission_sets (id, group_id)
VALUES (sqlc.arg(id), sqlc.arg(group_id));

-- name: RenameUserGroup :one
-- Renames a group, the default one included (FR-PERM-009). No row when it
-- does not exist.
UPDATE user_groups
SET name = sqlc.arg(name), updated_at = now()
WHERE id = sqlc.arg(id)
RETURNING id, name, is_default;

-- name: DeleteUserGroupRow :execrows
-- Deletes a non-default group; the foreign keys remove its memberships, its
-- permission set and the grants of the set (FR-PERM-009).
DELETE FROM user_groups WHERE id = sqlc.arg(id) AND NOT is_default;

-- name: UserGroupMembers :many
-- The members of one group, ordered by username.
SELECT u.id, u.username
FROM user_group_members m
JOIN users u ON u.id = m.user_id
WHERE m.group_id = sqlc.arg(group_id)
ORDER BY lower(u.username), u.id;

-- name: ExistingUserIDs :many
-- Of the listed IDs, those that are accounts.
SELECT id FROM users WHERE id = ANY (sqlc.arg(user_ids)::uuid[]);

-- name: RemoveUserGroupMembersNotIn :many
-- Removes the members that are not listed and returns their IDs.
DELETE FROM user_group_members
WHERE group_id = sqlc.arg(group_id) AND NOT (user_id = ANY (sqlc.arg(user_ids)::uuid[]))
RETURNING user_id;

-- name: AddUserGroupMembers :many
-- Adds the listed users that are not members yet and returns their IDs. A
-- user deleted meanwhile breaks the foreign key (23503).
INSERT INTO user_group_members (group_id, user_id)
SELECT sqlc.arg(group_id)::uuid, u
FROM unnest(sqlc.arg(user_ids)::uuid[]) AS u
ON CONFLICT (group_id, user_id) DO NOTHING
RETURNING user_id;

-- name: UserGroupHasGrants :one
-- Whether the group's permission set holds any grant: only then a change of
-- membership or the deletion of the group changes its members' effective
-- rights (FR-PERM-009).
SELECT (
    EXISTS (SELECT 1 FROM speaker_grants g JOIN permission_sets ps ON ps.id = g.permission_set_id WHERE ps.group_id = sqlc.arg(group_id))
 OR EXISTS (SELECT 1 FROM room_grants g JOIN permission_sets ps ON ps.id = g.permission_set_id WHERE ps.group_id = sqlc.arg(group_id))
 OR EXISTS (SELECT 1 FROM speaker_group_grants g JOIN permission_sets ps ON ps.id = g.permission_set_id WHERE ps.group_id = sqlc.arg(group_id))
 OR EXISTS (SELECT 1 FROM library_grants g JOIN permission_sets ps ON ps.id = g.permission_set_id WHERE ps.group_id = sqlc.arg(group_id))
)::boolean AS has_grants;

-- name: UserGroupSpeakerGrants :many
-- The speaker grants of a group's permission set, ordered by speaker ID.
SELECT g.speaker_id AS item_id, g.can_manage
FROM speaker_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.group_id = sqlc.arg(group_id)
ORDER BY g.speaker_id;

-- name: UserGroupRoomGrants :many
-- The room grants of a group's permission set, ordered by room ID.
SELECT g.room_id AS item_id, g.can_manage
FROM room_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.group_id = sqlc.arg(group_id)
ORDER BY g.room_id;

-- name: UserGroupSpeakerGroupGrants :many
-- The speaker-group grants of a group's permission set, ordered by ID.
SELECT g.speaker_group_id AS item_id, g.can_manage
FROM speaker_group_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.group_id = sqlc.arg(group_id)
ORDER BY g.speaker_group_id;

-- name: UserGroupLibraryGrants :many
-- The library grants of a group's permission set, ordered by library ID
-- (D-176).
SELECT g.library_id AS item_id, g.can_manage
FROM library_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.group_id = sqlc.arg(group_id)
ORDER BY g.library_id;
