-- The speakers and rooms an administrator made visible to Spotify (D-279,
-- ADR 0168, FR-AUDIO-004).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- 6. Playback sessions. FR-AUDIO-004. No row means hidden. The row ID is the
-- receiver's ID in the Spotify service. The service's key and sign-ins are
-- never in the database.
CREATE TABLE spotify_targets (
    id         uuid NOT NULL,
    speaker_id uuid REFERENCES speakers (id) ON DELETE CASCADE,
    room_id    uuid REFERENCES rooms (id) ON DELETE CASCADE,
    CONSTRAINT spotify_targets_pkey PRIMARY KEY (id),
    CONSTRAINT spotify_targets_speaker_id_key UNIQUE (speaker_id),
    CONSTRAINT spotify_targets_room_id_key UNIQUE (room_id),
    CHECK (num_nonnulls(speaker_id, room_id) = 1)
);
