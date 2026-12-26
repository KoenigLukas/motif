-- Adoption of pending speakers by administrators (listPendingSpeakers,
-- adoptSpeaker, rejectSpeaker; FR-DISC-001, FR-DISC-002, DR-SPKR-001,
-- IR-DISC-001, FR-APP-009).

-- name: ListPendingSpeakers :many
-- Pending speakers, oldest first. pairing_code_expires_at is NULL when no
-- code was requested; the caller treats an expired one as none.
SELECT id, name, node_identity, address, first_seen_at,
       pairing_code_expires_at
FROM speakers
WHERE adoption_state = 'pending'
ORDER BY first_seen_at, id;

-- name: LockSpeakerForDecision :one
-- Locks one speaker row for an adoption or a rejection, so two decisions on
-- the same speaker run one after the other. No row: no such speaker.
SELECT adoption_state, pairing_code_hmac, pairing_code_expires_at
FROM speakers
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: GetRoomName :one
-- The name of a room, to validate roomId and to answer the assignment. No
-- row: no such room.
SELECT name FROM rooms WHERE id = sqlc.arg(id);

-- name: AdoptSpeaker :one
-- Adopts the locked pending speaker: name, optional room, adopted_at; the
-- pairing code is consumed. A name taken by another adopted speaker raises
-- the unique violation of the lower(name) index; a room deleted in between
-- the foreign-key violation.
UPDATE speakers
SET adoption_state = 'adopted',
    name = sqlc.arg(name),
    room_id = sqlc.narg(room_id),
    adopted_at = sqlc.arg(now)::timestamptz,
    pairing_code_hmac = NULL,
    pairing_code_expires_at = NULL,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id)
  AND adoption_state = 'pending'
RETURNING id, name, description, room_id, saved_volume, output_method, last_heartbeat_at;

-- name: RejectSpeaker :execrows
-- Rejects a pending speaker and clears its pairing code.
UPDATE speakers
SET adoption_state = 'rejected',
    pairing_code_hmac = NULL,
    pairing_code_expires_at = NULL,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id)
  AND adoption_state = 'pending';

-- name: DeleteStalePendingSpeakers :many
-- The expiry sweep of pending speakers (nodes.pending_expiry, NFR-SEC-001):
-- deletes at most max_rows pending speakers whose last contact (updated_at)
-- is before cutoff, oldest first. Adopted and rejected speakers are never
-- selected (a rejected node stays rejected until fresh setup); a row an
-- adoption or rejection holds locked is skipped, and the outer WHERE checks
-- the state again, so a row decided meanwhile stays.
DELETE FROM speakers
WHERE id IN (
    SELECT s.id
    FROM speakers s
    WHERE s.adoption_state = 'pending'
      AND s.updated_at < sqlc.arg(cutoff)::timestamptz
    ORDER BY s.updated_at, s.id
    LIMIT sqlc.arg(max_rows)::integer
    FOR UPDATE SKIP LOCKED
)
  AND adoption_state = 'pending'
  AND updated_at < sqlc.arg(cutoff)::timestamptz
RETURNING id;
