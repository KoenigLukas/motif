package playback

import (
	"errors"
	"net/http"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/nodes"
)

// Verifies: NFR-PLAY-001 (only a reachable node's explicit cleanup refusal
// keeps its reservation; unreachable or other failures release it, D-048)
func TestStopRefused(t *testing.T) {
	nodeErr := func(status int) error {
		return &nodes.CallError{Kind: nodes.FailNodeError, Status: status, Code: "cleanup_failed"}
	}
	tests := []struct {
		name string
		r    Result
		want bool
	}{
		{name: "confirmed", r: Result{Outcome: Done}, want: false},
		{name: "documented 500", r: Result{Outcome: Refused, Err: nodeErr(http.StatusInternalServerError)}, want: true},
		{name: "documented 403", r: Result{Outcome: Refused, Err: nodeErr(http.StatusForbidden)}, want: false},
		{name: "500 with an unknown outcome", r: Result{Outcome: Unknown, Err: nodeErr(http.StatusInternalServerError)}, want: false},
		{name: "unreachable", r: Result{Outcome: Unknown, Err: &nodes.CallError{Kind: nodes.FailUnreachable}}, want: false},
		{name: "timeout", r: Result{Outcome: Unknown, Err: &nodes.CallError{Kind: nodes.FailTimeout}}, want: false},
		{name: "plain error", r: Result{Outcome: Refused, Err: errors.New("x")}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StopRefused(tt.r); got != tt.want {
				t.Errorf("StopRefused = %v, want %v", got, tt.want)
			}
		})
	}
}
