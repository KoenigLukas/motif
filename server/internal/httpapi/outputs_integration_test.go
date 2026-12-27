//go:build integration

package httpapi

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// testNode is a hand-written TLS fake of a node's Node API outputs
// operations. node-sim cannot be used here: depguard keeps every file under
// server/internal, tests included, from importing node-sim (ADR 0027), and
// its node implementation is in node-sim/internal. Like node-sim, it serves
// its own self-signed key with TLS 1.3, admits only the pinned control key
// (401 otherwise) and answers output_unknown for an output it does not offer.
type testNode struct {
	srv     *httptest.Server
	key     string // its SPKI fingerprint, the speaker's node identity
	control string

	mu       sync.Mutex
	selected string
	calls    []string
	// fault, when set, answers the next call instead (one-shot).
	fault http.HandlerFunc
	// mediaPath answers testNodeMediaPath; nil: 404, as software before Node API 1.4.0.
	mediaPath http.HandlerFunc
}

func newTestNode(t *testing.T, control string) *testNode {
	t.Helper()
	cert := clientCert(t)
	n := &testNode{key: keys.SPKIFingerprint(cert.Leaf), control: control, selected: "analog"}
	// Every request the real services send through the caller must pass node-api.yaml.
	n.srv = httptest.NewUnstartedServer(contracttest.Load(t, "node-api.yaml").Handler(t, http.HandlerFunc(n.serve), contracttest.Requests))
	n.srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert}
	n.srv.StartTLS()
	t.Cleanup(n.srv.Close)
	return n
}

func (n *testNode) serve(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	n.calls = append(n.calls, r.Method+" "+r.URL.Path)
	fault := n.fault
	n.fault = nil
	mediaPath := n.mediaPath
	n.mu.Unlock()
	answer := func(status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || keys.SPKIFingerprint(r.TLS.PeerCertificates[0]) != n.control {
		answer(401, `{"error":{"code":"unauthenticated","message":"no"}}`)
		return
	}
	if fault != nil {
		fault(w, r)
		return
	}
	if mediaPath != nil && r.URL.Path == "/node/v1/media-path-test" {
		mediaPath(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /node/v1/status":
		answer(200, `{"speakerId":null,"paired":true,"selectedOutputId":null,"volume":40,"localSession":null}`)
		return
	case "GET /node/v1/outputs":
	case "PUT /node/v1/outputs/selected":
		var b struct{ OutputID string }
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			answer(400, `{"error":{"code":"validation_failed","message":"bad"}}`)
			return
		}
		if b.OutputID != "analog" && b.OutputID != "hdmi" {
			answer(400, `{"error":{"code":"output_unknown","message":"no such output"}}`)
			return
		}
		n.mu.Lock()
		n.selected = b.OutputID
		n.mu.Unlock()
	default:
		answer(404, `{"error":{"code":"not_found","message":"no"}}`)
		return
	}
	n.mu.Lock()
	sel := n.selected
	n.mu.Unlock()
	answer(200, `{"outputs":[{"id":"analog","label":"Analog jack"},{"id":"hdmi","label":"HDMI"}],"selectedOutputId":"`+sel+`"}`)
}

// takeCalls returns and clears the calls received.
func (n *testNode) takeCalls() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := n.calls
	n.calls = nil
	return c
}

// outputsFixture is a speaker "Deck" served by a testNode, with bert
// holding Use, cara Manage, erin nothing.
type outputsFixture struct {
	*speakerFixture
	node *testNode
	deck pgtype.UUID
}

func newOutputsFixture(t *testing.T) *outputsFixture {
	t.Helper()
	f := &outputsFixture{speakerFixture: newSpeakerFixture(t)}
	control := clientCert(t)
	f.node = newTestNode(t, keys.SPKIFingerprint(control.Leaf))
	f.app.nodeCaller = nodes.NewCaller(nodes.CallerOptions{Certificate: control, Timeout: 500 * time.Millisecond})
	f.deck = f.rdb.speaker("Deck", "adopted", pgtype.UUID{})
	ap := netip.MustParseAddrPort(f.node.srv.Listener.Addr().String())
	f.rdb.exec(`UPDATE speakers SET address = $2, node_api_port = $3, node_identity = $4 WHERE id = $1`,
		f.deck, ap.Addr().String(), int(ap.Port()), f.node.key)
	f.rdb.speakerGrant(f.bertID, f.deck, false)
	f.rdb.speakerGrant(f.caraID, f.deck, true)
	return f
}

func (f *outputsFixture) path() string { return "/speakers/" + f.deck.String() + "/outputs" }

func (f *outputsFixture) online() {
	f.app.liveness.Beat(store.UUIDOf(f.deck), netip.MustParseAddr("127.0.0.1"), true)
}

func (f *outputsFixture) storedOutput() *string {
	f.t.Helper()
	var o *string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT output_method FROM speakers WHERE id = $1`, f.deck).Scan(&o); err != nil {
		f.t.Fatal(err)
	}
	return o
}

type outputsJSON struct {
	Outputs          []struct{ ID, Label string }
	SelectedOutputID *string
}

func decodeOutputs(t *testing.T, resp *http.Response) outputsJSON {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var o outputsJSON
	if err := json.NewDecoder(resp.Body).Decode(&o); err != nil {
		t.Fatal(err)
	}
	return o
}

// checkSpeakerError checks an error answer that names the speaker in
// details.speakerIds, and returns its message.
func checkSpeakerError(t *testing.T, resp *http.Response, status int, code errcode.Code, speaker pgtype.UUID) string {
	t.Helper()
	if resp.StatusCode != status {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d %s, want %d %s", resp.StatusCode, b, status, code)
	}
	var e struct {
		Error struct {
			Code    string
			Message string
			Details struct{ SpeakerIDs []string }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
		t.Fatal(err)
	}
	if e.Error.Code != string(code) || e.Error.Message == "" || len(e.Error.Details.SpeakerIDs) != 1 || e.Error.Details.SpeakerIDs[0] != speaker.String() {
		t.Errorf("error = %+v, want %s naming %s", e.Error, code, speaker)
	}
	return e.Error.Message
}

func outputBody(id string) string { return `{"outputId":"` + id + `"}` }

// Verifies: FR-PLAY-008 (list with Use; select with Manage while idle,
// stored, listed as selected; an unlisted output is rejected and changes
// nothing; offline is a conflict naming the speaker; no Use 404, Use
// without Manage 403), IR-PLAY-001 (defined bodies, contract-validated),
// FR-SEC-002 (calls go to the recorded address), ADR 0015 (control key
// presented)
func TestSpeakerOutputsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newOutputsFixture(t)

	// Offline: 409 speaker_offline without a node call.
	checkSpeakerError(t, f.get(f.path(), f.bert), 409, errcode.SpeakerOffline, f.deck)
	checkSpeakerError(t, f.send("PUT", f.path(), outputBody("hdmi"), f.cara), 409, errcode.SpeakerOffline, f.deck)
	if c := f.node.takeCalls(); len(c) != 0 {
		t.Errorf("offline speaker was called: %v", c)
	}

	f.online()
	o := decodeOutputs(t, f.get(f.path(), f.bert))
	if len(o.Outputs) != 2 || o.Outputs[1].ID != "hdmi" || o.Outputs[1].Label != "HDMI" || o.SelectedOutputID == nil || *o.SelectedOutputID != "analog" {
		t.Errorf("outputs = %+v", o)
	}
	if c := f.node.takeCalls(); len(c) != 1 || c[0] != "GET /node/v1/outputs" {
		t.Errorf("node calls = %v", c)
	}

	// Denials: no Use 404 (both), Use without Manage 403 on select.
	checkAnswer(t, f.get(f.path(), f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", f.path(), outputBody("hdmi"), f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.send("PUT", f.path(), outputBody("hdmi"), f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.get("/speakers/0190a8c0-0000-7000-8000-000000000999/outputs", f.admin), 404, errcode.NotFound)
	if c := f.node.takeCalls(); len(c) != 0 {
		t.Errorf("denied requests reached the node: %v", c)
	}
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)

	// Select with Manage: the node is asked, the selection stored and
	// published, and listed as selected (FR-PLAY-008 scenario 1).
	o = decodeOutputs(t, f.send("PUT", f.path(), outputBody("hdmi"), f.cara))
	if o.SelectedOutputID == nil || *o.SelectedOutputID != "hdmi" {
		t.Errorf("select answer = %+v", o)
	}
	if s := f.storedOutput(); s == nil || *s != "hdmi" {
		t.Errorf("stored output_method = %v", s)
	}
	expect(t, "anna", f.adminSub, changed(events.ResourceSpeaker, f.deck))
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeaker, f.deck))
	expect(t, "cara", f.caraSub, changed(events.ResourceSpeaker, f.deck))
	expect(t, "erin", f.erinSub)
	if o := decodeOutputs(t, f.get(f.path(), f.bert)); o.SelectedOutputID == nil || *o.SelectedOutputID != "hdmi" {
		t.Errorf("listed selection = %v", o.SelectedOutputID)
	}
	if s := decodeSpeaker(t, f.plain("GET", "/speakers/"+f.deck.String(), "", f.bert)); s.Name != "Deck" {
		t.Errorf("speaker = %+v", s)
	}
	f.node.takeCalls()

	// Unlisted output: 400 output_unknown, nothing changes (scenario 2).
	checkAnswer(t, f.send("PUT", f.path(), outputBody("optical"), f.cara), 400, errcode.OutputUnknown)
	if s := f.storedOutput(); s == nil || *s != "hdmi" {
		t.Errorf("stored output_method after unknown = %v", s)
	}
	expect(t, "anna", f.adminSub)
	// An ID outside the OutputId format is refused without a call (plain:
	// the validating client would refuse to send it).
	checkAnswer(t, f.plain("PUT", f.path(), outputBody("a b"), f.cara), 400, errcode.ValidationFailed)
	if c := f.node.takeCalls(); len(c) != 1 || c[0] != "PUT /node/v1/outputs/selected" {
		t.Errorf("node calls = %v", c)
	}
}
