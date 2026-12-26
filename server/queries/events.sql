-- name: GetStreamSession :one
-- The session of an open event stream, by ID, with its owner's current
-- administrator grant (ADR 0012, CON-APP-002). The stream re-checks it at
-- every keep-alive: a missing row or one past refresh_idle_expires_at ends
-- the stream with signed_out. Read only, so an open stream never extends the
-- session's idle lifetime.
SELECT s.refresh_idle_expires_at, u.is_admin
FROM auth_sessions s
JOIN users u ON u.id = s.user_id
WHERE s.id = sqlc.arg(id);
