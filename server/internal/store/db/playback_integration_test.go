//go:build integration

package db_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// The playback session queries (queries/playback.sql) against real
// PostgreSQL: DR-PLAY-001, FR-PLAY-004, FR-PLAY-005, D-067.

// playbackFixture is a migrated database with a few adopted speakers, a room
// and a speaker group.
type playbackFixture struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	user  pgtype.UUID
	room  pgtype.UUID
	group pgtype.UUID
	// speakers are adopted, named "Speaker 0".."Speaker n", saved volume
	// 10*(i+1).
	speakers []pgtype.UUID
	pending  pgtype.UUID
}

func newID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newPlaybackFixture(t *testing.T, speakers int) *playbackFixture {
	t.Helper()
	ctx := t.Context()
	pool := storetest.MigratedPool(t)
	f := &playbackFixture{pool: pool, q: db.New(pool), room: newID(t), group: newID(t), pending: newID(t)}
	if err := pool.QueryRow(ctx, `
		WITH u AS (INSERT INTO users (id, username, password_hash, is_admin)
		           VALUES (uuidv7(), 'starter', 'x', false) RETURNING id),
		     p AS (INSERT INTO permission_sets (id, user_id) SELECT uuidv7(), id FROM u)
		SELECT id FROM u`).Scan(&f.user); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO rooms (id, name, created_at, updated_at) VALUES ($1, 'Living', now(), now())`, f.room)
	exec(`INSERT INTO speaker_groups (id, name, created_at, updated_at) VALUES ($1, 'Party', now(), now())`, f.group)
	insertSpeaker := func(id pgtype.UUID, i int, state string) {
		exec(`INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, saved_volume, updated_at)
		      VALUES ($1, $2, $3, '192.0.2.1', 9444, $4, $5, now())`,
			id, fmt.Sprintf("sha256:%064x", i), state, fmt.Sprintf("Speaker %d", i), 10*(i+1))
	}
	for i := range speakers {
		id := newID(t)
		insertSpeaker(id, i, "adopted")
		f.speakers = append(f.speakers, id)
	}
	insertSpeaker(f.pending, speakers, "pending")
	return f
}

// start records a session the way a start does: in one transaction, lock the
// origin and the candidates, insert the session and its members.
func (f *playbackFixture) start(t *testing.T, p db.InsertPlaybackSessionParams, members []pgtype.UUID) error {
	t.Helper()
	ctx := t.Context()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := f.q.WithTx(tx)
	if _, err := q.LockSessionCandidates(ctx, members); err != nil {
		return err
	}
	if err := q.InsertPlaybackSession(ctx, p); err != nil {
		return err
	}
	origin := playback.SessionOrigin(p.OriginSpeakerID, p.OriginRoomID, p.OriginGroupID)
	n, err := q.InsertSessionMembers(ctx, db.InsertSessionMembersParams{
		SessionID: p.ID, MemberStatus: "starting", SpeakerIds: members,
		JoinedKind: string(origin.Kind), JoinedID: pgtype.UUID{Bytes: origin.Id, Valid: true}, JoinedAt: p.StartedAt,
	})
	if err != nil {
		return err
	}
	if int(n) != len(members) {
		return fmt.Errorf("inserted %d members, want %d", n, len(members))
	}
	return tx.Commit(ctx)
}

func (f *playbackFixture) roomSession(t *testing.T, runtime pgtype.UUID) db.InsertPlaybackSessionParams {
	t.Helper()
	master := int16(100)
	return db.InsertPlaybackSessionParams{
		ID: newID(t), RuntimeID: runtime, OriginRoomID: f.room, Source: "file", DisplayName: "Files",
		Lifecycle: "starting", SourceStatus: "waiting", Coordinator: "server", MasterVolume: &master,
		StartedBy: f.user, StartedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

func (f *playbackFixture) speakerSession(t *testing.T, runtime, speaker pgtype.UUID) db.InsertPlaybackSessionParams {
	t.Helper()
	return db.InsertPlaybackSessionParams{
		ID: newID(t), RuntimeID: runtime, OriginSpeakerID: speaker, Source: "bluetooth", DisplayName: "Phone",
		Lifecycle: "starting", SourceStatus: "waiting", Coordinator: "server", CaptureSpeakerID: speaker,
		StartedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

// Verifies: DR-PLAY-001 (Record actual roles: the session holds its origin,
// coordinator and members), FR-AUDIO-009 (members start at their saved
// volume), FR-PLAY-004
func TestPlaybackSessionCreateAndRead(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 3)
	ctx := t.Context()
	runtime := newID(t)
	deadline := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Microsecond)
	p := f.roomSession(t, runtime)
	p.SourceDeadlineAt = &deadline
	// Speaker 2 is skipped (offline at start); it gets no row (FR-PLAY-006).
	if err := f.start(t, p, []pgtype.UUID{f.speakers[1], f.speakers[0]}); err != nil {
		t.Fatal(err)
	}

	got, err := f.q.GetPlaybackSession(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := got.PlaybackSession
	if s.RuntimeID != runtime || s.Incarnation != 1 || s.OriginRoomID != f.room || s.OriginSpeakerID.Valid || s.OriginGroupID.Valid ||
		s.Source != "file" || s.DisplayName != "Files" || s.Lifecycle != "starting" || s.SourceStatus != "waiting" ||
		s.SourceDeadlineAt == nil || !s.SourceDeadlineAt.Equal(deadline) || s.Coordinator != "server" || s.CaptureSpeakerID.Valid ||
		s.MasterVolume == nil || *s.MasterVolume != 100 || s.StartedBy != f.user || !s.StartedAt.Equal(p.StartedAt) {
		t.Errorf("GetPlaybackSession = %+v, want the inserted values at incarnation 1", s)
	}
	if got.StartedByUsername == nil || *got.StartedByUsername != "starter" {
		t.Errorf("StartedByUsername = %v, want starter", got.StartedByUsername)
	}

	members, err := f.q.ListSessionMembers(ctx, []pgtype.UUID{p.ID})
	if err != nil {
		t.Fatal(err)
	}
	want := []db.ListSessionMembersRow{
		{SessionID: p.ID, SpeakerID: f.speakers[0], SpeakerName: "Speaker 0", MemberStatus: "starting", IndividualVolume: 10},
		{SessionID: p.ID, SpeakerID: f.speakers[1], SpeakerName: "Speaker 1", MemberStatus: "starting", IndividualVolume: 20},
	}
	if !slices.Equal(members, want) {
		t.Errorf("ListSessionMembers = %+v, want %+v", members, want)
	}

	list, err := f.q.ListPlaybackSessions(ctx)
	if err != nil || len(list) != 1 || list[0].PlaybackSession.ID != p.ID {
		t.Errorf("ListPlaybackSessions = %+v, %v; want the one session", list, err)
	}
	if _, err := f.q.GetPlaybackSession(ctx, newID(t)); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetPlaybackSession(unknown) error = %v, want pgx.ErrNoRows", err)
	}

	// The origin rows lock only what exists: an adopted speaker, the room,
	// the group.
	if _, err := f.q.LockSessionOriginSpeaker(ctx, f.pending); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("LockSessionOriginSpeaker(pending) error = %v, want pgx.ErrNoRows", err)
	}
	if r, err := f.q.LockSessionOriginRoom(ctx, f.room); err != nil || r.Name != "Living" {
		t.Errorf("LockSessionOriginRoom = %+v, %v", r, err)
	}
	if g, err := f.q.LockSessionOriginGroup(ctx, f.group); err != nil || g.Name != "Party" {
		t.Errorf("LockSessionOriginGroup = %+v, %v", g, err)
	}
	cands, err := f.q.LockSessionCandidates(ctx, []pgtype.UUID{f.speakers[2], f.pending, f.speakers[0]})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 || cands[0].ID != f.speakers[0] || cands[1].ID != f.speakers[2] || cands[1].SavedVolume != 30 {
		t.Errorf("LockSessionCandidates = %+v, want speakers 0 and 2 in ID order, without the pending one", cands)
	}
}

// Verifies: FR-PLAY-005 (a speaker is busy as a member, as the origin or as
// the capture node, also when offline)
func TestBusySessionSpeakers(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 5)
	ctx := t.Context()
	runtime := newID(t)
	s0, s1, s2, s3, s4 := f.speakers[0], f.speakers[1], f.speakers[2], f.speakers[3], f.speakers[4]

	// An individual session on speaker 0: origin, capture node and member.
	solo := f.speakerSession(t, runtime, s0)
	if err := f.start(t, solo, []pgtype.UUID{s0}); err != nil {
		t.Fatal(err)
	}
	// A group session with member 1 whose capture node is speaker 3, which
	// the data model allows to be recorded without a member row.
	grp := f.roomSession(t, runtime)
	grp.OriginRoomID, grp.OriginGroupID = pgtype.UUID{}, f.group
	grp.Source, grp.CaptureSpeakerID = "bluetooth", s3
	if err := f.start(t, grp, []pgtype.UUID{s1}); err != nil {
		t.Fatal(err)
	}
	// An offline member is still a member: the row stays (FR-PLAY-011).
	if _, err := f.q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{MemberStatus: "offline", SessionID: grp.ID, SpeakerID: s1}); err != nil {
		t.Fatal(err)
	}

	busy, err := f.q.BusySessionSpeakers(ctx, []pgtype.UUID{s4, s3, s2, s1, s0})
	if err != nil {
		t.Fatal(err)
	}
	want := []db.BusySessionSpeakersRow{{SpeakerID: s0, SessionID: solo.ID}, {SpeakerID: s1, SessionID: grp.ID}, {SpeakerID: s3, SessionID: grp.ID}}
	if !slices.Equal(busy, want) {
		t.Errorf("BusySessionSpeakers = %+v, want %+v", busy, want)
	}
	if busy, err := f.q.BusySessionSpeakers(ctx, []pgtype.UUID{s2, s4}); err != nil || len(busy) != 0 {
		t.Errorf("BusySessionSpeakers(idle) = %+v, %v; want none", busy, err)
	}
}

// Verifies: FR-PLAY-005, DR-PLAY-001 (Exclusive reservation: a second
// session cannot reserve a speaker of another, and nothing of it is stored)
func TestSessionMembersExclusive(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 3)
	ctx := t.Context()
	runtime := newID(t)
	first := f.roomSession(t, runtime)
	if err := f.start(t, first, []pgtype.UUID{f.speakers[0], f.speakers[1]}); err != nil {
		t.Fatal(err)
	}
	second := f.roomSession(t, runtime)
	second.OriginRoomID, second.OriginGroupID = pgtype.UUID{}, f.group
	err := f.start(t, second, []pgtype.UUID{f.speakers[1], f.speakers[2]})
	if !isUniqueViolation(err, "session_members_speaker_id_key") {
		t.Fatalf("second session on a busy speaker: error = %v, want a unique violation of session_members_speaker_id_key", err)
	}
	if _, err := f.q.GetPlaybackSession(ctx, second.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the refused session was stored: %v", err)
	}
	if busy, _ := f.q.BusySessionSpeakers(ctx, []pgtype.UUID{f.speakers[2]}); len(busy) != 0 {
		t.Errorf("speaker 2 of the refused start is busy: %+v", busy)
	}
	// One session per origin.
	again := f.roomSession(t, runtime)
	if err := f.start(t, again, nil); !isUniqueViolation(err, "playback_sessions_origin_room_id_key") {
		t.Errorf("second session on the same room: error = %v, want a unique violation of the origin", err)
	}
}

// Verifies: FR-PLAY-005 (two simultaneous starts for the same speaker: the
// second waits for the first's lock instead of passing the busy check)
func TestLockSessionCandidatesSerializesStarts(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 2)
	ctx := t.Context()
	tx1, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx1.Rollback(ctx) }()
	if _, err := f.q.WithTx(tx1).LockSessionCandidates(ctx, f.speakers); err != nil {
		t.Fatal(err)
	}
	tx2, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx2.Rollback(ctx) }()
	if _, err := tx2.Exec(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
		t.Fatal(err)
	}
	_, err = f.q.WithTx(tx2).LockSessionCandidates(ctx, f.speakers[1:])
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Errorf("second lock while the first is held: error = %v, want lock_not_available", err)
	}
}

// Verifies: NFR-PLAY-001 (a start holding its room or group origin lock
// excludes that origin's updates, deletion and membership changes, which
// take LockRoom, LockRoomForMembers or LockSpeakerGroup)
func TestSessionOriginLocksExcludeTargetChanges(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 1)
	ctx := t.Context()
	hold := func(lock func(q *db.Queries) error) pgx.Tx {
		t.Helper()
		tx, err := f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(ctx) })
		if err := lock(f.q.WithTx(tx)); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	blocked := func(name string, try func(q *db.Queries) error) {
		t.Helper()
		tx := hold(func(*db.Queries) error { return nil })
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
			t.Fatal(err)
		}
		err := try(f.q.WithTx(tx))
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			t.Errorf("%s while the origin lock is held: error = %v, want lock_not_available", name, err)
		}
	}
	room := hold(func(q *db.Queries) error { _, err := q.LockSessionOriginRoom(ctx, f.room); return err })
	blocked("LockRoom", func(q *db.Queries) error { _, err := q.LockRoom(ctx, f.room); return err })
	blocked("LockRoomForMembers", func(q *db.Queries) error { _, err := q.LockRoomForMembers(ctx, f.room); return err })
	_ = room.Rollback(ctx)

	group := hold(func(q *db.Queries) error { _, err := q.LockSessionOriginGroup(ctx, f.group); return err })
	blocked("LockSpeakerGroup", func(q *db.Queries) error { _, err := q.LockSpeakerGroup(ctx, f.group); return err })
	_ = group.Rollback(ctx)
}

// Verifies: D-067 (every session state change increases the incarnation),
// DR-PLAY-001 (Stopping is terminal; Volume survives temporary receiver
// loss)
func TestSessionStateChangesBumpIncarnation(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 2)
	ctx := t.Context()
	room := f.roomSession(t, newID(t))
	if err := f.start(t, room, f.speakers); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute).UTC().Truncate(time.Microsecond)
	steps := []struct {
		name string
		run  func() (int64, error)
	}{
		{"bump", func() (int64, error) { return f.q.BumpSessionIncarnation(ctx, room.ID) }},
		{"lifecycle active", func() (int64, error) {
			return f.q.SetSessionLifecycle(ctx, db.SetSessionLifecycleParams{Lifecycle: "active", ID: room.ID})
		}},
		{"source status", func() (int64, error) {
			return f.q.SetSessionSourceStatus(ctx, db.SetSessionSourceStatusParams{SourceStatus: "reconnect_wait", SourceDeadlineAt: &deadline, ID: room.ID})
		}},
		{"master volume", func() (int64, error) {
			return f.q.SetSessionMasterVolume(ctx, db.SetSessionMasterVolumeParams{MasterVolume: 50, ID: room.ID})
		}},
		{"member volume", func() (int64, error) {
			return f.q.SetSessionMemberVolume(ctx, db.SetSessionMemberVolumeParams{IndividualVolume: 80, SessionID: room.ID, SpeakerID: f.speakers[0]})
		}},
		{"member status", func() (int64, error) {
			return f.q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{MemberStatus: "offline", SessionID: room.ID, SpeakerID: f.speakers[1]})
		}},
		{"lifecycle stopping", func() (int64, error) {
			return f.q.SetSessionLifecycle(ctx, db.SetSessionLifecycleParams{Lifecycle: "stopping", ID: room.ID})
		}},
		{"all members stopping", func() (int64, error) {
			return f.q.SetAllSessionMembersStatus(ctx, db.SetAllSessionMembersStatusParams{MemberStatus: "stopping", ID: room.ID})
		}},
	}
	for i, st := range steps {
		got, err := st.run()
		if err != nil || got != int64(i+2) {
			t.Fatalf("%s: incarnation = %d, %v; want %d", st.name, got, err, i+2)
		}
	}
	last := int64(len(steps) + 1)

	got, err := f.q.GetPlaybackSession(ctx, room.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := got.PlaybackSession
	if s.Incarnation != last || s.Lifecycle != "stopping" || s.SourceStatus != "reconnect_wait" ||
		s.SourceDeadlineAt == nil || !s.SourceDeadlineAt.Equal(deadline) || s.MasterVolume == nil || *s.MasterVolume != 50 {
		t.Errorf("session after the changes = %+v", s)
	}
	members, err := f.q.ListSessionMembers(ctx, []pgtype.UUID{room.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 || members[0].IndividualVolume != 80 || members[1].IndividualVolume != 20 ||
		members[0].MemberStatus != "stopping" || members[1].MemberStatus != "stopping" {
		t.Errorf("members after the changes = %+v", members)
	}

	// Refused changes leave the incarnation alone.
	refused := []struct {
		name string
		run  func() (int64, error)
	}{
		{"stopping back to active", func() (int64, error) {
			return f.q.SetSessionLifecycle(ctx, db.SetSessionLifecycleParams{Lifecycle: "active", ID: room.ID})
		}},
		{"stopping back to starting", func() (int64, error) {
			return f.q.SetSessionLifecycle(ctx, db.SetSessionLifecycleParams{Lifecycle: "starting", ID: room.ID})
		}},
		{"status of a non-member", func() (int64, error) {
			return f.q.SetSessionMemberStatus(ctx, db.SetSessionMemberStatusParams{MemberStatus: "playing", SessionID: room.ID, SpeakerID: f.pending})
		}},
		{"volume of a non-member", func() (int64, error) {
			return f.q.SetSessionMemberVolume(ctx, db.SetSessionMemberVolumeParams{IndividualVolume: 1, SessionID: room.ID, SpeakerID: f.pending})
		}},
		{"unknown session", func() (int64, error) { return f.q.BumpSessionIncarnation(ctx, newID(t)) }},
	}
	for _, st := range refused {
		if _, err := st.run(); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: error = %v, want pgx.ErrNoRows", st.name, err)
		}
	}
	if lock, err := f.q.LockPlaybackSession(ctx, room.ID); err != nil || lock.Incarnation != last || lock.Lifecycle != "stopping" {
		t.Errorf("LockPlaybackSession = %+v, %v; want incarnation %d, stopping", lock, err, last)
	}
	if n, err := f.q.SetSessionLifecycle(ctx, db.SetSessionLifecycleParams{Lifecycle: "ending", ID: room.ID}); err != nil || n != last+1 {
		t.Errorf("stopping to ending: %d, %v; want %d", n, err, last+1)
	}
	if _, err := f.q.SetSessionLifecycle(ctx, db.SetSessionLifecycleParams{Lifecycle: "stopping", ID: room.ID}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("ending back to stopping: error = %v, want pgx.ErrNoRows", err)
	}

	// An individual session starts without a master volume (FR-AUDIO-010).
	solo := f.speakerSession(t, newID(t), newSpeakerlessOrigin(t, f))
	if err := f.start(t, solo, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.SetSessionMasterVolume(ctx, db.SetSessionMasterVolumeParams{MasterVolume: 50, ID: solo.ID}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("master volume of an individual session: error = %v, want pgx.ErrNoRows", err)
	}
}

// newSpeakerlessOrigin adds an adopted speaker that is in no session.
func newSpeakerlessOrigin(t *testing.T, f *playbackFixture) pgtype.UUID {
	t.Helper()
	id := newID(t)
	if _, err := f.pool.Exec(t.Context(), `INSERT INTO speakers (id, node_identity, adoption_state, address, node_api_port, name, updated_at)
		VALUES ($1, $2, 'adopted', '192.0.2.9', 9444, 'Solo', now())`, id, fmt.Sprintf("sha256:%064x", 999)); err != nil {
		t.Fatal(err)
	}
	return id
}

// Verifies: DR-PLAY-001 and D-048 (an ended session is deleted with its
// members; no history remains)
func TestDeletePlaybackSessionCascades(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 2)
	ctx := t.Context()
	p := f.roomSession(t, newID(t))
	if err := f.start(t, p, f.speakers); err != nil {
		t.Fatal(err)
	}
	if n, err := f.q.DeletePlaybackSession(ctx, p.ID); err != nil || n != 1 {
		t.Fatalf("DeletePlaybackSession = %d, %v; want 1", n, err)
	}
	var left int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM session_members WHERE session_id = $1`, p.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("member rows left = %d, %v; want 0", left, err)
	}
	if busy, err := f.q.BusySessionSpeakers(ctx, f.speakers); err != nil || len(busy) != 0 {
		t.Errorf("speakers still busy after the delete: %+v, %v", busy, err)
	}
	if n, err := f.q.DeletePlaybackSession(ctx, p.ID); err != nil || n != 0 {
		t.Errorf("second DeletePlaybackSession = %d, %v; want 0", n, err)
	}
	// The speakers are free again.
	if err := f.start(t, f.roomSession(t, newID(t)), f.speakers); err != nil {
		t.Errorf("new session on the freed speakers: %v", err)
	}
}

// Verifies: FR-PLAY-011 (sessions of an earlier server process are found at
// startup), D-067
func TestListSessionsOfOtherRuntimes(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 2)
	ctx := t.Context()
	old, current := newID(t), newID(t)
	oldSession := f.speakerSession(t, old, f.speakers[0])
	if err := f.start(t, oldSession, []pgtype.UUID{f.speakers[0]}); err != nil {
		t.Fatal(err)
	}
	if err := f.start(t, f.speakerSession(t, current, f.speakers[1]), []pgtype.UUID{f.speakers[1]}); err != nil {
		t.Fatal(err)
	}
	got, err := f.q.ListSessionsOfOtherRuntimes(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	want := []db.ListSessionsOfOtherRuntimesRow{{
		ID: oldSession.ID, Incarnation: 1, Lifecycle: "starting", Coordinator: "server", CaptureSpeakerID: f.speakers[0],
	}}
	if !slices.Equal(got, want) {
		t.Errorf("ListSessionsOfOtherRuntimes = %+v, want %+v", got, want)
	}
}
