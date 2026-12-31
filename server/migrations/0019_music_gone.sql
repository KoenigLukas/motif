-- Songs whose file is away keep their favourites, playlists and corrections
-- until it is back (ADR 0182).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- When the file was missed; such a song is not playable.
ALTER TABLE music_tracks ADD COLUMN gone_at timestamptz;
