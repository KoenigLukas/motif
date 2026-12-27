//go:build integration

package httpapi

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/speakerlogs"
)

func (f *speakerFixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// removeSpeaker through the real HTTP stack against real PostgreSQL: online
// and offline speakers, cascades, credential revoked, liveness forgotten,
// logs deleted, events, denial cases and the session rule.
//
// Verifies: FR-SPKR-004 (works online and offline; credential, grants,
// groups, position gone), FR-SPKR-005, FR-PLAY-003, D-036 (Use on the target
// of a session the speaker is in), FR-PERM-004 (Use without Manage 403, no
// Use 404, event to former rights holders), NFR-PERM-001 (denials change
// nothing), FR-DISC-004 (heartbeat after removal 404, liveness entry gone)
func TestRemoveSpeakerWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	logs, err := speakerlogs.Open(speakerlogs.Options{Directory: filepath.Join(t.TempDir(), "logs"), MaxFileMiB: 1, KeptFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })
	f.app.speakerLogs = logs

	// An online speaker with a node certificate, in a room, a group and a plan.
	nd := speakerDB{t: t, pool: f.pool, keyed: f.keyed}
	certs := newNodeCerts(t)
	kitchen := nd.speaker(certs.adopted, "adopted", "Kitchen", testCredential)
	room := d.room("Ground floor")
	d.exec(`UPDATE speakers SET room_id = $1 WHERE id = $2`, room, kitchen)
	d.exec(`INSERT INTO room_plans (room_id, width, height, updated_at) VALUES ($1, 100, 100, now())`, room)
	d.exec(`INSERT INTO speaker_positions (speaker_id, room_id, x, y) VALUES ($1, $2, 5, 5)`, kitchen, room)
	d.speakerGroup("Party", kitchen)
	d.speakerGrant(f.bertID, kitchen, true) // Use and Manage
	d.speakerGrant(f.caraID, kitchen, false)
	d.roomGrant(f.doraID, room, false) // Use via the room, nothing else
	hall := d.speaker("Hall", "adopted", pgtype.UUID{})
	d.speakerGrant(f.bertID, hall, true)
	// dora has Use on the kitchen through the room: 403 below. erin: no rights.

	nf := &nodeFixture{}
	nf.handler = NewClient(ClientOptions{Pool: f.pool, Keyed: f.keyed, Liveness: f.app.liveness})
	nf.srv, nf.c = tlsServer(t, nf.handler, "client-api.yaml", &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert})
	heartbeat := func() *http.Response {
		return do(t, nf.as(t, certs.adopted), http.MethodPost, nf.srv.URL+"/client/v1/heartbeats", "", bearer(testCredential))
	}
	kid := uuid.UUID(kitchen.Bytes)
	logLine := func() {
		if err := logs.Append(kid, time.Now(), []speakerlogs.Line{{Level: "info", Text: "x"}}); err != nil {
			t.Fatal(err)
		}
	}
	checkAnswer(t, heartbeat(), 200, "")
	logLine()
	if !f.app.liveness.Online(kid) {
		t.Fatal("not online after a heartbeat")
	}
	received(f.adminSub)
	received(f.bertSub)
	received(f.caraSub)
	received(f.erinSub)

	path := "/speakers/" + kitchen.String()
	stored := func() int { return f.count(`SELECT count(*) FROM speakers WHERE id = $1`, kitchen) }

	// Denials: nothing is removed.
	checkAnswer(t, f.plain("DELETE", path, "", device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.plain("DELETE", path, "", f.erin), 404, errcode.NotFound)  // no Use
	checkAnswer(t, f.plain("DELETE", path, "", f.cara), 403, errcode.Forbidden) // Use only
	checkAnswer(t, f.plain("DELETE", path, "", f.dora), 403, errcode.Forbidden) // Use via room only
	checkAnswer(t, f.plain("DELETE", "/speakers/"+uuid.NewString(), "", f.admin), 404, errcode.NotFound)
	if stored() != 1 || !f.app.liveness.Online(kid) {
		t.Fatal("a denied removal changed the speaker")
	}

	// A session the speaker is in, started from the room: Manage on the
	// speaker is not enough, Use on the room is needed (D-036).
	sess := d.id(`INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_room_id, source, display_name, lifecycle,
			source_status, coordinator, master_volume, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Test', 'active', 'ok', 'server', 50, now()) RETURNING id`, room)
	d.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at) VALUES ($1, $2, 'ok', 50, 'speaker', $2, now())`, sess, kitchen)
	checkAnswer(t, f.plain("DELETE", path, "", f.bert), 403, errcode.Forbidden)
	if stored() != 1 {
		t.Fatal("a refused removal deleted the speaker")
	}
	d.exec(`DELETE FROM session_members`)
	d.exec(`DELETE FROM playback_sessions`)

	// Removal of the online speaker.
	resp := f.plain("DELETE", path, "", f.bert)
	checkAnswer(t, resp, 200, "")
	var body map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if v, ok := body["stoppedSession"]; !ok || string(v) != "null" {
		t.Errorf("stoppedSession = %s, %v; want null", v, ok)
	}
	if stored() != 0 || f.count(`SELECT count(*) FROM speaker_grants WHERE speaker_id = $1`, kitchen) != 0 ||
		f.count(`SELECT count(*) FROM speaker_group_members WHERE speaker_id = $1`, kitchen) != 0 ||
		f.count(`SELECT count(*) FROM speaker_positions WHERE speaker_id = $1`, kitchen) != 0 {
		t.Error("row, grants, group memberships or position remain")
	}
	if f.app.liveness.Online(kid) {
		t.Error("liveness entry remains")
	}
	if got, err := logs.Tail(kid, 10); err != nil || len(got) != 0 {
		t.Errorf("logs after removal = %v, %v", got, err)
	}
	checkAnswer(t, heartbeat(), 404, errcode.NotFound) // credential and identity gone
	if f.app.liveness.Online(kid) {
		t.Error("a heartbeat after removal made the speaker online")
	}
	checkAnswer(t, f.plain("DELETE", path, "", f.admin), 404, errcode.NotFound) // twice
	expect(t, "anna", f.adminSub, deleted(events.ResourceSpeaker, kitchen))
	expect(t, "bert", f.bertSub, deleted(events.ResourceSpeaker, kitchen))
	expect(t, "cara", f.caraSub, deleted(events.ResourceSpeaker, kitchen))
	expect(t, "erin", f.erinSub)

	// An offline speaker, removed by an administrator; the other speaker stays.
	if f.app.liveness.Online(uuid.UUID(hall.Bytes)) {
		t.Fatal("hall online")
	}
	checkAnswer(t, f.plain("DELETE", "/speakers/"+hall.String(), "", f.admin), 200, "")
	if f.count(`SELECT count(*) FROM speakers`) != 0 {
		t.Errorf("speakers left = %d", f.count(`SELECT count(*) FROM speakers`))
	}
	expect(t, "bert", f.bertSub, deleted(events.ResourceSpeaker, hall))
	expect(t, "anna", f.adminSub, deleted(events.ResourceSpeaker, hall))
}

// Verifies: FR-SPKR-005 ("Authorized removal ends the session first": a
// session started from the speaker's room is ended first, the unreachable
// node reported unconfirmed), FR-PLAY-003, D-036, D-048
func TestRemoveSpeakerInSessionWithUseOnTargetEndsIt(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	d := f.rdb
	room := d.room("Room")
	sp := d.speaker("Kitchen", "adopted", room)
	sess := d.id(`INSERT INTO playback_sessions (id, runtime_id, incarnation, origin_room_id, source, display_name, lifecycle,
			source_status, coordinator, master_volume, started_at)
		VALUES (uuidv7(), uuidv7(), 1, $1, 'file', 'Test', 'active', 'ok', 'server', 50, now()) RETURNING id`, room)
	d.exec(`INSERT INTO session_members (session_id, speaker_id, member_status, individual_volume, joined_kind, joined_id, joined_at) VALUES ($1, $2, 'ok', 50, 'speaker', $2, now())`, sess, sp)
	resp := f.plain("DELETE", "/speakers/"+sp.String(), "", f.admin)
	checkAnswer(t, resp, 200, "")
	var body struct {
		StoppedSession *struct {
			SessionID string
			Members   []struct{ SpeakerID, Result string }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if s := body.StoppedSession; s == nil || s.SessionID != sess.String() || len(s.Members) != 1 ||
		s.Members[0].SpeakerID != sp.String() || s.Members[0].Result != "unconfirmed" {
		t.Errorf("stoppedSession = %+v", body.StoppedSession)
	}
	if f.count(`SELECT count(*) FROM speakers WHERE id = $1`, sp) != 0 || f.count(`SELECT count(*) FROM playback_sessions`) != 0 {
		t.Error("the speaker or the session remains")
	}
}
