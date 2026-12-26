//go:build integration

package db_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-PLAY-013, FR-PLAY-005, DR-PLAY-001 (a room joins a speaker's
// session, takes over as its origin when the speaker leaves, and each change
// raises the incarnation once; a member of another session is refused)
func TestSessionPlacesChange(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 4)
	ctx := t.Context()
	runtime := newID(t)
	solo := f.speakerSession(t, runtime, f.speakers[2])
	if err := f.start(t, solo, f.speakers[2:3]); err != nil {
		t.Fatal(err)
	}
	other := f.roomSession(t, runtime)
	other.OriginRoomID, other.OriginGroupID = pgtype.UUID{}, f.group
	if err := f.start(t, other, f.speakers[3:]); err != nil {
		t.Fatal(err)
	}
	joined := solo.StartedAt.Add(time.Minute)
	add := func(speakers ...pgtype.UUID) error {
		_, err := f.q.InsertSessionMembers(ctx, db.InsertSessionMembersParams{
			SessionID: solo.ID, MemberStatus: "starting", SpeakerIds: speakers,
			JoinedKind: "room", JoinedID: f.room, JoinedAt: joined,
		})
		return err
	}
	if err := add(f.speakers[0], f.speakers[3]); !isUniqueViolation(err, "session_members_speaker_id_key") {
		t.Fatalf("adding a member of another session: error = %v, want a unique violation", err)
	}
	if err := add(f.speakers[1], f.speakers[0]); err != nil {
		t.Fatal(err)
	}

	places := func(want ...db.SessionMemberPlacesRow) {
		t.Helper()
		got, err := f.q.SessionMemberPlaces(ctx, solo.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(got, want, func(a, b db.SessionMemberPlacesRow) bool {
			same := a.JoinedAt.Equal(b.JoinedAt)
			a.JoinedAt, b.JoinedAt = time.Time{}, time.Time{}
			return same && a == b
		}) {
			t.Errorf("SessionMemberPlaces = %+v, want %+v", got, want)
		}
	}
	first := db.SessionMemberPlacesRow{SpeakerID: f.speakers[2], SpeakerName: "Speaker 2", MemberStatus: "starting", JoinedKind: "speaker", JoinedID: f.speakers[2], JoinedAt: solo.StartedAt}
	added := []db.SessionMemberPlacesRow{
		{SpeakerID: f.speakers[0], SpeakerName: "Speaker 0", MemberStatus: "starting", JoinedKind: "room", JoinedID: f.room, JoinedAt: joined},
		{SpeakerID: f.speakers[1], SpeakerName: "Speaker 1", MemberStatus: "starting", JoinedKind: "room", JoinedID: f.room, JoinedAt: joined},
	}
	places(first, added[0], added[1])

	set := func(p db.SetSessionPlacesParams, engine string) (int64, error) {
		raw, err := json.Marshal(playback.SessionTransport{Engine: engine, MediaClientIDs: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		p.ID, p.Transport = solo.ID, raw
		return f.q.SetSessionPlaces(ctx, p)
	}
	check := func(what string, inc int64, origin db.InsertPlaybackSessionParams, name, engine string, master *int16) {
		t.Helper()
		got, err := f.q.GetPlaybackSession(ctx, solo.ID)
		if err != nil {
			t.Fatal(err)
		}
		s := got.PlaybackSession
		var tr playback.SessionTransport
		if err := json.Unmarshal(s.Transport, &tr); err != nil {
			t.Fatal(err)
		}
		if s.Incarnation != inc || s.OriginSpeakerID != origin.OriginSpeakerID || s.OriginRoomID != origin.OriginRoomID || s.OriginGroupID.Valid ||
			s.DisplayName != name || tr.Engine != engine || (s.MasterVolume == nil) != (master == nil) || master != nil && *s.MasterVolume != *master {
			t.Errorf("%s: session = %+v, transport %+v", what, s, tr)
		}
	}
	full, later := int16(100), int16(30)

	// Without an origin only the transport changes.
	if inc, err := set(db.SetSessionPlacesParams{}, "e1"); err != nil || inc != 2 {
		t.Fatalf("transport alone: %d, %v; want 2", inc, err)
	}
	check("transport alone", 2, solo, "Phone", "e1", nil)

	// Refused: a room without a master volume, two origins, a taken origin.
	var pgErr *pgconn.PgError
	if _, err := set(db.SetSessionPlacesParams{OriginRoomID: f.room}, "no"); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Errorf("room origin without a master volume: error = %v, want a check violation", err)
	}
	if _, err := set(db.SetSessionPlacesParams{OriginRoomID: f.room, OriginSpeakerID: f.speakers[0], MasterVolume: &full}, "no"); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Errorf("two origins: error = %v, want a check violation", err)
	}
	if _, err := set(db.SetSessionPlacesParams{OriginGroupID: f.group, MasterVolume: &full}, "no"); !isUniqueViolation(err, "playback_sessions_origin_group_id_key") {
		t.Errorf("origin of another session: error = %v, want a unique violation", err)
	}

	// The addition gives the speaker session its master volume, once.
	if inc, err := set(db.SetSessionPlacesParams{MasterVolume: &full}, "e2"); err != nil || inc != 3 {
		t.Fatalf("first addition: %d, %v; want 3", inc, err)
	}
	check("first addition", 3, solo, "Phone", "e2", &full)

	// The speaker leaves; the room becomes the origin with its name.
	if n, err := f.q.DeleteSessionMembers(ctx, db.DeleteSessionMembersParams{SessionID: solo.ID, SpeakerIds: f.speakers[2:]}); err != nil || n != 1 {
		t.Fatalf("DeleteSessionMembers = %d, %v; want 1 (not the other session's member)", n, err)
	}
	places(added...)
	living := "Living"
	if inc, err := set(db.SetSessionPlacesParams{OriginRoomID: f.room, DisplayName: &living, MasterVolume: &later}, "e3"); err != nil || inc != 4 {
		t.Fatalf("handover: %d, %v; want 4", inc, err)
	}
	check("handover", 4, db.InsertPlaybackSessionParams{OriginRoomID: f.room}, "Living", "e3", &full)
	if _, err := f.q.SetSessionPlaces(ctx, db.SetSessionPlacesParams{ID: newID(t), Transport: []byte(`{}`)}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("unknown session: error = %v, want pgx.ErrNoRows", err)
	}

	// Several sessions are locked in ID order; one that is gone has no row.
	locked, err := f.q.LockPlaybackSessions(ctx, []pgtype.UUID{other.ID, newID(t), solo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(locked) != 2 || locked[0].ID != solo.ID || locked[0].Incarnation != 4 || locked[1].ID != other.ID {
		t.Errorf("LockPlaybackSessions = %+v, want the two live sessions in ID order", locked)
	}
}
