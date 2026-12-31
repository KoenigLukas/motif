-- A song that is there twice: one copy is kept in the lists, the others are
-- hidden behind it (ADR 0182).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- The item of the same library that is shown instead; such a song is not
-- playable.
ALTER TABLE music_tracks
    ADD COLUMN copy_of text,
    ADD CONSTRAINT music_tracks_library_id_copy_of_fkey FOREIGN KEY (library_id, copy_of)
        REFERENCES music_tracks (library_id, item_id) ON UPDATE CASCADE ON DELETE SET NULL (copy_of);
CREATE INDEX music_tracks_library_id_copy_of_idx ON music_tracks (library_id, copy_of) WHERE copy_of IS NOT NULL;
