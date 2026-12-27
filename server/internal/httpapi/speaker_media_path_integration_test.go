//go:build integration

package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/audio"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// Verifies: NFR-AUDIO-002 (an administrator tests an offline speaker through
// the real node call; a stage's failure is a 200 result), NFR-PERM-001,
// NFR-AUDIO-003 (the node's refusal of the server key is told apart)
func TestSpeakerMediaPathWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newOutputsFixture(t) // Deck is offline: no heartbeat yet
	media := newFakeMedia()
	media.testStatus = func(string) (audio.TestStatus, error) {
		return audio.TestStatus{Version: "0.31.0", Connected: true}, nil
	}
	f.app.media, f.app.audio = media, config.Audio{MediaHost: "media.test", MediaPort: 1704}
	path := func(id string) string { return "/speakers/" + id + "/media-path-test" }
	deck := f.deck.String()
	check := func(what string, want [4]string) {
		t.Helper()
		resp := f.send("POST", path(deck), "", f.admin)
		checkAnswer(t, resp, 200, "")
		var r struct{ ControlChannel, MediaPort, MediaClient, EngineVersions string }
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			t.Fatal(err)
		}
		if got := [4]string{r.ControlChannel, r.MediaPort, r.MediaClient, r.EngineVersions}; got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}

	check("software before the test", [4]string{"reachable", "not_tested", "not_tested", "unknown"})
	f.node.mu.Lock()
	f.node.mediaPath = func(w http.ResponseWriter, r *http.Request) {
		var req nodeapi.MediaPathTestRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Host != "media.test" || req.Port != 1704 {
			t.Errorf("request %+v, %v", req, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"mediaPort":"reachable","mediaClientVersion":"0.31.0","streamReceived":true}`)
	}
	f.node.mu.Unlock()
	check("everything works", [4]string{"reachable", "reachable", "connected", "match"})

	f.node.mu.Lock()
	f.node.control = "sha256:another"
	f.node.mu.Unlock()
	check("server key refused", [4]string{"authentication_failed", "not_tested", "not_tested", "unknown"})
	f.node.srv.Close()
	check("node gone", [4]string{"unreachable", "not_tested", "not_tested", "unknown"})

	pending := f.rdb.speaker("Porch", "pending", pgtype.UUID{})
	for _, id := range []string{pending.String(), uuid.NewString()} {
		checkAnswer(t, f.send("POST", path(id), "", f.admin), 404, errcode.NotFound)
	}
	checkAnswer(t, f.send("POST", path(deck), "", f.cara), 403, errcode.Forbidden) // Manage is not enough
	resp := do(t, f.loose, "POST", f.srv.URL+"/api/v1"+path(deck), "", stateChanging(""))
	checkAnswer(t, resp, 401, errcode.Unauthenticated)
}
