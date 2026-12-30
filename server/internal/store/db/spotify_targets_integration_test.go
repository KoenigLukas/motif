//go:build integration

package db_test

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-AUDIO-004 (what a session occupies is not offered: a member, the
// origin and the capture node of any session; a target goes with its speaker
// or room)
func TestSpotifyTargetsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t, 3)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c := f.speakers[0], f.speakers[1], f.speakers[2]
	exec(`UPDATE speakers SET room_id = $1 WHERE id = ANY ($2)`, f.room, []pgtype.UUID{a, b})
	for range 2 { // the second time changes nothing
		for _, p := range []db.ShowSpotifyTargetParams{{RoomID: f.room}, {SpeakerID: b}, {SpeakerID: a}, {SpeakerID: c}} {
			p.ID = newID(t)
			if err := f.q.ShowSpotifyTarget(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(what string, want ...string) []db.ListSpotifyTargetsRow {
		t.Helper()
		rows, err := f.q.ListSpotifyTargets(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, r := range rows {
			s := r.Kind + " " + r.Name
			if r.Playing {
				s += " playing"
			}
			if r.InUse {
				s += " in use"
			}
			got = append(got, s)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
		return rows
	}
	rows := check("shown", "speaker Speaker 0", "speaker Speaker 1", "speaker Speaker 2", "room Living")
	members := []pgtype.UUID{a, b}
	slices.SortFunc(members, func(x, y pgtype.UUID) int { return slices.Compare(x.Bytes[:], y.Bytes[:]) })
	if rows[0].TargetID != a || rows[3].TargetID != f.room || !slices.Equal(rows[0].SpeakerIds, []pgtype.UUID{a}) || !slices.Equal(rows[3].SpeakerIds, members) {
		t.Errorf("targets = %+v", rows)
	}

	runtime := newID(t)
	session := f.speakerSession(t, runtime, a)
	if err := f.start(t, session, []pgtype.UUID{a}); err != nil {
		t.Fatal(err)
	}
	check("a session on one speaker", "speaker Speaker 0 in use", "speaker Speaker 1", "speaker Speaker 2", "room Living in use")
	exec(`DELETE FROM session_members`)
	exec(`UPDATE playback_sessions SET capture_speaker_id = $1`, c)
	check("only origin and capture node", "speaker Speaker 0 in use", "speaker Speaker 1", "speaker Speaker 2 in use", "room Living in use")
	exec(`DELETE FROM playback_sessions`)

	onRoom := f.roomSession(t, runtime)
	onRoom.Source = "spotify"
	if err := f.start(t, onRoom, []pgtype.UUID{b}); err != nil {
		t.Fatal(err)
	}
	check("Spotify in the room", "speaker Speaker 0", "speaker Speaker 1 in use", "speaker Speaker 2", "room Living playing in use")
	exec(`DELETE FROM playback_sessions`)

	exec(`DELETE FROM speakers WHERE id = $1`, a)
	if err := f.q.HideSpotifyTarget(ctx, db.HideSpotifyTargetParams{SpeakerID: c}); err != nil {
		t.Fatal(err)
	}
	check("one deleted, one hidden", "speaker Speaker 1", "room Living")
	exec(`DELETE FROM rooms WHERE id = $1`, f.room)
	check("the room deleted", "speaker Speaker 1")
}
