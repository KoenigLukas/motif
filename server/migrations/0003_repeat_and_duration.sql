-- Repeat mode and current item duration of a file session (D-177, ADR 0066).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- Both columns are null for existing rows: an unknown duration, and a repeat
-- mode the server reads as off.

-- +goose Up

-- 6. Playback sessions. DR-AUDIO-003, FR-AUDIO-017, FR-AUDIO-022.
ALTER TABLE playback_sessions
    ADD COLUMN media_duration_ms bigint CHECK (media_duration_ms >= 1000),
    ADD COLUMN repeat_mode       text   CHECK (repeat_mode IN ('off', 'all', 'one'));
