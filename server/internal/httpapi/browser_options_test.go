package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/playback"
)

// noDeadlines is a playback.DeadlineStore with no session due.
type noDeadlines struct{}

func (noDeadlines) DueSessions(context.Context, time.Time) ([]uuid.UUID, error) { return nil, nil }
func (noDeadlines) NextDeadline(context.Context) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

// TestNewBrowserRefusesHalfDeadlineJob: the deadline job and its store come
// together; one without the other would leave the job unbound, and no
// session would end at its source deadline, so NewBrowser refuses it.
// Verifies: FR-AUDIO-016
func TestNewBrowserRefusesHalfDeadlineJob(t *testing.T) {
	tests := []struct {
		name    string
		opts    BrowserOptions
		refused bool
	}{
		{name: "neither", opts: BrowserOptions{}},
		{name: "both", opts: BrowserOptions{Deadlines: playback.NewDeadlines(), DeadlineStore: noDeadlines{}}},
		{name: "job only", opts: BrowserOptions{Deadlines: playback.NewDeadlines()}, refused: true},
		{name: "store only", opts: BrowserOptions{DeadlineStore: noDeadlines{}}, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.opts.checkDeadlines(); (err != nil) != tt.refused || (err != nil && !errors.Is(err, errHalfDeadlines)) {
				t.Fatalf("checkDeadlines() = %v, want refused %v", err, tt.refused)
			}
			var got any
			func() {
				defer func() { got = recover() }()
				NewBrowser(tt.opts)
			}()
			if (got != nil) != tt.refused {
				t.Fatalf("NewBrowser panic = %v, want refused %v", got, tt.refused)
			}
		})
	}
}
