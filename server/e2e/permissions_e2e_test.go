//go:build e2e

package e2e

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// collectUntil takes frames until one matches the change, and returns every
// frame taken (the match last) as {type, resourceType, resourceID}.
func (st *stream) collectUntil(within time.Duration, what, typ, resourceType, resourceID string) [][3]string {
	st.t.Helper()
	deadline := time.Now().Add(within)
	var got [][3]string
	for {
		f := st.next(time.Until(deadline), what)
		gt, grt, gid := f.change(st.t)
		got = append(got, [3]string{gt, grt, gid})
		if gt == typ && grt == resourceType && gid == resourceID {
			return got
		}
	}
}

// noEventsAbout fails when a frame concerns one of the IDs.
func noEventsAbout(t *testing.T, got [][3]string, what string, ids ...string) {
	t.Helper()
	for _, g := range got {
		if slices.Contains(ids, g[2]) {
			t.Errorf("%s: the stream carried %v about an item the user may not use", what, g)
		}
	}
}

// idsOf returns the sorted IDs of a list answer.
func idsOf(a answer) []string {
	out := []string{}
	for _, m := range items(a) {
		id, _ := m["id"].(string)
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func sorted(ids ...string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

// viaOf returns the sources of the effective right on an item, as "source:id".
func viaOf(rights answer, kind, itemID string) []string {
	eff, _ := rights.body["effective"].(map[string]any)
	list, _ := eff[kind].([]any)
	for _, r := range list {
		m, _ := r.(map[string]any)
		if m["itemId"] != itemID {
			continue
		}
		var out []string
		via, _ := m["via"].([]any)
		for _, v := range via {
			vm, _ := v.(map[string]any)
			src, _ := vm["source"].(string)
			id, _ := vm["id"].(string)
			out = append(out, src+":"+id)
		}
		return out
	}
	return nil
}

// memberCount returns the length of the "members" array of an answer.
func memberCount(a answer) int {
	m, _ := a.body["members"].([]any)
	return len(m)
}

// Verifies: FR-ROOM-001, FR-ROOM-002, FR-ROOM-003, FR-ROOM-004, FR-ROOM-008 (rooms and their members),
// FR-GRP-001 (a user with Manage on every member creates a group and gets Manage on it; refused with
// a speaker he cannot manage), FR-GRP-002, FR-GRP-003, FR-GRP-004, FR-GRP-005, FR-GRP-006 (speaker
// group update, read, delete), FR-PERM-002 (replacement of grants; Use only is 403 on updateRoom),
// FR-PERM-003 (getUserRights shows via userGroup and via room), FR-PERM-004 (a room without Use is 404;
// lists show only usable items), FR-PERM-007 (Use on a room gives Use on its speakers),
// FR-PERM-008 (user group membership), CON-APP-002 (rights events about the user, room and speaker
// events only for holders), ADR 0019 (the A4 flows against node-sim in the Compose stack)
func TestPermissionFlows(t *testing.T) {
	t.Parallel()
	const (
		adminName, adminPass = "e2eadmin", "admin-pass-1"
		bertName, bertPass   = "bert", "bert-pass-one"
		within               = 5 * time.Second // FR-PLAY-010
	)
	docker(t, "image", "inspect", releaseImage)
	docker(t, "image", "inspect", nodeSimImage)
	dir := secrets(t, "staging")
	controlCert, err := keys.ReadCertificate("control", filepath.Join(dir, keys.ControlCertFile))
	if err != nil {
		t.Fatal(err)
	}
	httpsPort, httpPort, clientPort, simPort := freePort(t), freePort(t), freePort(t), freePort(t)
	origin := "https://localhost:" + strconv.Itoa(httpsPort)
	s := &stack{
		t: t, project: "motif-e2e-perms-" + strconv.Itoa(httpsPort),
		files:    []string{"compose.yaml", "compose.sim.yaml"},
		profiles: []string{"sim"},
		env: []string{
			"MOTIF_SERVER_IMAGE=" + releaseImage, "MOTIF_SECRETS_DIR=" + dir,
			"MOTIF_PUBLIC_ORIGIN=" + origin,
			"MOTIF_HTTPS_PORT=" + strconv.Itoa(httpsPort), "MOTIF_HTTP_PORT=" + strconv.Itoa(httpPort),
			"MOTIF_CLIENT_PORT=" + strconv.Itoa(clientPort),
			"MOTIF_NODE_SIM_IMAGE=" + nodeSimImage, "MOTIF_SIM_CONTROL_PORT=" + strconv.Itoa(simPort),
			"MOTIF_SIM_SERVER_FINGERPRINT=" + keys.SPKIFingerprint(controlCert),
			"MOTIF_SIM_HEARTBEAT_INTERVAL=" + heartbeat.String(), "MOTIF_SIM_OFFLINE_TIMEOUT=" + offlineTimeout.String(),
			"MOTIF_SIM_NODE_CALL_TIMEOUT=" + nodeCallLimit.String(),
		},
	}
	s.up()
	ctx := t.Context()

	if _, code := runOnTerminal(t, s.composeCmd("exec", "server", "/motif-server", "setup-admin"),
		[]string{"Administrator username: ", "Password (not shown): ", "Repeat the password: "},
		[]string{adminName, adminPass, adminPass}); code != 0 {
		t.Fatalf("setup-admin exit %d (output not printed: it holds the reset code)", code)
	}
	adminB := newBrowser(t, dir, httpsPort, origin)
	adminB.want(adminB.send("POST", "/auth/login", map[string]any{"username": adminName, "password": adminPass}, nil), 200, "", "login as the administrator")
	adminID := strings.TrimSpace(s.psql("SELECT id FROM users WHERE username = '" + adminName + "'"))
	sim := simclient.New("http://127.0.0.1:"+strconv.Itoa(simPort), nil)
	waitFor(t, 30*time.Second, "answer from node-sim's control interface", func() bool {
		_, err := sim.List(ctx)
		return err == nil
	})

	// 1. The administrator adopts three simulated speakers.
	adopt := func(name string) string {
		n, err := sim.Create(ctx, simclient.CreateRequest{})
		if err != nil {
			t.Fatal(err)
		}
		waitSim(t, sim, n.SimID, "pending")
		st := waitSim(t, sim, n.SimID, "pairing_code")
		adminB.want(adminB.send("POST", "/pending-speakers/"+st.SpeakerID+"/adopt",
			map[string]any{"pairingCode": st.PairingCode.Code, "name": name}, nil), 200, "", "adoptSpeaker "+name)
		waitSim(t, sim, n.SimID, "online")
		return st.SpeakerID
	}
	k1, k2, h1 := adopt("Speaker 1"), adopt("Speaker 2"), adopt("Speaker 3")

	// 2. Rooms Kitchen and Hall; two speakers into Kitchen, one into Hall.
	room := func(name string) string {
		a := adminB.send("POST", "/rooms", map[string]any{"name": name}, nil)
		adminB.want(a, 201, "", "createRoom "+name)
		if a.header.Get("Location") == "" || a.str("name") != name {
			t.Errorf("createRoom %s answered %v, Location %q", name, a.body, a.header.Get("Location"))
		}
		return a.str("id")
	}
	kitchen, hall := room("Kitchen"), room("Hall")
	adminB.want(adminB.send("POST", "/rooms", map[string]any{"name": "kitchen"}, nil), 409, "name_taken", "createRoom with a taken name")
	mv := adminB.send("POST", "/rooms/"+kitchen+"/members", map[string]any{"addSpeakerIds": []string{k1, k2}}, nil)
	adminB.want(mv, 200, "", "changeRoomMembers Kitchen")
	if memberCount(mv) != 2 {
		t.Errorf("changeRoomMembers answered members %v, want two", mv.body["members"])
	}
	adminB.want(adminB.send("POST", "/rooms/"+hall+"/members", map[string]any{"addSpeakerIds": []string{h1}}, nil), 200, "", "changeRoomMembers Hall")
	rl := adminB.send("GET", "/rooms", nil, nil)
	adminB.want(rl, 200, "", "listRooms as the administrator")
	if got := idsOf(rl); !slices.Equal(got, sorted(kitchen, hall)) {
		t.Errorf("listRooms as the administrator = %v, want both rooms", got)
	}
	adminB.want(adminB.send("GET", "/rooms/"+kitchen, nil, nil), 200, "", "getRoom Kitchen")

	// 3. Bert signs up and joins a new user group.
	inv := adminB.send("POST", "/invitations", nil, nil)
	adminB.want(inv, 201, "", "createInvitation")
	bertB := newBrowser(t, dir, httpsPort, origin)
	su := bertB.send("POST", "/auth/signup", map[string]any{"token": strings.TrimPrefix(inv.str("link"), origin+"/signup#token="), "username": bertName, "password": bertPass}, nil)
	bertB.want(su, 201, "", "signup")
	bertObj, _ := su.body["user"].(map[string]any)
	bertID, _ := bertObj["id"].(string)
	bertB.want(bertB.send("POST", "/auth/login", map[string]any{"username": bertName, "password": bertPass}, nil), 200, "", "login as Bert")
	ug := adminB.send("POST", "/user-groups", map[string]any{"name": "Cooks"}, nil)
	adminB.want(ug, 201, "", "createUserGroup")
	cooks := ug.str("id")
	adminB.want(adminB.send("PUT", "/user-groups/"+cooks+"/members", map[string]any{"userIds": []string{bertID}}, nil), 200, "", "replaceUserGroupMembers")
	bertB.want(bertB.send("GET", "/user-groups", nil, nil), 403, "forbidden", "listUserGroups as a standard user")
	bertB.want(bertB.send("POST", "/rooms", map[string]any{"name": "Mine"}, nil), 403, "forbidden", "createRoom as a standard user")

	// Without grants Bert sees nothing.
	for _, p := range []string{"/speakers", "/rooms", "/speaker-groups"} {
		a := bertB.send("GET", p, nil, nil)
		bertB.want(a, 200, "", "GET "+p+" without grants")
		if len(items(a)) != 0 {
			t.Errorf("GET %s without grants = %v, want empty", p, a.body)
		}
	}
	bs := bertB.openStream("")

	// 4. The group gets Use on Kitchen.
	adminB.want(adminB.send("PUT", "/user-groups/"+cooks+"/grants/rooms", map[string]any{"grants": []map[string]any{{"itemId": kitchen, "manage": false}}}, nil), 200, "", "replaceUserGroupGrants")
	bs.await(within, "rights event about Bert after the group grant", "resource_changed", "rights", bertID)
	a := bertB.send("GET", "/speakers", nil, nil)
	bertB.want(a, 200, "", "listSpeakers as Bert")
	if got := idsOf(a); !slices.Equal(got, sorted(k1, k2)) {
		t.Errorf("listSpeakers as Bert = %v, want the two Kitchen speakers %v", got, sorted(k1, k2))
	}
	a = bertB.send("GET", "/rooms", nil, nil)
	bertB.want(a, 200, "", "listRooms as Bert")
	if got := idsOf(a); !slices.Equal(got, []string{kitchen}) {
		t.Errorf("listRooms as Bert = %v, want only Kitchen", got)
	}
	bertB.want(bertB.send("GET", "/speakers/"+k1, nil, nil), 200, "", "getSpeaker as Bert")
	bertB.want(bertB.send("GET", "/speakers/"+h1, nil, nil), 404, "not_found", "getSpeaker in Hall as Bert")
	rights := bertB.send("GET", "/users/"+bertID+"/rights", nil, nil)
	bertB.want(rights, 200, "", "getUserRights as Bert")
	if got := viaOf(rights, "rooms", kitchen); !slices.Equal(got, []string{"userGroup:" + cooks}) {
		t.Errorf("rights on Kitchen via %v, want userGroup %s", got, cooks)
	}
	if got := viaOf(rights, "speakers", k1); !slices.Equal(got, []string{"room:" + kitchen}) {
		t.Errorf("rights on speaker 1 via %v, want room %s", got, kitchen)
	}
	if got := viaOf(rights, "rooms", hall); got != nil {
		t.Errorf("rights on Hall via %v, want none", got)
	}
	bertB.want(bertB.send("GET", "/users/"+adminID+"/rights", nil, nil), 404, "not_found", "getUserRights of another user as Bert")

	// Use only: 403 on updateRoom Kitchen; Hall does not exist for Bert.
	bertB.want(bertB.send("PATCH", "/rooms/"+kitchen, map[string]any{"name": "Cooking"}, nil), 403, "forbidden", "updateRoom with Use only")
	bertB.want(bertB.send("GET", "/rooms/"+hall, nil, nil), 404, "not_found", "getRoom Hall as Bert")
	bertB.want(bertB.send("PATCH", "/rooms/"+hall, map[string]any{"name": "X"}, nil), 404, "not_found", "updateRoom Hall as Bert")

	// Events: changes in Hall are not delivered; the later one in Kitchen is, and
	// everything before it is in the frames collected.
	adminB.want(adminB.send("PATCH", "/rooms/"+hall, map[string]any{"name": "Entrance"}, nil), 200, "", "updateRoom Hall")
	adminB.want(adminB.send("PATCH", "/speakers/"+h1, map[string]any{"name": "Door"}, nil), 200, "", "updateSpeaker in Hall")
	adminB.want(adminB.send("PATCH", "/rooms/"+kitchen, map[string]any{"description": "Where we cook"}, nil), 200, "", "updateRoom Kitchen")
	noEventsAbout(t, bs.collectUntil(within, "room event for Kitchen", "resource_changed", "room", kitchen), "after changes in Hall", hall, h1)

	// 5. Direct Manage on speaker 1: Bert creates a speaker group with it, not with speaker 2.
	adminB.want(adminB.send("PUT", "/users/"+bertID+"/grants/speakers", map[string]any{"grants": []map[string]any{{"itemId": k1, "manage": true}}}, nil), 200, "", "replaceUserGrants")
	bs.await(within, "rights event about Bert after the direct grant", "resource_changed", "rights", bertID)
	bertB.want(bertB.send("POST", "/speaker-groups", map[string]any{"name": "Both", "speakerIds": []string{k1, k2}}, nil), 403, "forbidden", "createSpeakerGroup with a speaker Bert cannot manage")
	bertB.want(bertB.send("POST", "/speaker-groups", map[string]any{"name": "None"}, nil), 403, "forbidden", "createSpeakerGroup without members as a standard user")
	cg := bertB.send("POST", "/speaker-groups", map[string]any{"name": "Counter", "speakerIds": []string{k1}}, nil)
	bertB.want(cg, 201, "", "createSpeakerGroup as Bert")
	grp := cg.str("id")
	if cr, _ := cg.body["rights"].(map[string]any); cr["use"] != true || cr["manage"] != true {
		t.Errorf("createSpeakerGroup answered rights %v, want use and manage", cg.body["rights"])
	}
	ren := bertB.send("PATCH", "/speaker-groups/"+grp, map[string]any{"name": "Counter top"}, nil)
	bertB.want(ren, 200, "", "updateSpeakerGroup as Bert")
	if ren.str("name") != "Counter top" {
		t.Errorf("updateSpeakerGroup answered name %q", ren.str("name"))
	}
	bs.await(within, "speakerGroup event after the rename", "resource_changed", "speakerGroup", grp)
	got := bertB.send("GET", "/speaker-groups/"+grp, nil, nil)
	bertB.want(got, 200, "", "getSpeakerGroup as Bert")
	if memberCount(got) != 1 || got.str("name") != "Counter top" {
		t.Errorf("getSpeakerGroup = %v, want one member and the new name", got.body)
	}
	bertB.want(bertB.send("PATCH", "/speaker-groups/"+grp, map[string]any{"addSpeakerIds": []string{k2}}, nil), 403, "forbidden", "updateSpeakerGroup adding a speaker Bert cannot manage")
	ga := adminB.send("GET", "/speaker-groups/"+grp, nil, nil)
	adminB.want(ga, 200, "", "getSpeakerGroup as the administrator")
	if memberCount(ga) != 1 {
		t.Errorf("the refused update changed the group: %v", ga.body)
	}

	// 6. The administrator moves speaker 2 out of Kitchen: Bert loses it and learns of it.
	adminB.want(adminB.send("POST", "/rooms/"+kitchen+"/members", map[string]any{"removeSpeakerIds": []string{k2}}, nil), 200, "", "changeRoomMembers remove")
	// Both events arrive, in either order.
	seen := bs.collectUntil(within, "speaker event for the removed speaker", "resource_changed", "speaker", k2)
	if !slices.Contains(seen, [3]string{"resource_changed", "room", kitchen}) {
		bs.await(within, "room event for Kitchen after the removal", "resource_changed", "room", kitchen)
	}
	a = bertB.send("GET", "/speakers", nil, nil)
	bertB.want(a, 200, "", "listSpeakers after the removal")
	if got := idsOf(a); !slices.Equal(got, []string{k1}) {
		t.Errorf("listSpeakers as Bert after the removal = %v, want only speaker 1", got)
	}
	bertB.want(bertB.send("GET", "/speakers/"+k2, nil, nil), 404, "not_found", "getSpeaker after the removal")

	// 7. The administrator deletes the group grant, then the direct ones: Bert's lists empty out.
	adminB.want(adminB.send("PUT", "/user-groups/"+cooks+"/grants/rooms", map[string]any{"grants": []map[string]any{}}, nil), 200, "", "replaceUserGroupGrants empty")
	bs.await(within, "rights event after the group grant was deleted", "resource_changed", "rights", bertID)
	a = bertB.send("GET", "/rooms", nil, nil)
	bertB.want(a, 200, "", "listRooms after the grant was deleted")
	if len(items(a)) != 0 {
		t.Errorf("listRooms as Bert = %v, want empty", a.body)
	}
	adminB.want(adminB.send("PUT", "/users/"+bertID+"/grants/speakers", map[string]any{"grants": []map[string]any{}}, nil), 200, "", "replaceUserGrants speakers empty")
	adminB.want(adminB.send("PUT", "/users/"+bertID+"/grants/speaker-groups", map[string]any{"grants": []map[string]any{}}, nil), 200, "", "replaceUserGrants speaker groups empty")
	for _, p := range []string{"/speakers", "/rooms", "/speaker-groups"} {
		a := bertB.send("GET", p, nil, nil)
		bertB.want(a, 200, "", "GET "+p+" at the end")
		if len(items(a)) != 0 {
			t.Errorf("GET %s as Bert at the end = %v, want empty", p, a.body)
		}
	}
	bertB.want(bertB.send("GET", "/speaker-groups/"+grp, nil, nil), 404, "not_found", "getSpeakerGroup without Use")
	bertB.want(bertB.send("DELETE", "/speaker-groups/"+grp, nil, nil), 404, "not_found", "deleteSpeakerGroup without Use")

	// 8. Deletions by the administrator; final state.
	adminB.want(adminB.send("DELETE", "/rooms/"+hall, nil, nil), 200, "", "deleteRoom Hall")
	adminB.want(adminB.send("GET", "/rooms/"+hall, nil, nil), 404, "not_found", "getRoom after deleteRoom")
	adminB.want(adminB.send("GET", "/speakers/"+h1, nil, nil), 200, "", "getSpeaker after its room was deleted")
	adminB.want(adminB.send("DELETE", "/speaker-groups/"+grp, nil, nil), 200, "", "deleteSpeakerGroup")
	adminB.want(adminB.send("GET", "/speaker-groups/"+grp, nil, nil), 404, "not_found", "getSpeakerGroup after deleteSpeakerGroup")
	a = adminB.send("GET", "/speakers", nil, nil)
	adminB.want(a, 200, "", "listSpeakers at the end")
	if got := idsOf(a); !slices.Equal(got, sorted(k1, k2, h1)) {
		t.Errorf("listSpeakers at the end = %v, want all three speakers still adopted", got)
	}
	a = adminB.send("GET", "/rooms", nil, nil)
	adminB.want(a, 200, "", "listRooms at the end")
	if got := idsOf(a); !slices.Equal(got, []string{kitchen}) {
		t.Errorf("listRooms at the end = %v, want only Kitchen", got)
	}
	a = adminB.send("GET", "/speaker-groups", nil, nil)
	adminB.want(a, 200, "", "listSpeakerGroups at the end")
	if len(items(a)) != 0 {
		t.Errorf("listSpeakerGroups at the end = %v, want empty", a.body)
	}
}
