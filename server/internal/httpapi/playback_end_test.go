package httpapi

import (
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Verifies: FR-PLAY-002, D-207 (a passed source deadline ends the session
// with the reason of its source status at that moment), FR-AUDIO-004 (only
// Spotify's pause has one)
func TestDeadlineReason(t *testing.T) {
	tests := []struct {
		source appapi.SourceKind
		status appapi.PlaybackSessionSourceStatus
		want   appapi.PlaybackSessionEndReason
	}{
		{appapi.SourceKindBluetooth, appapi.PlaybackSessionSourceStatusWaiting, appapi.PlaybackSessionEndReasonWaitExpired},
		{appapi.SourceKindBluetooth, appapi.PlaybackSessionSourceStatusReconnectWait, appapi.PlaybackSessionEndReasonSourceLost},
		{appapi.SourceKindBluetooth, appapi.PlaybackSessionSourceStatusSourceError, appapi.PlaybackSessionEndReasonSourceError},
		{appapi.SourceKindBluetooth, appapi.PlaybackSessionSourceStatusConnected, appapi.PlaybackSessionEndReasonSourceError},
		{appapi.SourceKindBluetooth, appapi.PlaybackSessionSourceStatusPaused, appapi.PlaybackSessionEndReasonSourceError},
		{appapi.SourceKindSpotify, appapi.PlaybackSessionSourceStatusPaused, appapi.PlaybackSessionEndReasonWaitExpired},
		{appapi.SourceKindSpotify, appapi.PlaybackSessionSourceStatusSourceError, appapi.PlaybackSessionEndReasonSourceError},
	}
	for _, tt := range tests {
		t.Run(string(tt.source+" ")+string(tt.status), func(t *testing.T) {
			got := endReasonArg(deadlineCause, db.PlaybackSession{Source: string(tt.source), SourceStatus: string(tt.status)})
			if got == nil || *got != string(tt.want) {
				t.Errorf("reason = %v, want %s", got, tt.want)
			}
		})
	}
	if got := endReasonArg(nil, db.PlaybackSession{}); got != nil {
		t.Errorf("no cause writes %q, want none", *got)
	}
}
