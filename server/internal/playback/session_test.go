package playback

import (
	"errors"
	"maps"
	"testing"

	"github.com/google/uuid"
)

// Verifies: IR-AUDIO-002, FR-PLAY-013 (a joining speaker gets a media client
// ID no other member has, one that left loses its own, and a failed random
// source changes nothing)
func TestSessionTransportMembers(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	noEntropy := errors.New("no entropy")
	source := func(ids ...string) func() (string, error) {
		return func() (string, error) {
			if len(ids) == 0 {
				return "", noEntropy
			}
			id := ids[0]
			ids = ids[1:]
			return id, nil
		}
	}
	tr := SessionTransport{Engine: "snapcast"}
	want := func(what string, w map[string]string) {
		t.Helper()
		if !maps.Equal(tr.MediaClientIDs, w) || tr.Engine != "snapcast" {
			t.Errorf("%s: transport = %+v, want IDs %v", what, tr, w)
		}
	}

	tr.DropMembers(a)
	if err := tr.AddMembers(source("1", "1", "2"), a, b); err != nil {
		t.Fatal(err)
	}
	want("two members, one ID repeated", map[string]string{a.String(): "1", b.String(): "2"})
	if err := tr.AddMembers(source("3"), c, a); !errors.Is(err, noEntropy) {
		t.Errorf("error = %v, want %v", err, noEntropy)
	}
	want("a failed addition", map[string]string{a.String(): "1", b.String(): "2"})
	if err := tr.AddMembers(source("2", "1", "4", "5"), c, a); err != nil {
		t.Fatal(err)
	}
	want("a new member and one that joins again", map[string]string{a.String(): "5", b.String(): "2", c.String(): "4"})
	tr.DropMembers(a, c, uuid.New())
	want("two left", map[string]string{b.String(): "2"})
}
