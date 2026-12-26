package httpapi

import (
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-PLAY-002, D-207 (a passed source deadline ends the session
// with the reason of its source status at that moment)
func TestDeadlineReason(t *testing.T) {
	tests := []struct {
		status appapi.PlaybackSessionSourceStatus
		want   appapi.PlaybackSessionEndReason
	}{
		{appapi.PlaybackSessionSourceStatusWaiting, appapi.PlaybackSessionEndReasonWaitExpired},
		{appapi.PlaybackSessionSourceStatusReconnectWait, appapi.PlaybackSessionEndReasonSourceLost},
		{appapi.PlaybackSessionSourceStatusSourceError, appapi.PlaybackSessionEndReasonSourceError},
		{appapi.PlaybackSessionSourceStatusConnected, appapi.PlaybackSessionEndReasonSourceError},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			got := endReasonArg(deadlineCause, db.PlaybackSession{SourceStatus: string(tt.status)})
			if got == nil || *got != string(tt.want) {
				t.Errorf("reason = %v, want %s", got, tt.want)
			}
		})
	}
	if got := endReasonArg(nil, db.PlaybackSession{}); got != nil {
		t.Errorf("no cause writes %q, want none", *got)
	}
}
