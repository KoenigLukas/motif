-- Password recovery by reset code and by administrator-issued recovery link
-- (FR-AUTH-006, FR-AUTH-012, FR-AUTH-015, D-012, D-044, data-model.md
-- users and recovery_links). Reset codes and link tokens are stored only as
-- keyed hashes (NFR-AUTH-002, ADR 0010).
--
-- Lock order: the users row first, then its recovery_links rows. Deleting
-- an account (users_admin.sql) removes its links through the cascade in the
-- same order, so the recovery transactions cannot deadlock with it.

-- name: LockUserForRecovery :one
-- Locks an account row while its credentials or recovery links change and
-- returns what the recovery operations re-check under the lock: the
-- administrator grant (links are only for standard accounts, FR-AUTH-015)
-- and the current reset code. NO KEY UPDATE conflicts with the update that
-- grants administrator status, so a promotion and a link redemption are
-- serialized, and does not block foreign-key checks. The username lets a
-- link recovery clear the account's throttle streak (NFR-AUTH-005).
SELECT id, username, is_admin, reset_code_hmac
FROM users
WHERE id = sqlc.arg(id)
FOR NO KEY UPDATE;

-- name: InsertRecoveryLink :exec
-- A new recovery link for a standard account (issueRecoveryLink). Run under
-- LockUserForRecovery after checking the account is not an administrator.
INSERT INTO recovery_links (id, user_id, token_hmac, created_by, created_at, expires_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(token_hmac), sqlc.arg(created_by), sqlc.arg(created_at), sqlc.arg(expires_at));

-- name: GetRecoveryLinkByToken :one
-- The recovery link a token belongs to, without a lock: recoverWithLink
-- checks it before hashing the new password, then re-checks it under
-- LockRecoveryLink.
SELECT id, user_id, expires_at, consumed_at, revoked_at
FROM recovery_links
WHERE token_hmac = sqlc.arg(token_hmac);

-- name: LockRecoveryLink :one
-- Locks a recovery link for its redemption, so two redemptions of one link
-- are serialized and the second sees it consumed (single use). Run after
-- LockUserForRecovery.
SELECT id, user_id, expires_at, consumed_at, revoked_at
FROM recovery_links
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: ConsumeRecoveryLink :exec
-- Marks a recovery link used (FR-AUTH-015).
UPDATE recovery_links SET consumed_at = sqlc.arg(now)::timestamptz WHERE id = sqlc.arg(id);

-- name: RevokeOutstandingRecoveryLinks :execrows
-- Revokes every unused, unrevoked recovery link of an account after a
-- successful recovery (FR-AUTH-006, FR-AUTH-015, data-model.md
-- recovery_links.revoked_at). Run after ConsumeRecoveryLink, so the
-- consumed link keeps consumed_at only.
UPDATE recovery_links
SET revoked_at = sqlc.arg(now)::timestamptz
WHERE user_id = sqlc.arg(user_id) AND consumed_at IS NULL AND revoked_at IS NULL;

-- name: ReplaceUserCredentials :execrows
-- Sets a new password hash and reset code after a successful recovery
-- (FR-AUTH-006, FR-AUTH-012, FR-AUTH-015). Run under LockUserForRecovery.
UPDATE users
SET password_hash = sqlc.arg(password_hash), reset_code_hmac = sqlc.arg(reset_code_hmac), updated_at = now()
WHERE id = sqlc.arg(id);
