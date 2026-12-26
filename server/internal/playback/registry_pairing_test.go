package playback

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Verifies: FR-AUDIO-002 (D-194: ended attempts are remembered, so an
// answer to one is told from an attempt never reported; an accepted attempt
// stays until the source connects)
func TestRegistryPairingEndedAttempts(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	attempt := func(d time.Duration) PairingAttempt {
		return PairingAttempt{AttemptID: uuid.New(), ComparisonCode: "123456", ExpiresAt: now.Add(d)}
	}
	tests := []struct {
		name  string
		setup func(r *Registry, s uuid.UUID) (ended, never uuid.UUID)
		want  bool // the attempt is ended
	}{
		{"replaced", func(r *Registry, s uuid.UUID) (uuid.UUID, uuid.UUID) {
			a, b := attempt(time.Minute), attempt(time.Minute)
			r.SetPairing(s, a)
			r.SetPairing(s, b)
			return a.AttemptID, b.AttemptID
		}, true},
		{"expired", func(r *Registry, s uuid.UUID) (uuid.UUID, uuid.UUID) {
			a := attempt(-time.Second)
			r.SetPairing(s, a)
			r.Pairing(s, now)
			return a.AttemptID, uuid.New()
		}, true},
		{"cleared", func(r *Registry, s uuid.UUID) (uuid.UUID, uuid.UUID) {
			a := attempt(time.Minute)
			r.SetPairing(s, a)
			r.ClearPairing(s, a.AttemptID)
			return a.AttemptID, uuid.New()
		}, true},
		{"current is not ended", func(r *Registry, s uuid.UUID) (uuid.UUID, uuid.UUID) {
			a := attempt(time.Minute)
			r.SetPairing(s, a)
			return a.AttemptID, uuid.New()
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRegistry(0)
			s := uuid.New()
			id, never := tt.setup(r, s)
			if got := r.AttemptEnded(s, id); got != tt.want {
				t.Errorf("AttemptEnded = %v, want %v", got, tt.want)
			}
			if r.AttemptEnded(s, never) {
				t.Error("an attempt never reported is ended")
			}
		})
	}
}

// Verifies: FR-AUDIO-002 (the remembered ended attempts are bounded)
func TestRegistryEndedAttemptsBounded(t *testing.T) {
	r := NewRegistry(0)
	s := uuid.New()
	var first uuid.UUID
	for i := range maxEndedAttempts + 5 {
		a := PairingAttempt{AttemptID: uuid.New(), ExpiresAt: time.Now().Add(time.Hour)}
		if i == 0 {
			first = a.AttemptID
		}
		r.SetPairing(s, a)
	}
	if r.AttemptEnded(s, first) {
		t.Error("the oldest ended attempt is still remembered beyond the bound")
	}
	if got := len(r.sessions[s].ended); got != maxEndedAttempts {
		t.Errorf("remembered = %d, want %d", got, maxEndedAttempts)
	}
}
