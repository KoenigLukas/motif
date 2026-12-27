-- Revocable access of its own for a program such as Home Assistant (D-272,
-- ADR 0161, FR-AUTH-017).
-- ADR 0029: goose migration, forward only (ADR 0020). Never edit this file
-- once merged; server/migrations/migrations.sum holds its checksum.

-- +goose Up

-- 2. Users and sign-in. FR-AUTH-017. The application keeps at most 10 per
-- user (httpapi.MaxDeviceTokensPerUser).
CREATE TABLE device_tokens (
    id           uuid        NOT NULL,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Keyed hash of the token (ADR 0010); the token itself is never stored.
    token_hmac   bytea       NOT NULL,
    -- Given by the program; shown only to the user, never logged.
    name         text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    created_at   timestamptz NOT NULL,
    -- Starts at created_at; written at most once an hour.
    last_used_at timestamptz NOT NULL,
    CONSTRAINT device_tokens_pkey PRIMARY KEY (id),
    CONSTRAINT device_tokens_token_hmac_key UNIQUE (token_hmac)
);
CREATE INDEX device_tokens_user_id_idx ON device_tokens (user_id);
