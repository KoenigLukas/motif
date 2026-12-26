-- The place each session member joined through and when, and a master volume
-- for a speaker session with added places (D-245, ADR 0126, DR-PLAY-001).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- Until now every member joined with the start, so existing rows get their
-- session's origin and start time.

-- +goose Up

-- 6. Playback sessions. FR-PLAY-013.
ALTER TABLE session_members
    ADD COLUMN joined_kind text CHECK (joined_kind IN ('speaker', 'room', 'speakerGroup')),
    -- Model: no foreign key; the place may be deleted while the member stays.
    ADD COLUMN joined_id   uuid,
    ADD COLUMN joined_at   timestamptz;
UPDATE session_members m
SET joined_kind = CASE WHEN p.origin_speaker_id IS NOT NULL THEN 'speaker'
                       WHEN p.origin_room_id IS NOT NULL THEN 'room'
                       ELSE 'speakerGroup' END,
    joined_id = COALESCE(p.origin_speaker_id, p.origin_room_id, p.origin_group_id),
    joined_at = p.started_at
FROM playback_sessions p
WHERE p.id = m.session_id;
ALTER TABLE session_members
    ALTER COLUMN joined_kind SET NOT NULL,
    ALTER COLUMN joined_id SET NOT NULL,
    ALTER COLUMN joined_at SET NOT NULL;

-- Migration 0001 did not name the check "master volume exactly for rooms and
-- groups", so it is found by the two columns it is about, not by the name
-- PostgreSQL chose. Anything but one match fails the migration.
-- +goose StatementBegin
DO $$
DECLARE
    names text[];
BEGIN
    SELECT array_agg(c.conname::text) INTO names
    FROM pg_constraint c
    WHERE c.conrelid = 'playback_sessions'::regclass AND c.contype = 'c'
      AND (SELECT array_agg(a.attname::text ORDER BY a.attname::text)
           FROM pg_attribute a
           WHERE a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
          ) = ARRAY['master_volume', 'origin_speaker_id'];
    IF cardinality(names) IS DISTINCT FROM 1 THEN
        RAISE EXCEPTION 'expected one master volume check on playback_sessions, found %', names;
    END IF;
    EXECUTE format('ALTER TABLE playback_sessions DROP CONSTRAINT %I', names[1]);
END
$$;
-- +goose StatementEnd

-- A room or group session always has a master volume, a speaker session from
-- its first added place on (FR-AUDIO-010).
ALTER TABLE playback_sessions
    ADD CONSTRAINT playback_sessions_master_volume_present
        CHECK (origin_speaker_id IS NOT NULL OR master_volume IS NOT NULL);
