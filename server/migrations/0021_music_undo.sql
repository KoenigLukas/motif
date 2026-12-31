-- What the last correction of a user changed, so that it can be taken back
-- (ADR 0182).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- songs: [{"track": row of music_tracks, "edit": row of music_edits or null}];
-- rules: [{"id": playlist, "rules": its rules}]. Both as they were before.
CREATE TABLE music_undo (
    user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    made_at timestamptz NOT NULL,
    songs   jsonb       NOT NULL,
    rules   jsonb       NOT NULL DEFAULT '[]',
    CONSTRAINT music_undo_pkey PRIMARY KEY (user_id)
);
