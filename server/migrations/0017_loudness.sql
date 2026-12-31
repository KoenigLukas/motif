-- How loud each song is, and whether all songs play equally loud (ADR 0185).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

ALTER TABLE music_tracks ADD COLUMN loudness real, ADD COLUMN peak real;

CREATE TABLE music_settings (
    only_row      boolean NOT NULL DEFAULT true CHECK (only_row),
    even_loudness boolean NOT NULL DEFAULT true,
    CONSTRAINT music_settings_pkey PRIMARY KEY (only_row)
);
INSERT INTO music_settings DEFAULT VALUES;
