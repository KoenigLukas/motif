package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/playback"
)

// Verifies: IR-PLAY-002 (the node's code is relayed; a speaker_busy, which
// the coordinator also answers before the prepare, never hides another
// member's media_client_version_mismatch or output_unknown, FEAT-053)
func TestNodeFailures(t *testing.T) {
	timeout := func() error { return &nodes.CallError{Kind: nodes.FailTimeout} }
	nodeErr := func(code string) error { return &nodes.CallError{Kind: nodes.FailNodeError, Code: code} }
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	tests := []struct {
		name         string
		failed       []playback.Result
		allTimeouts  bool
		code         string
		wantSpeakers []uuid.UUID
	}{
		{"none", nil, true, "", nil},
		{"all timeouts", []playback.Result{{SpeakerID: a, Err: timeout()}, {SpeakerID: b, Err: timeout()}}, true, "", []uuid.UUID{a, b}},
		{"first node code wins", []playback.Result{{SpeakerID: a, Err: timeout()}, {SpeakerID: b, Err: nodeErr("output_unknown")}, {SpeakerID: c, Err: nodeErr("other")}}, false, "output_unknown", []uuid.UUID{a, b, c}},
		{"busy yields to a later fault", []playback.Result{{SpeakerID: a, Err: nodeErr("speaker_busy")}, {SpeakerID: b, Err: nodeErr("media_client_version_mismatch")}}, false, "media_client_version_mismatch", []uuid.UUID{a, b}},
		{"busy alone", []playback.Result{{SpeakerID: a, Err: timeout()}, {SpeakerID: b, Err: nodeErr("speaker_busy")}, {SpeakerID: c, Err: nodeErr("speaker_busy")}}, false, "speaker_busy", []uuid.UUID{a, b, c}},
		{"call without a node", []playback.Result{{SpeakerID: b, Err: errors.New("no address")}}, false, "", []uuid.UUID{b}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &appServer{log: slog.New(slog.DiscardHandler)}
			var speakers []pgtype.UUID
			all, code := s.nodeFailures(context.Background(), "startPlayback", tc.failed, &speakers)
			if all != tc.allTimeouts || code != tc.code {
				t.Fatalf("nodeFailures = (%v, %q), want (%v, %q)", all, code, tc.allTimeouts, tc.code)
			}
			if len(speakers) != len(tc.wantSpeakers) {
				t.Fatalf("speakers = %v, want %v", speakers, tc.wantSpeakers)
			}
			for i, want := range tc.wantSpeakers {
				if !speakers[i].Valid || speakers[i].Bytes != want {
					t.Fatalf("speakers[%d] = %v, want %v", i, speakers[i], want)
				}
			}
		})
	}
}
