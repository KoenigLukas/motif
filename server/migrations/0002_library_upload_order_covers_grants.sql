-- Library upload, saved folder order, cover snapshots and library grants
-- (D-176, ADR 0063 points 2, 3, 8 and 9, ADR 0064 point 5).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- Model: ALTER TABLE ADD COLUMN appends, so the new columns of
-- audio_libraries and queue_items come after the existing ones; the model's
-- table lists them in their logical place. Existing rows take the defaults:
-- every existing library is server_created = false and writable = false (the
-- next availability check refreshes writable), every queued item has no
-- cover_ref.

-- +goose Up

-- 3. Permissions: library grants. Same shape, cascades and index as the three
-- grant tables of 0001. FR-PERM-002, FR-PERM-003, FR-PERM-006, DR-PERM-002,
-- FR-AUDIO-013.
CREATE TABLE library_grants (
    permission_set_id uuid    NOT NULL REFERENCES permission_sets (id) ON DELETE CASCADE,
    library_id        uuid    NOT NULL REFERENCES audio_libraries (id) ON DELETE CASCADE,
    can_manage        boolean NOT NULL DEFAULT false,
    CONSTRAINT library_grants_pkey PRIMARY KEY (permission_set_id, library_id)
);
CREATE INDEX library_grants_library_id_idx ON library_grants (library_id);

-- 5. Audio libraries. DR-AUDIO-002, FR-AUDIO-015, FR-AUDIO-018, FR-AUDIO-019.
ALTER TABLE audio_libraries
    ADD COLUMN server_created boolean NOT NULL DEFAULT false,
    ADD COLUMN writable       boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT audio_libraries_server_created_check CHECK (NOT server_created OR kind = 'server_folder');

-- DR-AUDIO-004, FR-AUDIO-020. The saved manual order of one folder; the
-- primary key keeps one folder's positions unique, the UNIQUE constraint lists
-- an entry at most once per folder.
CREATE TABLE library_folder_order (
    library_id uuid    NOT NULL REFERENCES audio_libraries (id) ON DELETE CASCADE,
    -- The empty string is the library root.
    folder_ref text    NOT NULL,
    position   integer NOT NULL,
    item_ref   text    NOT NULL,
    CONSTRAINT library_folder_order_pkey PRIMARY KEY (library_id, folder_ref, position),
    CONSTRAINT library_folder_order_item_key UNIQUE (library_id, folder_ref, item_ref)
);

-- 6. Playback sessions. DR-AUDIO-003, FR-AUDIO-021, ADR 0064 point 5.
ALTER TABLE queue_items ADD COLUMN cover_ref text;
