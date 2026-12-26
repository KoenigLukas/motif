-- name: RecordHeartbeat :execrows
-- Stores the wall-clock time of a valid heartbeat (display only, FR-DISC-005;
-- the offline decision uses the server's monotonic clock, NFR-DISC-002) and
-- the address it came from (FR-DISC-003). The caller proved the node key and
-- credential. No row means the speaker was removed or is no longer adopted
-- meanwhile.
UPDATE speakers
SET last_heartbeat_at = sqlc.arg(at)::timestamptz,
    updated_at = CASE WHEN address IS DISTINCT FROM sqlc.arg(address)::inet THEN sqlc.arg(at)::timestamptz ELSE updated_at END,
    address = sqlc.arg(address)::inet
WHERE id = sqlc.arg(id)
  AND adoption_state = 'adopted';
