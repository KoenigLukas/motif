-- Device tokens, the access of a program such as Home Assistant (D-272,
-- ADR 0161, FR-AUTH-017). A token is stored only as its keyed hash (ADR 0010).
-- DeleteAllUserAccess (users_admin.sql) ends an account's tokens together with
-- its sessions; a password change ends none.

-- name: InsertDeviceToken :exec
-- A new device token; last_used_at starts at the creation time.
INSERT INTO device_tokens (id, user_id, token_hmac, name, created_at, last_used_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(token_hmac), sqlc.arg(name), sqlc.arg(created_at), sqlc.arg(created_at));

-- name: TrimUserDeviceTokens :many
-- Makes room for a new device token: deletes all but the keep most recently
-- used ones of the account. Run under LockUserForSignIn. Returns the deleted
-- IDs, so their open event streams can be ended (CON-APP-002).
DELETE FROM device_tokens t
WHERE t.user_id = sqlc.arg(user_id)
  AND t.id NOT IN (
      SELECT k.id FROM device_tokens k
      WHERE k.user_id = sqlc.arg(user_id)
      ORDER BY k.last_used_at DESC, k.id DESC
      LIMIT sqlc.arg(keep)::int)
RETURNING t.id;

-- name: GetDeviceTokenByHMAC :one
-- The device token with this keyed hash and its user's current administrator
-- grant, read on every request like a session (FR-PERM-011).
SELECT t.id, t.user_id, t.last_used_at, u.is_admin
FROM device_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hmac = sqlc.arg(token_hmac);

-- name: GetStreamDeviceToken :one
-- The device token of an open event stream, by ID, for the re-check at every
-- keep-alive (compare GetStreamSession). A missing row ends the stream.
SELECT t.last_used_at, u.is_admin
FROM device_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.id = sqlc.arg(id);

-- name: TouchDeviceToken :execrows
-- Records a use, unless one was recorded after stale_before (at most one write
-- an hour, also when several requests arrive at once).
UPDATE device_tokens
SET last_used_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND last_used_at <= sqlc.arg(stale_before);

-- name: ListUserDeviceTokens :many
-- The account's device tokens, most recently used first. Never selects the
-- token hash (FR-APP-005).
SELECT id, name, created_at, last_used_at
FROM device_tokens
WHERE user_id = sqlc.arg(user_id)
ORDER BY last_used_at DESC, id DESC;

-- name: DeleteUserDeviceToken :execrows
-- Ends one device token of the user. Zero rows means it is unknown or belongs
-- to another user (FR-AUTH-017: not found).
DELETE FROM device_tokens WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);
