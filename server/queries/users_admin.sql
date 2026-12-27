-- User administration and account deletion (FR-AUTH-005, FR-AUTH-008,
-- FR-AUTH-009, FR-AUTH-013, FR-PERM-011, FR-PERM-012). Deleting a users row
-- removes everything the account owns through the foreign keys of the
-- migrations: its auth_sessions, device_tokens, recovery_links,
-- user_group_members and its permission_sets row with the speaker, room and
-- speaker-group grants cascade away; invitations.created_by,
-- invitations.redeemed_user_id, recovery_links.created_by and
-- playback_sessions.started_by are set to NULL (data-model.md sections 2
-- and 3).

-- name: ListUserProfiles :many
-- Every account's profile fields, without any secret, ordered by username
-- (listUsers, FR-AUTH-008). Usernames are unique case-insensitively, so
-- lower(username) orders them completely.
SELECT id, username, avatar, is_admin, created_at
FROM users
ORDER BY lower(username), id;

-- name: ListAllUserGroupRefs :many
-- The user-group memberships of every account, for listUsers in one query
-- instead of one per account (FR-AUTH-008).
SELECT m.user_id, g.id, g.name
FROM user_group_members m
JOIN user_groups g ON g.id = m.group_id
ORDER BY m.user_id, lower(g.name), g.id;

-- name: LockAdministrators :many
-- Locks every administrator row, in a fixed order so concurrent callers
-- cannot deadlock, and returns their IDs (FR-PERM-012, FR-AUTH-009,
-- data-model.md users: "locks all admin rows first"). Run first in every
-- transaction that revokes administrator status or deletes an account. Under
-- READ COMMITTED a row that another transaction revoked while this one
-- waited is re-checked and left out, so two concurrent revocations of the
-- last two administrators see each other and the second one is refused.
-- NO KEY UPDATE conflicts with itself, so revocations and deletions are
-- still serialized, but not with the KEY SHARE locks of foreign-key checks:
-- an administrator's sign-in (auth_sessions insert) or a row naming an
-- administrator in created_by is not blocked and cannot deadlock with it.
-- deleteUser then upgrades its target's lock to FOR UPDATE (LockUserAccount).
SELECT id FROM users WHERE is_admin ORDER BY id FOR NO KEY UPDATE;

-- name: SetUserAdministrator :one
-- Grants or revokes the direct administrator grant (FR-PERM-011,
-- FR-PERM-012) and returns the updated profile. No row means the account
-- does not exist.
UPDATE users
SET is_admin = sqlc.arg(is_admin), updated_at = now()
WHERE id = sqlc.arg(id)
RETURNING id, username, avatar, is_admin, created_at;

-- name: DeleteUserAccount :execrows
-- Deletes an account with everything it owns (FR-AUTH-009, see the head of
-- this file). Zero rows means the account does not exist.
DELETE FROM users WHERE id = sqlc.arg(id);

-- name: DetachUserInvitations :many
-- Clears the references of an account that is about to be deleted from the
-- invitations it issued or redeemed, as ON DELETE SET NULL would, and
-- returns the IDs of the changed invitations, so administrators get a
-- change event for each (CON-APP-002). Run under LockUserAccount (FOR
-- UPDATE), which blocks every insert referencing the account until the
-- deletion commits, so the cascade finds nothing left to change.
UPDATE invitations
SET created_by       = NULLIF(created_by, sqlc.arg(user_id)::uuid),
    redeemed_user_id = NULLIF(redeemed_user_id, sqlc.arg(user_id)::uuid)
WHERE created_by = sqlc.arg(user_id)::uuid OR redeemed_user_id = sqlc.arg(user_id)::uuid
RETURNING id;

-- name: LockUserAccount :one
-- Locks an account row against concurrent changes and returns what
-- self-deletion re-checks under the lock (FR-AUTH-013): the administrator
-- grant and the password hash that was verified. FOR UPDATE, because the
-- transaction deletes the row; deleteUser takes it as well. It also
-- conflicts with the KEY SHARE locks of foreign-key checks, so no session,
-- invitation or other row referencing the account can be inserted until
-- the deletion commits.
SELECT id, is_admin, password_hash FROM users WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: GetUserPasswordHash :one
-- The username, administrator grant and password hash of an account, for
-- verifying the current password before a password change or self-deletion
-- (FR-AUTH-007, FR-AUTH-013); the username keys the per-username throttle
-- (NFR-AUTH-005).
SELECT username, is_admin, password_hash FROM users WHERE id = sqlc.arg(id);

-- name: LockUserForSessionEnd :one
-- Locks an account row while all of its sessions are ended (FR-AUTH-005),
-- so a sign-in running at the same time either finishes first and its
-- session is ended too, or starts after the end. NO KEY UPDATE matches the
-- sign-in lock (LockUserForSignIn) and does not block foreign-key checks.
SELECT id FROM users WHERE id = sqlc.arg(id) FOR NO KEY UPDATE;

-- name: DeleteAllUserAccess :many
-- Ends every session and every device token of an account at once: all their
-- tokens stop working (FR-AUTH-005, FR-AUTH-017, ADR 0011, ADR 0161). Returns
-- the deleted IDs of both kinds, so their open event streams can be ended
-- (CON-APP-002).
WITH sessions AS (
    DELETE FROM auth_sessions s WHERE s.user_id = sqlc.arg(user_id) RETURNING s.id
), tokens AS (
    DELETE FROM device_tokens t WHERE t.user_id = sqlc.arg(user_id) RETURNING t.id
)
SELECT id FROM sessions
UNION ALL
SELECT id FROM tokens;
