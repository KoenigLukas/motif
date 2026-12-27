-- Audio libraries (FR-AUDIO-012, FR-AUDIO-013, FR-AUDIO-015, DR-AUDIO-002,
-- D-075). Lists are ordered by name (case-insensitive), then ID.

-- name: ListLibraries :many
-- Every library: what an administrator sees.
SELECT * FROM audio_libraries
ORDER BY lower(name), id;

-- name: ListReadableLibraries :many
-- The libraries a non-administrator reader sees: published, enabled and
-- available (FR-AUDIO-013).
SELECT * FROM audio_libraries
WHERE published AND enabled AND availability = 'available'
ORDER BY lower(name), id;

-- name: GetLibrary :one
SELECT * FROM audio_libraries WHERE id = sqlc.arg(id);

-- name: InsertLibrary :one
-- A new library, always unpublished (D-075). server_created: the server made
-- its folder in the data root (ADR 0063 point 2).
INSERT INTO audio_libraries (
    id, name, kind, root_path, expected_mount_source, enabled, published,
    availability, availability_checked_at, server_created, writable, created_at, updated_at, symbol
) VALUES (
    sqlc.arg(id), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(root_path),
    sqlc.narg(expected_mount_source), sqlc.arg(enabled), false,
    sqlc.arg(availability), sqlc.narg(availability_checked_at),
    sqlc.arg(server_created), sqlc.arg(writable), sqlc.arg(now), sqlc.arg(now), sqlc.narg(symbol)
)
RETURNING *;

-- name: PublishLibrary :one
-- Publishes a library; publishing a published library changes nothing
-- (not even updated_at). Returns the library and whether it was published
-- before; no row when no library has the ID.
WITH old AS (
    SELECT l.id, l.published FROM audio_libraries l WHERE l.id = sqlc.arg(id) FOR UPDATE
)
UPDATE audio_libraries a
SET published = true,
    updated_at = CASE WHEN old.published THEN a.updated_at ELSE sqlc.arg(now) END
FROM old
WHERE a.id = old.id
RETURNING a.id, a.name, a.kind, a.root_path, a.expected_mount_source, a.enabled, a.published,
          a.availability, a.availability_checked_at, a.created_at, a.updated_at,
          a.server_created, a.writable, a.symbol,
          old.published AS was_published;

-- name: LockLibrary :one
-- Reads a library and holds its row lock until the transaction ends, so a
-- queue append or file start (FOR SHARE) is serialized against a change or
-- deletion (FR-AUDIO-012, ADR 0054).
SELECT * FROM audio_libraries WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: LibraryQueueSessions :many
-- The IDs of every session whose queue references the library, ordered
-- (library_in_use of updateLibrary and deleteLibrary names them, D-207);
-- none when no queue does.
SELECT DISTINCT session_id FROM queue_items WHERE library_id = sqlc.arg(id)
ORDER BY session_id;

-- name: LibraryItemQueueSession :one
-- The lowest ID of the sessions whose queue references the file with the
-- item ID item_ref in the library (deleteLibraryItem answers library_in_use
-- naming it); no row when none does. Item IDs are canonical, so the stored
-- ID of a queued file equals the ID of its path.
SELECT session_id FROM queue_items
WHERE library_id = sqlc.arg(id) AND item_ref = sqlc.arg(item_ref)
ORDER BY session_id LIMIT 1;

-- name: UpdateLibrary :one
-- Stores the full new configuration of a library the caller has locked.
UPDATE audio_libraries
SET name = sqlc.arg(name),
    root_path = sqlc.arg(root_path),
    expected_mount_source = sqlc.narg(expected_mount_source),
    enabled = sqlc.arg(enabled),
    published = sqlc.arg(published),
    availability = sqlc.arg(availability),
    availability_checked_at = sqlc.narg(availability_checked_at),
    writable = sqlc.arg(writable),
    symbol = sqlc.narg(symbol),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteLibrary :execrows
-- Removes the configuration only; the caller removes the files of a
-- server-created library after the commit (FR-AUDIO-015, FR-AUDIO-019). queue_items.library_id is ON DELETE RESTRICT.
DELETE FROM audio_libraries WHERE id = sqlc.arg(id);

-- name: SetLibraryAvailability :one
-- Records the result of an availability check (FR-AUDIO-015). Only the
-- availability columns change; updated_at stays, as the library's
-- configuration did not change. Returns the library with its availability
-- before; no row when no library has the ID or when its kind, root or mount
-- source are no longer the ones that were checked (a re-point committed
-- meanwhile: the old root's result must not be recorded).
WITH old AS (
    SELECT l.id, l.availability, l.writable FROM audio_libraries l WHERE l.id = sqlc.arg(id) FOR UPDATE
)
UPDATE audio_libraries a
SET availability = sqlc.arg(availability),
    availability_checked_at = sqlc.arg(checked_at),
    writable = sqlc.arg(writable)
FROM old
WHERE a.id = old.id
  AND a.kind = sqlc.arg(kind)
  AND a.root_path = sqlc.arg(root_path)
  AND a.expected_mount_source IS NOT DISTINCT FROM sqlc.narg(expected_mount_source)
RETURNING a.id, a.name, a.kind, a.root_path, a.expected_mount_source, a.enabled, a.published,
          a.availability, a.availability_checked_at, a.created_at, a.updated_at,
          a.server_created, a.writable, a.symbol,
          old.availability AS was_availability, old.writable AS was_writable;
