-- Signup invitations and their redemption (FR-AUTH-011, FR-AUTH-014,
-- D-007, D-044, data-model.md invitations). Tokens are stored only as keyed
-- hashes (NFR-AUTH-002, ADR 0010). The caller generates every UUIDv7 key
-- (store.NewID) and passes the server clock as now, so the state an
-- administrator sees and the state signup checks come from the same clock.

-- name: InsertInvitation :exec
-- A new invitation issued by an administrator (createInvitation).
INSERT INTO invitations (id, token_hmac, created_by, created_at, expires_at, note)
VALUES (sqlc.arg(id), sqlc.arg(token_hmac), sqlc.arg(created_by), sqlc.arg(created_at), sqlc.arg(expires_at), sqlc.narg(note));

-- name: ListInvitations :many
-- Every invitation, newest first, with its issuing administrator and the
-- account that redeemed it (listInvitations). Never selects the token hash.
-- A deleted account leaves NULL (ON DELETE SET NULL).
SELECT i.id, i.created_at, i.expires_at, i.revoked_at, i.redeemed_at,
       i.created_by, c.username AS created_by_username,
       i.redeemed_user_id, r.username AS redeemed_username, i.note
FROM invitations i
LEFT JOIN users c ON c.id = i.created_by
LEFT JOIN users r ON r.id = i.redeemed_user_id
ORDER BY i.created_at DESC, i.id DESC;

-- name: GetInvitation :one
-- One invitation as ListInvitations returns it.
SELECT i.id, i.created_at, i.expires_at, i.revoked_at, i.redeemed_at,
       i.created_by, c.username AS created_by_username,
       i.redeemed_user_id, r.username AS redeemed_username, i.note
FROM invitations i
LEFT JOIN users c ON c.id = i.created_by
LEFT JOIN users r ON r.id = i.redeemed_user_id
WHERE i.id = sqlc.arg(id);

-- name: LockInvitation :one
-- Locks an invitation for revocation (revokeInvitation), so a revocation
-- and a redemption of the same invitation are serialized.
SELECT id, expires_at, revoked_at, redeemed_at
FROM invitations
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: RevokeInvitation :exec
-- Revokes an unused invitation (FR-AUTH-014). Run under LockInvitation.
UPDATE invitations SET revoked_at = sqlc.arg(now)::timestamptz WHERE id = sqlc.arg(id);

-- name: GetInvitationByToken :one
-- The invitation a signup token belongs to, without a lock: signup checks
-- it before hashing the password, so a request without a valid invitation
-- costs no Argon2id work, then re-checks it under LockInvitationByToken.
SELECT id, expires_at, revoked_at, redeemed_at
FROM invitations
WHERE token_hmac = sqlc.arg(token_hmac);

-- name: LockInvitationByToken :one
-- The invitation a signup token belongs to, locked for its redemption: a
-- concurrent signup with the same token waits here and then sees it
-- redeemed (single use, data-model.md invitations).
SELECT id, expires_at, revoked_at, redeemed_at
FROM invitations
WHERE token_hmac = sqlc.arg(token_hmac)
FOR UPDATE;

-- name: RedeemInvitation :exec
-- Marks an invitation redeemed by the account created in the same
-- transaction (FR-AUTH-011). Run under LockInvitationByToken.
UPDATE invitations
SET redeemed_at = sqlc.arg(now)::timestamptz, redeemed_user_id = sqlc.arg(user_id)
WHERE id = sqlc.arg(id);
