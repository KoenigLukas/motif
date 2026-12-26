-- The caller's own profile: avatar and password change (FR-AUTH-007,
-- FR-AUTH-008, D-105, D-108). The ending of the other sessions on a
-- password change uses DeleteOtherUserSessions (auth.sql).

-- name: SetUserAvatar :execrows
-- Sets or clears (NULL) the avatar of an account (updateMe). The handler has
-- checked the key against the built-in set; the column's CHECK constraint
-- keeps the key format (data-model.md users). Zero rows means the account
-- does not exist.
UPDATE users
SET avatar = sqlc.narg(avatar), updated_at = now()
WHERE id = sqlc.arg(id);

-- name: ChangeUserPassword :execrows
-- Replaces the password hash of an account after its current password was
-- verified against old_hash (changeMyPassword, FR-AUTH-007). It matches
-- only the verified hash, so a password changed in the meantime (another
-- change, a recovery or a rehash at sign-in) is kept and zero rows come
-- back: the handler verifies once more against the new hash and retries
-- once, else answers wrong_password. Under READ COMMITTED a
-- concurrent update of the row is waited for and the condition re-checked.
UPDATE users
SET password_hash = sqlc.arg(new_hash), updated_at = now()
WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(old_hash);
