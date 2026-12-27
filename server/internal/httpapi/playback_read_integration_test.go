//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/playback"
	"github.com/KoenigLukas/motif/server/internal/store"
)

// The session reads and the playback state of the speaker, room and group
// views against real PostgreSQL (A5.7).

// readJSON decodes a 200 answer into a generic value.
func readJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	checkAnswer(t, resp, 200, "")
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// playbackOf reads the list at path as d and returns the playback of the
// item with the given ID. Speaker lists go through plain (the oneOf of
// roomAssignment, see speakerFixture.plain); the others are validated.
func (f *startFixture) playbackOf(path string, d device, id pgtype.UUID) map[string]any {
	f.t.Helper()
	var resp *http.Response
	if path == "/speakers" {
		resp = f.plain("GET", path, "", d)
	} else {
		resp = do(f.t, f.loose, "GET", f.srv.URL+"/api/v1"+path, "", cookie(access(d.access)))
	}
	items, _ := readJSON(f.t, resp)["items"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		if m["id"] == id.String() {
			pb, _ := m["playback"].(map[string]any)
			return pb
		}
	}
	f.t.Fatalf("%s as a user lists no %s", path, id)
	return nil
}

func (f *startFixture) sessionList(d device) []any {
	f.t.Helper()
	resp := do(f.t, f.loose, "GET", f.srv.URL+"/api/v1/playback/sessions", "", cookie(access(d.access)))
	items, _ := readJSON(f.t, resp)["items"].([]any)
	return items
}

func (f *startFixture) sessionGet(id string, d device) *http.Response {
	f.t.Helper()
	return f.get("/playback/sessions/"+id, d)
}

func wantState(t *testing.T, what string, pb map[string]any, state, session string) {
	t.Helper()
	got, _ := pb["sessionId"].(string)
	if pb["state"] != state || got != session {
		t.Errorf("%s playback = %v, want state %s session %q", what, pb, state, session)
	}
}

// Verifies: FR-PLAY-007 (list shows only sessions with Use on the origin;
// get is 404 without Use and for an unknown session; the pairing attempt is
// the starter's only, the song of the phone everyone's who may read the
// session and only while the source is connected, D-237; speaker, room and group views report starting, playing
// and idle, and busy without identity for a caller without Use on the
// origin), IR-PLAY-003 (a Bluetooth session waiting for its source is
// starting), NFR-PERM-001 (denial)
func TestPlaybackReadsWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	deck := f.speaker("Deck", patio, true)
	grill := f.speaker("Grill", patio, true)
	lamp := f.speaker("Lamp", pgtype.UUID{}, true)
	mix := f.rdb.speakerGroup("Mix", grill, lamp)
	f.rdb.roomGrant(f.bertID, patio, false)
	f.rdb.speakerGrant(f.caraID, grill, false)
	f.rdb.speakerGroupGrant(f.doraID, mix, false)

	// Nothing plays: idle everywhere, no sessions listed.
	wantState(t, "idle speaker", f.playbackOf("/speakers", f.admin, deck), "idle", "")
	wantState(t, "idle room", f.playbackOf("/rooms", f.admin, patio), "idle", "")
	if got := f.sessionList(f.admin); len(got) != 0 {
		t.Fatalf("sessions = %v", got)
	}
	checkAnswer(t, f.sessionGet(uuid.NewString(), f.admin), 404, errcode.NotFound)

	// Bert starts a Bluetooth session on Patio: lifecycle active, source
	// waiting, members starting.
	s := decodeStarted(t, f.start("room", patio, f.bert))
	if s.Lifecycle != "active" || s.SourceStatus != "waiting" {
		t.Fatalf("session = %+v", s)
	}

	// Listing: users with Use on the origin see it, others do not.
	for name, d := range map[string]device{"admin": f.admin, "bert": f.bert} {
		if got := f.sessionList(d); len(got) != 1 {
			t.Errorf("%s lists %d sessions, want 1", name, len(got))
		}
	}
	for name, d := range map[string]device{"erin": f.erin, "cara": f.cara, "dora": f.dora} {
		if got := f.sessionList(d); len(got) != 0 {
			t.Errorf("%s lists %v, want none", name, got)
		}
	}
	checkAnswer(t, do(t, f.loose, "GET", f.srv.URL+"/api/v1/playback/sessions", "", nil), 401, errcode.Unauthenticated)

	// Get: the same rule; no Use is as unknown.
	for _, d := range []device{f.admin, f.bert} {
		got := readJSON(t, f.sessionGet(s.ID, d))
		if got["id"] != s.ID || got["lifecycle"] != "active" || got["sourceStatus"] != "waiting" {
			t.Errorf("session = %v", got)
		}
		// originName is the origin's current name; a live session has no endReason.
		if got["originName"] != "Patio" || got["endReason"] != nil {
			t.Errorf("originName = %v, endReason = %v", got["originName"], got["endReason"])
		}
	}
	// The name follows a rename of the origin, also in the list.
	f.rdb.exec(`UPDATE rooms SET name = 'Terrace' WHERE id = $1`, patio)
	if items := f.sessionList(f.bert); len(items) != 1 || items[0].(map[string]any)["originName"] != "Terrace" {
		t.Errorf("listed originName = %v", items)
	}
	for name, d := range map[string]device{"erin": f.erin, "cara": f.cara, "dora": f.dora} {
		resp := f.sessionGet(s.ID, d)
		if resp.StatusCode != 404 {
			t.Errorf("%s: get status = %d, want 404", name, resp.StatusCode)
		}
	}
	checkAnswer(t, f.sessionGet("not-an-id", f.admin), 400, errcode.InvalidRequest)

	// The pairing attempt is the starter's.
	f.app.sessions.SetPairing(uuid.MustParse(s.ID), playback.PairingAttempt{
		AttemptID: uuid.New(), ComparisonCode: "123456", ExpiresAt: f.clock.Now().Add(time.Minute), StarterUserID: store.UUIDOf(f.bertID),
	})
	if got := readJSON(t, f.sessionGet(s.ID, f.bert))["bluetoothPairing"]; got == nil {
		t.Error("the starter does not see the pairing attempt")
	}
	if got := readJSON(t, f.sessionGet(s.ID, f.admin))["bluetoothPairing"]; got != nil {
		t.Errorf("an administrator sees the pairing attempt: %v", got)
	}
	for _, d := range f.sessionList(f.admin) {
		if m, _ := d.(map[string]any); m["bluetoothPairing"] != nil {
			t.Errorf("list shows the pairing attempt to a non-starter: %v", m)
		}
	}
	if items := f.sessionList(f.bert); len(items) != 1 || items[0].(map[string]any)["bluetoothPairing"] == nil {
		t.Errorf("list hides the pairing attempt from the starter: %v", items)
	}

	// The song is everyone's with Use, and gone with the source, also when no
	// event of the node ended it (a lapse, a node gone offline).
	f.app.sessions.SetBluetoothTrack(uuid.MustParse(s.ID), playback.BluetoothTrack{Artist: "Band"})
	for _, tc := range []struct {
		lifecycle, source string
		shown             bool
	}{
		{"active", "connected", true}, {"active", "reconnect_wait", false}, {"active", "source_error", false},
		{"stopping", "connected", false}, {"active", "waiting", false},
	} {
		f.rdb.exec(`UPDATE playback_sessions SET lifecycle = $1, source_status = $2`, tc.lifecycle, tc.source)
		for _, d := range []device{f.bert, f.admin} {
			seen := []any{readJSON(t, f.sessionGet(s.ID, d))}
			for _, v := range append(seen, f.sessionList(d)...) {
				track, _ := v.(map[string]any)["bluetoothTrack"].(map[string]any)
				if _, titled := track["title"]; (track["artist"] == "Band") != tc.shown || titled {
					t.Errorf("%s/%s: bluetoothTrack = %v, want shown %v", tc.lifecycle, tc.source, track, tc.shown)
				}
			}
		}
	}

	// States while starting: room, its speakers, a group holding one of
	// them. Cara has Use on Grill only (busy, volume shown), Dora on Mix
	// only (busy).
	wantState(t, "room as bert", f.playbackOf("/rooms", f.bert, patio), "starting", s.ID)
	wantState(t, "speaker as admin", f.playbackOf("/speakers", f.admin, deck), "starting", s.ID)
	wantState(t, "group as admin", f.playbackOf("/speaker-groups", f.admin, mix), "starting", s.ID)
	wantState(t, "idle speaker in no session", f.playbackOf("/speakers", f.admin, lamp), "idle", "")
	pb := f.playbackOf("/speakers", f.cara, grill)
	wantState(t, "speaker as cara", pb, "busy", "")
	if pb["origin"] != nil {
		t.Errorf("busy speaker shows its origin: %v", pb)
	}
	if v, _ := pb["sessionVolume"].(map[string]any); v["individualVolume"] != float64(40) || v["outputVolume"] != float64(40) {
		t.Errorf("busy speaker sessionVolume = %v", pb["sessionVolume"])
	}
	wantState(t, "group as dora", f.playbackOf("/speaker-groups", f.dora, mix), "busy", "")
	pb = f.playbackOf("/speakers", f.admin, deck)
	if o, _ := pb["origin"].(map[string]any); o["kind"] != "room" || o["id"] != patio.String() {
		t.Errorf("speaker origin = %v", pb["origin"])
	}
	if pb["sessionVolume"] != nil {
		t.Errorf("a starting speaker shows sessionVolume: %v", pb["sessionVolume"])
	}

	// Once the members play, everything reads playing.
	f.rdb.exec(`UPDATE session_members SET member_status = 'playing'`)
	wantState(t, "room playing", f.playbackOf("/rooms", f.bert, patio), "playing", s.ID)
	pb = f.playbackOf("/speakers", f.admin, grill)
	wantState(t, "speaker playing", pb, "playing", s.ID)
	if v, _ := pb["sessionVolume"].(map[string]any); v["individualVolume"] != float64(40) || v["outputVolume"] != float64(40) {
		t.Errorf("playing speaker sessionVolume = %v", pb["sessionVolume"])
	}
	wantState(t, "group playing", f.playbackOf("/speaker-groups", f.admin, mix), "playing", s.ID)
	wantState(t, "group as dora playing", f.playbackOf("/speaker-groups", f.dora, mix), "busy", "")
	if got := f.playbackOf("/speakers", f.admin, lamp)["state"]; got != "idle" {
		t.Errorf("lamp = %v", got)
	}
}

// Verifies: FR-ROOM-008 and FR-SPKR-003 (an affected room with a session
// refuses naming it; a speaker busy in a session that targets no affected
// room can still change room)
func TestRoomChangesRefusedWhileRoomPlaysWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	patio := f.rdb.room("Patio")
	hall := f.rdb.room("Hall")
	deck := f.speaker("Deck", patio, true)
	lamp := f.speaker("Lamp", pgtype.UUID{}, true)
	free := f.speaker("Free", pgtype.UUID{}, true)
	decodeStarted(t, f.start("speaker", lamp, f.admin))
	patioSession := decodeStarted(t, f.start("room", patio, f.admin))

	conflict := func(resp *http.Response, session string) {
		t.Helper()
		if resp.StatusCode != 409 {
			t.Fatalf("status = %d, want 409", resp.StatusCode)
		}
		var e struct {
			Error struct {
				Code    string
				Details struct{ SessionID string }
			}
		}
		if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Error.Code != string(errcode.TargetPlaying) || e.Error.Details.SessionID != session {
			t.Errorf("error = %+v, want target_playing naming %s", e.Error, session)
		}
	}

	// An affected room with a session refuses, naming it.
	conflict(f.send("POST", "/rooms/"+hall.String()+"/members", memberBody([]pgtype.UUID{deck, free}, nil), f.admin), patioSession.ID)
	conflict(f.send("PATCH", "/speakers/"+deck.String(), `{"roomId":null}`, f.admin), patioSession.ID)
	conflict(f.send("PATCH", "/speakers/"+free.String(), `{"roomId":"`+patio.String()+`"}`, f.admin), patioSession.ID)
	if r := f.roomOf(deck); r == nil || *r != patio.String() {
		t.Errorf("Deck room = %v, want Patio", r)
	}
	if r := f.roomOf(free); r != nil {
		t.Errorf("Free moved to room %s", *r)
	}

	// Lamp is busy in a session of its own that targets no affected room:
	// it may change room (FR-SPKR-003, D-054).
	checkAnswer(t, f.send("POST", "/rooms/"+hall.String()+"/members", memberBody([]pgtype.UUID{lamp}, nil), f.admin), 200, "")
	if r := f.roomOf(lamp); r == nil || *r != hall.String() {
		t.Errorf("Lamp room = %v, want Hall", r)
	}
	checkAnswer(t, f.plain("PATCH", "/speakers/"+lamp.String(), `{"roomId":null}`, f.admin), 200, "")
	if r := f.roomOf(lamp); r != nil {
		t.Errorf("Lamp room = %s, want none", *r)
	}

	// After the room session ends, Deck may move.
	checkAnswer(t, f.stop(patioSession.ID, "", f.admin), 200, "")
	checkAnswer(t, f.send("POST", "/rooms/"+hall.String()+"/members", memberBody([]pgtype.UUID{deck}, nil), f.admin), 200, "")
	if r := f.roomOf(deck); r == nil || *r != hall.String() {
		t.Errorf("Deck room = %v, want Hall", r)
	}
}

// Verifies: FR-PLAY-007 (get and list show one state of a session: a member
// that starts to play while the session is read never appears with the
// incarnation from before, which the next change would be refused for, D-067)
func TestSessionReadIsOneSnapshotWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newStartFixture(t)
	deck := f.speaker("Deck", pgtype.UUID{}, true)
	s := decodeStarted(t, f.start("speaker", deck, f.admin))
	reads := map[string]func() map[string]any{
		"getPlaybackSession": func() map[string]any { return readJSON(t, f.sessionGet(s.ID, f.admin)) },
		"listPlaybackSessions": func() map[string]any {
			items := f.sessionList(f.admin)
			if len(items) != 1 {
				t.Errorf("%d sessions, want 1", len(items))
				return nil
			}
			return items[0].(map[string]any) //nolint:forcetypeassert // contract shape
		},
	}
	for name, read := range reads {
		f.rdb.exec(`UPDATE session_members SET member_status = 'starting' WHERE session_id = $1`, s.ID)
		before := readJSON(t, f.sessionGet(s.ID, f.admin))["incarnation"]
		// The members are locked, so the read stops after the session's row.
		tx, err := f.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`LOCK TABLE session_members IN ACCESS EXCLUSIVE MODE`,
			`UPDATE session_members SET member_status = 'playing'`,
			`UPDATE playback_sessions SET incarnation = incarnation + 1`,
		} {
			if _, err := tx.Exec(t.Context(), q); err != nil {
				t.Fatal(err)
			}
		}
		got := make(chan map[string]any, 1)
		go func() { got <- read() }()
		f.waitForLockWait()
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		v := <-got
		members, _ := v["members"].([]any)
		if len(members) != 1 {
			t.Fatalf("%s: members = %v", name, members)
		}
		status := members[0].(map[string]any)["status"] //nolint:forcetypeassert // contract shape
		if old := v["incarnation"] == before; old != (status == "starting") {
			t.Errorf("%s: incarnation %v (before: %v) with a member %v, want both from one state", name, v["incarnation"], before, status)
		}
	}
}
