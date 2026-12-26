-- The phones a user paired with a speaker and may reconnect without a code
-- (D-253, ADR 0143, FR-AUDIO-024).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- 4. Speakers, rooms and speaker groups. FR-AUDIO-024. The application keeps
-- the limits of 5 phones per user and speaker and 100 per speaker
-- (store.RememberPhone).
CREATE TABLE remembered_phones (
    id            uuid        NOT NULL,
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    speaker_id    uuid        NOT NULL REFERENCES speakers (id) ON DELETE CASCADE,
    -- Model: the phoneId the node made for the bond, never the phone's address.
    node_phone_id uuid        NOT NULL,
    -- Personal data: shown only to the user, never logged.
    name          text        CHECK (length(name) BETWEEN 1 AND 100),
    paired_at     timestamptz NOT NULL,
    last_used_at  timestamptz NOT NULL,
    CONSTRAINT remembered_phones_pkey PRIMARY KEY (id),
    CONSTRAINT remembered_phones_speaker_id_node_phone_id_key UNIQUE (speaker_id, node_phone_id)
);
CREATE INDEX remembered_phones_user_id_speaker_id_idx ON remembered_phones (user_id, speaker_id);
