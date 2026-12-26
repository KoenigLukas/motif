package playback

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Verifies: FR-PLAY-012 and ADR 0078 point 4 (a local_session_cleared is
// stale only when detected before the rejoin's latest prepare with a grant
// since it; a grant alone, such as a renewal answered while the node
// cleared, never makes it stale; review D-2)
func TestRegistryStaleClear(t *testing.T) {
	t0 := time.Unix(1000, 0)
	session, deck := uuid.New(), uuid.New()
	at := func(d time.Duration) *time.Time { v := t0.Add(d); return &v }
	tests := []struct {
		name     string
		prepared *time.Time
		granted  *time.Time
		detected time.Time
		want     bool
	}{
		{name: "no re-prepare, grant after the clear", granted: at(2 * time.Second), detected: t0, want: false},
		{name: "re-prepared after the clear, granted since", prepared: at(time.Second), granted: at(2 * time.Second), detected: t0, want: true},
		{name: "re-prepared after the clear, no grant since", prepared: at(time.Second), granted: at(0), detected: t0.Add(-time.Second), want: false},
		{name: "cleared after the re-prepare", prepared: at(0), granted: at(time.Second), detected: t0.Add(2 * time.Second), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRegistry(0)
			if tt.prepared != nil {
				r.SetPrepared(session, deck, *tt.prepared)
			}
			if tt.granted != nil {
				r.SetGranted(session, deck, 1, *tt.granted)
			}
			if got := r.StaleClear(session, deck, tt.detected); got != tt.want {
				t.Errorf("StaleClear = %v, want %v", got, tt.want)
			}
		})
	}
	if r := NewRegistry(0); r.StaleClear(session, deck, t0) || r.Len() != 0 {
		t.Error("StaleClear without state is stale or created state")
	}
	r := NewRegistry(0)
	r.SetPrepared(session, deck, t0)
	if got, ok := r.PreparedAt(session, deck); !ok || !got.Equal(t0) {
		t.Errorf("PreparedAt = %v, %v", got, ok)
	}
}

// Verifies: D-067 (a repeated session event is recognized as a duplicate)
func TestRegistryAcceptEventDedupesWithinBound(t *testing.T) {
	r := NewRegistry(3)
	s, other := uuid.New(), uuid.New()
	e := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	tests := []struct {
		name    string
		session uuid.UUID
		event   uuid.UUID
		want    bool
	}{
		{"first", s, e[0], true},
		{"repeat", s, e[0], false},
		{"same event in another session", other, e[0], true},
		{"second", s, e[1], true},
		{"third", s, e[2], true},
		{"repeat within bound", s, e[1], false},
		{"fourth drops the oldest", s, e[3], true},
		{"oldest counts as new again", s, e[0], true},
		{"newest still known", s, e[3], false},
	}
	for _, tc := range tests {
		if got := r.AcceptEvent(tc.session, tc.event); got != tc.want {
			t.Errorf("%s: AcceptEvent = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Verifies: FR-AUDIO-002 (one current pairing attempt per session, shown
// until it expires)
func TestRegistryPairing(t *testing.T) {
	r := NewRegistry(0)
	s := uuid.New()
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	if _, ok := r.Pairing(s, now); ok {
		t.Error("Pairing of an unknown session found an attempt")
	}
	first := PairingAttempt{AttemptID: uuid.New(), ComparisonCode: "123456", ExpiresAt: now.Add(time.Minute), StarterUserID: uuid.New()}
	r.SetPairing(s, first)
	if got, ok := r.Pairing(s, now); !ok || got != first {
		t.Errorf("Pairing = %+v, %v, want the attempt", got, ok)
	}
	second := first
	second.AttemptID, second.ComparisonCode = uuid.New(), "654321"
	r.SetPairing(s, second)
	if r.ClearPairing(s, first.AttemptID) {
		t.Error("ClearPairing of a replaced attempt succeeded")
	}
	if got, _ := r.Pairing(s, now); got != second {
		t.Errorf("Pairing = %+v, want the newer attempt", got)
	}
	if !r.ClearPairing(s, second.AttemptID) {
		t.Error("ClearPairing of the current attempt failed")
	}
	if _, ok := r.Pairing(s, now); ok {
		t.Error("Pairing found a cleared attempt")
	}
	r.SetPairing(s, first)
	if _, ok := r.Pairing(s, first.ExpiresAt); ok {
		t.Error("Pairing found an attempt at its expiry")
	}
	if r.ClearPairing(s, first.AttemptID) {
		t.Error("an expired attempt was still held")
	}
}

// The registry is used from many handler goroutines at once; run with -race.
func TestRegistryConcurrentUse(t *testing.T) {
	r := NewRegistry(0) // large enough that the shared event is never dropped
	sessions := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	event := uuid.New()
	var wg sync.WaitGroup
	accepted := make(chan uuid.UUID, 64)
	for i := range 32 {
		wg.Go(func() {
			s := sessions[i%len(sessions)]
			r.SetSkipped(s, []uuid.UUID{uuid.New()})
			_ = r.Skipped(s)
			if r.AcceptEvent(s, event) {
				accepted <- s
			}
			r.AcceptEvent(s, uuid.New())
			a := PairingAttempt{AttemptID: uuid.New(), ExpiresAt: time.Now().Add(time.Minute)}
			r.SetPairing(s, a)
			r.Pairing(s, time.Now())
			r.ClearPairing(s, a.AttemptID)
		})
	}
	wg.Wait()
	close(accepted)
	var got []uuid.UUID
	for s := range accepted {
		got = append(got, s)
	}
	// The same event is accepted exactly once per session.
	slices.SortFunc(got, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	want := slices.Clone(sessions)
	slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if !slices.Equal(got, want) {
		t.Errorf("sessions that accepted the shared event = %v, want each once: %v", got, want)
	}
	for _, s := range sessions {
		r.Forget(s)
	}
	if r.Len() != 0 {
		t.Errorf("Len = %d after forgetting every session", r.Len())
	}
}
