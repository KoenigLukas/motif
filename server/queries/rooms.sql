-- App API rooms (listRooms, createRoom, getRoom, updateRoom, deleteRoom;
-- FR-ROOM-001..004, DR-ROOM-001, IR-ROOM-001, NFR-ROOM-001).

-- name: ListRoomsByID :many
-- The rooms among the given IDs with whether they have a plan, ordered by
-- name (case-insensitive), then ID.
SELECT r.id, r.name, r.description, r.symbol, r.floor_id, r.place_x, r.place_z,
       EXISTS (SELECT 1 FROM room_plans p WHERE p.room_id = r.id)::boolean AS has_plan
FROM rooms r
WHERE r.id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY lower(r.name), r.id;

-- name: GetRoom :one
-- One room with whether it has a plan; no row when none has the ID.
SELECT r.id, r.name, r.description, r.symbol, r.floor_id, r.place_x, r.place_z,
       EXISTS (SELECT 1 FROM room_plans p WHERE p.room_id = r.id)::boolean AS has_plan
FROM rooms r
WHERE r.id = sqlc.arg(id);

-- name: LockRoom :one
-- Locks one room for an update or deletion; no row when none has the ID.
SELECT id FROM rooms WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: LockRoomForMembers :one
-- Locks one room for a membership change without blocking the key-share lock
-- that updateSpeaker's foreign key takes on its new room; it still conflicts
-- with LockRoom (updateRoom, deleteRoom) and with itself. No row when none
-- has the ID.
SELECT id FROM rooms WHERE id = sqlc.arg(id) FOR NO KEY UPDATE;

-- name: KeyShareRoom :many
-- Takes the key-share lock that a speaker's foreign key on its new room takes,
-- before updateSpeaker locks the speaker, so the room comes first as in every
-- other operation that locks a room and a speaker (BUG-005). It keeps the room
-- from being deleted (LockRoom) but not from a membership change
-- (LockRoomForMembers). No row when none has the ID.
SELECT id FROM rooms WHERE id = sqlc.arg(id) FOR KEY SHARE;

-- name: RoomMembersOf :many
-- The adopted speakers of the given rooms, ordered by room, name, ID.
SELECT s.room_id, s.id, s.name
FROM speakers s
WHERE s.adoption_state = 'adopted' AND s.room_id = ANY(sqlc.arg(room_ids)::uuid[])
ORDER BY s.room_id, lower(s.name), s.id;

-- name: InsertRoom :exec
-- A name held by another room raises the unique violation of
-- rooms_name_lower_key.
INSERT INTO rooms (id, name, description, symbol, floor_id, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.narg(description), sqlc.narg(symbol), sqlc.narg(floor_id), sqlc.arg(now), sqlc.arg(now));

-- name: UpdateRoom :execrows
-- Applies the members the request carried: a set_* flag true writes that
-- column (all but the name may be NULL), false keeps it. A trigger clears the
-- place of a room whose floor changes (FR-ROOM-012).
UPDATE rooms
SET name = CASE WHEN sqlc.arg(set_name)::boolean THEN sqlc.arg(name)::text ELSE name END,
    description = CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description)::text ELSE description END,
    symbol = CASE WHEN sqlc.arg(set_symbol)::boolean THEN sqlc.narg(symbol)::text ELSE symbol END,
    floor_id = CASE WHEN sqlc.arg(set_floor)::boolean THEN sqlc.narg(floor_id)::uuid ELSE floor_id END,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id);

-- name: RoomSpeakerIDs :many
-- Every speaker assigned to the room, ordered by ID.
SELECT id FROM speakers WHERE room_id = sqlc.arg(room_id) ORDER BY id;

-- name: DeleteRoom :execrows
-- Deletes the room; its plan, positions and grants cascade and its
-- speakers' room_id is set to NULL (FR-ROOM-003, NFR-ROOM-001).
DELETE FROM rooms WHERE id = sqlc.arg(id);

-- name: LockAdoptedSpeakersRooms :many
-- Locks the adopted speakers among the given IDs, in ID order so concurrent
-- membership changes cannot deadlock, and returns each one's current room
-- (changeRoomMembers; FR-ROOM-008).
SELECT id, room_id
FROM speakers
WHERE id = ANY(sqlc.arg(ids)::uuid[]) AND adoption_state = 'adopted'
ORDER BY id
FOR UPDATE;

-- name: SetSpeakersRoom :execrows
-- Moves the given speakers into the room, or out of every room when room_id
-- is NULL. A trigger deletes the plan position of each speaker whose room
-- changes (FR-ROOM-010).
UPDATE speakers
SET room_id = sqlc.narg(room_id)::uuid, updated_at = sqlc.arg(now)::timestamptz
WHERE id = ANY(sqlc.arg(ids)::uuid[]) AND adoption_state = 'adopted';

-- name: SpeakerPositionRooms :many
-- The rooms in which the given speakers have a plan position, ordered by
-- speaker. Read before a room change, since the change deletes the position.
SELECT speaker_id, room_id
FROM speaker_positions
WHERE speaker_id = ANY(sqlc.arg(speaker_ids)::uuid[])
ORDER BY speaker_id;

-- name: RoomsActiveSession :one
-- A session that targets one of the given rooms, no row when none does
-- (409 target_playing, FR-ROOM-008).
SELECT id FROM playback_sessions
WHERE origin_room_id = ANY(sqlc.arg(room_ids)::uuid[])
ORDER BY id
LIMIT 1;
