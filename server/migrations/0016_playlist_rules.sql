-- Playlists that fill themselves by rules (ADR 0182).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

ALTER TABLE playlists ADD COLUMN rules jsonb;
