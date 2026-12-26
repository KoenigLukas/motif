-- App API reads and edits of adopted speakers (listSpeakers, getSpeaker,
-- updateSpeaker; FR-SPKR-001..003, FR-AUDIO-005, IR-SPKR-001).

-- name: ListAdoptedSpeakersByID :many
-- The adopted speakers among the given IDs with their room name, ordered by
-- name (case-insensitive), then ID.
SELECT s.id, s.name, s.description, s.room_id, s.saved_volume, s.output_method,
       s.last_heartbeat_at, s.identity_conflict_at, s.identity_conflict_address, r.name AS room_name
FROM speakers s
LEFT JOIN rooms r ON r.id = s.room_id
WHERE s.adoption_state = 'adopted'
  AND s.id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY lower(s.name), s.id;

-- name: GetAdoptedSpeaker :one
-- One adopted speaker with its room name; no row when none has the ID.
SELECT s.id, s.name, s.description, s.room_id, s.saved_volume, s.output_method,
       s.last_heartbeat_at, s.identity_conflict_at, s.identity_conflict_address, r.name AS room_name
FROM speakers s
LEFT JOIN rooms r ON r.id = s.room_id
WHERE s.id = sqlc.arg(id) AND s.adoption_state = 'adopted';

-- name: LockAdoptedSpeaker :one
-- Locks one adopted speaker for an update and returns its current room and
-- saved volume; no row when none has the ID.
SELECT id, room_id, saved_volume
FROM speakers
WHERE id = sqlc.arg(id) AND adoption_state = 'adopted'
FOR UPDATE;

-- name: UpdateAdoptedSpeaker :execrows
-- Applies the members the request carried: a set_* flag true writes that
-- column (description and room may be NULL), false keeps it. A name taken by
-- another adopted speaker raises the unique violation of the lower(name)
-- index, a room deleted meanwhile the foreign-key violation.
UPDATE speakers
SET name = CASE WHEN sqlc.arg(set_name)::boolean THEN sqlc.arg(name)::text ELSE name END,
    description = CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description)::text ELSE description END,
    room_id = CASE WHEN sqlc.arg(set_room)::boolean THEN sqlc.narg(room_id)::uuid ELSE room_id END,
    saved_volume = CASE WHEN sqlc.arg(set_volume)::boolean THEN sqlc.arg(saved_volume)::smallint ELSE saved_volume END,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id) AND adoption_state = 'adopted';
