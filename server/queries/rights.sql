-- Effective rights on speakers and rooms (FR-PERM-003, FR-PERM-004,
-- FR-PERM-007, D-014). A grant row means Use, can_manage adds Manage. A
-- user's grants are those of their own permission set and of the sets of all
-- their user groups. Speaker Use also comes from Use on the speaker's room or
-- on a speaker group containing it (the view effective_speaker_use); Manage
-- stays scoped to the item named in the grant (FR-PERM-007), so speaker
-- Manage comes only from speaker grants. Administrators hold every right; the
-- caller (internal/httpapi rights.go) applies that from the administrator
-- flag read with the session (FR-PERM-011). The Use answers read the view,
-- whose administrator branch also counts; the Manage answers and
-- SpeakerUseHolders look only at grants. Only adopted speakers have rights
-- (the view's rule).

-- name: SpeakerRightsOfUser :one
-- The caller's Use and Manage on one adopted speaker; no row when no adopted
-- speaker has the ID (unknown, pending or rejected).
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    EXISTS (
        SELECT 1 FROM effective_speaker_use e
        WHERE e.user_id = sqlc.arg(user_id) AND e.speaker_id = s.id
    )::boolean AS can_use,
    EXISTS (
        SELECT 1 FROM speaker_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.speaker_id = s.id AND g.can_manage
    )::boolean AS can_manage
FROM speakers s
WHERE s.id = sqlc.arg(speaker_id) AND s.adoption_state = 'adopted';

-- name: RoomRightsOfUser :one
-- The caller's Use and Manage on one room; no row when no room has the ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    EXISTS (
        SELECT 1 FROM room_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.room_id = r.id
    )::boolean AS can_use,
    EXISTS (
        SELECT 1 FROM room_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.room_id = r.id AND g.can_manage
    )::boolean AS can_manage
FROM rooms r
WHERE r.id = sqlc.arg(room_id);

-- name: RoomsRightsOfUser :many
-- RoomRightsOfUser for each listed room, in one query (listRooms,
-- listSpeakers); listed IDs with no room have no row. Ordered by ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    r.id,
    EXISTS (
        SELECT 1 FROM room_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.room_id = r.id
    )::boolean AS can_use,
    EXISTS (
        SELECT 1 FROM room_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.room_id = r.id AND g.can_manage
    )::boolean AS can_manage
FROM rooms r
WHERE r.id = ANY (sqlc.arg(room_ids)::uuid[])
ORDER BY r.id;

-- name: UsableSpeakerIDsOfUser :many
-- The adopted speakers a user has effective Use on, each once (FR-PERM-003,
-- FR-PERM-004), ordered by ID.
SELECT DISTINCT e.speaker_id
FROM effective_speaker_use e
WHERE e.user_id = sqlc.arg(user_id)
ORDER BY e.speaker_id;

-- name: AdoptedSpeakerIDs :many
-- Every adopted speaker, ordered by ID: what an administrator sees.
SELECT id FROM speakers WHERE adoption_state = 'adopted' ORDER BY id;

-- name: SpeakerUseHolders :many
-- The users whose grants give them Use on one adopted speaker (direct, room
-- or speaker-group grant, own or through a user group), each once, without
-- the administrator branch: administrators are admitted by the event
-- audience from their current flag instead.
WITH user_sets AS (
    SELECT ps.user_id, ps.id AS permission_set_id
    FROM permission_sets ps
    WHERE ps.user_id IS NOT NULL
    UNION
    SELECT m.user_id, ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
),
target AS (
    SELECT s.id, s.room_id
    FROM speakers s
    WHERE s.id = sqlc.arg(speaker_id) AND s.adoption_state = 'adopted'
)
SELECT DISTINCT us.user_id::uuid AS user_id
FROM user_sets us
JOIN target t ON true
WHERE EXISTS (SELECT 1 FROM speaker_grants g
              WHERE g.permission_set_id = us.permission_set_id AND g.speaker_id = t.id)
   OR EXISTS (SELECT 1 FROM room_grants g
              WHERE g.permission_set_id = us.permission_set_id AND g.room_id = t.room_id)
   OR EXISTS (SELECT 1 FROM speaker_group_grants g
              JOIN speaker_group_members m ON m.group_id = g.speaker_group_id
              WHERE g.permission_set_id = us.permission_set_id AND m.speaker_id = t.id)
ORDER BY 1;

-- name: SpeakersRightsOfUser :many
-- The caller's Use and Manage on each listed adopted speaker, in one query
-- (listSpeakers, and custom rules such as "manage:speaker on every listed
-- speaker"); listed IDs with no adopted speaker have no row. Ordered by ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    s.id,
    EXISTS (
        SELECT 1 FROM effective_speaker_use e
        WHERE e.user_id = sqlc.arg(user_id) AND e.speaker_id = s.id
    )::boolean AS can_use,
    EXISTS (
        SELECT 1 FROM speaker_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.speaker_id = s.id AND g.can_manage
    )::boolean AS can_manage
FROM speakers s
WHERE s.id = ANY (sqlc.arg(speaker_ids)::uuid[]) AND s.adoption_state = 'adopted'
ORDER BY s.id;

-- name: SpeakersInRoomsNotManagedByUser :many
-- Of the listed adopted speakers, those whose current room the user holds no
-- Manage grant on (the rule "manage:room on each speaker's current room").
-- A speaker without a room passes; listed IDs with no adopted speaker are not
-- returned. Ordered by ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT s.id
FROM speakers s
WHERE s.id = ANY (sqlc.arg(speaker_ids)::uuid[])
  AND s.adoption_state = 'adopted'
  AND s.room_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM room_grants g
      JOIN user_sets us ON us.id = g.permission_set_id
      WHERE g.room_id = s.room_id AND g.can_manage
  )
ORDER BY s.id;

-- name: SpeakerGroupRightsOfUser :one
-- The caller's Use and Manage on one speaker group from speaker-group grants;
-- no row when no group has the ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    EXISTS (
        SELECT 1 FROM speaker_group_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.speaker_group_id = sg.id
    )::boolean AS can_use,
    EXISTS (
        SELECT 1 FROM speaker_group_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.speaker_group_id = sg.id AND g.can_manage
    )::boolean AS can_manage
FROM speaker_groups sg
WHERE sg.id = sqlc.arg(group_id);

-- name: SpeakerGroupsRightsOfUser :many
-- SpeakerGroupRightsOfUser for each listed speaker group, in one query
-- (listSpeakerGroups); listed IDs with no group have no row. Ordered by ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    sg.id,
    EXISTS (
        SELECT 1 FROM speaker_group_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.speaker_group_id = sg.id
    )::boolean AS can_use,
    EXISTS (
        SELECT 1 FROM speaker_group_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.speaker_group_id = sg.id AND g.can_manage
    )::boolean AS can_manage
FROM speaker_groups sg
WHERE sg.id = ANY (sqlc.arg(group_ids)::uuid[])
ORDER BY sg.id;

-- name: UsableRoomIDsOfUser :many
-- The rooms a user has Use on through room grants (own or through a user
-- group), each once (listRooms, FR-PERM-004), ordered by ID.
SELECT DISTINCT g.room_id
FROM room_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.user_id = sqlc.arg(user_id)
   OR ps.group_id IN (SELECT m.group_id FROM user_group_members m WHERE m.user_id = sqlc.arg(user_id))
ORDER BY g.room_id;

-- name: AllRoomIDs :many
-- Every room, ordered by ID: what an administrator sees.
SELECT id FROM rooms ORDER BY id;

-- name: UsableSpeakerGroupIDsOfUser :many
-- The speaker groups a user has Use on through speaker-group grants (own or
-- through a user group), each once (listSpeakerGroups, FR-PERM-004,
-- FR-GRP-006), ordered by ID.
SELECT DISTINCT g.speaker_group_id
FROM speaker_group_grants g
JOIN permission_sets ps ON ps.id = g.permission_set_id
WHERE ps.user_id = sqlc.arg(user_id)
   OR ps.group_id IN (SELECT m.group_id FROM user_group_members m WHERE m.user_id = sqlc.arg(user_id))
ORDER BY g.speaker_group_id;

-- name: AllSpeakerGroupIDs :many
-- Every speaker group, ordered by ID: what an administrator sees.
SELECT id FROM speaker_groups ORDER BY id;

-- name: RoomUseHolders :many
-- The users whose room grants (own or through a user group) give them Use
-- on one room, each once, without the administrator branch (the event
-- audience admits administrators by their current flag).
SELECT DISTINCT u.user_id::uuid AS user_id
FROM (
    SELECT ps.user_id
    FROM room_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    WHERE g.room_id = sqlc.arg(room_id) AND ps.user_id IS NOT NULL
    UNION
    SELECT m.user_id
    FROM room_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    JOIN user_group_members m ON m.group_id = ps.group_id
    WHERE g.room_id = sqlc.arg(room_id)
) u
ORDER BY 1;

-- name: SpeakerGroupUseHolders :many
-- The users whose speaker-group grants (own or through a user group) give
-- them Use on one speaker group, each once, without the administrator
-- branch.
SELECT DISTINCT u.user_id::uuid AS user_id
FROM (
    SELECT ps.user_id
    FROM speaker_group_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    WHERE g.speaker_group_id = sqlc.arg(group_id) AND ps.user_id IS NOT NULL
    UNION
    SELECT m.user_id
    FROM speaker_group_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    JOIN user_group_members m ON m.group_id = ps.group_id
    WHERE g.speaker_group_id = sqlc.arg(group_id)
) u
ORDER BY 1;

-- name: UserGroupMemberIDs :many
-- The members of one user group, ordered by ID: the users whose rights a
-- change of the group's grants or membership affects (rights events).
SELECT user_id FROM user_group_members WHERE group_id = sqlc.arg(group_id) ORDER BY user_id;

-- name: UserHasTargetUse :one
-- Whether a user holds at least one Use grant (own or through a user group)
-- on any playback target: an adopted speaker, a room or a speaker group.
-- This is the library_browse rule for non-administrators (FR-AUDIO-013,
-- D-075): a grant row means Use (D-014), and a room or speaker-group grant
-- is Use on that target itself (FR-PERM-007).
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT (
    EXISTS (
        SELECT 1 FROM speaker_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        JOIN speakers s ON s.id = g.speaker_id
        WHERE s.adoption_state = 'adopted'
    )
    OR EXISTS (
        SELECT 1 FROM room_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
    )
    OR EXISTS (
        SELECT 1 FROM speaker_group_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
    )
)::boolean AS eligible;

-- name: TargetUseHolders :many
-- The users UserHasTargetUse admits, each once, ordered by ID, without the
-- administrator branch (the event audience admits administrators by their
-- current flag): the shared audience of published libraries.
WITH user_sets AS (
    SELECT ps.user_id, ps.id AS permission_set_id
    FROM permission_sets ps
    WHERE ps.user_id IS NOT NULL
    UNION
    SELECT m.user_id, ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
)
SELECT DISTINCT us.user_id::uuid AS user_id
FROM user_sets us
WHERE EXISTS (SELECT 1 FROM speaker_grants g
              JOIN speakers s ON s.id = g.speaker_id
              WHERE g.permission_set_id = us.permission_set_id AND s.adoption_state = 'adopted')
   OR EXISTS (SELECT 1 FROM room_grants g
              WHERE g.permission_set_id = us.permission_set_id)
   OR EXISTS (SELECT 1 FROM speaker_group_grants g
              WHERE g.permission_set_id = us.permission_set_id)
ORDER BY 1;

-- Library rights (FR-AUDIO-013, FR-PERM-002, FR-PERM-003, D-075, D-176).
-- Effective Use on a library comes from a library grant (own or through a
-- user group), or from publication: the library is published and enabled
-- and the user holds Use on a playback target (UserHasTargetUse). Manage
-- comes only from a grant with can_manage, and implies Use. A disabled
-- library gives neither right to anybody but an administrator, grant or not
-- (FEAT-021: it is invisible and unusable for them). Availability is
-- not read here: the operations that touch the files refresh it themselves
-- and answer 409 library_unavailable (ADR 0054). Administrators hold every
-- right; the caller applies that from the session's flag.

-- name: LibraryRightsOfUser :one
-- The caller's Use and Manage on one library (both false while it is
-- disabled); no row when no library has
-- the ID.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
)
SELECT
    (l.enabled AND (
        EXISTS (
            SELECT 1 FROM library_grants g
            JOIN user_sets us ON us.id = g.permission_set_id
            WHERE g.library_id = l.id
        )
        OR (
            l.published AND (
                EXISTS (
                    SELECT 1 FROM speaker_grants g
                    JOIN user_sets us ON us.id = g.permission_set_id
                    JOIN speakers s ON s.id = g.speaker_id
                    WHERE s.adoption_state = 'adopted'
                )
                OR EXISTS (SELECT 1 FROM room_grants g JOIN user_sets us ON us.id = g.permission_set_id)
                OR EXISTS (SELECT 1 FROM speaker_group_grants g JOIN user_sets us ON us.id = g.permission_set_id)
            )
        )
    ))::boolean AS can_use,
    (l.enabled AND EXISTS (
        SELECT 1 FROM library_grants g
        JOIN user_sets us ON us.id = g.permission_set_id
        WHERE g.library_id = l.id AND g.can_manage
    ))::boolean AS can_manage
FROM audio_libraries l
WHERE l.id = sqlc.arg(library_id);

-- name: UserHasLibraryGrant :one
-- Whether a user holds at least one grant (own or through a user group) on
-- an enabled library: the part of library_browse that D-176 adds. A grant
-- on a disabled library does not count (FEAT-021).
SELECT EXISTS (
    SELECT 1 FROM library_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    JOIN audio_libraries l ON l.id = g.library_id
    WHERE l.enabled
      AND (ps.user_id = sqlc.arg(user_id)
       OR ps.group_id IN (SELECT m.group_id FROM user_group_members m WHERE m.user_id = sqlc.arg(user_id)))
)::boolean AS granted;

-- name: VisibleLibrariesOfUser :many
-- The libraries a non-administrator sees in listLibraries, ordered by name
-- (case-insensitive) and ID: only enabled ones (a disabled library is
-- invisible to them, grant or not; FEAT-021), namely every enabled library
-- the user holds a grant on, whatever its publication or availability, and,
-- when target_use (the user holds Use on a playback target), the published,
-- available ones. can_manage is the user's Manage from grants.
WITH user_sets AS (
    SELECT ps.id
    FROM permission_sets ps
    WHERE ps.user_id = sqlc.arg(user_id)
    UNION
    SELECT ps.id
    FROM user_group_members m
    JOIN permission_sets ps ON ps.group_id = m.group_id
    WHERE m.user_id = sqlc.arg(user_id)
),
granted AS (
    SELECT g.library_id, bool_or(g.can_manage) AS can_manage
    FROM library_grants g
    JOIN user_sets us ON us.id = g.permission_set_id
    GROUP BY g.library_id
)
SELECT sqlc.embed(l), COALESCE(gr.can_manage, false)::boolean AS can_manage
FROM audio_libraries l
LEFT JOIN granted gr ON gr.library_id = l.id
WHERE l.enabled
  AND (gr.library_id IS NOT NULL
   OR (sqlc.arg(target_use)::boolean AND l.published AND l.availability = 'available'))
ORDER BY lower(l.name), l.id;

-- name: LibraryGrantHolders :many
-- The users whose library grants (own or through a user group) give them
-- Use on one library, each once, ordered by ID, without the administrator
-- branch: the part of a `library` event audience that D-176 adds.
SELECT DISTINCT u.user_id::uuid AS user_id
FROM (
    SELECT ps.user_id
    FROM library_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    WHERE g.library_id = sqlc.arg(library_id) AND ps.user_id IS NOT NULL
    UNION
    SELECT m.user_id
    FROM library_grants g
    JOIN permission_sets ps ON ps.id = g.permission_set_id
    JOIN user_group_members m ON m.group_id = ps.group_id
    WHERE g.library_id = sqlc.arg(library_id)
) u
ORDER BY 1;
