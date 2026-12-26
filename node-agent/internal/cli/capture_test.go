package cli

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contracttest"
	"github.com/KoenigLukas/motif/node-agent/internal/controlclient"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// apiServer is a Client API stand-in on its own control key; the returned
// state points at it with that key pinned and the node paired. Every request
// is checked against client-api.yaml (CON-SYS-001).
func apiServer(t *testing.T, h http.HandlerFunc) (*authority, func() string) {
	t.Helper()
	key, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(contracttest.LoadContract(t, "client-api.yaml").CheckRequests(t, h))
	cert := key.TLSCertificate()
	ts.TLS = &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert, Certificates: []tls.Certificate{cert}}, nil
		},
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	node, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	st := state.State{ServerURL: ts.URL, ServerFingerprint: key.Fingerprint(), Paired: true, Credential: "cred"}
	get := func() state.State { return st }
	return &authority{id: node, state: get}, credential(get)
}

func testBinding(t *testing.T) common.SessionBinding {
	t.Helper()
	var s, r common.Id
	if err := s.UnmarshalText([]byte("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0001")); err != nil {
		t.Fatal(err)
	}
	if err := r.UnmarshalText([]byte("0193a5f2-7c1e-7b2a-9f00-3c4d5e6f0002")); err != nil {
		t.Fatal(err)
	}
	return common.SessionBinding{SessionId: s, RuntimeId: r, Incarnation: 2}
}

// Verifies: FR-AUDIO-002, FR-AUDIO-016, FR-PLAY-007, IR-PLAY-003: the agent's Client API
// side reports the capture events through reportSessionEvent with their
// payloads and the session sender's eventId.
func TestReportCaptureEvent(t *testing.T) {
	var mu sync.Mutex
	var bodies []clientapi.SessionEvent
	a, cred := apiServer(t, func(w http.ResponseWriter, r *http.Request) {
		var ev clientapi.SessionEvent
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if r.URL.Path != "/client/v1/session-events" || r.Header.Get("Authorization") != "Bearer cred" || dec.Decode(&ev) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		bodies = append(bodies, ev)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	var rep session.CaptureEventReporter = a
	b := testBinding(t)
	attempt := b.RuntimeId
	evID := b.SessionId
	events := []session.CaptureEvent{
		{SessionEvent: controlclient.SessionEvent{EventID: evID, Type: session.EventSourceConnected}},
		{SessionEvent: controlclient.SessionEvent{EventID: evID, Type: session.EventBluetoothPairingRequested},
			Pairing: &session.PairingRequest{AttemptID: attempt, ComparisonCode: "123456"}},
		{SessionEvent: controlclient.SessionEvent{EventID: evID, Type: session.EventBluetoothPairingEnded},
			Outcome: &session.PairingOutcome{AttemptID: attempt, Outcome: "expired"}},
		{SessionEvent: controlclient.SessionEvent{EventID: evID, Type: session.EventBluetoothTrackChanged,
			Track: &controlclient.Track{Title: "Glass Harbour", Artist: "Mock Duo"}}},
	}
	for _, ev := range events {
		if err := rep.ReportCaptureEvent(t.Context(), cred(), b, ev); err != nil {
			t.Fatalf("%s: %v", ev.Type, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != len(events) {
		t.Fatalf("%d events", len(bodies))
	}
	if bodies[0].Type != clientapi.SourceConnected || bodies[0].EventId != evID || bodies[0].Session != b || bodies[0].Pairing != nil {
		t.Errorf("source_connected %+v", bodies[0])
	}
	if p := bodies[1].Pairing; p == nil || p.AttemptId != attempt || p.ComparisonCode != "123456" {
		t.Errorf("pairing %+v", bodies[1])
	}
	if o := bodies[2].PairingOutcome; o == nil || o.AttemptId != attempt || o.Outcome != clientapi.Expired {
		t.Errorf("outcome %+v", bodies[2])
	}
	if s := bodies[3].Track; s == nil || s.Title == nil || *s.Title != "Glass Harbour" || s.Artist == nil || *s.Artist != "Mock Duo" {
		t.Errorf("track %+v", bodies[3])
	}
}

var f44 = bluetooth.Format{Rate: 44100, Channels: 2, SampleFormat: "s16le"}

// Verifies: FR-AUDIO-001, NFR-AUDIO-006: the capture sink uploads the PCM
// for the session's binding and returns when it ends.
func TestCaptureUploadStreams(t *testing.T) {
	got := make(chan string, 1)
	a, cred := apiServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		q := r.URL.Query()
		got <- q.Get("sessionId") + " " + q.Get("runtimeId") + " " + q.Get("rate") + " " + string(body)
		w.WriteHeader(http.StatusNoContent)
	})
	u := &captureUpload{auth: a, credential: cred, log: slog.New(slog.DiscardHandler)}
	b := testBinding(t)
	if err := u.Stream(t.Context(), b, f44, strings.NewReader("pcm-bytes")); err != nil {
		t.Fatal(err)
	}
	want := b.SessionId.String() + " " + b.RuntimeId.String() + " 44100 pcm-bytes"
	if s := <-got; s != want {
		t.Fatalf("server saw %q, want %q", s, want)
	}
}
