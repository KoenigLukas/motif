package nodeserver

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// logsHarness starts a paired node whose readNodeLogs serves sink, filled
// with n lines through the agent's logger.
func logsHarness(t *testing.T, n int) (*harness, *logging.Sink) {
	t.Helper()
	sink := logging.NewSink()
	log, err := logging.NewWithSink(io.Discard, "debug", "agent", sink)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		log.Info("line", "i", i)
	}
	h := startWith(t, pairedStatus(), func(o *Options) { o.Logs = sink })
	return h, sink
}

func readLogs(t *testing.T, raw []byte) nodeapi.ReadNodeLogs200JSONResponse {
	t.Helper()
	var out nodeapi.ReadNodeLogs200JSONResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("body %s is not a readNodeLogs answer: %v", raw, err)
	}
	return out
}

// Verifies: FR-SEC-003, FR-OPS-013 (readNodeLogs): the pinned controller
// reads the newest lines, newest last, 200 by default, up to limit.
func TestReadNodeLogs(t *testing.T) {
	h, _ := logsHarness(t, 300)
	code, raw := h.ctl(t, http.MethodGet, "/logs", "")
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	out := readLogs(t, raw)
	if out.SpeakerId.String() != testSpeakerID || len(out.Lines) != 200 {
		t.Fatalf("speaker %s, %d lines", out.SpeakerId, len(out.Lines))
	}
	if out.Lines[0].Text != "line component=agent i=100" || out.Lines[199].Text != "line component=agent i=299" {
		t.Errorf("first %q last %q", out.Lines[0].Text, out.Lines[199].Text)
	}
	if out.Lines[0].Level != "info" || out.Lines[0].LoggedAt.IsZero() {
		t.Errorf("line %+v", out.Lines[0])
	}
	for _, tc := range []struct{ limit, want int }{{1, 1}, {1000, 300}, {5, 5}} {
		code, raw := h.ctl(t, http.MethodGet, "/logs?limit="+strconv.Itoa(tc.limit), "")
		if code != http.StatusOK {
			t.Fatalf("limit %d: %d %s", tc.limit, code, raw)
		}
		out := readLogs(t, raw)
		if len(out.Lines) != tc.want || out.Lines[len(out.Lines)-1].Text != "line component=agent i=299" {
			t.Errorf("limit %d: %d lines", tc.limit, len(out.Lines))
		}
	}
}

// Verifies: NFR-OPS-002: the served lines hold no credential or pairing
// code, logged the way the agent logs its state and codes.
func TestReadNodeLogsHoldsNoSecrets(t *testing.T) {
	const planted = "cred-SECRET-77aa"
	const code = "482913"
	sink := logging.NewSink()
	log, err := logging.NewWithSink(io.Discard, "debug", "agent", sink)
	if err != nil {
		t.Fatal(err)
	}
	lc := log.With("component", "lifecycle")
	lc.Info("state", "state", state.State{SpeakerID: testSpeakerID, Credential: planted, Paired: true})
	lc.Info("code", "code", controlclient.Code{Code: code})
	lc.Info("credential", "credential", controlclient.Credential{Value: planted})
	h := startWith(t, pairedStatus(), func(o *Options) { o.Logs = sink })
	status, raw := h.ctl(t, http.MethodGet, "/logs", "")
	if status != http.StatusOK || len(readLogs(t, raw).Lines) != 3 {
		t.Fatalf("%d %s", status, raw)
	}
	if bytes.Contains(raw, []byte(planted)) || bytes.Contains(raw, []byte(code)) {
		t.Errorf("answer %s contains a secret", raw)
	}
}
