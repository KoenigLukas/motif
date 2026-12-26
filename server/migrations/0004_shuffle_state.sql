-- Shuffle state of a file session and the original place of each queue item
-- (D-179). ADR 0029: goose migration, forward only (ADR 0020). Never edit this
-- file once merged; server/migrations/migrations.sum holds its checksum.
--
-- Existing queues keep their present order as the original one, with shuffle
-- off. Other sessions, and file sessions whose queue is not written yet, keep
-- shuffle null.

-- +goose Up

-- 6. Playback sessions. DR-AUDIO-003, FR-AUDIO-014, FR-AUDIO-017.
ALTER TABLE playback_sessions ADD COLUMN shuffle boolean;
UPDATE playback_sessions SET shuffle = false WHERE source = 'file' AND queue_revision IS NOT NULL;

ALTER TABLE queue_items ADD COLUMN original_position integer;
UPDATE queue_items SET original_position = position;
ALTER TABLE queue_items ALTER COLUMN original_position SET NOT NULL;
