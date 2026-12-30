-- The speakers and rooms visible to Spotify (getSpotifySettings,
-- setSpeakerSpotifyVisibility, setRoomSpotifyVisibility; FR-AUDIO-004, D-279,
-- ADR 0168). A row exists only while its target is visible.

-- name: ListSpotifyTargets :many
-- The visible targets, speakers first, each kind ordered by name
-- (case-insensitive), then ID. id is the receiver's ID in the Spotify service.
-- speaker_ids are the target's adopted speakers. playing: a Spotify session
-- started from the target runs on it. in_use: any session, that one included,
-- has the target as its origin or one of its speakers as member, origin or
-- capture node (compare BusySessionSpeakers and SessionsOfOrigin).
SELECT t.id,
       (CASE WHEN t.room_id IS NULL THEN 'speaker' ELSE 'room' END)::text AS kind,
       COALESCE(t.speaker_id, t.room_id)::uuid AS target_id,
       COALESCE(o.name, r.name, '')::text AS name,
       m.speaker_ids::uuid[] AS speaker_ids,
       EXISTS (SELECT 1 FROM playback_sessions p
               WHERE p.source = 'spotify'
                 AND (p.origin_speaker_id = t.speaker_id OR p.origin_room_id = t.room_id))::boolean AS playing,
       (EXISTS (SELECT 1 FROM playback_sessions p
                WHERE p.origin_room_id = t.room_id
                   OR p.origin_speaker_id = ANY (m.speaker_ids)
                   OR p.capture_speaker_id = ANY (m.speaker_ids))
        OR EXISTS (SELECT 1 FROM session_members sm WHERE sm.speaker_id = ANY (m.speaker_ids)))::boolean AS in_use
FROM spotify_targets t
LEFT JOIN speakers o ON o.id = t.speaker_id
LEFT JOIN rooms r ON r.id = t.room_id
CROSS JOIN LATERAL (
    SELECT ARRAY(SELECT s.id FROM speakers s
                 WHERE s.adoption_state = 'adopted' AND (s.id = t.speaker_id OR s.room_id = t.room_id)
                 ORDER BY s.id) AS speaker_ids
) m
ORDER BY t.room_id IS NOT NULL, lower(COALESCE(o.name, r.name, '')), t.id;

-- name: KeyShareAdoptedSpeaker :many
-- Keeps an adopted speaker from being deleted while its visibility changes,
-- with the lock that a foreign key takes. No row: no adopted speaker has the ID.
SELECT id FROM speakers
WHERE id = sqlc.arg(id) AND adoption_state = 'adopted'
FOR KEY SHARE;

-- name: ShowSpotifyTarget :exec
-- Makes a speaker or a room visible; exactly one of the two is given. A
-- visible target keeps its row and so its receiver. Take KeyShareAdoptedSpeaker
-- or KeyShareRoom first.
INSERT INTO spotify_targets (id, speaker_id, room_id)
VALUES (sqlc.arg(id), sqlc.narg(speaker_id), sqlc.narg(room_id))
ON CONFLICT DO NOTHING;

-- name: HideSpotifyTarget :exec
-- Hides a speaker or a room; exactly one of the two is given.
DELETE FROM spotify_targets
WHERE speaker_id = sqlc.narg(speaker_id) OR room_id = sqlc.narg(room_id);

-- name: SpotifySessionStates :many
-- What the Spotify job follows of the given sessions: volume is the level that
-- Spotify's slider stands for, a speaker's own in a session of a speaker and
-- the master volume in one of a room. A session without a row is gone.
SELECT p.id, p.lifecycle, p.source_status,
       COALESCE(m.individual_volume, p.master_volume, 0)::integer AS volume
FROM playback_sessions p
LEFT JOIN session_members m ON m.session_id = p.id AND m.speaker_id = p.origin_speaker_id
WHERE p.id = ANY (sqlc.arg(ids)::uuid[]);
