-- name: LockAccountSetup :exec
-- Transaction-level advisory lock of `motif-server setup-admin` and the
-- development seed. It serializes account setup, so concurrent runs create at
-- most one first administrator (FR-AUTH-001). Released at commit or rollback.
SELECT pg_advisory_xact_lock(sqlc.arg(lock_key)::bigint);

-- name: InsertUser :exec
-- A new account. The caller adds its permission set and its default-group
-- membership in the same transaction (data-model.md permission_sets,
-- user_group_members). The caller generates the UUIDv7 key (data-model.md
-- Conventions): sqlc's catalogue does not know PostgreSQL 18's uuidv7().
INSERT INTO users (id, username, password_hash, reset_code_hmac, is_admin)
VALUES (sqlc.arg(id), sqlc.arg(username), sqlc.arg(password_hash), sqlc.arg(reset_code_hmac), sqlc.arg(is_admin));

-- name: InsertUserPermissionSet :exec
-- The personal permission set every user has (DR-PERM-001).
INSERT INTO permission_sets (id, user_id)
VALUES (sqlc.arg(id), sqlc.arg(user_id));

-- name: AddUserToDefaultGroup :execrows
-- New users join the default group in the transaction that creates them
-- (FR-AUTH-011, FR-PERM-009). Zero rows means the default group is missing.
INSERT INTO user_group_members (group_id, user_id)
SELECT g.id, sqlc.arg(user_id)
FROM user_groups g
WHERE g.is_default;
