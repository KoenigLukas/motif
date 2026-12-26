-- App API output operations of adopted speakers (listSpeakerOutputs,
-- selectSpeakerOutput; FR-PLAY-008, IR-PLAY-001, FR-SEC-002).

-- name: GetSpeakerNodeTarget :one
-- Where the server calls an adopted speaker's Node API: the recorded
-- address, the reported port and the pinned node key (FR-SEC-002, ADR 0015);
-- no row when no adopted speaker has the ID.
SELECT id, address, node_api_port, node_identity
FROM speakers
WHERE id = sqlc.arg(id) AND adoption_state = 'adopted';

-- name: SpeakerInLiveSession :one
-- Whether the speaker takes part in a playback session in any lifecycle
-- state: as a member, as the origin or as the capture node. Session rows
-- exist only while a session lives, so false means the speaker is idle
-- (FR-PLAY-008).
SELECT EXISTS (
    SELECT 1 FROM session_members m WHERE m.speaker_id = sqlc.arg(id)
    UNION ALL
    SELECT 1 FROM playback_sessions p
    WHERE p.origin_speaker_id = sqlc.arg(id) OR p.capture_speaker_id = sqlc.arg(id)
) AS busy;

-- name: SetSpeakerOutputMethod :execrows
-- Stores the output the node confirmed as selected; no row when the speaker
-- is no longer adopted.
UPDATE speakers
SET output_method = sqlc.narg(output_method)::text,
    updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id) AND adoption_state = 'adopted';
