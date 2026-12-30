-- File queues of playback sessions (data-model.md section 6, queue_items;
-- DR-AUDIO-003, FR-AUDIO-012, FR-AUDIO-014). A queue belongs to one live file
-- session and goes with it (ON DELETE CASCADE); its rows reference their
-- library ON DELETE RESTRICT, and updateLibrary/deleteLibrary refuse while
-- any row references the library (libraries.sql LibraryQueueSession).
--
-- Lock order: LockPlaybackSession first, then ShareLibrary, then the queue
-- rows. A library change takes only its own row (LockLibrary, FOR UPDATE),
-- so a file start or a queue append, which holds FOR SHARE on the library
-- while it writes queue rows, serializes against it without a cycle.

-- name: ShareLibrary :one
-- Reads a library and holds a share lock on its row until the transaction
-- ends, so an update or deletion (LockLibrary) waits for the queue rows this
-- transaction writes, and this transaction sees a change that committed
-- before (FR-AUDIO-012, ADR 0054). No row: the library was deleted.
SELECT id, kind, root_path, expected_mount_source, enabled, published
FROM audio_libraries
WHERE id = sqlc.arg(id)
FOR SHARE;

-- name: InsertQueueItems :execrows
-- Writes the queue of a file session: item i of the arrays at position i
-- (0-based), all from one library, each with its place in the order without
-- shuffle (FR-AUDIO-014), and its title and artist tags (empty: none,
-- D-228). The arrays have the same length. They are unnested side by side: a
-- subscript walks its text array from the start, for every row again.
INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name, title, artist, cover_ref, original_position)
SELECT sqlc.arg(session_id)::uuid, i.position, sqlc.arg(library_id)::uuid, i.item_ref, i.file_name,
       NULLIF(i.title, ''), NULLIF(i.artist, ''), NULLIF(i.cover_ref, ''), i.original_position
FROM (
    SELECT generate_series(0, cardinality(sqlc.arg(item_refs)::text[]) - 1)::integer AS position,
           unnest(sqlc.arg(item_refs)::text[]) AS item_ref, unnest(sqlc.arg(file_names)::text[]) AS file_name,
           unnest(sqlc.arg(titles)::text[]) AS title, unnest(sqlc.arg(artists)::text[]) AS artist,
           unnest(sqlc.arg(cover_refs)::text[]) AS cover_ref,
           unnest(sqlc.arg(original_positions)::integer[]) AS original_position
) AS i;

-- name: StartFileSessionQueue :one
-- Marks the queue of an activating file session: revision 0, the first item
-- current at media position 0, the source connected without a deadline (a
-- file has no source wait, ADR 0054), repeat off, the shuffle state, and the
-- first item's duration (null: not known; FR-AUDIO-022). The caller's lifecycle change has
-- increased the incarnation; this does not. Returns the incarnation. No row:
-- no live session has the ID.
UPDATE playback_sessions
SET source_status = 'connected', source_deadline_at = NULL,
    queue_revision = 0, queue_current_position = 0, media_position_ms = 0,
    media_duration_ms = sqlc.narg(media_duration_ms)::bigint, repeat_mode = 'off',
    shuffle = sqlc.arg(shuffle)::boolean
WHERE id = sqlc.arg(id)
RETURNING incarnation;

-- name: GetQueueItem :one
-- One queue item of a session by position, for example the current item.
-- No row: the session has no item there.
SELECT position, library_id, item_ref, file_name, title, artist, cover_ref
FROM queue_items
WHERE session_id = sqlc.arg(session_id) AND position = sqlc.arg(position);

-- name: CountQueueItems :one
-- The number of items in a session's queue, played ones included.
SELECT count(*) FROM queue_items WHERE session_id = sqlc.arg(session_id);

-- name: ListQueueItems :many
-- The queue of a session in position order, each item with the code of the
-- last check that skipped it (null: none since it last played).
SELECT position, library_id, item_ref, file_name, title, artist, cover_ref, original_position, item_error
FROM queue_items
WHERE session_id = sqlc.arg(session_id)
ORDER BY position;

-- name: DeleteQueueItemsAfter :exec
-- Removes the pending items of a session's queue (positions after the given
-- one). With position -1 the whole queue goes (the new order of a lap,
-- FR-AUDIO-017); the caller writes the new items in the same transaction.
DELETE FROM queue_items
WHERE session_id = sqlc.arg(session_id) AND position > sqlc.arg(position)::integer;

-- name: DeleteQueueItemsBetween :exec
-- Removes the items at the positions first to last of a session's queue, the
-- first half of a move, a removal or a new order of the pending items; the
-- caller writes the changed items back in the same transaction (editQueue,
-- FR-AUDIO-014).
DELETE FROM queue_items
WHERE session_id = sqlc.arg(session_id)
  AND position BETWEEN sqlc.arg(first)::integer AND sqlc.arg(last)::integer;

-- name: AppendQueueItems :execrows
-- Writes items at consecutive positions from first_position: item i of the
-- arrays (1-based) at first_position + i - 1. The arrays have the same
-- length. Items may come from different libraries. An empty title, artist
-- or item error is none, so a rewritten item keeps the tags and the error it
-- had. Unnested side by side for the reason given at InsertQueueItems.
INSERT INTO queue_items (session_id, position, library_id, item_ref, file_name, title, artist, cover_ref, original_position, item_error)
SELECT sqlc.arg(session_id)::uuid, sqlc.arg(first_position)::integer + i.position, i.library_id, i.item_ref, i.file_name,
       NULLIF(i.title, ''), NULLIF(i.artist, ''), NULLIF(i.cover_ref, ''), i.original_position, NULLIF(i.item_error, '')
FROM (
    SELECT generate_series(0, cardinality(sqlc.arg(item_refs)::text[]) - 1)::integer AS position,
           unnest(sqlc.arg(library_ids)::uuid[]) AS library_id,
           unnest(sqlc.arg(item_refs)::text[]) AS item_ref, unnest(sqlc.arg(file_names)::text[]) AS file_name,
           unnest(sqlc.arg(titles)::text[]) AS title, unnest(sqlc.arg(artists)::text[]) AS artist,
           unnest(sqlc.arg(cover_refs)::text[]) AS cover_ref,
           unnest(sqlc.arg(original_positions)::integer[]) AS original_position,
           unnest(sqlc.arg(item_errors)::text[]) AS item_error
) AS i;

-- name: SetQueueItemErrors :exec
-- Sets the item error of the items at positions (D-207): the code of an item
-- an advance skipped, or the empty string (stored as null) for the item that
-- became current and plays. The arrays have the same length.
UPDATE queue_items AS q
SET item_error = NULLIF((sqlc.arg(codes)::text[])[i], '')
FROM generate_subscripts(sqlc.arg(positions)::integer[], 1) AS i
WHERE q.session_id = sqlc.arg(session_id) AND q.position = (sqlc.arg(positions)::integer[])[i];

-- name: FillQueueItemDetails :execrows
-- Fills the empty title, artist and cover of the items of one library that
-- were queued before the server had looked for them (ADR 0148); the empty
-- string is none, and a value that is there stays. An item is found by its
-- item ID, since an edit may have moved it. The arrays have the same length.
-- The caller holds the session lock. No join: without statistics on a queue
-- just written, PostgreSQL compared every row with every array element (2.3 s
-- for 200 of 40,000 rows). Returns the number of those items in the queue
-- that still lacked something.
UPDATE queue_items
SET title = COALESCE(title, NULLIF((sqlc.arg(titles)::text[])[array_position(sqlc.arg(item_refs)::text[], item_ref)], '')),
    artist = COALESCE(artist, NULLIF((sqlc.arg(artists)::text[])[array_position(sqlc.arg(item_refs)::text[], item_ref)], '')),
    cover_ref = COALESCE(cover_ref, NULLIF((sqlc.arg(cover_refs)::text[])[array_position(sqlc.arg(item_refs)::text[], item_ref)], ''))
WHERE session_id = sqlc.arg(session_id) AND library_id = sqlc.arg(library_id)
  AND item_ref = ANY (sqlc.arg(item_refs)::text[])
  AND (title IS NULL OR artist IS NULL OR cover_ref IS NULL);

-- name: BumpQueueRevision :one
-- Increments the queue revision of a file session once per successful edit
-- (data-model.md, queue_items) and returns it. The incarnation does not
-- change: a queue edit is bound to the revision. No row: no live file
-- session has the ID.
UPDATE playback_sessions
SET queue_revision = queue_revision + 1
WHERE id = sqlc.arg(id) AND queue_revision IS NOT NULL
RETURNING queue_revision;

-- name: SetSessionShuffle :exec
-- Switches shuffle on or off (editQueue, FR-AUDIO-014). The incarnation does
-- not change: a queue edit is bound to the revision (BumpQueueRevision).
UPDATE playback_sessions
SET shuffle = sqlc.arg(shuffle)::boolean
WHERE id = sqlc.arg(id);
