-- Registration and the pairing exchange of the Client API (registerNode,
-- requestPairingCode, issueNodeCredential; FR-DISC-001..003, IR-DISC-001,
-- DR-DISC-001, ADR 0015). The node identity always comes from the TLS
-- handshake, the address from the TCP peer (NFR-DISC-004).

-- name: RegisterPendingSpeaker :one
-- Upserts on node_identity (DR-DISC-001): concurrent first contacts insert
-- exactly one row, the others take the conflict path. A pending speaker's
-- address and Node API port are updated when they differ; an adopted or
-- rejected speaker, or a pending one whose values are unchanged, is left
-- alone and no row is returned (the caller then reads the row with
-- GetSpeakerByNodeIdentity). inserted reports a new pending speaker; id is
-- a new store.NewID, used only when the row is inserted.
INSERT INTO speakers (id, node_identity, address, node_api_port, name, first_seen_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(node_identity), sqlc.arg(address), sqlc.arg(node_api_port), sqlc.arg(name), sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz)
ON CONFLICT (node_identity) DO UPDATE
SET address = EXCLUDED.address,
    node_api_port = EXCLUDED.node_api_port,
    updated_at = EXCLUDED.updated_at
WHERE speakers.adoption_state = 'pending'
  AND (speakers.address IS DISTINCT FROM EXCLUDED.address
       OR speakers.node_api_port IS DISTINCT FROM EXCLUDED.node_api_port)
RETURNING id, (xmax = 0)::boolean AS inserted;

-- name: SetPairingCode :one
-- Stores the keyed hash of a new pairing code of a pending speaker and its
-- expiry, replacing any earlier code (ADR 0015 point 4). No row: the identity
-- is unknown or the speaker is not pending.
UPDATE speakers
SET pairing_code_hmac = sqlc.arg(pairing_code_hmac),
    pairing_code_expires_at = sqlc.arg(expires_at)::timestamptz,
    updated_at = sqlc.arg(now)::timestamptz
WHERE node_identity = sqlc.arg(node_identity)
  AND adoption_state = 'pending'
RETURNING id;

-- name: IssueNodeCredential :one
-- Stores the keyed hash of a new node credential of an adopted speaker whose
-- credential has not been used yet, replacing an earlier one (ADR 0015 point
-- 5). No row: the speaker is gone, not adopted, or the credential has had its
-- first use, which closes the pairing exchange.
UPDATE speakers
SET credential_hmac = sqlc.arg(credential_hmac),
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id)
  AND adoption_state = 'adopted'
  AND credential_first_used_at IS NULL
RETURNING id;

-- name: GetSpeakerPairingState :one
-- The adoption state and first credential use of a speaker, to tell why
-- IssueNodeCredential matched no row.
SELECT adoption_state, credential_first_used_at
FROM speakers
WHERE id = sqlc.arg(id);

-- name: LockPendingSpeakerCap :exec
-- Transaction-level advisory lock around the pending-speaker cap
-- (nodes.pending_max, NFR-SEC-001): a registration that would insert a new
-- pending speaker takes it before it counts, so concurrent first contacts
-- of different identities count one after the other and never overshoot the
-- cap. Released at commit or rollback.
SELECT pg_advisory_xact_lock(sqlc.arg(lock_key)::bigint);

-- name: PendingSpeakerCapState :one
-- The number of pending speakers and the last contact of the oldest one
-- (updated_at; now when there is none), for the cap decision and its
-- Retry-After.
SELECT count(*)::bigint AS pending,
       COALESCE(min(updated_at), sqlc.arg(now)::timestamptz)::timestamptz AS oldest_seen_at
FROM speakers
WHERE adoption_state = 'pending';

-- name: UpdatePendingSpeakerAddress :one
-- Updates the address and Node API port of a known pending speaker when they
-- differ. No row: the values are unchanged, the speaker is not pending, or
-- it is gone. It never inserts, so a known node never meets the cap.
UPDATE speakers
SET address = sqlc.arg(address),
    node_api_port = sqlc.arg(node_api_port),
    updated_at = sqlc.arg(now)::timestamptz
WHERE node_identity = sqlc.arg(node_identity)
  AND adoption_state = 'pending'
  AND (address IS DISTINCT FROM sqlc.arg(address)::inet
       OR node_api_port IS DISTINCT FROM sqlc.arg(node_api_port)::integer)
RETURNING id;

-- name: TouchPendingSpeaker :one
-- Records a contact of a pending speaker in updated_at, which is its last
-- contact for the expiry sweep (nodes.pending_expiry). At most one write per
-- stale_before: a row touched since then is left alone. Returns the id while
-- the identity is still a pending speaker, written or not; no row: it is
-- gone or no longer pending, and the caller reads it again.
WITH touched AS (
    UPDATE speakers
    SET updated_at = sqlc.arg(now)::timestamptz
    WHERE node_identity = sqlc.arg(node_identity)
      AND adoption_state = 'pending'
      AND updated_at < sqlc.arg(stale_before)::timestamptz
    RETURNING id
)
SELECT s.id
FROM speakers s
WHERE s.node_identity = sqlc.arg(node_identity)
  AND s.adoption_state = 'pending';
