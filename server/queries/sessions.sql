-- name: GetSessionByAccessHMAC :one
-- The session an access token belongs to, looked up by the token's keyed
-- hash (ADR 0010, ADR 0011), with the caller's direct administrator grant
-- read fresh on every request (FR-PERM-011). The caller compares
-- access_expires_at with the current time: a session that is found but past
-- it answers access_expired (IR-AUTH-002).
SELECT s.id, s.user_id, s.access_expires_at, u.is_admin
FROM auth_sessions s
JOIN users u ON u.id = s.user_id
WHERE s.access_hmac = sqlc.arg(access_hmac);

-- name: DeleteIdleSessions :many
-- The periodic cleanup: deletes the sessions whose refresh idle lifetime
-- ended at or before cutoff (data-model.md auth_sessions) and returns their
-- IDs, so their open event streams can be ended (CON-APP-002).
DELETE FROM auth_sessions
WHERE refresh_idle_expires_at <= sqlc.arg(cutoff)
RETURNING id;
