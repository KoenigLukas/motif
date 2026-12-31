-- Music that starts at a time of day (ADR 0186).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

CREATE TABLE alarms (
    id         uuid NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    speaker_id uuid REFERENCES speakers (id) ON DELETE CASCADE,
    room_id    uuid REFERENCES rooms (id) ON DELETE CASCADE,
    group_id   uuid REFERENCES speaker_groups (id) ON DELETE CASCADE,
    at_time    text NOT NULL,
    time_zone  text NOT NULL,
    days       smallint NOT NULL,
    volume     smallint NOT NULL,
    selection  jsonb NOT NULL,
    shuffle    boolean NOT NULL,
    music_name text NOT NULL,
    next_at    timestamptz,
    problem    text NOT NULL DEFAULT '',
    CONSTRAINT alarms_pkey PRIMARY KEY (id),
    CHECK (num_nonnulls(speaker_id, room_id, group_id) = 1)
);
CREATE INDEX ON alarms (user_id);
CREATE INDEX ON alarms (next_at);
