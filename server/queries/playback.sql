-- Playback sessions (data-model.md section 6; DR-PLAY-001, FR-PLAY-004,
-- FR-PLAY-005, D-067). Rows hold current sessions only: an ended session is
-- deleted, and its members go with it (ON DELETE CASCADE). Every write that
-- changes the state of a session increases its incarnation, so events and
-- grants of an older incarnation can be told apart (D-067, NFR-AUDIO-006).
--
-- Start order, so concurrent starts and target changes cannot deadlock: lock
-- the origin row (LockSessionOriginSpeaker, LockSessionOriginRoom or
-- LockSessionOriginGroup), then the candidate speakers in ID order
-- (LockSessionCandidates), then check them (BusySessionSpeakers) and insert.
-- The locks are FOR NO KEY UPDATE: they conflict with updates and deletions
-- of the row and with each other, but not with the key-share locks that
-- foreign keys of other writes take, which the room and group membership
-- operations rely on (rooms.sql LockRoomForMembers).
--
-- Every change to an existing session takes LockPlaybackSession first, then
-- whatever else it changes: the member updates below lock member rows and
-- then the session row, so two writers that skip the session lock first can
-- deadlock. A transaction that holds a target row (speaker, room or group)
-- may take a session lock after it, never the other way round; ending a
-- session takes only the session lock, and a removal ends the session in
-- transactions of its own before it locks its target again for the delete.
--
-- A change of places that touches several sessions (FR-PLAY-013, ADR 0126)
-- locks the target place, then the speakers (LockSessionCandidates), then
-- all the sessions at once (LockPlaybackSessions), and reads the membership
-- again before it writes.

-- name: LockSessionOriginSpeaker :one
-- Locks an adopted speaker as the origin of a start. No row: no adopted
-- speaker has the ID.
SELECT id, name FROM speakers
WHERE id = sqlc.arg(id) AND adoption_state = 'adopted'
FOR NO KEY UPDATE;

-- name: LockSessionOriginRoom :one
-- Locks a room as the origin of a start, so a start on it and its membership
-- changes or deletion take turns. No row: no room has the ID.
SELECT id, name FROM rooms WHERE id = sqlc.arg(id) FOR NO KEY UPDATE;

-- name: LockSessionOriginGroup :one
-- Locks a speaker group as the origin of a start, so a start on it and its
-- membership changes or deletion take turns. No row: no group has the ID.
SELECT id, name FROM speaker_groups WHERE id = sqlc.arg(id) FOR NO KEY UPDATE;

-- name: TryLockSuccessorRoom :one
-- The room a running session is handed over to (FR-PLAY-013, ADR 0126
-- point 4), locked as LockSessionOriginRoom locks it but without waiting: the
-- caller holds a session lock, and a place is never waited for after one.
-- locked is false when another transaction holds the room; the change then
-- starts over with the room locked first. No row: the room is gone.
WITH l AS (
    SELECT rooms.id FROM rooms WHERE rooms.id = sqlc.arg(id) FOR NO KEY UPDATE SKIP LOCKED
)
SELECT r.name, EXISTS (SELECT 1 FROM l) AS locked FROM rooms r WHERE r.id = sqlc.arg(id);

-- name: TryLockSuccessorGroup :one
-- TryLockSuccessorRoom for a speaker group.
WITH l AS (
    SELECT speaker_groups.id FROM speaker_groups WHERE speaker_groups.id = sqlc.arg(id) FOR NO KEY UPDATE SKIP LOCKED
)
SELECT g.name, EXISTS (SELECT 1 FROM l) AS locked FROM speaker_groups g WHERE g.id = sqlc.arg(id);

-- name: LockSessionCandidates :many
-- Locks the adopted speakers among the candidate members in ID order (a
-- stable order avoids deadlocks between concurrent starts) and returns what
-- a start needs of them: the room (a start on a room drops the speakers
-- that moved out while it waited for their lock), the selected output and
-- where the node is called. IDs that are not adopted speakers return no row.
SELECT id, name, saved_volume, room_id, output_method, address, node_api_port, node_identity
FROM speakers
WHERE id = ANY (sqlc.arg(ids)::uuid[]) AND adoption_state = 'adopted'
ORDER BY id
FOR NO KEY UPDATE;

-- name: BusySessionSpeakers :many
-- The candidate speakers that already take part in a live session, in any
-- lifecycle state and also when offline: as a member, as the origin or as
-- the capture node (FR-PLAY-005). One row per speaker and session, ordered
-- by speaker ID.
SELECT m.speaker_id, m.session_id
FROM session_members m
WHERE m.speaker_id = ANY (sqlc.arg(ids)::uuid[])
UNION
SELECT p.origin_speaker_id, p.id
FROM playback_sessions p
WHERE p.origin_speaker_id = ANY (sqlc.arg(ids)::uuid[])
UNION
SELECT p.capture_speaker_id, p.id
FROM playback_sessions p
WHERE p.capture_speaker_id = ANY (sqlc.arg(ids)::uuid[])
ORDER BY 1, 2;

-- name: SessionsOfOrigin :many
-- The live sessions started from the given room or speaker group (one of
-- the two arguments is null), in ID order; the origin's UNIQUE index keeps
-- it at most one. A start checks it with the busy speakers (FR-PLAY-005),
-- a room or group deletion ends it first (FR-ROOM-009, FR-GRP-003).
SELECT id FROM playback_sessions
WHERE origin_room_id = sqlc.narg(room_id) OR origin_group_id = sqlc.narg(group_id)
ORDER BY id;

-- name: InsertPlaybackSession :exec
-- Records a new session at incarnation 1 (DR-PLAY-001, FR-PLAY-004). Exactly
-- one origin is set (the table's check), and a room or group session has a
-- master_volume; a speaker session starts without one. transport is the media transport issued at
-- admission ({"engine":"snapcast","mediaClientIds":{...}}, IR-AUDIO-002). A
-- second session on the same origin breaks its UNIQUE index.
INSERT INTO playback_sessions (
    id, runtime_id, incarnation, origin_speaker_id, origin_room_id, origin_group_id,
    source, display_name, lifecycle, source_status, source_deadline_at,
    coordinator, capture_speaker_id, master_volume, transport, started_by, started_at
) VALUES (
    sqlc.arg(id), sqlc.arg(runtime_id), 1, sqlc.narg(origin_speaker_id), sqlc.narg(origin_room_id),
    sqlc.narg(origin_group_id), sqlc.arg(source), sqlc.arg(display_name), sqlc.arg(lifecycle),
    sqlc.arg(source_status), sqlc.narg(source_deadline_at), sqlc.arg(coordinator),
    sqlc.narg(capture_speaker_id), sqlc.narg(master_volume), sqlc.arg(transport)::jsonb,
    sqlc.narg(started_by), sqlc.arg(started_at)::timestamptz
);

-- name: InsertSessionMembers :execrows
-- Admits the given adopted speakers as members, each starting at its saved
-- volume (FR-AUDIO-009), at a start and when a place is added (FR-PLAY-013).
-- joined_kind and joined_id name the place they join through, the target of
-- the start or of the addition; joined_at is the session's started_at or the
-- time of the addition. The incarnation stays (SetSessionPlaces raises it for
-- an addition). Returns the number of rows inserted. A speaker that
-- is already a member of a session breaks the UNIQUE (speaker_id) index
-- (FR-PLAY-005), and the whole statement fails.
INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at)
SELECT sqlc.arg(session_id)::uuid, s.id, sqlc.arg(member_status)::text, s.saved_volume,
       sqlc.arg(joined_kind)::text, sqlc.arg(joined_id)::uuid, sqlc.arg(joined_at)::timestamptz
FROM speakers s
WHERE s.id = ANY (sqlc.arg(speaker_ids)::uuid[]) AND s.adoption_state = 'adopted'
ORDER BY s.id;

-- name: GetPlaybackSession :one
-- One session with the username of its starter (null when the account was
-- deleted or none is recorded) and the current name of its origin speaker,
-- room or speaker group (FR-PLAY-007; the origin rows are kept while the
-- session lives, ON DELETE RESTRICT). No row: no live session has the ID.
SELECT sqlc.embed(ps), u.username AS started_by_username,
       COALESCE(os.name, orm.name, og.name, '')::text AS origin_name
FROM playback_sessions ps
LEFT JOIN users u ON u.id = ps.started_by
LEFT JOIN speakers os ON os.id = ps.origin_speaker_id
LEFT JOIN rooms orm ON orm.id = ps.origin_room_id
LEFT JOIN speaker_groups og ON og.id = ps.origin_group_id
WHERE ps.id = sqlc.arg(id);

-- name: LockPlaybackSession :one
-- Locks one session row for a state change, so changes of one session run
-- one after the other; returns its lifecycle and incarnation. No row: no
-- live session has the ID.
SELECT id, runtime_id, incarnation, lifecycle
FROM playback_sessions
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: LockPlaybackSessions :many
-- LockPlaybackSession for several sessions, locked and returned in ID order,
-- so two changes that touch the same sessions cannot deadlock (ADR 0126
-- point 5). A session that ended meanwhile returns no row.
SELECT id, runtime_id, incarnation, lifecycle
FROM playback_sessions
WHERE id = ANY (sqlc.arg(ids)::uuid[])
ORDER BY id
FOR UPDATE;

-- name: CurrentTxID :one
-- The ID of the running transaction (one is assigned when it has none yet),
-- read before a commit so that a commit that answered an error can be
-- judged by the transaction's own outcome (TxStatus).
SELECT pg_current_xact_id()::text::bigint AS xid;

-- name: TxStatus :one
-- The outcome of a transaction by its ID (CurrentTxID): committed, aborted
-- or in progress; unknown when it is too old to be known.
SELECT coalesce(pg_xact_status(sqlc.arg(xid)::bigint::text::xid8), 'unknown')::text AS status;

-- name: ListPlaybackSessions :many
-- Every live session with the username of its starter, oldest first.
SELECT sqlc.embed(ps), u.username AS started_by_username
FROM playback_sessions ps
LEFT JOIN users u ON u.id = ps.started_by
ORDER BY ps.started_at, ps.id;

-- name: ListSessionMembers :many
-- The members of the given sessions with the speaker names (for SpeakerRef),
-- ordered by session, then by name ignoring case, then by speaker ID.
SELECT m.session_id, m.speaker_id, s.name AS speaker_name, m.member_status, m.individual_volume
FROM session_members m
JOIN speakers s ON s.id = m.speaker_id
WHERE m.session_id = ANY (sqlc.arg(session_ids)::uuid[])
ORDER BY m.session_id, lower(s.name), m.speaker_id;

-- name: SessionMemberships :many
-- The memberships of the given sessions as the authority lapse job reads
-- them (NFR-AUDIO-006): joined_at tells two memberships of one speaker in the
-- same session apart.
SELECT session_id, speaker_id, member_status, joined_at
FROM session_members
WHERE session_id = ANY (sqlc.arg(session_ids)::uuid[])
ORDER BY session_id, speaker_id;

-- name: SessionMemberPlaces :many
-- The members of a session with the place each joined through, the longest-
-- standing first, then by speaker ID: when no member of the origin's place
-- remains, the first remaining one names the next origin (FR-PLAY-013,
-- ADR 0126 point 4). Take LockPlaybackSession first.
SELECT m.speaker_id, s.name AS speaker_name, m.member_status, m.joined_kind, m.joined_id, m.joined_at
FROM session_members m
JOIN speakers s ON s.id = m.speaker_id
WHERE m.session_id = sqlc.arg(session_id)
ORDER BY m.joined_at, m.speaker_id;

-- name: SetSessionMemberJoinedAsSpeaker :execrows
-- Makes a member one that joined through itself, for a session handed over to
-- that speaker because the place it joined through cannot be the origin
-- (FR-PLAY-013, ADR 0126 point 4), so the origin has a member that joined
-- through it. joined_at stays. The incarnation stays (SetSessionPlaces raises
-- it). Take LockPlaybackSession first.
UPDATE session_members SET joined_kind = 'speaker', joined_id = speaker_id
WHERE session_id = sqlc.arg(session_id) AND speaker_id = sqlc.arg(speaker_id);

-- name: ClearReleasedCapture :exec
-- Forgets the capture node of a stopping session when it is among the
-- speakers a refused stop released, so it no longer counts as taking part
-- (BusySessionSpeakers, SpeakerPlaybackRows, SpeakerSessions). The
-- incarnation stays: the stop raised it. Take LockPlaybackSession first.
UPDATE playback_sessions SET capture_speaker_id = NULL
WHERE id = sqlc.arg(id) AND capture_speaker_id = ANY (sqlc.arg(speaker_ids)::uuid[]);

-- name: SessionStopTargets :many
-- The members of a session with where their nodes are called, in speaker ID
-- order: the targets of a stop (FR-PLAY-002). Take LockPlaybackSession
-- first.
SELECT s.id, s.address, s.node_api_port, s.node_identity, s.saved_volume
FROM session_members m
JOIN speakers s ON s.id = m.speaker_id
WHERE m.session_id = sqlc.arg(session_id)
ORDER BY s.id;

-- name: BumpSessionIncarnation :one
-- Increases the incarnation of a session and returns the new value. No row:
-- no live session has the ID.
UPDATE playback_sessions SET incarnation = incarnation + 1
WHERE id = sqlc.arg(id)
RETURNING incarnation;

-- name: SetSessionLifecycle :one
-- Sets the lifecycle and increases the incarnation; returns the new value.
-- stopping and ending are terminal (FR-PLAY-011, D-067): from them only
-- ending, or the same state, is accepted. end_reason is written only when
-- none is stored yet, so the first reason of an end is kept (D-207); null
-- leaves it as it is. No row: no live session has the ID, or the change
-- would leave a terminal state.
UPDATE playback_sessions
SET lifecycle = sqlc.arg(lifecycle), incarnation = incarnation + 1,
    end_reason = COALESCE(end_reason, sqlc.narg(end_reason)::text)
WHERE id = sqlc.arg(id)
  AND (lifecycle IN ('starting', 'active')
       OR sqlc.arg(lifecycle)::text = 'ending'
       OR lifecycle = sqlc.arg(lifecycle)::text)
RETURNING incarnation;

-- name: SetSessionSourceStatus :one
-- Sets the source status and its deadline (the initial source wait of D-044
-- or the phone grace of FR-AUDIO-016; null for none) and increases the
-- incarnation; returns the new value. No row: no live session has the ID.
UPDATE playback_sessions
SET source_status = sqlc.arg(source_status), source_deadline_at = sqlc.narg(source_deadline_at),
    incarnation = incarnation + 1
WHERE id = sqlc.arg(id)
RETURNING incarnation;

-- name: SetFileSessionTransport :one
-- Sets the transport state of a file session (FR-AUDIO-017, ADR 0073):
-- the source status (connected or paused), the
-- current queue position, the retained media position and the current
-- item's duration (null: not known; FR-AUDIO-022), ends a wait for the file
-- (WaitForSessionFile), and increases the
-- incarnation; returns the new value. The queue revision stays: it
-- counts queue edits, and an edit bound to the old incarnation is stale.
-- Take LockPlaybackSession first. No row: no live file session has the ID.
UPDATE playback_sessions
SET source_status = sqlc.arg(source_status),
    queue_current_position = sqlc.arg(queue_current_position)::integer,
    media_position_ms = sqlc.arg(media_position_ms)::bigint,
    media_duration_ms = sqlc.narg(media_duration_ms)::bigint,
    source_deadline_at = NULL,
    incarnation = incarnation + 1
WHERE id = sqlc.arg(id) AND source = 'file'
RETURNING incarnation;

-- name: WaitForSessionFile :one
-- Has a file session wait until source_deadline_at for a library that
-- cannot be read (ADR 0181), at the media position reached, and increases
-- the incarnation; returns the new value. Take LockPlaybackSession first.
UPDATE playback_sessions
SET source_status = 'reconnect_wait',
    source_deadline_at = sqlc.arg(source_deadline_at)::timestamptz,
    media_position_ms = sqlc.arg(media_position_ms)::bigint,
    incarnation = incarnation + 1
WHERE id = sqlc.arg(id) AND source = 'file'
RETURNING incarnation;

-- name: SetSessionRepeatMode :one
-- Sets the repeat mode of a file session (FR-AUDIO-017) and increases the
-- incarnation; returns the new value. Take LockPlaybackSession first. No
-- row: no live file session has the ID.
UPDATE playback_sessions
SET repeat_mode = sqlc.arg(repeat_mode)::text, incarnation = incarnation + 1
WHERE id = sqlc.arg(id) AND source = 'file'
RETURNING incarnation;

-- name: SetSessionMasterVolume :one
-- Sets the master volume of a session that has one: a room or group session,
-- or a speaker session with an added place (FR-AUDIO-010, D-245). Increases
-- the incarnation and returns the new value. No row: no such live session has
-- the ID.
UPDATE playback_sessions
SET master_volume = sqlc.arg(master_volume)::smallint, incarnation = incarnation + 1
WHERE id = sqlc.arg(id) AND master_volume IS NOT NULL
RETURNING incarnation;

-- name: SetSessionPlaces :one
-- Completes one change of a session's members (FR-PLAY-013, ADR 0126):
-- stores the transport with the media client IDs of the new member set and
-- increases the incarnation once; returns the new value. An origin argument
-- hands the session over to that place, together with display_name, the
-- place's name, as a start stores it; all three null keep the origin, a null
-- display_name keeps the name. master_volume is stored only when the session
-- has none yet (the first addition to a speaker session, or its handover to a
-- room or group); null adds none. More than one origin, or a room or group
-- left without a master volume, breaks a check of the table; a place that is
-- the origin of another session breaks its UNIQUE index. clear_capture forgets
-- the capture node, which left the session with this change: the column counts
-- as taking part (BusySessionSpeakers, SpeakerPlaybackRows, SpeakerSessions).
-- Take LockPlaybackSession first. No row: no live session has the ID.
UPDATE playback_sessions
SET origin_speaker_id = CASE
        WHEN num_nonnulls(sqlc.narg(origin_speaker_id)::uuid, sqlc.narg(origin_room_id)::uuid, sqlc.narg(origin_group_id)::uuid) = 0
        THEN origin_speaker_id ELSE sqlc.narg(origin_speaker_id)::uuid END,
    origin_room_id = CASE
        WHEN num_nonnulls(sqlc.narg(origin_speaker_id)::uuid, sqlc.narg(origin_room_id)::uuid, sqlc.narg(origin_group_id)::uuid) = 0
        THEN origin_room_id ELSE sqlc.narg(origin_room_id)::uuid END,
    origin_group_id = CASE
        WHEN num_nonnulls(sqlc.narg(origin_speaker_id)::uuid, sqlc.narg(origin_room_id)::uuid, sqlc.narg(origin_group_id)::uuid) = 0
        THEN origin_group_id ELSE sqlc.narg(origin_group_id)::uuid END,
    display_name = COALESCE(sqlc.narg(display_name)::text, display_name),
    master_volume = COALESCE(master_volume, sqlc.narg(master_volume)::smallint),
    transport = sqlc.arg(transport)::jsonb,
    capture_speaker_id = CASE WHEN sqlc.arg(clear_capture)::boolean THEN NULL ELSE capture_speaker_id END,
    incarnation = incarnation + 1
WHERE id = sqlc.arg(id)
RETURNING incarnation;

-- name: SetSessionMemberStatus :one
-- Sets the status of one member and increases the session's incarnation;
-- returns the new value. No row: the speaker is no member of the session.
WITH m AS (
    UPDATE session_members SET member_status = sqlc.arg(member_status)
    WHERE session_id = sqlc.arg(session_id) AND speaker_id = sqlc.arg(speaker_id)
    RETURNING session_id
)
UPDATE playback_sessions p SET incarnation = p.incarnation + 1
FROM m
WHERE p.id = m.session_id
RETURNING p.incarnation;

-- name: SetAllSessionMembersStatus :one
-- Sets the status of every member of a session (for example stopping) and
-- increases its incarnation once; returns the new value. No row: no live
-- session has the ID.
WITH m AS (
    UPDATE session_members SET member_status = sqlc.arg(member_status)
    WHERE session_id = sqlc.arg(id)
)
UPDATE playback_sessions p SET incarnation = p.incarnation + 1
WHERE p.id = sqlc.arg(id)
RETURNING p.incarnation;

-- name: SetSessionMemberVolume :one
-- Sets the individual volume of one member (FR-AUDIO-009) and increases the
-- session's incarnation; returns the new value. No row: the speaker is no
-- member of the session.
WITH m AS (
    UPDATE session_members SET individual_volume = sqlc.arg(individual_volume)
    WHERE session_id = sqlc.arg(session_id) AND speaker_id = sqlc.arg(speaker_id)
    RETURNING session_id
)
UPDATE playback_sessions p SET incarnation = p.incarnation + 1
FROM m
WHERE p.id = m.session_id
RETURNING p.incarnation;

-- name: DeleteSessionMembers :execrows
-- Releases the given members of a session whose node confirmed cleanup or
-- could not be reached (NFR-PLAY-001, FR-PLAY-002), or that leave a running
-- session (FR-PLAY-013; SetSessionPlaces then raises the incarnation).
-- Returns the number of rows deleted. Take LockPlaybackSession first.
DELETE FROM session_members
WHERE session_id = sqlc.arg(session_id) AND speaker_id = ANY (sqlc.arg(speaker_ids)::uuid[]);

-- name: DeletePlaybackSession :execrows
-- Deletes an ended session; its members and queue items cascade (D-048: no
-- session history). Returns 0 when no live session has the ID.
DELETE FROM playback_sessions WHERE id = sqlc.arg(id);

-- name: ListSessionsOfOtherRuntimes :many
-- The sessions recorded by an earlier server process, oldest first: at
-- startup they are ended and deleted (FR-PLAY-011).
SELECT id, incarnation, lifecycle, coordinator, capture_speaker_id
FROM playback_sessions
WHERE runtime_id <> sqlc.arg(runtime_id)
ORDER BY started_at, id;

-- name: SessionOfSpeaker :one
-- The session a speaker is a member of (a speaker is in at most one). No
-- row: the speaker is in no session.
SELECT session_id FROM session_members WHERE speaker_id = sqlc.arg(speaker_id);

-- name: StoppingSessionOfSpeaker :one
-- The stopping session that still holds the speaker as a member (BUG-088):
-- one whose cleanup the speaker refused, or whose stop is running. No row:
-- none does.
SELECT p.id
FROM session_members m
JOIN playback_sessions p ON p.id = m.session_id
WHERE m.speaker_id = sqlc.arg(speaker_id) AND p.lifecycle = 'stopping';

-- name: SessionVolumeTargets :many
-- The members of a session with where their nodes are called, their status
-- and individual volume, in speaker ID order: the targets of a master volume
-- change (FR-AUDIO-010). Take LockPlaybackSession first.
SELECT s.id, s.address, s.node_api_port, s.node_identity, m.member_status, m.individual_volume
FROM session_members m
JOIN speakers s ON s.id = m.speaker_id
WHERE m.session_id = sqlc.arg(session_id)
ORDER BY s.id;

-- name: GetSessionMemberStatus :one
-- The status of one member of a session: renewPlaybackAuthority and
-- reportSessionEvent accept only a member's node (NFR-AUDIO-006). No row: the
-- speaker is no member of the session. Take LockPlaybackSession first.
SELECT member_status FROM session_members
WHERE session_id = sqlc.arg(session_id) AND speaker_id = sqlc.arg(speaker_id);

-- name: SessionOfMember :one
-- The live session the speaker is a member of; UNIQUE (speaker_id) keeps it
-- at most one (FR-PLAY-005). No row: the speaker is in no session.
SELECT session_id FROM session_members WHERE speaker_id = sqlc.arg(speaker_id);

-- name: DueSessionDeadlines :many
-- The starting or active sessions of this runtime whose source deadline (the
-- initial source wait, the phone grace, or an end the server asked for) is
-- at or before now, earliest first: the deadline job ends them (D-044,
-- FR-AUDIO-016, FR-PLAY-011).
SELECT id FROM playback_sessions
WHERE runtime_id = sqlc.arg(runtime_id)
  AND lifecycle IN ('starting', 'active')
  AND source_deadline_at <= sqlc.arg(now)::timestamptz
ORDER BY source_deadline_at, id;

-- name: NextSessionDeadline :one
-- The earliest source deadline of the starting or active sessions of this
-- runtime, for the deadline job's next wake-up. No row: no session has one.
SELECT source_deadline_at FROM playback_sessions
WHERE runtime_id = sqlc.arg(runtime_id)
  AND lifecycle IN ('starting', 'active')
  AND source_deadline_at IS NOT NULL
ORDER BY source_deadline_at
LIMIT 1;

-- name: SpeakerPlaybackRows :many
-- The live sessions each of the given adopted speakers takes part in, as a
-- member, as the origin or as the capture node (FR-PLAY-007), with what the
-- playback state of a speaker, room or group view needs: the origin, the
-- lifecycle, whether every member still starts, the master volume and the
-- speaker's individual volume (null for a speaker that is no member). One row
-- per speaker and session, oldest session first.
SELECT sp.id AS speaker_id, p.id AS session_id, p.lifecycle, p.origin_speaker_id, p.origin_room_id,
       p.origin_group_id, p.master_volume, p.started_at, m.individual_volume,
       NOT EXISTS (
           SELECT 1 FROM session_members m2
           WHERE m2.session_id = p.id AND m2.member_status <> 'starting'
       ) AS all_starting
FROM speakers sp
JOIN playback_sessions p ON TRUE
LEFT JOIN session_members m ON m.session_id = p.id AND m.speaker_id = sp.id
WHERE sp.id = ANY (sqlc.arg(speaker_ids)::uuid[])
  AND (m.speaker_id IS NOT NULL OR p.origin_speaker_id = sp.id OR p.capture_speaker_id = sp.id)
ORDER BY p.started_at, p.id, sp.id;
