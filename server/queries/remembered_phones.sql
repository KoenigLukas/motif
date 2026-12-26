-- The phones remembered for the user who paired them (FR-AUDIO-024, D-253,
-- ADR 0143). "Last used first" breaks a tie by the newer row.

-- name: ListRememberedPhones :many
-- The phones of one user with their speakers' names, last used first
-- (listMyBluetoothPhones). The caller hides a speaker the user may not see.
SELECT p.id, p.name, p.speaker_id, s.name AS speaker_name, p.paired_at, p.last_used_at
FROM remembered_phones p
JOIN speakers s ON s.id = p.speaker_id
WHERE p.user_id = sqlc.arg(user_id)
ORDER BY p.last_used_at DESC, p.id DESC;

-- name: DeleteRememberedPhone :execrows
-- Forgets a phone of the user (forgetMyBluetoothPhone). Zero rows: no such
-- phone, or another user's.
DELETE FROM remembered_phones
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: KnownNodePhoneIDs :many
-- Every phone remembered on a speaker, for any user (CaptureSettings.phones
-- known), last used first.
SELECT node_phone_id
FROM remembered_phones
WHERE speaker_id = sqlc.arg(speaker_id)
ORDER BY last_used_at DESC, id DESC;

-- name: UserNodePhoneIDs :many
-- The phones a user paired with a speaker (CaptureSettings.phones starter),
-- last used first.
SELECT node_phone_id
FROM remembered_phones
WHERE speaker_id = sqlc.arg(speaker_id) AND user_id = sqlc.arg(user_id)
ORDER BY last_used_at DESC, id DESC;

-- name: SpeakerOfLastUsedPhone :one
-- Of the listed speakers, the one that remembers the user's most recently
-- used phone (ADR 0143 point 8). No row: none remembers a phone of the user.
SELECT speaker_id
FROM remembered_phones
WHERE user_id = sqlc.arg(user_id) AND speaker_id = ANY (sqlc.arg(speaker_ids)::uuid[])
ORDER BY last_used_at DESC, id DESC
LIMIT 1;

-- name: LockPhoneOwner :one
-- Keeps the user until the transaction ends. No row: the user is gone, or
-- deleteUser holds the row; waiting for it could deadlock, because
-- deleteUser takes the session lock after the user's.
SELECT id FROM users WHERE id = sqlc.arg(user_id) FOR KEY SHARE SKIP LOCKED;

-- name: UpsertRememberedPhone :one
-- Inserts a phone, or marks the same user's phone as used now; a phone that
-- gives no name this time keeps its earlier one. No row: the phone ID belongs
-- to another user on this speaker, and nothing changed. Call it through
-- store.RememberPhone, which keeps the limits.
INSERT INTO remembered_phones (id, user_id, speaker_id, node_phone_id, name, paired_at, last_used_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(speaker_id), sqlc.arg(node_phone_id), sqlc.narg(name), sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (speaker_id, node_phone_id) DO UPDATE
SET name = COALESCE(EXCLUDED.name, remembered_phones.name), last_used_at = EXCLUDED.last_used_at
WHERE remembered_phones.user_id = EXCLUDED.user_id
RETURNING id;

-- name: TouchRememberedPhone :execrows
-- Marks the user's phone as used now, as UpsertRememberedPhone does, but
-- never brings back one that is gone. Call it through store.RememberPhone.
UPDATE remembered_phones
SET name = COALESCE(sqlc.narg(name), name), last_used_at = sqlc.arg(now)
WHERE speaker_id = sqlc.arg(speaker_id) AND node_phone_id = sqlc.arg(node_phone_id) AND user_id = sqlc.arg(user_id);

-- name: TrimUserPhonesOnSpeaker :exec
-- Keeps, beside the phone keep_id, the keep_others last used phones of the
-- user on the speaker and deletes the rest.
DELETE FROM remembered_phones
WHERE id IN (
    SELECT p.id
    FROM remembered_phones p
    WHERE p.speaker_id = sqlc.arg(speaker_id) AND p.user_id = sqlc.arg(user_id) AND p.id <> sqlc.arg(keep_id)
    ORDER BY p.last_used_at DESC, p.id DESC
    OFFSET sqlc.arg(keep_others)::integer
);

-- name: TrimPhonesOnSpeaker :exec
-- TrimUserPhonesOnSpeaker for the phones of all users on the speaker.
DELETE FROM remembered_phones
WHERE id IN (
    SELECT p.id
    FROM remembered_phones p
    WHERE p.speaker_id = sqlc.arg(speaker_id) AND p.id <> sqlc.arg(keep_id)
    ORDER BY p.last_used_at DESC, p.id DESC
    OFFSET sqlc.arg(keep_others)::integer
);
