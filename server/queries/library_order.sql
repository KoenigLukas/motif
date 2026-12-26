-- Saved folder order (FR-AUDIO-020, DR-AUDIO-004, ADR 0063). folder_ref is
-- the item ID of the folder, the empty string for the library root;
-- item_ref the item ID of an entry.

-- name: GetLibraryFolderOrder :many
SELECT item_ref FROM library_folder_order
WHERE library_id = sqlc.arg(library_id) AND folder_ref = sqlc.arg(folder_ref)
ORDER BY position;

-- name: ListLibraryFolderOrders :many
-- Every saved order of a library, for the walk of a start or an append in the
-- default order (D-224, D-251): grouped by folder, each in position order.
SELECT folder_ref, item_ref FROM library_folder_order
WHERE library_id = sqlc.arg(library_id)
ORDER BY folder_ref, position;

-- name: DeleteLibraryFolderOrder :exec
DELETE FROM library_folder_order
WHERE library_id = sqlc.arg(library_id) AND folder_ref = sqlc.arg(folder_ref);

-- name: InsertLibraryFolderOrder :exec
INSERT INTO library_folder_order (library_id, folder_ref, position, item_ref)
SELECT sqlc.arg(library_id)::uuid, sqlc.arg(folder_ref)::text, (p.position - 1)::integer, p.item_ref
FROM unnest(sqlc.arg(item_refs)::text[]) WITH ORDINALITY AS p(item_ref, position);

-- name: PruneLibraryItemOrder :exec
-- A deleted item leaves the saved order of its folder, and a deleted
-- folder its own saved order.
DELETE FROM library_folder_order
WHERE library_id = sqlc.arg(library_id)
  AND (item_ref = sqlc.arg(item_ref) OR folder_ref = sqlc.arg(item_ref));

