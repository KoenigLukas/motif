package httpapi

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// The router's use:speaker and manage:speaker rules through the real HTTP
// stack with a fake RightsStore, and the Rights evaluator's administrator
// rule. The grant paths themselves are tested against PostgreSQL in
// rights_integration_test.go.

var (
	speakerUsable  = uuidOf(31) // alice: Use
	speakerManaged = uuidOf(32) // alice: Use and Manage
	speakerHidden  = uuidOf(33) // adopted, alice: nothing
	speakerUnknown = uuidOf(39) // no adopted speaker
	roomManaged    = uuidOf(41) // alice: Use and Manage
	roomHidden     = uuidOf(42) // alice: nothing
	groupUsable    = uuidOf(51) // speaker group, alice: Use
	groupHidden    = uuidOf(52) // speaker group, alice: nothing

	useOnly   = ItemRights{Exists: true, Use: true}
	useManage = ItemRights{Exists: true, Use: true, Manage: true}
)

const selectBody = `{"outputId":"hdmi"}`

func speakerOutputs(id pgtype.UUID) string { return "/speakers/" + id.String() + "/outputs" }

type rightsKey struct{ user, item pgtype.UUID }

// fakeRights is a RightsStore over maps of the grant-based rights.
type fakeRights struct {
	mu            sync.Mutex
	speakers      map[pgtype.UUID]bool // adopted speakers
	rooms         map[pgtype.UUID]bool
	speakerGroups map[pgtype.UUID]bool
	libraries     map[pgtype.UUID]bool
	grants        map[rightsKey]ItemRights
	err           error
	lookups       int
}

func newFakeRights() *fakeRights {
	return &fakeRights{
		speakers:      map[pgtype.UUID]bool{speakerUsable: true, speakerManaged: true, speakerHidden: true},
		rooms:         map[pgtype.UUID]bool{roomManaged: true, roomHidden: true},
		speakerGroups: map[pgtype.UUID]bool{groupUsable: true, groupHidden: true},
		libraries:     map[pgtype.UUID]bool{},
		grants: map[rightsKey]ItemRights{
			{aliceID, speakerUsable}:  {Exists: true, Use: true},
			{aliceID, speakerManaged}: {Exists: true, Use: true, Manage: true},
			{aliceID, roomManaged}:    {Exists: true, Use: true, Manage: true},
			{aliceID, groupUsable}:    {Exists: true, Use: true},
		},
	}
}

func (f *fakeRights) item(exists map[pgtype.UUID]bool, user, id pgtype.UUID) (ItemRights, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.err != nil {
		return ItemRights{}, f.err
	}
	if !exists[id] {
		return ItemRights{}, nil
	}
	if g, ok := f.grants[rightsKey{user, id}]; ok {
		return g, nil
	}
	return ItemRights{Exists: true}, nil
}

func (f *fakeRights) items(exists map[pgtype.UUID]bool, user pgtype.UUID, ids []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	out := map[pgtype.UUID]ItemRights{}
	for _, id := range ids {
		ir, err := f.item(exists, user, id)
		if err != nil {
			return nil, err
		}
		if ir.Exists {
			out[id] = ir
		}
	}
	return out, nil
}

func (f *fakeRights) SpeakerRights(_ context.Context, user, id pgtype.UUID) (ItemRights, error) {
	return f.item(f.speakers, user, id)
}

func (f *fakeRights) RoomRights(_ context.Context, user, id pgtype.UUID) (ItemRights, error) {
	return f.item(f.rooms, user, id)
}

func (f *fakeRights) UsableSpeakerIDs(_ context.Context, user pgtype.UUID) ([]pgtype.UUID, error) {
	if user == aliceID {
		return []pgtype.UUID{speakerUsable, speakerManaged}, nil
	}
	return []pgtype.UUID{}, nil
}

func (f *fakeRights) AdoptedSpeakerIDs(context.Context) ([]pgtype.UUID, error) {
	return []pgtype.UUID{speakerUsable, speakerManaged, speakerHidden}, nil
}

func (f *fakeRights) SpeakersRights(_ context.Context, user pgtype.UUID, ids []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	return f.items(f.speakers, user, ids)
}

func (f *fakeRights) RoomsRights(_ context.Context, user pgtype.UUID, ids []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	return f.items(f.rooms, user, ids)
}

// SpeakersInUnmanagedRooms: speakerHidden is in roomHidden, the others in
// no room.
func (f *fakeRights) SpeakersInUnmanagedRooms(_ context.Context, _ pgtype.UUID, ids []pgtype.UUID) ([]pgtype.UUID, error) {
	out := []pgtype.UUID{}
	for _, id := range ids {
		if id == speakerHidden {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeRights) SpeakerGroupRights(_ context.Context, user, id pgtype.UUID) (ItemRights, error) {
	return f.item(f.speakerGroups, user, id)
}

func (f *fakeRights) SpeakerGroupsRights(_ context.Context, user pgtype.UUID, ids []pgtype.UUID) (map[pgtype.UUID]ItemRights, error) {
	return f.items(f.speakerGroups, user, ids)
}

func (f *fakeRights) UsableRoomIDs(_ context.Context, user pgtype.UUID) ([]pgtype.UUID, error) {
	if user == aliceID {
		return []pgtype.UUID{roomManaged}, nil
	}
	return []pgtype.UUID{}, nil
}

func (f *fakeRights) AllRoomIDs(context.Context) ([]pgtype.UUID, error) {
	return []pgtype.UUID{roomManaged, roomHidden}, nil
}

func (f *fakeRights) UsableSpeakerGroupIDs(_ context.Context, user pgtype.UUID) ([]pgtype.UUID, error) {
	if user == aliceID {
		return []pgtype.UUID{groupUsable}, nil
	}
	return []pgtype.UUID{}, nil
}

func (f *fakeRights) AllSpeakerGroupIDs(context.Context) ([]pgtype.UUID, error) {
	return []pgtype.UUID{groupUsable, groupHidden}, nil
}

// HasTargetUse: alice holds grants, nobody else does.
func (f *fakeRights) HasTargetUse(_ context.Context, user pgtype.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.err != nil {
		return false, f.err
	}
	for k := range f.grants {
		if k.user == user && !f.libraries[k.item] {
			return true, nil
		}
	}
	return false, nil
}

// LibraryRights: the grants map holds the effective rights (grant or
// publication) of each library.
func (f *fakeRights) LibraryRights(_ context.Context, user, id pgtype.UUID) (ItemRights, error) {
	return f.item(f.libraries, user, id)
}

// HasLibraryGrant: whether the grants map holds rights of the user on a
// library.
func (f *fakeRights) HasLibraryGrant(_ context.Context, user pgtype.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.err != nil {
		return false, f.err
	}
	for k := range f.grants {
		if k.user == user && f.libraries[k.item] {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeRights) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// Verifies: NFR-PERM-001 (use:speaker and manage:speaker deny callers
// without the right), FR-PERM-004 (a hidden speaker answers exactly as a
// missing one), FR-PERM-011 (administrators hold both rights on every
// adopted speaker), D-014 (Use without Manage is forbidden under Manage)
func TestSpeakerRuleKinds(t *testing.T) {
	f := newFixture(t, config.Requests{})
	tests := []struct {
		name, method, path, body string
		token                    string
		wantStatus               int
		wantCode                 errcode.Code
		wantOp                   string
	}{
		{name: "use: expired token", method: "GET", path: speakerOutputs(speakerUsable), token: aliceExpired, wantStatus: 401, wantCode: errcode.AccessExpired},
		{name: "use: Use", method: "GET", path: speakerOutputs(speakerUsable), token: aliceAccess, wantStatus: 200, wantOp: "listSpeakerOutputs"},
		{name: "use: Manage", method: "GET", path: speakerOutputs(speakerManaged), token: aliceAccess, wantStatus: 200, wantOp: "listSpeakerOutputs"},
		{name: "use: no right", method: "GET", path: speakerOutputs(speakerHidden), token: aliceAccess, wantStatus: 404, wantCode: errcode.NotFound},
		{name: "use: unknown", method: "GET", path: speakerOutputs(speakerUnknown), token: aliceAccess, wantStatus: 404, wantCode: errcode.NotFound},
		{name: "use: malformed id", method: "GET", path: "/speakers/not-a-uuid/outputs", token: aliceAccess, wantStatus: 400, wantCode: errcode.InvalidRequest},
		{name: "use: administrator", method: "GET", path: speakerOutputs(speakerHidden), token: adminAccess, wantStatus: 200, wantOp: "listSpeakerOutputs"},
		{name: "use: administrator, unknown", method: "GET", path: speakerOutputs(speakerUnknown), token: adminAccess, wantStatus: 404, wantCode: errcode.NotFound},

		{name: "manage: Use only", method: "PUT", path: speakerOutputs(speakerUsable), body: selectBody, token: aliceAccess, wantStatus: 403, wantCode: errcode.Forbidden},
		{name: "manage: Manage", method: "PUT", path: speakerOutputs(speakerManaged), body: selectBody, token: aliceAccess, wantStatus: 200, wantOp: "selectSpeakerOutput"},
		{name: "manage: no right", method: "PUT", path: speakerOutputs(speakerHidden), body: selectBody, token: aliceAccess, wantStatus: 404, wantCode: errcode.NotFound},
		{name: "manage: unknown", method: "PUT", path: speakerOutputs(speakerUnknown), body: selectBody, token: aliceAccess, wantStatus: 404, wantCode: errcode.NotFound},
		{name: "manage: administrator", method: "PUT", path: speakerOutputs(speakerHidden), body: selectBody, token: adminAccess, wantStatus: 200, wantOp: "selectSpeakerOutput"},
		{name: "manage: administrator, unknown", method: "PUT", path: speakerOutputs(speakerUnknown), body: selectBody, token: adminAccess, wantStatus: 404, wantCode: errcode.NotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := f.app.called(tc.wantOp)
			total := f.app.called("listSpeakerOutputs") + f.app.called("selectSpeakerOutput")
			h := cookie(access(tc.token))
			if tc.method != "GET" {
				h = stateChanging(access(tc.token))
			}
			c := f.c
			if tc.wantStatus == 400 {
				c = f.loose // the malformed ID is no valid request
			}
			checkAnswer(t, do(t, c, tc.method, f.srv.URL+"/api/v1"+tc.path, tc.body, h), tc.wantStatus, tc.wantCode)
			if tc.wantOp != "" && f.app.called(tc.wantOp) != before+1 {
				t.Errorf("handler %s did not run", tc.wantOp)
			}
			if tc.wantOp == "" && f.app.called("listSpeakerOutputs")+f.app.called("selectSpeakerOutput") != total {
				t.Error("a refused request reached a handler")
			}
		})
	}
	// A refused manage:speaker request never reaches its body rules: an
	// unknown member is not reported to a caller without the right.
	checkAnswer(t, do(t, f.loose, "PUT", f.srv.URL+"/api/v1"+speakerOutputs(speakerHidden), `{"outputId":"hdmi","x":1}`, stateChanging(access(aliceAccess))), 404, errcode.NotFound)
}

// Verifies: FR-PERM-011 (administrator status gives both rights on every
// existing item, never on a missing one), FR-PERM-004 (visible speakers)
func TestRightsEvaluator(t *testing.T) {
	ctx := t.Context()
	r := Rights{Store: newFakeRights()}
	alice := Caller{UserID: aliceID}
	admin := Caller{UserID: adminID, IsAdmin: true}
	tests := []struct {
		name string
		got  func() (ItemRights, error)
		want ItemRights
	}{
		{"alice, used speaker", func() (ItemRights, error) { return r.Speaker(ctx, alice, speakerUsable) }, ItemRights{Exists: true, Use: true}},
		{"alice, hidden speaker", func() (ItemRights, error) { return r.Speaker(ctx, alice, speakerHidden) }, ItemRights{Exists: true}},
		{"admin, hidden speaker", func() (ItemRights, error) { return r.Speaker(ctx, admin, speakerHidden) }, ItemRights{Exists: true, Use: true, Manage: true}},
		{"admin, unknown speaker", func() (ItemRights, error) { return r.Speaker(ctx, admin, speakerUnknown) }, ItemRights{}},
		{"alice, managed room", func() (ItemRights, error) { return r.Room(ctx, alice, roomManaged) }, ItemRights{Exists: true, Use: true, Manage: true}},
		{"alice, hidden room", func() (ItemRights, error) { return r.Room(ctx, alice, roomHidden) }, ItemRights{Exists: true}},
		{"admin, hidden room", func() (ItemRights, error) { return r.Room(ctx, admin, roomHidden) }, ItemRights{Exists: true, Use: true, Manage: true}},
		{"admin, unknown room", func() (ItemRights, error) { return r.Room(ctx, admin, uuidOf(49)) }, ItemRights{}},
		{"nil store", func() (ItemRights, error) { return Rights{}.Speaker(ctx, admin, speakerUsable) }, ItemRights{}},
	}
	for _, tc := range tests {
		got, err := tc.got()
		if err != nil || got != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.name, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		fn   func() (bool, error)
		want bool
	}{
		{"CanUseSpeaker", func() (bool, error) { return r.CanUseSpeaker(ctx, alice, speakerUsable) }, true},
		{"CanManageSpeaker, Use only", func() (bool, error) { return r.CanManageSpeaker(ctx, alice, speakerUsable) }, false},
		{"CanManageSpeaker", func() (bool, error) { return r.CanManageSpeaker(ctx, alice, speakerManaged) }, true},
		{"CanManageRoom", func() (bool, error) { return r.CanManageRoom(ctx, alice, roomManaged) }, true},
		{"CanManageRoom, hidden", func() (bool, error) { return r.CanManageRoom(ctx, alice, roomHidden) }, false},
	} {
		if got, err := tc.fn(); err != nil || got != tc.want {
			t.Errorf("%s = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	if ids, _ := r.VisibleSpeakerIDs(ctx, admin); len(ids) != 3 {
		t.Errorf("administrator sees %d speakers, want 3", len(ids))
	}
	if ids, _ := r.VisibleSpeakerIDs(ctx, alice); len(ids) != 2 {
		t.Errorf("alice sees %d speakers, want 2", len(ids))
	}
	if ids, err := (Rights{}).VisibleSpeakerIDs(ctx, admin); err != nil || ids == nil || len(ids) != 0 {
		t.Errorf("nil store: %v, %v", ids, err)
	}
}

// Verifies: FR-PERM-011 (administrators hold both rights on every existing
// speaker group and room, see every one), FR-PERM-004 (lists show only
// items within the caller's Use), D-014 (Use without Manage)
func TestRightsEvaluatorGroupsAndRooms(t *testing.T) {
	ctx := t.Context()
	r := Rights{Store: newFakeRights()}
	alice := Caller{UserID: aliceID}
	admin := Caller{UserID: adminID, IsAdmin: true}
	for _, tc := range []struct {
		name   string
		caller Caller
		group  pgtype.UUID
		want   ItemRights
	}{
		{"alice, usable group", alice, groupUsable, ItemRights{Exists: true, Use: true}},
		{"alice, hidden group", alice, groupHidden, ItemRights{Exists: true}},
		{"admin, hidden group", admin, groupHidden, ItemRights{Exists: true, Use: true, Manage: true}},
		{"admin, unknown group", admin, uuidOf(59), ItemRights{}},
	} {
		if got, err := r.SpeakerGroup(ctx, tc.caller, tc.group); err != nil || got != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.name, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		fn   func() (bool, error)
		want bool
	}{
		{"CanUseSpeakerGroup", func() (bool, error) { return r.CanUseSpeakerGroup(ctx, alice, groupUsable) }, true},
		{"CanUseSpeakerGroup, hidden", func() (bool, error) { return r.CanUseSpeakerGroup(ctx, alice, groupHidden) }, false},
		{"CanManageSpeakerGroup, Use only", func() (bool, error) { return r.CanManageSpeakerGroup(ctx, alice, groupUsable) }, false},
		{"CanManageSpeakerGroup, admin", func() (bool, error) { return r.CanManageSpeakerGroup(ctx, admin, groupHidden) }, true},
		{"CanUseRoom", func() (bool, error) { return r.CanUseRoom(ctx, alice, roomManaged) }, true},
		{"CanUseRoom, hidden", func() (bool, error) { return r.CanUseRoom(ctx, alice, roomHidden) }, false},
	} {
		if got, err := tc.fn(); err != nil || got != tc.want {
			t.Errorf("%s = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		fn   func() ([]pgtype.UUID, error)
		want []pgtype.UUID
	}{
		{"alice rooms", func() ([]pgtype.UUID, error) { return r.VisibleRoomIDs(ctx, alice) }, []pgtype.UUID{roomManaged}},
		{"admin rooms", func() ([]pgtype.UUID, error) { return r.VisibleRoomIDs(ctx, admin) }, []pgtype.UUID{roomManaged, roomHidden}},
		{"alice groups", func() ([]pgtype.UUID, error) { return r.VisibleSpeakerGroupIDs(ctx, alice) }, []pgtype.UUID{groupUsable}},
		{"admin groups", func() ([]pgtype.UUID, error) { return r.VisibleSpeakerGroupIDs(ctx, admin) }, []pgtype.UUID{groupUsable, groupHidden}},
		{"nil store rooms", func() ([]pgtype.UUID, error) { return Rights{}.VisibleRoomIDs(ctx, admin) }, []pgtype.UUID{}},
		{"nil store groups", func() ([]pgtype.UUID, error) { return Rights{}.VisibleSpeakerGroupIDs(ctx, admin) }, []pgtype.UUID{}},
	} {
		if got, err := tc.fn(); err != nil || got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}

	// Rooms answers Room for each listed room in one store call (BUG-005,
	// listRooms), with an entry for unknown IDs too.
	unknown := uuidOf(58)
	listed := []pgtype.UUID{roomManaged, roomHidden, unknown, roomManaged}
	for _, caller := range []Caller{alice, admin} {
		got, err := r.Rooms(ctx, caller, listed)
		if err != nil || len(got) != 3 {
			t.Fatalf("Rooms(%v) = %v, %v", caller.IsAdmin, got, err)
		}
		for _, id := range listed {
			if want, _ := r.Room(ctx, caller, id); got[id] != want {
				t.Errorf("Rooms(%v)[%v] = %+v, want %+v", caller.IsAdmin, id, got[id], want)
			}
		}
	}
	if got, err := (Rights{}).Rooms(ctx, admin, listed); err != nil || len(got) != 3 || got[unknown] != (ItemRights{}) {
		t.Errorf("nil store Rooms = %v, %v", got, err)
	}

	// SpeakerGroups does the same for speaker groups (listSpeakerGroups).
	groups := []pgtype.UUID{groupUsable, groupHidden, unknown, groupUsable}
	for _, caller := range []Caller{alice, admin} {
		got, err := r.SpeakerGroups(ctx, caller, groups)
		if err != nil || len(got) != 3 {
			t.Fatalf("SpeakerGroups(%v) = %v, %v", caller.IsAdmin, got, err)
		}
		for _, id := range groups {
			if want, _ := r.SpeakerGroup(ctx, caller, id); got[id] != want {
				t.Errorf("SpeakerGroups(%v)[%v] = %+v, want %+v", caller.IsAdmin, id, got[id], want)
			}
		}
	}
	if got, err := (Rights{}).SpeakerGroups(ctx, admin, groups); err != nil || len(got) != 3 || got[unknown] != (ItemRights{}) {
		t.Errorf("nil store SpeakerGroups = %v, %v", got, err)
	}
}

// Libraries beyond the shared fakeRights fixture; the grants map holds the
// effective rights from grants and publication (rights_integration_test.go
// tests how PostgreSQL computes them).
var (
	libraryUsable  = uuidOf(81) // alice: Use
	libraryManaged = uuidOf(82) // alice: Use and Manage
	libraryHidden  = uuidOf(83) // alice: nothing
	libraryUnknown = uuidOf(89) // no library
)

// The router's use:library and manage:library rules (browseLibrary,
// deleteLibraryItem). Neither is served by fakeApp, so an admitted request
// gets the router's "not available yet" 403, told apart from a refusal by
// its message; deleteLibraryItem's handler is a placeholder in the server
// too (later FEAT-021 tasks).
//
// Verifies: FR-PERM-002 (Use only under manage:library is 403),
// FR-PERM-004 / FR-PERM-005 (no Use and an unknown library answer 404
// alike), FR-PERM-011 (administrators pass on every existing library),
// NFR-PERM-001
func TestLibraryRules(t *testing.T) {
	f := newFixture(t, config.Requests{})
	f.rights.set(func() {
		for _, id := range []pgtype.UUID{libraryUsable, libraryManaged, libraryHidden} {
			f.rights.libraries[id] = true
		}
		f.rights.grants[rightsKey{aliceID, libraryUsable}] = useOnly
		f.rights.grants[rightsKey{aliceID, libraryManaged}] = useManage
	})
	const admitted = "This operation is not available yet."
	for _, k := range []struct {
		name, method, suffix string
		manage               bool
	}{
		{"use:library", "GET", "/items", false},
		{"manage:library", "DELETE", "/items/aW1n", true},
	} {
		h := func(token string) map[string]string {
			c := ""
			if token != "" {
				c = access(token)
			}
			if k.method == "GET" {
				return cookie(c)
			}
			hd := stateChanging(c)
			delete(hd, "Content-Type")
			return hd
		}
		useStatus, useMsg := 403, admitted
		if k.manage {
			useMsg = "This operation needs the Manage right on the library."
		}
		for _, tc := range []struct {
			name, id, token string
			wantStatus      int
			wantMsg         string
		}{
			{"without cookie", libraryUsable.String(), "", 401, ""},
			{"with malformed id", "not-a-uuid", aliceAccess, 400, ""},
			{"for an unknown library", libraryUnknown.String(), aliceAccess, 404, "No such resource."},
			{"for a hidden library", libraryHidden.String(), aliceAccess, 404, "No such resource."},
			{"with Use", libraryUsable.String(), aliceAccess, useStatus, useMsg},
			{"with Manage", libraryManaged.String(), aliceAccess, 403, admitted},
			{"as administrator", libraryHidden.String(), adminAccess, 403, admitted},
			{"as administrator for an unknown library", libraryUnknown.String(), adminAccess, 404, "No such resource."},
		} {
			t.Run(k.name+" "+tc.name, func(t *testing.T) {
				resp := do(t, f.c, k.method, f.srv.URL+"/api/v1/libraries/"+tc.id+k.suffix, "", h(tc.token))
				if resp.StatusCode != tc.wantStatus {
					t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
				}
				if tc.wantMsg != "" {
					if e := decodeEnvelope(t, resp); e.Error.Message != tc.wantMsg {
						t.Errorf("message = %q, want %q", e.Error.Message, tc.wantMsg)
					}
				}
			})
		}
	}
}
