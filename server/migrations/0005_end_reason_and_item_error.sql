-- Why a session is ending, and why a queue item was skipped (D-207, D-224).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- Both columns are null for existing rows: a session that began ending
-- before this migration has no recorded reason, and no item is marked.

-- +goose Up

-- 6. Playback sessions. FR-PLAY-002, FR-PLAY-007, FR-AUDIO-014.
ALTER TABLE playback_sessions
    ADD COLUMN end_reason text
        CHECK (end_reason IN ('stopped', 'queue_finished', 'source_error', 'source_lost', 'wait_expired'));

ALTER TABLE queue_items
    ADD COLUMN item_error text CHECK (item_error IN ('unreadable', 'unsupported', 'corrupt'));
