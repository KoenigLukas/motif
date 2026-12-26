package httpapi

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// fakeRemoval is a removal's pass: it finds sessions in its way the first
// blocked passes, then answers.
type fakeRemoval struct {
	blocked int
	stops   []*appapi.StopResult // the stopped value of each pass
}

func (f *fakeRemoval) once(stopped *appapi.StopResult) (appapi.DeleteRoomResponseObject, []pgtype.UUID, bool) {
	f.stops = append(f.stops, stopped)
	if len(f.stops) <= f.blocked {
		return nil, []pgtype.UUID{{Bytes: [16]byte{1}, Valid: true}}, false
	}
	return jsonOK{body: appapi.RemovalResult{StoppedSession: stopped}}, nil, true
}

// The removal loop of DeleteRoom, DeleteSpeakerGroup and RemoveSpeaker
// (FR-PLAY-003): an answer on the first pass ends it; a pass blocked by a
// session ends the session and runs again with its stop result; a refused
// cleanup answers the refusal; after removalAttempts blocked passes it
// gives up.
func TestRetryRemoval(t *testing.T) {
	stop := &appapi.StopResult{}
	refused := speakersError{code: errcode.NodeRefused, msg: "refused"}
	giveUp := apiError{code: errcode.InternalError, msg: "gave up"}
	tests := []struct {
		name      string
		blocked   int
		refuse    bool
		wantPass  int
		wantEnds  int
		wantGive  bool
		wantStops []*appapi.StopResult
	}{
		{"first pass", 0, false, 1, 0, false, []*appapi.StopResult{nil}},
		{"after a stop", 1, false, 2, 1, false, []*appapi.StopResult{nil, stop}},
		{"refused cleanup", 1, true, 1, 1, false, []*appapi.StopResult{nil}},
		{"gives up", removalAttempts, false, removalAttempts, removalAttempts - 1, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRemoval{blocked: tt.blocked}
			ends := 0
			got := retryRemoval(f.once, func(sessions []pgtype.UUID) (*appapi.StopResult, removalAnswer) {
				ends++
				if len(sessions) != 1 {
					t.Fatalf("end got %d sessions, want 1", len(sessions))
				}
				if tt.refuse {
					return nil, refused
				}
				return stop, nil
			}, func() removalAnswer { return giveUp })
			if len(f.stops) != tt.wantPass || ends != tt.wantEnds {
				t.Fatalf("passes %d, ends %d; want %d, %d", len(f.stops), ends, tt.wantPass, tt.wantEnds)
			}
			switch {
			case tt.wantGive:
				if a, ok := got.(apiError); !ok || a.msg != giveUp.msg {
					t.Fatalf("answer %#v, want the give-up answer", got)
				}
			case tt.refuse:
				if a, ok := got.(speakersError); !ok || a.code != errcode.NodeRefused {
					t.Fatalf("answer %#v, want the refusal", got)
				}
			default:
				ok, isOK := got.(jsonOK)
				if !isOK || ok.body.(appapi.RemovalResult).StoppedSession != tt.wantStops[len(tt.wantStops)-1] {
					t.Fatalf("answer %#v, want the pass's answer with the last stop", got)
				}
				for i, want := range tt.wantStops {
					if f.stops[i] != want {
						t.Fatalf("pass %d got stopped %v, want %v", i+1, f.stops[i], want)
					}
				}
			}
		})
	}
}
