-- The latest conflicting identity claim of an adopted speaker (FR-DISC-003,
-- D-210, D-227): a call with the speaker's node key and a wrong credential
-- or none, or a repeated credential request after the credential was used.
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.
--
-- Both columns are null for existing rows: no claim was recorded before.

-- +goose Up

-- Speakers. FR-DISC-003, FR-SPKR-001.
ALTER TABLE speakers
    ADD COLUMN identity_conflict_at timestamptz,
    ADD COLUMN identity_conflict_address inet,
    ADD CONSTRAINT speakers_identity_conflict_check
        CHECK ((identity_conflict_at IS NULL) = (identity_conflict_address IS NULL));
