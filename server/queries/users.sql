-- name: GetUserByUsername :one
-- Usernames are compared case-insensitively through the unique index on
-- lower(username) (FR-AUTH-002, DR-AUTH-001).
SELECT id, username, password_hash, reset_code_hmac, is_admin, avatar, created_at, updated_at
FROM users
WHERE lower(username) = lower(sqlc.arg(username)::text);

-- name: CountAdministrators :one
-- Accounts holding the direct administrator grant (FR-PERM-011).
SELECT count(*) FROM users WHERE is_admin;
