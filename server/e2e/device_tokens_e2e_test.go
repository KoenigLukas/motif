//go:build e2e

package e2e

import "testing"

// Verifies: FR-AUTH-017 (A program plays with its token; The user removes a
// program), FR-PLAY-001, NFR-SEC-002 (the Origin rule holds for a program too)
func TestDeviceTokenSmoke(t *testing.T) {
	t.Parallel()
	f := newPlaybackFixture(t)
	roomID := mustCreate(f, "/rooms", map[string]any{"name": "Kitchen"}, "createRoom")
	sp := f.addSpeaker("Shelf")
	f.admin.want(f.admin.send("POST", "/rooms/"+roomID+"/members", map[string]any{"addSpeakerIds": []string{sp.speakerID}}, nil), 200, "", "changeRoomMembers")

	program := newBrowser(t, f.dir, f.httpsPort, f.origin)
	issued := program.send("POST", "/auth/device-tokens", map[string]any{"username": "e2eadmin", "password": "admin-pass-1", "name": "Home Assistant"}, nil)
	if issued.status != 201 || issued.str("token") == "" {
		t.Fatalf("createDeviceToken answered %d %q", issued.status, issued.code())
	}
	if c := program.cookies(); len(c) != 0 {
		t.Errorf("createDeviceToken set %d cookies", len(c))
	}
	program.token = issued.str("token")

	rooms := program.want(program.send("GET", "/rooms", nil, nil), 200, "", "listRooms with the token")
	if items, _ := rooms.body["items"].([]any); len(items) != 1 {
		t.Errorf("listRooms = %v, want the one room", rooms.body)
	}
	start := map[string]any{"target": map[string]any{"kind": "room", "id": roomID}, "source": map[string]any{"kind": "bluetooth"}}
	other := "https://example.org"
	program.want(program.send("POST", "/playback/sessions", start, &other), 403, "origin_rejected", "startPlayback from another origin")
	session := program.want(program.send("POST", "/playback/sessions", start, nil), 201, "", "startPlayback with the token")
	f.waitPlaying(session.str("id"), 1)
	program.want(program.send("GET", "/users", nil, nil), 401, "unauthenticated", "listUsers with the token")

	f.admin.want(f.admin.send("DELETE", "/me/device-tokens/"+issued.str("id"), nil, nil), 204, "", "revokeMyDeviceToken")
	program.want(program.send("GET", "/rooms", nil, nil), 401, "unauthenticated", "listRooms with the revoked token")
	f.admin.want(f.session(session.str("id")), 200, "", "the playback goes on")
}
