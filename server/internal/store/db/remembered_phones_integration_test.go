//go:build integration

package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// phoneFixture remembers phones at a clock that moves one minute per call.
type phoneFixture struct {
	*playbackFixture
	at time.Time
}

func newPhoneFixture(t *testing.T, speakers int) *phoneFixture {
	return &phoneFixture{playbackFixture: newPlaybackFixture(t, speakers), at: time.Now().UTC().Truncate(time.Microsecond)}
}

func (f *phoneFixture) newUser(t *testing.T, name string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(t.Context(), `
		WITH u AS (INSERT INTO users (id, username, password_hash, is_admin)
		           VALUES (uuidv7(), $1, 'x', false) RETURNING id),
		     p AS (INSERT INTO permission_sets (id, user_id) SELECT uuidv7(), id FROM u)
		SELECT id FROM u`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *phoneFixture) use(t *testing.T, user, speaker, phone pgtype.UUID, name *string) error {
	t.Helper()
	f.at = f.at.Add(time.Minute)
	return store.RememberPhone(t.Context(), f.q, store.PhoneUse{UserID: user, SpeakerID: speaker, NodePhoneID: phone, Name: name, At: f.at, Compared: true})
}

// pair remembers a new phone and returns its node ID.
func (f *phoneFixture) pair(t *testing.T, user, speaker pgtype.UUID) pgtype.UUID {
	t.Helper()
	phone := newID(t)
	if err := f.use(t, user, speaker, phone, nil); err != nil {
		t.Fatal(err)
	}
	return phone
}

func (f *phoneFixture) wantPhones(t *testing.T, what string, user, speaker pgtype.UUID, want ...pgtype.UUID) {
	t.Helper()
	got, err := f.q.UserNodePhoneIDs(t.Context(), db.UserNodePhoneIDsParams{UserID: user, SpeakerID: speaker})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: phones %v, want %v", what, got, want)
	}
}

// Verifies: FR-AUDIO-024 (last used first, one row per phone, a sixth phone
// replaces the one used longest ago, another user's phone is refused)
func TestRememberPhonePerUser(t *testing.T) {
	f := newPhoneFixture(t, 2)
	kitchen, patio := f.speakers[0], f.speakers[1]
	other := f.newUser(t, "other")

	var p []pgtype.UUID
	for range store.MaxPhonesPerUserAndSpeaker {
		p = append(p, f.pair(t, f.user, kitchen))
	}
	elsewhere, theirs := f.pair(t, f.user, patio), f.pair(t, other, kitchen)

	// A second use moves the phone to the front and keeps its pairing time;
	// a use without a name keeps the earlier name.
	name := "Anna's phone"
	for _, n := range []*string{&name, nil} {
		if err := f.use(t, f.user, kitchen, p[0], n); err != nil {
			t.Fatal(err)
		}
	}
	f.wantPhones(t, "after a second use", f.user, kitchen, p[0], p[4], p[3], p[2], p[1])
	rows, err := f.q.ListRememberedPhones(t.Context(), f.user)
	if err != nil || len(rows) != 6 {
		t.Fatalf("list: %d rows, %v", len(rows), err)
	}
	if r := rows[0]; r.Name == nil || *r.Name != name || !r.LastUsedAt.Equal(f.at) || !r.PairedAt.Before(rows[1].PairedAt) {
		t.Errorf("first row = %+v, want the reused phone with its name and pairing time", r)
	}

	sixth := f.pair(t, f.user, kitchen)
	f.wantPhones(t, "after a sixth phone", f.user, kitchen, sixth, p[0], p[4], p[3], p[2])
	f.wantPhones(t, "the other speaker", f.user, patio, elsewhere)

	if err := f.use(t, f.user, kitchen, theirs, &name); !errors.Is(err, store.ErrPhoneOfAnotherUser) {
		t.Errorf("another user's phone: %v, want ErrPhoneOfAnotherUser", err)
	}
	f.wantPhones(t, "after the refusal", f.user, kitchen, sixth, p[0], p[4], p[3], p[2])
	f.wantPhones(t, "the other user", other, kitchen, theirs)

	// A clock set back never makes the phone being written the one to drop.
	f.at = f.at.Add(-24 * time.Hour)
	late := f.pair(t, f.user, kitchen)
	f.wantPhones(t, "after a clock step", f.user, kitchen, sixth, p[0], p[4], p[3], late)

	known, err := f.q.KnownNodePhoneIDs(t.Context(), kitchen)
	if err != nil || !slices.Equal(known, []pgtype.UUID{sixth, p[0], theirs, p[4], p[3], late}) {
		t.Errorf("known = %v %v", known, err)
	}
}

// Verifies: FR-AUDIO-024 (at most 100 phones per speaker, the one used
// longest ago goes, whoever paired it)
func TestSpeakerPhoneLimit(t *testing.T) {
	f := newPhoneFixture(t, 1)
	oldest := f.newUser(t, "oldest")
	first, second := f.pair(t, oldest, f.speakers[0]), f.pair(t, oldest, f.speakers[0])
	if _, err := f.pool.Exec(t.Context(), `
		INSERT INTO remembered_phones (id, user_id, speaker_id, node_phone_id, paired_at, last_used_at)
		SELECT uuidv7(), $1, $2, uuidv7(), $3, $3 FROM generate_series(1, $4)`,
		f.newUser(t, "many"), f.speakers[0], f.at.Add(time.Minute), store.MaxPhonesPerSpeaker-2); err != nil {
		t.Fatal(err)
	}
	f.at = f.at.Add(time.Hour)
	added := f.pair(t, f.user, f.speakers[0])
	known, err := f.q.KnownNodePhoneIDs(t.Context(), f.speakers[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(known) != store.MaxPhonesPerSpeaker || known[0] != added || !slices.Contains(known, second) || slices.Contains(known, first) {
		t.Errorf("%d phones, newest kept %v, oldest gone %v", len(known), known[0] == added, !slices.Contains(known, first))
	}
}

// Verifies: FR-AUDIO-024 (a room start finds the speaker of the user's last
// used phone, ADR 0143 point 8)
func TestSpeakerOfLastUsedPhone(t *testing.T) {
	f := newPhoneFixture(t, 4)
	other := f.newUser(t, "other")
	f.pair(t, f.user, f.speakers[2])
	f.pair(t, f.user, f.speakers[1])
	f.pair(t, f.user, f.speakers[3])
	f.pair(t, other, f.speakers[0])
	for _, tc := range []struct {
		name  string
		among []pgtype.UUID
		want  pgtype.UUID
	}{
		{"latest of two", f.speakers[:3], f.speakers[1]},
		{"only one listed", []pgtype.UUID{f.speakers[0], f.speakers[2]}, f.speakers[2]},
		{"another user's only", f.speakers[:1], pgtype.UUID{}},
		{"no speakers", nil, pgtype.UUID{}},
	} {
		got, err := f.q.SpeakerOfLastUsedPhone(t.Context(), db.SpeakerOfLastUsedPhoneParams{UserID: f.user, SpeakerIds: tc.among})
		if got != tc.want || (err != nil) != !tc.want.Valid || (err != nil && !errors.Is(err, pgx.ErrNoRows)) {
			t.Errorf("%s: %v %v, want %v", tc.name, got, err, tc.want)
		}
	}
}

// Verifies: FR-AUDIO-024 (the phones of a deleted user and of a removed
// speaker are forgotten)
func TestPhonesGoWithUserAndSpeaker(t *testing.T) {
	f := newPhoneFixture(t, 2)
	other := f.newUser(t, "other")
	f.pair(t, other, f.speakers[0])
	f.pair(t, f.user, f.speakers[1])
	kept := f.pair(t, f.user, f.speakers[0])
	if _, err := f.pool.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `DELETE FROM speakers WHERE id = $1`, f.speakers[1]); err != nil {
		t.Fatal(err)
	}
	var phones []pgtype.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT array_agg(node_phone_id) FROM remembered_phones`).Scan(&phones); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(phones, []pgtype.UUID{kept}) {
		t.Errorf("phones left = %v, want %v", phones, kept)
	}
}

// Verifies: FR-AUDIO-024 (a user who is gone or being deleted gets no phone,
// and the event does not wait for the deletion)
func TestRememberPhoneOfDepartingUser(t *testing.T) {
	f := newPhoneFixture(t, 1)
	leaving := f.newUser(t, "leaving")
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), "SELECT id FROM users WHERE id = $1 FOR UPDATE", leaving); err != nil {
		t.Fatal(err)
	}
	if err := f.use(t, leaving, f.speakers[0], newID(t), nil); !errors.Is(err, store.ErrPhoneOwnerGone) {
		t.Errorf("while the user is being deleted: %v, want ErrPhoneOwnerGone", err)
	}
	if err := f.use(t, newID(t), f.speakers[0], newID(t), nil); !errors.Is(err, store.ErrPhoneOwnerGone) {
		t.Errorf("unknown user: %v, want ErrPhoneOwnerGone", err)
	}
	f.wantPhones(t, "nothing stored", leaving, f.speakers[0])
}

// Verifies: FR-AUDIO-024 (without a comparison a remembered phone is used
// again and an unknown one is not stored)
func TestRememberPhoneWithoutComparison(t *testing.T) {
	f := newPhoneFixture(t, 1)
	speaker := f.speakers[0]
	owner, other := f.newUser(t, "owner"), f.newUser(t, "visitor")
	first := f.pair(t, owner, speaker)
	second := f.pair(t, owner, speaker)
	again := func(user, phone pgtype.UUID) error {
		f.at = f.at.Add(time.Minute)
		return store.RememberPhone(t.Context(), f.q, store.PhoneUse{UserID: user, SpeakerID: speaker, NodePhoneID: phone, At: f.at})
	}
	if err := again(owner, first); err != nil {
		t.Fatal(err)
	}
	f.wantPhones(t, "used again", owner, speaker, first, second)
	for what, err := range map[string]error{"unknown phone": again(owner, newID(t)), "another user's phone": again(other, first)} {
		if !errors.Is(err, store.ErrPhoneForgotten) {
			t.Errorf("%s: %v, want ErrPhoneForgotten", what, err)
		}
	}
	f.wantPhones(t, "unchanged", owner, speaker, first, second)
	f.wantPhones(t, "nothing for the visitor", other, speaker)
}
