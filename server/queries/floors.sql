-- App API floors and the places of rooms (listFloors, createFloor,
-- setFloorOrder, updateFloor, deleteFloor, setRoomPlaces; FR-ROOM-011,
-- FR-ROOM-012, DR-ROOM-002). Lock order: LockFloors, then a floor, then
-- rooms in ID order.

-- name: LockFloors :exec
-- Transaction-level advisory lock of every change to the set of floors or
-- their order, so concurrent ones take turns.
SELECT pg_advisory_xact_lock(sqlc.arg(lock_key)::bigint);

-- name: ListFloors :many
-- Every floor, the lowest first.
SELECT id, name FROM floors ORDER BY position;

-- name: InsertFloor :exec
-- Adds a floor on top of the others. The caller holds LockFloors. A name held
-- by another floor raises the unique violation of floors_name_lower_key.
INSERT INTO floors (id, name, position, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), (SELECT coalesce(max(f.position) + 1, 0) FROM floors f), sqlc.arg(now), sqlc.arg(now));

-- name: SetFloorPositions :exec
-- Numbers the floors from 0 in the given order. The caller holds LockFloors.
UPDATE floors f
SET position = (o.position - 1)::integer, updated_at = sqlc.arg(now)::timestamptz
FROM unnest(sqlc.arg(ids)::uuid[]) WITH ORDINALITY AS o(id, position)
WHERE f.id = o.id;

-- name: RenameFloor :execrows
-- A name held by another floor raises the unique violation of
-- floors_name_lower_key.
UPDATE floors SET name = sqlc.arg(name), updated_at = sqlc.arg(now) WHERE id = sqlc.arg(id);

-- name: LockFloor :one
-- Locks one floor for its deletion; no row when none has the ID.
SELECT id FROM floors WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: KeyShareFloor :many
-- Takes the key-share lock that a room's foreign key on its floor takes,
-- before the room is locked, so the floor comes first as in deleteFloor. It
-- keeps the floor from being deleted. No row when none has the ID.
SELECT id FROM floors WHERE id = sqlc.arg(id) FOR KEY SHARE;

-- name: DeleteFloor :exec
-- Deletes the floor; the foreign key takes its rooms off it and a trigger
-- clears their places.
DELETE FROM floors WHERE id = sqlc.arg(id);

-- name: LockFloorRooms :many
-- Locks the rooms of a floor, in ID order.
SELECT id FROM rooms WHERE floor_id = sqlc.arg(floor_id)::uuid ORDER BY id FOR NO KEY UPDATE;

-- name: LockRoomsForPlaces :many
-- Locks the given rooms, in ID order, and returns the floor and place of each.
SELECT id, floor_id, place_x, place_z FROM rooms WHERE id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY id FOR NO KEY UPDATE;

-- name: SetRoomPlaces :exec
-- Writes the places of the given rooms; placed false clears one. The arrays
-- have the same length.
UPDATE rooms r
SET place_x = CASE WHEN p.placed THEN p.x END,
    place_z = CASE WHEN p.placed THEN p.z END,
    updated_at = sqlc.arg(now)::timestamptz
FROM (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(placed)::boolean[]) AS placed,
             unnest(sqlc.arg(xs)::integer[]) AS x, unnest(sqlc.arg(zs)::integer[]) AS z) p
WHERE r.id = p.id;

-- name: RoomIDsOnFloor :many
-- The rooms of a floor, or those without one when floor_id is NULL.
SELECT id FROM rooms WHERE floor_id IS NOT DISTINCT FROM sqlc.narg(floor_id)::uuid ORDER BY id;
