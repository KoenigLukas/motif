-- name: SpeakerSessions :many
-- The live sessions that refer to the speaker, as a member, as their origin
-- or as their capture node, in ID order. Each one blocks the delete (the
-- foreign keys are ON DELETE RESTRICT), so a removal ends them first
-- (FR-SPKR-005, FR-PLAY-003). FR-PLAY-005 keeps it at most one.
SELECT m.session_id AS id FROM session_members m WHERE m.speaker_id = sqlc.arg(speaker_id)
UNION
SELECT p.id FROM playback_sessions p
WHERE p.origin_speaker_id = sqlc.arg(speaker_id) OR p.capture_speaker_id = sqlc.arg(speaker_id)
ORDER BY 1;

-- name: DeleteAdoptedSpeaker :execrows
-- Removes an adopted speaker; the credential goes with the row and the
-- grants, group memberships and plan position cascade (FR-SPKR-004).
DELETE FROM speakers WHERE id = sqlc.arg(id) AND adoption_state = 'adopted';

-- name: SpeakerAdoptionState :one
-- The adoption state of a speaker; no row when it was removed.
SELECT adoption_state FROM speakers WHERE id = sqlc.arg(id);
