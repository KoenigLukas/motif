-- name: GetSpeakerByNodeIdentity :one
-- The speaker of a node identity ("sha256:" plus the SPKI fingerprint of the
-- TLS client key, ADR 0015, FR-DISC-003). The Client API authenticator reads
-- it on every call that needs an adopted node; no row means the identity is
-- unknown (never registered, or removed, D-028).
SELECT *
FROM speakers
WHERE node_identity = sqlc.arg(node_identity);

-- name: StampCredentialFirstUse :execrows
-- Records the first successful use of a node credential, which closes the
-- pairing exchange (ADR 0015 point 5). It matches only while the credential
-- verified is still the stored one: a concurrent pairing exchange that
-- replaced it makes this affect no row, and the call is refused. An earlier
-- stamp is kept (concurrent first uses).
UPDATE speakers
SET credential_first_used_at = COALESCE(credential_first_used_at, sqlc.arg(used_at)::timestamptz)
WHERE id = sqlc.arg(id)
  AND adoption_state = 'adopted'
  AND credential_hmac = sqlc.arg(credential_hmac);

-- name: RecordIdentityConflict :execrows
-- Records a conflicting identity claim on an adopted speaker (FR-DISC-003,
-- D-227): the claim's time and source address replace an older claim. At
-- most one write a minute per speaker: a claim within a minute of the stored
-- one affects no row (the abuse bound). Pending, rejected and removed
-- speakers record nothing.
UPDATE speakers
SET identity_conflict_at = sqlc.arg(at)::timestamptz,
    identity_conflict_address = sqlc.arg(address)::inet
WHERE id = sqlc.arg(id)
  AND adoption_state = 'adopted'
  AND (identity_conflict_at IS NULL
       OR identity_conflict_at < sqlc.arg(at)::timestamptz - interval '1 minute');
