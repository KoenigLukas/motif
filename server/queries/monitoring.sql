-- The counts of the monitoring page and of GET /metrics (ADR 0183).

-- name: MonitoringSessions :many
-- The live sessions per source, and how many of them make sound.
SELECT source, count(*)::int AS sessions,
       (count(*) FILTER (WHERE lifecycle = 'active' AND source_status = 'connected'))::int AS playing
FROM playback_sessions
GROUP BY source
ORDER BY source;

-- name: MonitoringLibraries :one
-- The enabled libraries, and how many could not be read at the last check.
SELECT count(*)::int AS total,
       (count(*) FILTER (WHERE availability = 'unavailable'))::int AS unavailable
FROM audio_libraries
WHERE enabled;

-- name: MonitoringSpeakerIDs :many
SELECT id FROM speakers WHERE adoption_state = 'adopted';

-- name: DatabaseSize :one
SELECT pg_database_size(current_database())::bigint AS bytes;
