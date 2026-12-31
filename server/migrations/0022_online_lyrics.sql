-- Whether LRCLIB is asked for the words of songs that have none (D-287, ADR 0188).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

ALTER TABLE music_settings ADD COLUMN online_lyrics boolean NOT NULL DEFAULT false;
