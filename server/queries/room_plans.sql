-- App API room plans and speaker positions (getRoomPlan, putRoomPlan,
-- deleteRoomPlan, setSpeakerPosition, clearSpeakerPosition; FR-ROOM-010,
-- FR-SPKR-009, D-105).

-- name: GetRoomPlan :one
-- The plan rectangle of a room; no row when the room has no plan.
SELECT room_id, width, height FROM room_plans WHERE room_id = sqlc.arg(room_id);

-- name: LockRoomPlan :one
-- Locks the plan row of a room, so a resize and a placement take turns; no
-- row when the room has no plan.
SELECT room_id, width, height FROM room_plans WHERE room_id = sqlc.arg(room_id) FOR UPDATE;

-- name: ListRoomPlanPositions :many
-- The positions on a room's plan, ordered by speaker.
SELECT speaker_id, x, y FROM speaker_positions
WHERE room_id = sqlc.arg(room_id)
ORDER BY speaker_id;

-- name: UpsertRoomPlan :exec
-- Creates the plan or resizes it.
INSERT INTO room_plans (room_id, width, height, updated_at)
VALUES (sqlc.arg(room_id), sqlc.arg(width), sqlc.arg(height), sqlc.arg(now))
ON CONFLICT (room_id) DO UPDATE
SET width = EXCLUDED.width, height = EXCLUDED.height, updated_at = EXCLUDED.updated_at;

-- name: DeletePositionsOutsidePlan :execrows
-- Clears the positions beyond the (new) rectangle of a room's plan.
DELETE FROM speaker_positions
WHERE room_id = sqlc.arg(room_id) AND (x > sqlc.arg(width)::integer OR y > sqlc.arg(height)::integer);

-- name: DeleteRoomPlan :execrows
-- Deletes the plan; its positions go with it (ON DELETE CASCADE).
DELETE FROM room_plans WHERE room_id = sqlc.arg(room_id);

-- name: UpsertSpeakerPosition :exec
-- Places or moves a speaker on its room's plan.
INSERT INTO speaker_positions (speaker_id, room_id, x, y)
VALUES (sqlc.arg(speaker_id), sqlc.arg(room_id), sqlc.arg(x), sqlc.arg(y))
ON CONFLICT (speaker_id) DO UPDATE
SET room_id = EXCLUDED.room_id, x = EXCLUDED.x, y = EXCLUDED.y;

-- name: DeleteSpeakerPosition :execrows
-- Clears a speaker's position.
DELETE FROM speaker_positions WHERE speaker_id = sqlc.arg(speaker_id);

-- name: SpeakerRoomOf :one
-- The room of an adopted speaker, read without a lock (room first, then the
-- speaker row); NULL room_id when it has none, no row when it is not adopted.
SELECT room_id FROM speakers WHERE id = sqlc.arg(id) AND adoption_state = 'adopted';

-- name: LockRoomShared :one
-- Locks a room FOR NO KEY UPDATE: it excludes deleteRoom and other room
-- locks but not the key-share lock of updateSpeaker.
SELECT id FROM rooms WHERE id = sqlc.arg(id) FOR NO KEY UPDATE;
