-- name: GetSpeakerAdoptionState :one
-- The adoption state of a speaker, for getSpeakerLogs (FR-APP-015): logs are
-- served for adopted speakers only; no row means no such speaker.
SELECT adoption_state
FROM speakers
WHERE id = sqlc.arg(id);
