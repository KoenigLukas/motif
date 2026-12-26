-- Sign-in, session rotation and the caller's own sessions (FR-AUTH-003,
-- FR-AUTH-004, FR-AUTH-005, FR-AUTH-016, NFR-AUTH-004, ADR 0011). Tokens are
-- stored only as keyed hashes (ADR 0010). The caller generates every UUIDv7
-- key (store.NewID).

-- name: LockUserForSignIn :one
-- Locks the account row for the sign-in transaction, so concurrent sign-ins
-- of one account are serialized and the session limit holds (NFR-AUTH-004,
-- data-model.md auth_sessions "at most 5 rows per user", App invariant). NO
-- KEY UPDATE does not block the foreign-key checks of other transactions.
-- It returns the password hash, so the sign-in can check under the lock
-- that the hash it verified is still the stored one: a password changed
-- after the verification (changeMyPassword, recovery) refuses the sign-in
-- (FR-AUTH-007).
SELECT id, password_hash FROM users WHERE id = sqlc.arg(id) FOR NO KEY UPDATE;

-- name: TrimUserSessions :many
-- Makes room for a new session: deletes the account's sessions past their
-- refresh idle lifetime and all but the keep most recently refreshed live
-- ones, so the least recently used sessions end first (NFR-AUTH-004). Run
-- under LockUserForSignIn. Returns the deleted session IDs, so their open
-- event streams can be ended (CON-APP-002).
DELETE FROM auth_sessions s
WHERE s.user_id = sqlc.arg(user_id)
  AND (s.refresh_idle_expires_at <= sqlc.arg(now)
       OR s.id NOT IN (
           SELECT k.id FROM auth_sessions k
           WHERE k.user_id = sqlc.arg(user_id) AND k.refresh_idle_expires_at > sqlc.arg(now)
           ORDER BY k.last_refreshed_at DESC, k.id DESC
           LIMIT sqlc.arg(keep)::int))
RETURNING s.id;

-- name: InsertSession :exec
-- A new sign-in session; last_refreshed_at starts at the sign-in time
-- (data-model.md auth_sessions, D-108).
INSERT INTO auth_sessions (id, user_id, access_hmac, access_expires_at, refresh_hmac,
                           refresh_idle_expires_at, device_label, created_at, last_refreshed_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(access_hmac), sqlc.arg(access_expires_at), sqlc.arg(refresh_hmac),
        sqlc.arg(refresh_idle_expires_at), sqlc.arg(device_label), sqlc.arg(created_at), sqlc.arg(created_at));

-- name: UpdatePasswordHashIfUnchanged :execrows
-- Stores a rehash with the current Argon2id parameters after a successful
-- sign-in (ADR 0010, NFR-AUTH-001). A password changed in the meantime is
-- kept: the update matches only the hash that was verified.
UPDATE users
SET password_hash = sqlc.arg(new_hash), updated_at = now()
WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(old_hash);

-- name: GetSessionByRefreshHMAC :one
-- The session a refresh token belongs to, as its current or its previous
-- (already rotated) token, locked for the rotation (FR-AUTH-004, ADR 0011).
-- reused is true when the token is the previous one.
SELECT id, refresh_idle_expires_at, (refresh_hmac <> sqlc.arg(refresh_hmac)::bytea)::boolean AS reused
FROM auth_sessions
WHERE refresh_hmac = sqlc.arg(refresh_hmac) OR previous_refresh_hmac = sqlc.arg(refresh_hmac)
LIMIT 1
FOR UPDATE;

-- name: RotateSession :execrows
-- Replaces both tokens of a session, keeps the presented refresh token as the
-- previous one for reuse detection and restarts the refresh idle lifetime
-- (FR-AUTH-004, NFR-AUTH-007). The right-hand refresh_hmac is the old value.
UPDATE auth_sessions
SET access_hmac             = sqlc.arg(access_hmac),
    access_expires_at       = sqlc.arg(access_expires_at),
    previous_refresh_hmac   = refresh_hmac,
    refresh_hmac            = sqlc.arg(refresh_hmac),
    refresh_idle_expires_at = sqlc.arg(refresh_idle_expires_at),
    last_refreshed_at       = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: DeleteSession :execrows
-- Ends a session: both of its tokens stop working at once (FR-AUTH-005,
-- ADR 0011).
DELETE FROM auth_sessions WHERE id = sqlc.arg(id);

-- name: DeleteUserSession :execrows
-- Ends one of the caller's own sessions. Zero rows means the session is
-- unknown or belongs to another user (FR-AUTH-016: not found).
DELETE FROM auth_sessions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DeleteOtherUserSessions :many
-- Ends all of the caller's sessions except the current one (FR-AUTH-016)
-- and returns their IDs, so their open event streams can be ended
-- (CON-APP-002).
DELETE FROM auth_sessions WHERE user_id = sqlc.arg(user_id) AND id <> sqlc.arg(current_id)
RETURNING id;

-- name: ListUserSessions :many
-- The account's live sessions, most recently refreshed first (FR-AUTH-016).
-- Never selects a token hash (FR-APP-005).
SELECT id, device_label, created_at, last_refreshed_at
FROM auth_sessions
WHERE user_id = sqlc.arg(user_id) AND refresh_idle_expires_at > sqlc.arg(now)
ORDER BY last_refreshed_at DESC, id DESC;

-- name: CountUserSessions :one
-- The number of the account's live sessions (Me.sessionCount, NFR-AUTH-004).
SELECT count(*) FROM auth_sessions
WHERE user_id = sqlc.arg(user_id) AND refresh_idle_expires_at > sqlc.arg(now);

-- name: GetUserProfile :one
-- The profile fields of an account, without any secret (FR-AUTH-008).
SELECT id, username, avatar, is_admin, created_at
FROM users
WHERE id = sqlc.arg(id);

-- name: ListUserGroupRefs :many
-- The user groups an account belongs to, shown to administrators only
-- (FR-AUTH-008).
SELECT g.id, g.name
FROM user_groups g
JOIN user_group_members m ON m.group_id = g.id
WHERE m.user_id = sqlc.arg(user_id)
ORDER BY lower(g.name), g.id;
