//go:build integration

package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/jobs"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// renewPlaybackAuthority, reportSessionEvent, the deadline job and the
// offline hook against real PostgreSQL, through the real HTTP stacks of both
// listeners with every request and response validated against its contract.
// The nodes are the TLS fakes of playback_start_integration_test.go; each
// calls the Client API with its own key and the test credential.

type authorityFixture struct {
	*startFixture
	client    *httptest.Server
	deadlines *playback.Deadlines
	presence  *jobs.PlaybackPresence
	retries   *playback.EndRetries
	// loose lets a request break the contract on purpose; answers are still
	// checked.
	loose bool
	logMu sync.Mutex
	logs  strings.Builder // what the Client API logged, at every level
}

const (
	testValidity    = 20 * time.Second
	testRenewWithin = 5 * time.Second
)

func newAuthorityFixture(t *testing.T) *authorityFixture {
	t.Helper()
	f := &authorityFixture{startFixture: newStartFixture(t), deadlines: playback.NewDeadlines()}
	f.deadlines.Bind(jobs.SessionDeadlines{Queries: f.app.queries, RuntimeID: f.app.runtimeID}, f.app.endDue)
	f.retries = f.endRetries()
	h := NewClient(ClientOptions{
		Pool: f.pool, Keyed: f.keyed, Liveness: f.app.liveness, Events: f.app.events, Now: f.clock.Now, EndRetries: f.retries,
		RuntimeID: f.app.runtimeID, PlaybackSessions: f.app.sessions, Deadlines: f.deadlines,
		Playback: config.Playback{AuthorityValidity: config.Duration(testValidity), AuthorityRenewWithin: config.Duration(testRenewWithin)},
		Nodes:    config.Nodes{AdoptedPerMinute: 1_000_000}, Logger: lockedTextLogger(&f.logMu, &f.logs),
	})
	f.client, _ = tlsServer(t, h, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	f.presence = jobs.NewPlaybackPresence(jobs.PresenceOptions{Pool: f.pool, Liveness: f.app.liveness, Events: f.app.events, Deadlines: f.deadlines, Now: f.clock.Now, Logger: discard()})
	return f
}

// speaker adds a speaker whose node may call the Client API.
func (f *authorityFixture) speaker(name string, room pgtype.UUID) pgtype.UUID {
	f.t.Helper()
	id := f.startFixture.speaker(name, room, true)
	f.rdb.exec(`UPDATE speakers SET credential_hmac = $2 WHERE id = $1`, id, f.keyed.Sum(testCredential))
	return id
}

// call sends a Client API request as the node of speaker; an empty
// credential sends none.
func (f *authorityFixture) call(speaker pgtype.UUID, path, body, credential string) *http.Response {
	f.t.Helper()
	c := newClient(f.t, f.client, "client-api.yaml", f.nodes[speaker].srv.TLS.Certificates[0])
	if f.loose {
		c = newClient(f.t, f.client, "", f.nodes[speaker].srv.TLS.Certificates[0])
		c.Transport = contracttest.Load(f.t, "client-api.yaml").Transport(f.t, c.Transport, contracttest.Answers)
	}
	h := map[string]string{"Content-Type": "application/json"}
	if credential != "" {
		h["Authorization"] = "Bearer " + credential
	}
	return do(f.t, c, http.MethodPost, f.client.URL+"/client/v1"+path, body, h)
}

func (f *authorityFixture) runtime() string { return f.app.runtimeID.String() }

func (f *authorityFixture) renew(speaker pgtype.UUID, session, runtime string) *http.Response {
	f.t.Helper()
	return f.call(speaker, "/playback-authority", `{"sessionId":"`+session+`","runtimeId":"`+runtime+`"}`, testCredential)
}

type grantJSON struct {
	SessionID, RuntimeID                 string
	Incarnation, ValidForMs, RenewWithin int
}

func (f *authorityFixture) granted(resp *http.Response) grantJSON {
	f.t.Helper()
	checkAnswer(f.t, resp, 200, "")
	var g struct {
		SessionID, RuntimeID                   string
		Incarnation, ValidForMs, RenewWithinMs int
	}
	if err := json.NewDecoder(resp.Body).Decode(&g); err != nil {
		f.t.Fatal(err)
	}
	return grantJSON{g.SessionID, g.RuntimeID, g.Incarnation, g.ValidForMs, g.RenewWithinMs}
}

// event sends a session event; extra is appended to the body's members.
func (f *authorityFixture) event(speaker pgtype.UUID, session string, incarnation int, typ, eventID, extra string) *http.Response {
	f.t.Helper()
	body := `{"eventId":"` + eventID + `","session":{"sessionId":"` + session + `","runtimeId":"` + f.runtime() +
		`","incarnation":` + strconv.Itoa(incarnation) + `},"type":"` + typ + `"` + extra + `}`
	return f.call(speaker, "/session-events", body, testCredential)
}

// state is a live session's row as the tests check it.
type sessionState struct {
	lifecycle, source string
	deadline          *time.Time
	incarnation       int
	members           map[pgtype.UUID]string
}

func (f *authorityFixture) state(session string) sessionState {
	f.t.Helper()
	var s sessionState
	if err := f.pool.QueryRow(f.t.Context(), `SELECT lifecycle, source_status, source_deadline_at, incarnation FROM playback_sessions WHERE id = $1`, session).
		Scan(&s.lifecycle, &s.source, &s.deadline, &s.incarnation); err != nil {
		f.t.Fatal(err)
	}
	rows, err := f.pool.Query(f.t.Context(), `SELECT speaker_id, member_status FROM session_members WHERE session_id = $1`, session)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	s.members = map[pgtype.UUID]string{}
	for rows.Next() {
		var id pgtype.UUID
		var st string
		if err := rows.Scan(&id, &st); err != nil {
			f.t.Fatal(err)
		}
		s.members[id] = st
	}
	return s
}

func (f *authorityFixture) capture(session string) pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `SELECT capture_speaker_id FROM playback_sessions WHERE id = $1`, session).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// waitGone waits until the session row is deleted (TI-010: wait on state).
func (f *authorityFixture) waitGone(session string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM playback_sessions WHERE id = $1`, session).Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("session %s did not end", session)
}

// track reports a song as the node of speaker; track is the JSON of the
// event's track member.
func (f *authorityFixture) track(speaker pgtype.UUID, session string, incarnation int, track string) {
	f.t.Helper()
	checkAnswer(f.t, f.event(speaker, session, incarnation, "bluetooth_track_changed", uuid.NewString(), `,"track":`+track), 204, "")
}

// wantTrack checks the bluetoothTrack the administrator and bert see; nil
// means the member is absent and the registry keeps no song either.
func (f *authorityFixture) wantTrack(what, session string, want map[string]any) {
	f.t.Helper()
	for name, d := range map[string]device{"admin": f.admin, "bert": f.bert} {
		got, shown := readJSON(f.t, f.sessionGet(session, d))["bluetoothTrack"]
		if shown != (want != nil) || (shown && !reflect.DeepEqual(got, any(want))) {
			f.t.Errorf("%s: %s sees the track %v, want %v", what, name, got, want)
		}
	}
	if kept := f.app.sessions.BluetoothTrack(uuid.MustParse(session)); want == nil && kept != (playback.BluetoothTrack{}) {
		f.t.Errorf("%s: the registry keeps a song", what)
	}
}

func wantError(t *testing.T, resp *http.Response, status int, code errcode.Code) {
	t.Helper()
	if e := decodeEnvelope(t, resp); resp.StatusCode != status || e.Error.Code != string(code) {
		t.Errorf("answer = %d %+v, want %d %s", resp.StatusCode, e, status, code)
	}
}

// Verifies: NFR-AUDIO-006 (authority is granted only to an admitted member
// of a live session of this runtime, with a validity within the 35 s hard
// bound and renewal at most 10 s apart; a stopping, ended or other-runtime
// session is refused), FR-AUDIO-008 (the refusal is 409 session_not_active),
// D-067, FR-PLAY-012 (the first grant makes a starting member playing),
// NFR-PERM-001 (denial)
func TestRenewPlaybackAuthorityWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	shed := f.speaker("Shed", pgtype.UUID{})
	party := f.rdb.speakerGroup("Party", deck, grill)
	s := decodeStarted(t, f.start("speakerGroup", party, f.admin))
	if st := f.state(s.ID); st.members[deck] != "starting" || st.members[grill] != "starting" {
		t.Fatalf("members before any grant = %v", st.members)
	}

	// Denials: no credential, another runtime, an unknown session, a node
	// that is no member. Nothing changes.
	before := f.state(s.ID)
	wantError(t, f.call(deck, "/playback-authority", `{"sessionId":"`+s.ID+`","runtimeId":"`+f.runtime()+`"}`, ""), 401, errcode.Unauthenticated)
	wantError(t, f.renew(deck, s.ID, uuid.NewString()), 409, errcode.SessionNotActive)
	wantError(t, f.renew(deck, uuid.NewString(), f.runtime()), 409, errcode.SessionNotActive)
	wantError(t, f.renew(shed, s.ID, f.runtime()), 409, errcode.SessionNotActive)
	if after := f.state(s.ID); after.incarnation != before.incarnation {
		t.Errorf("refused renewals changed the session: %+v", after)
	}

	// An admitted member gets authority within the hard bound; its member
	// status becomes playing and the grant names the new incarnation.
	g := f.granted(f.renew(deck, s.ID, f.runtime()))
	st := f.state(s.ID)
	if g.SessionID != s.ID || g.RuntimeID != f.runtime() || g.Incarnation != st.incarnation {
		t.Errorf("grant = %+v, session incarnation %d", g, st.incarnation)
	}
	if g.ValidForMs != int(testValidity.Milliseconds()) || g.ValidForMs > 35000 || g.RenewWithin != int(testRenewWithin.Milliseconds()) || g.RenewWithin > 10000 {
		t.Errorf("grant timing = %d ms valid, renew within %d ms", g.ValidForMs, g.RenewWithin)
	}
	if st.members[deck] != "playing" || st.members[grill] != "starting" {
		t.Errorf("members after deck's grant = %v", st.members)
	}
	// A renewal changes nothing more.
	if g2 := f.granted(f.renew(deck, s.ID, f.runtime())); g2.Incarnation != g.Incarnation {
		t.Errorf("a second renewal moved the incarnation %d -> %d", g.Incarnation, g2.Incarnation)
	}

	// A session of another runtime is refused.
	f.rdb.exec(`UPDATE playback_sessions SET runtime_id = uuidv7() WHERE id = $1`, s.ID)
	wantError(t, f.renew(grill, s.ID, f.runtime()), 409, errcode.SessionNotActive)
	f.rdb.exec(`UPDATE playback_sessions SET runtime_id = $2 WHERE id = $1`, s.ID, f.app.runtimeID)

	// A stopping session (a member refused cleanup) is refused, and so is
	// an ended one.
	f.nodes[grill].failStop(refuse(500, "cleanup_failed"))
	r := decodeStop(t, f.stop(s.ID, "", f.admin))
	wantResults(t, r, map[pgtype.UUID]string{deck: "confirmed", grill: "refused"})
	if lc, _ := f.retained(s.ID); lc != "stopping" {
		t.Fatalf("lifecycle after a refused stop = %s", lc)
	}
	wantError(t, f.renew(grill, s.ID, f.runtime()), 409, errcode.SessionNotActive)
	decodeStop(t, f.stop(s.ID, "", f.admin))
	if f.sessionCount() != 0 {
		t.Fatal("the session was not ended")
	}
	wantError(t, f.renew(deck, s.ID, f.runtime()), 409, errcode.SessionNotActive)
	if f.app.sessions.Len() != 0 {
		t.Errorf("an ended session left registry state (%d)", f.app.sessions.Len())
	}
}

// Verifies: IR-PLAY-003 (duplicate event IDs are accepted once; old-runtime,
// ended or stopping events change nothing; events from an older authority
// of the node are stale, the prepare incarnation alone is not),
// FR-AUDIO-016 (the grace starts at detection; repeats never extend it;
// reconnecting clears it), FR-PLAY-011 (local_session_cleared of the
// required source node ends the session), FR-PLAY-007 (the song of the phone
// is shown to everyone with Use while the phone is connected, D-237),
// NFR-OPS-002 (no title or artist in the log), D-067, NFR-PERM-001 (denial)
func TestReportSessionEventWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	party := f.rdb.speakerGroup("Party", deck, grill)
	f.rdb.speakerGroupGrant(f.bertID, party, false)
	s := decodeStarted(t, f.start("speakerGroup", party, f.admin))
	capture := f.capture(s.ID)
	other := grill
	if capture == grill {
		other = deck
	}
	if st := f.state(s.ID); st.source != "waiting" || st.deadline == nil {
		t.Fatalf("source after start = %s %v", st.source, st.deadline)
	}

	// Denials and fencing that change nothing.
	wantError(t, f.call(capture, "/session-events", `{"eventId":"`+uuid.NewString()+`","session":{"sessionId":"`+s.ID+`","runtimeId":"`+f.runtime()+`","incarnation":1},"type":"source_connected"}`, ""), 401, errcode.Unauthenticated)
	other1 := `{"eventId":"` + uuid.NewString() + `","session":{"sessionId":"` + s.ID + `","runtimeId":"` + uuid.NewString() + `","incarnation":1},"type":"source_connected"}`
	wantError(t, f.call(capture, "/session-events", other1, testCredential), 409, errcode.SessionNotActive)
	wantError(t, f.event(capture, uuid.NewString(), 1, "source_connected", uuid.NewString(), ""), 409, errcode.SessionNotActive)
	wantError(t, f.event(capture, s.ID, 1, "bluetooth_pairing_requested", uuid.NewString(), ""), 400, errcode.ValidationFailed)

	// The other member was prepared at incarnation 1 and has no grant yet:
	// its event at incarnation 1 is current for it (D-067 binds intake to
	// the node's own authority, not to every later session change).
	start := f.state(s.ID)
	if start.incarnation <= 1 {
		t.Fatalf("incarnation after activation = %d", start.incarnation)
	}
	checkAnswer(t, f.event(other, s.ID, 1, "output_fault", uuid.NewString(), ""), 204, "")
	if st := f.state(s.ID); st.members[other] != "output_fault" {
		t.Errorf("member after output_fault = %v", st.members)
	}

	// After its grant, the capture node's events at an older incarnation are
	// stale; one newer than the session's is too.
	g := f.granted(f.renew(capture, s.ID, f.runtime()))
	resp := f.event(capture, s.ID, 1, "source_connected", uuid.NewString(), "")
	var stale struct {
		Error struct {
			Code    string
			Details struct{ CurrentIncarnation int }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&stale); err != nil || resp.StatusCode != 409 || stale.Error.Code != string(errcode.StaleIncarnation) ||
		stale.Error.Details.CurrentIncarnation != f.state(s.ID).incarnation {
		t.Errorf("stale event = %d %+v (%v)", resp.StatusCode, stale, err)
	}
	wantError(t, f.event(capture, s.ID, g.Incarnation+100, "source_connected", uuid.NewString(), ""), 409, errcode.StaleIncarnation)
	if st := f.state(s.ID); st.source != "waiting" {
		t.Fatalf("a stale event changed the source to %s", st.source)
	}
	song := map[string]any{"title": "Quiet Title", "artist": "Quiet Artist"}
	const songJSON = `{"title":"Quiet Title","artist":"Quiet Artist"}`
	f.track(capture, s.ID, g.Incarnation, songJSON)
	f.wantTrack("while the source is waiting", s.ID, nil)

	// source_connected moves the source to connected and clears the deadline;
	// its repeat is accepted without effect.
	connected := uuid.NewString()
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "source_connected", connected, ""), 204, "")
	st := f.state(s.ID)
	if st.source != "connected" || st.deadline != nil {
		t.Errorf("after source_connected: %s %v", st.source, st.deadline)
	}
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "source_connected", connected, ""), 204, "")
	if again := f.state(s.ID); again.incarnation != st.incarnation {
		t.Errorf("a repeated event changed the session (%d -> %d)", st.incarnation, again.incarnation)
	}

	// The phone's song: shown, published once per change, no new incarnation.
	var pgSid pgtype.UUID
	_ = pgSid.Scan(s.ID)
	songChanged := changed(events.ResourcePlaybackSession, pgSid)
	received(f.adminSub)
	received(f.bertSub)
	before := f.state(s.ID).incarnation
	f.track(other, s.ID, 1, songJSON)
	f.wantTrack("from a receiver", s.ID, nil)
	expect(t, "anna", f.adminSub)
	first := uuid.NewString()
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "bluetooth_track_changed", first, `,"track":`+songJSON), 204, "")
	f.wantTrack("after the first song", s.ID, song)
	f.track(capture, s.ID, g.Incarnation, songJSON)
	expect(t, "anna", f.adminSub, songChanged) // not for the unchanged value
	expect(t, "bert", f.bertSub, songChanged)
	f.track(capture, s.ID, g.Incarnation, `{"title":"Quiet Second"}`)
	f.wantTrack("after a song without an artist", s.ID, map[string]any{"title": "Quiet Second"})
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "bluetooth_track_changed", first, `,"track":`+songJSON), 204, "")
	f.wantTrack("after a repeated event ID", s.ID, map[string]any{"title": "Quiet Second"})
	f.track(capture, s.ID, g.Incarnation, `{}`)
	f.wantTrack("after an empty track", s.ID, nil)
	expect(t, "anna", f.adminSub, songChanged, songChanged)

	// Hostile text is cleaned; what is invalid is refused without its value.
	f.loose = true
	long := strings.Repeat("ü", 200)
	for _, tc := range []struct {
		name, track string
		want        map[string]any
	}{
		{"control characters", `{"title":"\u0000 Quiet\u001b\n\u202e Song\u0007 ","artist":"\t\u200b "}`, map[string]any{"title": "Quiet Song"}},
		{"nothing left", `{"title":"\u0001","artist":"   "}`, nil},
		{"invalid UTF-8", "{\"title\":\"Quiet\xff\",\"artist\":\"\\ud800Quiet\"}", map[string]any{"title": "Quiet\ufffd", "artist": "\ufffdQuiet"}},
		{"the longest value", `{"title":"` + long + `"}`, map[string]any{"title": long}},
	} {
		f.track(capture, s.ID, g.Incarnation, tc.track)
		f.wantTrack(tc.name, s.ID, tc.want)
	}
	f.track(capture, s.ID, g.Incarnation, songJSON)
	for _, tc := range []struct{ typ, extra, field, problem string }{
		{"bluetooth_track_changed", ``, "/track", ProblemRequired},
		{"output_recovered", `,"track":` + songJSON, "/track", ProblemNotAllowed},
		{"bluetooth_track_changed", `,"track":{"title":"Quiet` + long + `"}`, "/track/title", ProblemTooLong},
		{"bluetooth_track_changed", `,"track":{"artist":"Quiet` + long + `"}`, "/track/artist", ProblemTooLong},
		{"bluetooth_track_changed", `,"track":{"title":""}`, "/track/title", ProblemTooShort},
	} {
		resp := f.event(capture, s.ID, g.Incarnation, tc.typ, uuid.NewString(), tc.extra)
		raw, err := io.ReadAll(resp.Body)
		if body := string(raw); err != nil || resp.StatusCode != 400 || !strings.Contains(body, string(errcode.ValidationFailed)) ||
			!strings.Contains(body, `"`+tc.field+`"`) || !strings.Contains(body, `"`+tc.problem+`"`) || strings.Contains(body, "Quiet") {
			t.Errorf("%s%.40s = %d %s (%v), want 400 %s %s", tc.typ, tc.extra, resp.StatusCode, body, err, tc.field, tc.problem)
		}
	}
	f.loose = false
	f.wantTrack("after refused events", s.ID, song)
	if after := f.state(s.ID).incarnation; after != before {
		t.Errorf("songs moved the incarnation %d -> %d", before, after)
	}

	// A source event from a node that is not the capture node has no effect.
	checkAnswer(t, f.event(other, s.ID, 1, "source_disconnected", uuid.NewString(), ""), 204, "")
	if again := f.state(s.ID); again.source != "connected" {
		t.Errorf("a receiver's source event moved the source to %s", again.source)
	}

	// source_disconnected starts the grace at detection, 5 s before sending.
	sent := f.clock.Now()
	lost := uuid.NewString()
	// A loss that is not stored leaves the song; the node's retry counts.
	f.rdb.exec(`CREATE FUNCTION refuse_loss() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
	f.rdb.exec(`CREATE CONSTRAINT TRIGGER refuse_loss AFTER UPDATE ON playback_sessions
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_loss()`)
	resp = f.event(capture, s.ID, g.Incarnation, "source_disconnected", lost, `,"detectedAgoMs":5000`)
	f.rdb.exec(`DROP TRIGGER refuse_loss ON playback_sessions`)
	wantError(t, resp, http.StatusInternalServerError, errcode.InternalError)
	f.wantTrack("after a loss that was not stored", s.ID, song)
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "source_disconnected", lost, `,"detectedAgoMs":5000`), 204, "")
	st = f.state(s.ID)
	if want := sent.Add(-5 * time.Second).Add(config.DefaultReconnectGrace); st.source != "reconnect_wait" || st.deadline == nil || !st.deadline.Equal(want) {
		t.Errorf("after source_disconnected: %s %v, want reconnect_wait until %v", st.source, st.deadline, want)
	}
	f.wantTrack("after source_disconnected", s.ID, nil)
	f.track(capture, s.ID, g.Incarnation, songJSON)
	f.wantTrack("during the grace", s.ID, nil)
	// Neither the repeat nor a later report of the same loss extends it.
	f.clock.Advance(10 * time.Second)
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "source_disconnected", lost, ""), 204, "")
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "source_disconnected", uuid.NewString(), ""), 204, "")
	if again := f.state(s.ID); again.deadline == nil || !again.deadline.Equal(*st.deadline) {
		t.Errorf("a repeated loss moved the grace to %v", again.deadline)
	}
	// The phone comes back within the grace.
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "source_connected", uuid.NewString(), ""), 204, "")
	if st = f.state(s.ID); st.source != "connected" || st.deadline != nil {
		t.Errorf("after reconnecting: %s %v", st.source, st.deadline)
	}
	f.wantTrack("after reconnecting", s.ID, nil)
	f.track(capture, s.ID, g.Incarnation, songJSON)
	f.wantTrack("sent again after reconnecting", s.ID, song)
	// output_recovered makes the faulted member playing again.
	checkAnswer(t, f.event(other, s.ID, 1, "output_recovered", uuid.NewString(), ""), 204, "")
	if st = f.state(s.ID); st.members[other] != "playing" {
		t.Errorf("member after output_recovered = %v", st.members)
	}

	// The required source node clears its session: the session ends through
	// the end-session routine.
	checkAnswer(t, f.event(capture, s.ID, g.Incarnation, "local_session_cleared", uuid.NewString(), ""), 204, "")
	if st = f.state(s.ID); st.source != "source_error" || st.deadline == nil {
		t.Errorf("after the source node cleared: %s %v", st.source, st.deadline)
	}
	f.wantTrack("after the source node cleared", s.ID, nil)
	f.nodes[deck].takeCalls()
	f.nodes[grill].takeCalls()
	f.deadlines.Pass(t.Context(), f.clock.Now, discard())
	if f.sessionCount() != 0 || f.app.sessions.Len() != 0 {
		t.Fatalf("session not ended: %d rows, registry %d", f.sessionCount(), f.app.sessions.Len())
	}
	if !f.stopCalled(deck) || !f.stopCalled(grill) {
		t.Error("a member was not asked to stop")
	}
	// An event for the ended session changes nothing and creates no state.
	wantError(t, f.event(capture, s.ID, g.Incarnation, "source_connected", uuid.NewString(), ""), 409, errcode.SessionNotActive)
	if f.app.sessions.Len() != 0 {
		t.Error("a late event recreated registry state")
	}

	// source_failed clears the song too.
	f.online(deck)
	f.online(grill)
	s = decodeStarted(t, f.start("speakerGroup", party, f.admin))
	capture = f.capture(s.ID)
	checkAnswer(t, f.event(capture, s.ID, 1, "source_connected", uuid.NewString(), ""), 204, "")
	f.track(capture, s.ID, 1, songJSON)
	f.wantTrack("in the second session", s.ID, song)
	checkAnswer(t, f.event(capture, s.ID, 1, "source_failed", uuid.NewString(), ""), 204, "")
	f.wantTrack("after source_failed", s.ID, nil)

	// The log has lines (the refused credential above), none with a song.
	f.logMu.Lock()
	defer f.logMu.Unlock()
	if out := f.logs.String(); out == "" || strings.Contains(out, "Quiet") {
		t.Errorf("log = %q, want lines without a title or artist", out)
	}
}

// Verifies: IR-PLAY-003 ("Missing initial readiness beyond the configured
// wait initiates normal ending"), FR-AUDIO-002 (a pairing attempt is
// recorded for the starter, bounded by the source deadline), FR-AUDIO-016
// (grace expiry, counted from detection, initiates normal ending),
// D-044
func TestSessionDeadlinesWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newAuthorityFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{})
	grill := f.speaker("Grill", pgtype.UUID{})
	ctx := t.Context()

	// Source wait: a pairing request is recorded, nothing ends before the
	// deadline, and the session ends once it passed.
	s := decodeStarted(t, f.start("speaker", deck, f.admin))
	wait := f.state(s.ID)
	attempt := uuid.New()
	checkAnswer(t, f.event(deck, s.ID, 1, "bluetooth_pairing_requested", uuid.NewString(),
		`,"detectedAgoMs":1000,"pairing":{"attemptId":"`+attempt.String()+`","comparisonCode":"123456"}`), 204, "")
	sid := uuid.MustParse(s.ID)
	a, ok := f.app.sessions.Pairing(sid, f.clock.Now())
	if !ok || a.AttemptID != attempt || a.ComparisonCode != "123456" || a.StarterUserID != store.UUIDOf(f.adminID) ||
		!a.ExpiresAt.Equal(f.clock.Now().Add(-time.Second).Add(pairingAttemptLimit)) || a.ExpiresAt.After(*wait.deadline) {
		t.Errorf("pairing attempt = %+v, %v", a, ok)
	}
	f.clock.Advance(config.DefaultSourceWait - time.Second)
	f.deadlines.Pass(ctx, f.clock.Now, discard())
	if f.sessionCount() != 1 {
		t.Fatal("the session ended before its source deadline")
	}
	f.nodes[deck].takeCalls()
	f.clock.Advance(time.Second)
	f.deadlines.Pass(ctx, f.clock.Now, discard())
	f.waitGone(s.ID)
	if !f.stopCalled(deck) || f.app.sessions.Len() != 0 {
		t.Error("the expired session was not stopped and forgotten")
	}

	// Reconnect grace through the running job: the loss was detected a full
	// grace before it was sent, so the event's kick ends the session.
	done := make(chan struct{})
	jobCtx, stop := context.WithCancel(ctx)
	go func() { defer close(done); f.deadlines.Run(jobCtx, f.clock.Now, discard()) }()
	t.Cleanup(func() { stop(); <-done })
	f.online(grill) // its last heartbeat is older than the offline timeout now
	s = decodeStarted(t, f.start("speaker", grill, f.admin))
	g := f.granted(f.renew(grill, s.ID, f.runtime()))
	checkAnswer(t, f.event(grill, s.ID, g.Incarnation, "source_connected", uuid.NewString(), ""), 204, "")
	if st := f.state(s.ID); st.lifecycle != "active" || st.source != "connected" {
		t.Fatalf("session before the loss: %+v", st)
	}
	f.nodes[grill].takeCalls()
	grace := strconv.Itoa(int(config.DefaultReconnectGrace.Milliseconds()))
	checkAnswer(t, f.event(grill, s.ID, g.Incarnation, "source_disconnected", uuid.NewString(), `,"detectedAgoMs":`+grace), 204, "")
	f.waitGone(s.ID)
	if !f.stopCalled(grill) {
		t.Error("the member was not asked to stop after the grace")
	}
}
