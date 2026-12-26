-- The title and artist tags of a queued file, taken when it was queued
-- (D-228, ADR 0096, DR-AUDIO-003), so reading a queue or a session opens no
-- file. ADR 0029: goose migration, forward only (ADR 0020). Never edit this
-- file once merged; server/migrations/migrations.sum holds its checksum.
--
-- Both columns are null for existing rows: they were queued without tags.

-- +goose Up

-- Queue items. FR-APP-016, DR-AUDIO-003.
ALTER TABLE queue_items
    ADD COLUMN title text CHECK (length(title) <= 200),
    ADD COLUMN artist text CHECK (length(artist) <= 200);
