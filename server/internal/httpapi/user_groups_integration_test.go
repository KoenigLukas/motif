//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// User groups against real PostgreSQL, through the real HTTP stack with
// every request and response validated against app-api.yaml (authFixture).

func (f *authFixture) defaultGroupID() pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(f.t.Context(), `SELECT id FROM user_groups WHERE is_default`).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func decodeBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// createGroup creates a group as device d and returns its ID.
func (f *authFixture) createGroup(d device, name string) pgtype.UUID {
	f.t.Helper()
	resp := f.send("POST", "/user-groups", `{"name":"`+name+`"}`, d)
	checkAnswer(f.t, resp, 201, "")
	g := decodeBody[appapi.UserGroup](f.t, resp)
	if loc := resp.Header.Get("Location"); loc != "/api/v1/user-groups/"+g.Id.String() {
		f.t.Errorf("Location = %q", loc)
	}
	return pgtype.UUID{Bytes: g.Id, Valid: true}
}

func (f *authFixture) setMembers(d device, group pgtype.UUID, users ...pgtype.UUID) *http.Response {
	f.t.Helper()
	ids := make([]string, 0, len(users))
	for _, u := range users {
		ids = append(ids, `"`+u.String()+`"`)
	}
	return f.send("PUT", "/user-groups/"+group.String()+"/members", `{"userIds":[`+strings.Join(ids, ",")+`]}`, d)
}

func memberNames(d appapi.UserGroupDetail) []string {
	out := []string{}
	for _, m := range d.Members {
		out = append(out, m.Username)
	}
	return out
}

// Verifies: FR-PERM-008 (create, list, read with members and grants),
// DR-PERM-003 (case-insensitive unique names, 1 to 100 characters after
// trimming), IR-PERM-001 (rename by path ID, no ID in the body), FR-PERM-009
// (the default group can be renamed, not deleted), FR-PERM-001 (delete)
func TestUserGroupCRUDWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEventsFixture(t)
	def := f.defaultGroupID()

	kids := f.createGroup(f.anna, "  Kids ")
	resp := f.get("/user-groups/"+kids.String(), f.anna)
	checkAnswer(t, resp, 200, "")
	d := decodeBody[appapi.UserGroupDetail](t, resp)
	if d.Name != "Kids" || d.IsDefault || d.MemberCount != 0 || len(d.Members) != 0 ||
		len(d.Grants.Speakers)+len(d.Grants.Rooms)+len(d.Grants.SpeakerGroups) != 0 {
		t.Errorf("new group = %+v, want trimmed name, empty membership and no grants", d)
	}

	resp = f.get("/user-groups", f.anna)
	checkAnswer(t, resp, 200, "")
	list := decodeBody[appapi.ListUserGroups200JSONResponse](t, resp)
	if len(list.Items) != 2 || list.Items[0].Name != "Default" || !list.Items[0].IsDefault || list.Items[0].MemberCount != 3 ||
		list.Items[1].Name != "Kids" || list.Items[1].MemberCount != 0 {
		t.Errorf("list = %+v", list.Items)
	}

	// Names: empty after trimming, too long, a case-insensitive duplicate.
	checkAnswer(t, f.send("POST", "/user-groups", `{"name":"   "}`, f.anna), 400, errcode.ValidationFailed)
	checkAnswer(t, do(t, newClient(t, f.srv, ""), "POST", f.srv.URL+"/api/v1/user-groups", `{"name":"`+strings.Repeat("x", 101)+`"}`, stateChanging(access(f.anna.access))), 400, errcode.ValidationFailed)
	checkAnswer(t, f.send("POST", "/user-groups", `{"name":"kids"}`, f.anna), 409, errcode.NameTaken)
	guests := f.createGroup(f.anna, "Guests")
	checkAnswer(t, f.send("PATCH", "/user-groups/"+guests.String(), `{"name":"KIDS"}`, f.anna), 409, errcode.NameTaken)
	checkAnswer(t, f.send("PATCH", "/user-groups/"+guests.String(), `{"name":" "}`, f.anna), 400, errcode.ValidationFailed)

	// Rename by path ID; the body carries no ID.
	resp = f.send("PATCH", "/user-groups/"+guests.String(), `{"name":"Visitors"}`, f.anna)
	checkAnswer(t, resp, 200, "")
	if g := decodeBody[appapi.UserGroup](t, resp); g.Name != "Visitors" {
		t.Errorf("renamed group = %+v", g)
	}
	// The same name in another capitalization is its own name, not a duplicate.
	checkAnswer(t, f.send("PATCH", "/user-groups/"+guests.String(), `{"name":"visitors"}`, f.anna), 200, "")
	checkAnswer(t, f.send("PATCH", "/user-groups/"+unknownUserID, `{"name":"Nobody"}`, f.anna), 404, errcode.NotFound)

	// The default group can be renamed but not deleted.
	checkAnswer(t, f.send("PATCH", "/user-groups/"+def.String(), `{"name":"Everybody"}`, f.anna), 200, "")
	checkAnswer(t, f.send("DELETE", "/user-groups/"+def.String(), "", f.anna), 409, errcode.DefaultGroupProtected)
	if n := f.rows(`SELECT count(*) FROM user_groups WHERE id = $1 AND name = 'Everybody'`, def); n != 1 {
		t.Errorf("default group rows after the refused deletion = %d", n)
	}

	checkAnswer(t, f.send("DELETE", "/user-groups/"+kids.String(), "", f.anna), 204, "")
	checkAnswer(t, f.get("/user-groups/"+kids.String(), f.anna), 404, errcode.NotFound)
	checkAnswer(t, f.send("DELETE", "/user-groups/"+kids.String(), "", f.anna), 404, errcode.NotFound)
	if n := f.rows(`SELECT count(*) FROM permission_sets WHERE group_id = $1`, kids); n != 0 {
		t.Errorf("permission sets of the deleted group = %d", n)
	}
}

// Verifies: FR-PERM-008 (membership equals the submitted set; an empty set
// clears it; unknown users and groups), FR-PERM-009 (a group deletion removes
// the memberships)
func TestReplaceUserGroupMembersWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newEventsFixture(t)
	g := f.createGroup(f.anna, "Kids")

	resp := f.setMembers(f.anna, g, f.bertID, f.carlID)
	checkAnswer(t, resp, 200, "")
	d := decodeBody[appapi.UserGroupDetail](t, resp)
	if d.MemberCount != 2 || strings.Join(memberNames(d), ",") != "bert,carl" {
		t.Errorf("members = %v (count %d), want bert,carl", memberNames(d), d.MemberCount)
	}
	// Replacing, not merging: carl stays, bert goes, anna comes.
	resp = f.setMembers(f.anna, g, f.carlID, f.annaID)
	checkAnswer(t, resp, 200, "")
	if d := decodeBody[appapi.UserGroupDetail](t, resp); strings.Join(memberNames(d), ",") != "anna,carl" {
		t.Errorf("members = %v, want anna,carl", memberNames(d))
	}
	// A repeated user ID (uniqueItems): 400 /userIds/1 duplicate, nothing changes.
	dup := do(t, newClient(t, f.srv, ""), "PUT", f.srv.URL+"/api/v1/user-groups/"+g.String()+"/members",
		`{"userIds":["`+f.bertID.String()+`","`+f.bertID.String()+`"]}`, stateChanging(access(f.anna.access)))
	checkFields(t, dup, []fieldJSON{{"/userIds/1", ProblemDuplicate}})
	// Unknown user: 400 and nothing changes.
	resp = f.send("PUT", "/user-groups/"+g.String()+"/members", `{"userIds":["`+f.bertID.String()+`","`+unknownUserID+`"]}`, f.anna)
	checkAnswer(t, resp, 400, errcode.ValidationFailed)
	if n := f.rows(`SELECT count(*) FROM user_group_members WHERE group_id = $1`, g); n != 2 {
		t.Errorf("members after the refused change = %d, want 2", n)
	}
	checkAnswer(t, f.setMembers(f.anna, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, f.bertID), 404, errcode.NotFound)

	// An empty list clears the membership.
	resp = f.setMembers(f.anna, g)
	checkAnswer(t, resp, 200, "")
	if d := decodeBody[appapi.UserGroupDetail](t, resp); d.MemberCount != 0 || len(d.Members) != 0 {
		t.Errorf("members = %+v, want none", d.Members)
	}
	// Deleting a group with members removes its memberships, not the users.
	checkAnswer(t, f.setMembers(f.anna, g, f.bertID), 200, "")
	checkAnswer(t, f.send("DELETE", "/user-groups/"+g.String(), "", f.anna), 204, "")
	if n := f.rows(`SELECT count(*) FROM user_group_members WHERE group_id = $1`, g); n != 0 {
		t.Errorf("memberships of the deleted group = %d", n)
	}
	if !f.userExists(f.bertID) {
		t.Error("bert was deleted with the group")
	}
}
