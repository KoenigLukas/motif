//go:build integration

package httpapi

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/nodes"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// startPlayback against real PostgreSQL, through the real HTTP stack with
// every request and response validated against app-api.yaml, with
// hand-written TLS fakes of the nodes' session operations (node-sim cannot
// be imported here, see testNode).

// sessionNode fakes a node's getNodeStatus, prepareNodeSession,
// stopNodeSession and listNodeOutputs. It records its calls and the prepare bodies; prepareFault
// and stopFault, when set, answer the next such call instead (one-shot).
type sessionNode struct {
	srv     *httptest.Server
	key     string
	control string

	mu           sync.Mutex
	calls        []string
	prepares     []map[string]any
	stops        []string // the stopNodeSession bodies
	prepareFault http.HandlerFunc
	stopFault    http.HandlerFunc
	statusBody   string // when set, the getNodeStatus answer (200) instead of paired and idle
}

func newSessionNode(t *testing.T, control string) *sessionNode {
	t.Helper()
	cert := clientCert(t)
	n := &sessionNode{key: keys.SPKIFingerprint(cert.Leaf), control: control}
	// Every request the real services send through the caller must pass node-api.yaml.
	n.srv = httptest.NewUnstartedServer(contracttest.Load(t, "node-api.yaml").Handler(t, http.HandlerFunc(n.serve), contracttest.Requests))
	n.srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert}
	n.srv.StartTLS()
	t.Cleanup(n.srv.Close)
	return n
}

func nodeAnswer(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body) //nolint:gosec // G705: a test fake writes fixed JSON
}

func (n *sessionNode) serve(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || keys.SPKIFingerprint(r.TLS.PeerCertificates[0]) != n.control {
		nodeAnswer(w, 401, `{"error":{"code":"unauthenticated","message":"no"}}`)
		return
	}
	call := r.Method + " " + r.URL.Path
	n.mu.Lock()
	n.calls = append(n.calls, call)
	var fault http.HandlerFunc
	switch {
	case call == "POST /node/v1/sessions":
		fault, n.prepareFault = n.prepareFault, nil
	case strings.HasSuffix(call, "/stop"):
		body, _ := io.ReadAll(r.Body)
		n.stops = append(n.stops, string(body))
		fault, n.stopFault = n.stopFault, nil
	}
	n.mu.Unlock()
	if fault != nil {
		fault(w, r)
		return
	}
	switch {
	case call == "GET /node/v1/status": // paired and idle; the coordinator reads it before each prepare
		n.mu.Lock()
		override := n.statusBody
		n.mu.Unlock()
		if override != "" {
			nodeAnswer(w, 200, override)
			return
		}
		nodeAnswer(w, 200, `{"speakerId":null,"paired":true,"selectedOutputId":"analog","volume":40,"localSession":null}`)
	case call == "GET /node/v1/outputs":
		nodeAnswer(w, 200, `{"outputs":[{"id":"analog","label":"Analog jack"},{"id":"hdmi","label":"HDMI"}],"selectedOutputId":"analog"}`)
	case call == "POST /node/v1/sessions":
		n.prepare(w, r)
	case strings.HasPrefix(call, "POST /node/v1/sessions/") && strings.HasSuffix(call, "/stop"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/node/v1/sessions/"), "/stop")
		nodeAnswer(w, 200, `{"sessionId":"`+id+`","result":"cleared"}`)
	default:
		nodeAnswer(w, 404, `{"error":{"code":"not_found","message":"no"}}`)
	}
}

// prepare answers prepareNodeSession as prepared and records the body.
func (n *sessionNode) prepare(w http.ResponseWriter, r *http.Request) {
	var b map[string]any
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		nodeAnswer(w, 400, `{"error":{"code":"validation_failed","message":"bad"}}`)
		return
	}
	n.mu.Lock()
	n.prepares = append(n.prepares, b)
	n.mu.Unlock()
	session, _ := json.Marshal(b["session"])
	role, _ := json.Marshal(b["role"])
	nodeAnswer(w, 200, `{"session":`+string(session)+`,"role":`+string(role)+`,"state":"prepared","authorityRemainingMs":null}`)
}

func (n *sessionNode) takeCalls() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := n.calls
	n.calls = nil
	return c
}

func (n *sessionNode) lastPrepare() map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.prepares) == 0 {
		return nil
	}
	return n.prepares[len(n.prepares)-1]
}

func (n *sessionNode) failPrepare(h http.HandlerFunc) { n.mu.Lock(); n.prepareFault = h; n.mu.Unlock() }
func (n *sessionNode) failStop(h http.HandlerFunc)    { n.mu.Lock(); n.stopFault = h; n.mu.Unlock() }

// refuse answers a documented node error.
func refuse(status int, code string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		nodeAnswer(w, status, `{"error":{"code":"`+code+`","message":"refused"}}`)
	}
}

// hang answers only after the server gave up (the connection closes).
func hang(_ http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body) // so the server notices the closed connection
	select {
	case <-r.Context().Done():
	case <-time.After(3 * startTimeout):
	}
}

// playbackFixture: speakers served by sessionNodes; bert gets grants per
// test, erin none.
type startFixture struct {
	*speakerFixture
	control tls.Certificate
	nodes   map[pgtype.UUID]*sessionNode
	// media fakes the media pipeline of file sessions (playback_media.go).
	media *fakeMedia
}

const startTimeout = 1500 * time.Millisecond

func newStartFixture(t *testing.T) *startFixture {
	t.Helper()
	f := &startFixture{speakerFixture: newSpeakerFixture(t), control: clientCert(t), nodes: map[pgtype.UUID]*sessionNode{}, media: newFakeMedia()}
	f.app.nodeCaller = nodes.NewCaller(nodes.CallerOptions{Certificate: f.control, Timeout: startTimeout})
	f.app.media = f.media
	// A configured media endpoint, as config validation guarantees on a real
	// server (audio.media_host), so prepareNodeSession follows node-api.yaml.
	f.app.audio = config.Audio{MediaHost: "motif.local", MediaPort: 1704}
	f.media.now = f.clock.Now // heard positions run with the fixture's clock
	return f
}

// speaker adds an adopted speaker in room (when valid) with its own node,
// online when online is set.
func (f *startFixture) speaker(name string, room pgtype.UUID, online bool) pgtype.UUID {
	f.t.Helper()
	id := f.rdb.speaker(name, "adopted", room)
	n := newSessionNode(f.t, keys.SPKIFingerprint(f.control.Leaf))
	ap := netip.MustParseAddrPort(n.srv.Listener.Addr().String())
	f.rdb.exec(`UPDATE speakers SET address = $2, node_api_port = $3, node_identity = $4, saved_volume = 40 WHERE id = $1`,
		id, ap.Addr().String(), int(ap.Port()), n.key)
	f.nodes[id] = n
	if online {
		f.online(id)
	}
	return id
}

func (f *startFixture) online(id pgtype.UUID) {
	f.app.liveness.Beat(store.UUIDOf(id), netip.MustParseAddr("127.0.0.1"), true)
}

func startBody(kind string, id pgtype.UUID) string {
	return `{"target":{"kind":"` + kind + `","id":"` + id.String() + `"},"source":{"kind":"bluetooth"}}`
}

func (f *startFixture) start(kind string, id pgtype.UUID, d device) *http.Response {
	f.t.Helper()
	return f.post(startBody(kind, id), d)
}

// post sends startPlayback with only the response validated: kin-openapi
// does not enforce `const`, so every source matches several oneOf branches
// of StartPlaybackRequest (see speakerFixture.plain).
func (f *startFixture) post(body string, d device) *http.Response {
	f.t.Helper()
	return do(f.t, f.loose, "POST", f.srv.URL+"/api/v1/playback/sessions", body, stateChanging(access(d.access)))
}

type memberJSON = struct {
	Speaker                        struct{ ID, Name string }
	Status                         string
	IndividualVolume, OutputVolume int
	CanSetVolume                   *bool
}

type sessionJSON struct {
	ID                string
	Incarnation       int
	Origin            struct{ Kind, ID string }
	Source            struct{ Kind, DisplayName string }
	Lifecycle         string
	SourceStatus      string
	SourceDeadlineAt  *time.Time
	MasterVolume      *int
	CanControl        *bool
	Members           []memberJSON
	SkippedSpeakerIDs []string
	StartedBy         *struct{ ID, Username string }
}

func decodeStarted(t *testing.T, resp *http.Response) sessionJSON {
	t.Helper()
	checkAnswer(t, resp, 201, "")
	var s sessionJSON
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if loc := resp.Header.Get("Location"); loc != "/api/v1/playback/sessions/"+s.ID {
		t.Errorf("Location = %q", loc)
	}
	return s
}

func sessionMemberNames(s sessionJSON) []string {
	out := []string{}
	for _, m := range s.Members {
		out = append(out, m.Speaker.Name)
	}
	return out
}

// checkSpeakersError checks an error answer naming exactly speakers in
// details.speakerIds (any order) and returns its details.sessionId.
func checkSpeakersError(t *testing.T, resp *http.Response, status int, code errcode.Code, speakers ...pgtype.UUID) string {
	t.Helper()
	session, _ := checkSpeakersErrorMessage(t, resp, status, code, speakers...)
	return session
}

// checkSpeakersErrorMessage is checkSpeakersError that also returns the
// message.
func checkSpeakersErrorMessage(t *testing.T, resp *http.Response, status int, code errcode.Code, speakers ...pgtype.UUID) (string, string) {
	t.Helper()
	if resp.StatusCode != status {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d %s, want %d %s", resp.StatusCode, b, status, code)
	}
	var e struct {
		Error struct {
			Code    string
			Message string
			Details struct {
				SpeakerIDs []string
				SessionID  string
			}
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
		t.Fatal(err)
	}
	want := []string{}
	for _, s := range speakers {
		want = append(want, s.String())
	}
	got := slices.Clone(e.Error.Details.SpeakerIDs)
	slices.Sort(got)
	slices.Sort(want)
	if e.Error.Code != string(code) || !slices.Equal(got, want) {
		t.Errorf("error = %+v, want %s naming %v", e.Error, code, want)
	}
	return e.Error.Details.SessionID, e.Error.Message
}

func (f *startFixture) sessionCount() int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM playback_sessions`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *startFixture) noNodeCalls(ids ...pgtype.UUID) {
	f.t.Helper()
	for _, id := range ids {
		if c := f.nodes[id].takeCalls(); len(c) != 0 {
			f.t.Errorf("node of %s was called: %v", id, c)
		}
	}
}

// waitForLockWait waits until a backend waits for a row lock, so a request
// started in a goroutine is known to be blocked (TI-010: wait on state). Only
// this test's database counts: parallel tests share the PostgreSQL server.
func (f *startFixture) waitForLockWait() {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`).Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("no request waits for a lock")
}

// Verifies: FR-PLAY-001 (Use on a room unlocks its speakers; no right is
// not found and nothing starts), FR-PLAY-004 (the capture node and
// coordinator are recorded consistently), FR-PLAY-005 (individual start on
// a busy speaker is refused naming it), FR-PLAY-006 (offline individual
// speaker), FR-PLAY-009 (unsupported and missing sources are refused before
// any node call), FR-AUDIO-001 (bluetooth start), FR-AUDIO-003 (target Use
// applies; no library), IR-PLAY-001 (start success has a body; unknown
// target 404), IR-PLAY-003 and NFR-PLAY-002 (answers without waiting for
// the source, sourceStatus waiting), NFR-PERM-001 (denial)
func TestStartPlaybackSpeakerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	grill := f.speaker("Grill", pgtype.UUID{}, false)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.bertID, grill, false)
	received(f.adminSub)
	received(f.bertSub)
	received(f.erinSub)

	// Denials and refusals before any node call.
	checkAnswer(t, f.start("speaker", deck, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.start("room", patio, f.erin), 404, errcode.NotFound)
	checkAnswer(t, f.start("room", pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, f.admin), 404, errcode.NotFound)
	checkAnswer(t, f.post(`{"target":{"kind":"speaker","id":"`+deck.String()+`"},"source":{"kind":"spotify"}}`, f.bert), 400, errcode.SourceUnsupported)
	checkAnswer(t, f.post(`{"target":{"kind":"speaker","id":"`+deck.String()+`"},"source":{"kind":"carrier-pigeon"}}`, f.bert), 400, errcode.SourceUnsupported)
	checkAnswer(t, f.post(`{"target":{"kind":"speaker","id":"`+deck.String()+`"}}`, f.bert), 400, errcode.ValidationFailed) // the request rules check required members
	checkAnswer(t, f.post(`{"target":{"kind":"speaker","id":"`+deck.String()+`"},"source":{"kind":"file","libraryId":"`+deck.String()+`","itemId":"a"}}`, f.bert), 404, errcode.NotFound)
	checkSpeakersError(t, f.start("speaker", grill, f.bert), 409, errcode.SpeakerOffline, grill)
	// A Bluetooth session needs the media pipeline too (FEAT-044.6, ADR 0077
	// point 6): a snapserver that is not ready starts none.
	f.media.set(func(m *fakeMedia) { m.readyErr = errors.New("snapserver 0.30.0, want 0.31.0") })
	checkAnswer(t, f.start("speaker", deck, f.bert), 503, errcode.AudioEngineUnavailable)
	f.media.set(func(m *fakeMedia) { m.readyErr = nil })
	f.noNodeCalls(deck, grill)
	if n := f.sessionCount(); n != 0 {
		t.Fatalf("sessions after refusals = %d", n)
	}
	if c := f.media.takeCalls(); len(c) != 0 {
		t.Fatalf("media calls after refusals = %v", c)
	}

	// Start: prepared as the capture node on its selected output, answered
	// in sourceStatus waiting.
	before := f.clock.Now()
	s := decodeStarted(t, f.start("speaker", deck, f.bert))
	if s.Origin.Kind != "speaker" || s.Origin.ID != deck.String() || s.Source.Kind != "bluetooth" || s.Source.DisplayName != "Deck" ||
		s.Lifecycle != "active" || s.SourceStatus != "waiting" || s.MasterVolume != nil || len(s.SkippedSpeakerIDs) != 0 ||
		s.StartedBy == nil || s.StartedBy.Username != "bert" || s.Incarnation < 1 {
		t.Errorf("session = %+v", s)
	}
	if s.SourceDeadlineAt == nil || !s.SourceDeadlineAt.Equal(before.Add(2*time.Minute).Truncate(time.Microsecond)) {
		t.Errorf("sourceDeadlineAt = %v, want %v", s.SourceDeadlineAt, before.Add(2*time.Minute))
	}
	if len(s.Members) != 1 || s.Members[0].Speaker.ID != deck.String() || s.Members[0].Status != "starting" ||
		s.Members[0].IndividualVolume != 40 || s.Members[0].OutputVolume != 40 {
		t.Errorf("members = %+v", s.Members)
	}
	if c := f.nodes[deck].takeCalls(); !slices.Equal(c, []string{"GET /node/v1/status", "POST /node/v1/sessions"}) {
		t.Errorf("node calls = %v", c)
	}
	p := f.nodes[deck].lastPrepare()
	binding, _ := p["session"].(map[string]any)
	if p["role"] != "capture" || p["sourceKind"] != "bluetooth" || p["outputId"] != "analog" || p["volume"] != float64(40) ||
		binding["sessionId"] != s.ID || binding["runtimeId"] != store.UUIDOf(f.app.runtimeID).String() || binding["incarnation"] != float64(1) {
		t.Errorf("prepare = %v", p)
	}
	var coordinator string
	var capture pgtype.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT coordinator, capture_speaker_id FROM playback_sessions WHERE id = $1`, s.ID).Scan(&coordinator, &capture); err != nil {
		t.Fatal(err)
	}
	if coordinator != deck.String() || capture != deck {
		t.Errorf("coordinator = %s, capture = %s, want %s", coordinator, capture, deck)
	}
	// The Bluetooth session registered its stream and the capture node's
	// media client at its saved volume (FEAT-044.6), and plays nothing yet:
	// the capture upload plays.
	if c := f.media.takeCalls(); len(c) != 1 || !strings.HasPrefix(c[0], "add "+s.ID+" "+deck.String()+"=") || !strings.HasSuffix(c[0], "/40/false") {
		t.Errorf("media calls of the Bluetooth start = %v", c)
	}
	sid := pgtype.UUID{}
	_ = sid.Scan(s.ID)
	expect(t, "anna", f.adminSub, changed(events.ResourcePlaybackSession, sid), changed(events.ResourceSpeaker, deck))
	expect(t, "bert", f.bertSub, changed(events.ResourcePlaybackSession, sid), changed(events.ResourceSpeaker, deck))
	expect(t, "erin", f.erinSub)

	// Busy: refused naming Deck, with the session for a caller with Use.
	if got := checkSpeakersError(t, f.start("speaker", deck, f.bert), 409, errcode.SpeakerBusy, deck); got != s.ID {
		t.Errorf("busy sessionId = %q, want %s", got, s.ID)
	}
	f.noNodeCalls(deck)

	// A stored output wins over the node's selection (its status still
	// comes first, ADR 0075 point 6).
	f.online(grill)
	f.rdb.exec(`UPDATE speakers SET output_method = 'hdmi' WHERE id = $1`, grill)
	decodeStarted(t, f.start("speaker", grill, f.bert))
	if c := f.nodes[grill].takeCalls(); !slices.Equal(c, []string{"GET /node/v1/status", "POST /node/v1/sessions"}) || f.nodes[grill].lastPrepare()["outputId"] != "hdmi" {
		t.Errorf("node calls = %v, prepare = %v", c, f.nodes[grill].lastPrepare())
	}
}

// Verifies: FR-PLAY-006 (some members offline: only online ones admitted,
// the others skipped and free for another session; no member online),
// FR-PLAY-004 (one capture node among admitted outputs), FR-PLAY-005 (a
// busy member refuses the room start, naming it without the session for a
// caller without Use on its origin)
func TestStartPlaybackRoomWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	grill := f.speaker("Grill", patio, false)
	lamp := f.speaker("Lamp", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	empty := f.rdb.room("Empty")
	dark := f.rdb.room("Dark")
	f.speaker("Off", dark, false)

	checkAnswer(t, f.start("room", empty, f.admin), 409, errcode.NoOnlineMember)
	checkAnswer(t, f.start("room", dark, f.admin), 409, errcode.NoOnlineMember)

	s := decodeStarted(t, f.start("room", patio, f.bert))
	if s.MasterVolume == nil || *s.MasterVolume != 100 || !slices.Equal(s.SkippedSpeakerIDs, []string{grill.String()}) ||
		!slices.Equal(sessionMemberNames(s), []string{"Deck", "Lamp"}) {
		t.Errorf("session = %+v", s)
	}
	var joined int
	if err := f.rdb.pool.QueryRow(t.Context(), `SELECT count(*) FROM session_members m JOIN playback_sessions p ON p.id = m.session_id
		WHERE m.joined_kind = 'room' AND m.joined_id = $1 AND m.joined_at = p.started_at`, patio).Scan(&joined); err != nil || joined != 2 {
		t.Errorf("%d members joined through the room at the start (%v), want 2 (FR-PLAY-013)", joined, err)
	}
	roles := map[any]int{}
	for _, id := range []pgtype.UUID{deck, lamp} {
		p := f.nodes[id].lastPrepare()
		roles[p["role"]]++
		cs, has := p["capture"].(map[string]any)
		if (p["role"] == "capture") != has || (has && (cs["sourceWaitMs"] != float64(config.DefaultSourceWait.Milliseconds()) ||
			cs["reconnectGraceMs"] != float64(config.DefaultReconnectGrace.Milliseconds()) || cs["deviceName"] == "")) {
			t.Errorf("capture settings of a %v node = %v (FR-AUDIO-002, D-194)", p["role"], p["capture"])
		}
	}
	if roles["capture"] != 1 || roles["output"] != 1 {
		t.Errorf("roles = %v", roles)
	}
	f.noNodeCalls(grill)

	// The skipped speaker can start elsewhere; a busy member refuses the
	// whole start, and dora (Use on Lamp only) does not see the session.
	f.online(grill)
	decodeStarted(t, f.start("speaker", grill, f.admin))
	f.rdb.speakerGrant(f.doraID, lamp, false)
	if got := checkSpeakersError(t, f.start("speaker", lamp, f.dora), 409, errcode.SpeakerBusy, lamp); got != "" {
		t.Errorf("busy answer shows session %s to a caller without Use on its origin", got)
	}
}

// Verifies: FR-PLAY-001 (Use on a group starts it), FR-PLAY-005 (group
// start with a busy member is refused naming it), FR-PLAY-006 (empty
// group), NFR-PLAY-001 (a start and a group deletion take turns on the
// group row)
func TestStartPlaybackGroupWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	grill := f.speaker("Grill", pgtype.UUID{}, true)
	party := f.rdb.speakerGroup("Party", deck, grill)
	empty := f.rdb.speakerGroup("Empty")
	f.rdb.speakerGroupGrant(f.bertID, party, false)

	checkAnswer(t, f.start("speakerGroup", empty, f.admin), 409, errcode.GroupEmpty)
	checkAnswer(t, f.start("speakerGroup", party, f.erin), 404, errcode.NotFound)

	// Deck plays alone: the group start is refused naming Deck, Grill stays idle.
	solo := decodeStarted(t, f.start("speaker", deck, f.admin))
	f.nodes[grill].takeCalls()
	checkSpeakersError(t, f.start("speakerGroup", party, f.bert), 409, errcode.SpeakerBusy, deck)
	f.noNodeCalls(grill)
	// Deck goes offline in its session: still busy, the online idle Grill is
	// not called (FR-PLAY-005 "Offline member of an active session"; A5.5
	// review D-4).
	f.app.liveness.Forget(store.UUIDOf(deck))
	checkSpeakersError(t, f.start("speakerGroup", party, f.bert), 409, errcode.SpeakerBusy, deck)
	f.noNodeCalls(grill)
	f.online(deck)
	f.rdb.exec(`DELETE FROM playback_sessions WHERE id = $1`, solo.ID)

	s := decodeStarted(t, f.start("speakerGroup", party, f.bert))
	if !slices.Equal(sessionMemberNames(s), []string{"Deck", "Grill"}) || s.Origin.Kind != "speakerGroup" {
		t.Errorf("session = %+v", s)
	}
	f.rdb.exec(`DELETE FROM playback_sessions WHERE id = $1`, s.ID)

	// A deletion holding the group row: the start waits, then finds no group.
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM speaker_groups WHERE id = $1 FOR UPDATE`, party); err != nil {
		t.Fatal(err)
	}
	done := make(chan *http.Response)
	go func() { done <- f.start("speakerGroup", party, f.admin) }()
	f.waitForLockWait()
	if _, err := tx.Exec(t.Context(), `DELETE FROM speaker_groups WHERE id = $1`, party); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkAnswer(t, <-done, 404, errcode.NotFound)
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions = %d", n)
	}
}

// Verifies: NFR-PLAY-001 (later prepare fails: compensation stops the
// prepared nodes and the reservation ends; an explicit cleanup refusal
// keeps a terminal stopping session), IR-PLAY-001 (node soft failure is
// 502 with the node's code), NFR-PLAY-002 (a node that does not answer is
// 504 within the limit, with compensation)
func TestStartPlaybackCompensationWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	a := f.speaker("A", patio, true)
	b := f.speaker("B", patio, true)
	c := f.speaker("C", patio, true)
	stopsOnly := func(id pgtype.UUID, want bool) {
		t.Helper()
		calls := f.nodes[id].takeCalls()
		stopped := slices.ContainsFunc(calls, func(s string) bool { return strings.HasSuffix(s, "/stop") })
		if stopped != want {
			t.Errorf("node %s calls = %v, want stop %v", id, calls, want)
		}
	}

	// Refused prepare on B: A and C are stopped, B is not; nothing remains.
	f.nodes[b].failPrepare(refuse(409, "speaker_busy"))
	resp := f.start("room", patio, f.admin)
	checkSpeakersError(t, resp, 502, errcode.NodeRefused, b)
	stopsOnly(a, true)
	stopsOnly(b, false)
	stopsOnly(c, true)
	if n := f.sessionCount(); n != 0 || f.app.sessions.Len() != 0 {
		t.Errorf("sessions = %d, registry = %d", n, f.app.sessions.Len())
	}

	// A soft failure (error body in a 200) is 502 too, carrying the node's
	// code (A5.5 review D-3).
	f.nodes[c].failPrepare(refuse(200, "already_listening"))
	if _, msg := checkSpeakersErrorMessage(t, f.start("room", patio, f.admin), 502, errcode.NodeRefused, c); !strings.Contains(msg, "already_listening") {
		t.Errorf("message = %q, want the node's code already_listening", msg)
	}
	stopsOnly(c, true) // outcome unknown: stopped best effort
	f.nodes[a].takeCalls()
	f.nodes[b].takeCalls()

	// B never answers: 504 within the limit, everyone stopped.
	f.nodes[b].failPrepare(hang)
	began := time.Now()
	checkSpeakersError(t, f.start("room", patio, f.admin), 504, errcode.NodeTimeout, b)
	if d := time.Since(began); d > 3*startTimeout {
		t.Errorf("answer took %v", d)
	}
	stopsOnly(a, true)
	stopsOnly(b, true)
	stopsOnly(c, true)
	if n := f.sessionCount(); n != 0 {
		t.Errorf("sessions = %d", n)
	}

	// B refuses, and A refuses its cleanup: the session stays stopping with
	// A stop_unconfirmed; C is released, A stays reserved.
	f.nodes[b].failPrepare(refuse(409, "output_unavailable"))
	f.nodes[a].failStop(refuse(500, "cleanup_failed"))
	f.rdb.speakerGrant(f.bertID, a, false)
	received(f.adminSub)
	received(f.bertSub)
	checkSpeakersError(t, f.start("room", patio, f.admin), 502, errcode.NodeRefused, b)
	var lifecycle, status string
	var members int
	if err := f.pool.QueryRow(t.Context(), `
		SELECT p.lifecycle, min(m.member_status), count(m.speaker_id)
		FROM playback_sessions p JOIN session_members m ON m.session_id = p.id
		WHERE m.speaker_id = $1 GROUP BY p.lifecycle`, a).Scan(&lifecycle, &status, &members); err != nil {
		t.Fatal(err)
	}
	if lifecycle != "stopping" || status != "stop_unconfirmed" || members != 1 {
		t.Errorf("retained session = %s %s %d", lifecycle, status, members)
	}
	if got := received(f.adminSub); len(got) != 2 || got[0].res != events.ResourcePlaybackSession || got[1] != changed(events.ResourceSpeaker, a) {
		t.Errorf("events = %v", got)
	}
	expect(t, "bert", f.bertSub, changed(events.ResourceSpeaker, a)) // he has Use on A alone
	checkSpeakersError(t, f.start("speaker", a, f.admin), 409, errcode.SpeakerBusy, a)
}

// Verifies: FR-PLAY-001, CON-APP-002 (a start tells a user with Use on a
// member speaker alone that it is busy, and nothing about the others,
// BUG-124)
func TestStartTellsUsersOfMemberSpeakersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	grill := f.speaker("Grill", patio, true)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.caraID, grill, false)

	s := decodeStarted(t, f.start("room", patio, f.admin))
	bert := received(f.bertSub)
	if want := changed(events.ResourcePlaybackSession, pgID(s.ID)); len(bert) != 3 || bert[0] != want ||
		!slices.Contains(bert, changed(events.ResourceSpeaker, deck)) || !slices.Contains(bert, changed(events.ResourceSpeaker, grill)) {
		t.Errorf("bert received %v", bert)
	}
	expect(t, "cara", f.caraSub, changed(events.ResourceSpeaker, grill))
}

// Verifies: NFR-PLAY-001, FR-PLAY-008 (ADR 0075 point 6: a node whose status
// says it is unpaired or holds another session is refused before
// prepareNodeSession; the start answers 502 node_refused naming it and
// compensates the prepared member)
func TestStartPlaybackRefusesFromStatusWithPostgreSQL(t *testing.T) {
	t.Parallel()
	const other = "0190a8c0-0000-7000-8000-0000000000aa"
	cases := map[string]string{
		"unpaired":        `{"speakerId":null,"paired":false,"selectedOutputId":null,"volume":100,"localSession":null}`,
		"another session": `{"speakerId":null,"paired":true,"selectedOutputId":"analog","volume":40,"localSession":{"session":{"sessionId":"` + other + `","runtimeId":"` + other + `","incarnation":1},"role":"output","state":"playing","authorityRemainingMs":null}}`,
	}
	for name, status := range cases {
		t.Run(name, func(t *testing.T) {
			f := newStartFixture(t)
			deck := f.speaker("Deck", pgtype.UUID{}, true)
			grill := f.speaker("Grill", pgtype.UUID{}, true)
			party := f.rdb.speakerGroup("Party", deck, grill)
			f.nodes[grill].mu.Lock()
			f.nodes[grill].statusBody = status
			f.nodes[grill].mu.Unlock()
			received(f.adminSub)

			checkSpeakersError(t, f.start("speakerGroup", party, f.admin), 502, errcode.NodeRefused, grill)

			if c := f.nodes[grill].takeCalls(); !slices.Equal(c, []string{"GET /node/v1/status"}) {
				t.Errorf("refused node calls = %v, want only the status read", c)
			}
			if c := f.nodes[deck].takeCalls(); !slices.Equal(c, []string{"GET /node/v1/status", "POST /node/v1/sessions", "POST /node/v1/sessions/" + stoppedID(f.nodes[deck]) + "/stop"}) {
				t.Errorf("other node calls = %v, want status, prepare, stop", c)
			}
			if n := f.sessionCount(); n != 0 || f.app.sessions.Len() != 0 {
				t.Errorf("sessions = %d, registry = %d", n, f.app.sessions.Len())
			}
			if got := received(f.adminSub); len(got) != 0 {
				t.Errorf("events = %v, want none", got)
			}
		})
	}
}

// stoppedID is the session id of the node's last prepare.
func stoppedID(n *sessionNode) string {
	b, _ := n.lastPrepare()["session"].(map[string]any)
	id, _ := b["sessionId"].(string)
	return id
}

// Verifies: FR-PLAY-005 and NFR-PLAY-001 (simultaneous starts on the same
// speaker: exactly one wins, the other is refused as busy)
func TestStartPlaybackRaceWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	f.speaker("Grill", patio, true)

	const n = 4
	statuses := make(chan int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			var resp *http.Response
			if i%2 == 0 {
				resp = f.start("speaker", deck, f.admin)
			} else {
				resp = f.start("room", patio, f.admin)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			statuses <- resp.StatusCode
		})
	}
	wg.Wait()
	close(statuses)
	var won, busy int
	for s := range statuses {
		switch s {
		case 201:
			won++
		case 409:
			busy++
		default:
			t.Errorf("status %d", s)
		}
	}
	if won != 1 || busy != n-1 {
		t.Errorf("won %d, busy %d", won, busy)
	}
	if c := f.sessionCount(); c != 1 {
		t.Errorf("sessions = %d", c)
	}
}
