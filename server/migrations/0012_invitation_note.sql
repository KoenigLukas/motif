-- The note an administrator gave an invitation, to tell the open ones apart
-- (D-271, FR-AUTH-014). ADR 0029: goose migration, forward only (ADR 0020).
-- Never edit this file once merged; server/migrations/migrations.sum holds its
-- checksum. Null for existing rows and for an invitation without a note.

-- +goose Up

ALTER TABLE invitations
    ADD COLUMN note text CHECK (length(note) BETWEEN 1 AND 100);
