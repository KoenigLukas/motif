package main

// Seeding of the load stack (FEAT-047.3): the accounts, speakers, groups,
// permissions and library of the D-083 scale, made through the App API and the
// node-sim control interface like deploy/stackseed does. Nothing is looked up
// by name: the seed runs once on a fresh stack and refuses any other.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/internal/appclient"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	// seedNodes is how many simulated nodes the stack runs: 32 adopted and one
	// kept pending for the 33rd-speaker check at the end of the run.
	seedNodes = 33
	// seedInvitedUsers plus the administrator are the 20 accounts of D-083.
	seedInvitedUsers = 19
	// seedPassword is the password of every invited account.
	seedPassword = "load-run-password"
	// seedUserGroup holds the 19 users.
	seedUserGroup = "load-users"
	// seedLibraryName is the library of the generated files.
	seedLibraryName = "load-library"
	// seedLibraryRoot is where compose.load.yaml mounts the generated folder
	// in the server container.
	seedLibraryRoot = "/srv/motif-load-library"
)

// seedGroupSizes are the sizes of the 8 speaker groups: one of 16 receivers,
// the rest split 2-2-2-2-2-3-3. They add up to the 32 adopted speakers.
var seedGroupSizes = [...]int{16, 2, 2, 2, 2, 2, 3, 3}

// seedPlan is what the seed makes, before any call.
type seedPlan struct {
	Users     []string       // usernames of the invited accounts
	Speakers  []string       // names of the adopted speakers
	Groups    []plannedGroup // speaker groups, in the order of seedGroupSizes
	UserGroup string
	Sessions  []plannedSession // one per speaker group
}

type plannedGroup struct {
	Name     string
	Speakers []int // indexes into seedPlan.Speakers
}

// plannedSession is one session of the run: User starts the file of Tone on
// speaker group Groups[Group]. The 8 users are distinct, so each user owns one
// session.
type plannedSession struct {
	User  string
	Group int
	Tone  int // Hz
}

// planSeed is pure: counts, the split of the speakers into groups and the
// assignment of users and tones to the sessions.
func planSeed() seedPlan {
	p := seedPlan{UserGroup: seedUserGroup}
	for i := 1; i <= seedInvitedUsers; i++ {
		p.Users = append(p.Users, fmt.Sprintf("load-user-%02d", i))
	}
	next := 0
	for g, size := range seedGroupSizes {
		pg := plannedGroup{Name: fmt.Sprintf("load-group-%d", g+1)}
		for range size {
			pg.Speakers = append(pg.Speakers, next)
			p.Speakers = append(p.Speakers, fmt.Sprintf("load-speaker-%02d", next+1))
			next++
		}
		p.Groups = append(p.Groups, pg)
		p.Sessions = append(p.Sessions, plannedSession{User: p.Users[g], Group: g, Tone: libraryTones[g]})
	}
	return p
}

// seedConfig is what the run loop gives the seed.
type seedConfig struct {
	Server        string       // https base of the browser listener, for example https://127.0.0.1:28444
	Origin        string       // Origin header of state-changing calls; empty means Server
	HTTP          *http.Client // trusts the server's browser certificate; copied, never modified
	SimURL        string       // node-sim control interface, for example http://127.0.0.1:19090
	AdminUser     string
	AdminPassword string
	LibraryRoot   string // path inside the server container; empty means seedLibraryRoot
	Out           io.Writer
}

// seededAccount is a signed-up or administrator account of the run.
type seededAccount struct {
	Username string
	Password string
	UserID   common.Id
	Admin    bool
}

// seededSpeaker is an adopted speaker and the simulated node behind it.
type seededSpeaker struct {
	Name      string
	SpeakerID common.Id
	SimID     string
	Identity  string
}

// seededGroup is a speaker group with its members.
type seededGroup struct {
	Name     string
	ID       common.Id
	Speakers []seededSpeaker
}

// seedSession is a planned session with the account that owns it.
type seedSession struct {
	User  seededAccount
	Group seededGroup
	Tone  int    // Hz
	File  string // library item ID of the tone's file
}

// seedResult is what the run loop needs after the seed.
type seedResult struct {
	Admin       seededAccount
	Users       []seededAccount // the 19 invited accounts
	UserGroupID common.Id
	LibraryID   common.Id
	Groups      []seededGroup
	Sessions    []seedSession
	FilesByTone map[int]string // library item IDs
	// Spare is the 33rd node, left pending for the end-of-run adoption check.
	Spare seededSpeaker
}

var errNotFresh = errors.New("the stack is not fresh")

// seedStack seeds a fresh stack. It does not repeat: on a stack that already
// holds speakers, simulated nodes, libraries, user groups or users other than
// the administrator it stops before changing anything, and a failure half-way
// needs `task load:down` and a new stack.
func seedStack(ctx context.Context, cfg seedConfig) (*seedResult, error) {
	plan := planSeed()
	out := cfg.Out
	if out == nil {
		out = io.Discard
	}
	root := cfg.LibraryRoot
	if root == "" {
		root = seedLibraryRoot
	}
	origin := cfg.Origin
	if origin == "" {
		origin = cfg.Server
	}
	admin, err := appclient.New(cfg.Server, origin, cfg.HTTP, true)
	if err != nil {
		return nil, err
	}
	anon, err := appclient.New(cfg.Server, origin, cfg.HTTP, false)
	if err != nil {
		return nil, err
	}
	sim := simclient.New(strings.TrimRight(cfg.SimURL, "/"), &http.Client{Timeout: 2 * time.Minute})

	pw := cfg.AdminPassword
	login, err := admin.LoginWithResponse(ctx, appapi.LoginJSONRequestBody{Username: cfg.AdminUser, Password: &pw})
	if err := seedExpect(login, err, http.StatusOK, "sign in as the administrator"); err != nil {
		return nil, err
	}
	defer func() { _, _ = admin.LogoutWithResponse(context.WithoutCancel(ctx)) }()

	res := &seedResult{
		Admin:       seededAccount{Username: cfg.AdminUser, Password: cfg.AdminPassword, Admin: true},
		FilesByTone: map[int]string{},
	}
	if err := seedCheckFresh(ctx, admin, sim); err != nil {
		return nil, err
	}
	if err := seedUsers(ctx, admin, anon, plan, res, out); err != nil {
		return nil, err
	}
	speakers, spare, err := seedAdopt(ctx, admin, sim, plan, out)
	if err != nil {
		return nil, err
	}
	res.Spare = spare
	if err := seedGroups(ctx, admin, plan, speakers, res, out); err != nil {
		return nil, err
	}
	if err := seedPermissions(ctx, admin, plan, res, out); err != nil {
		return nil, err
	}
	if err := seedToneLibrary(ctx, admin, root, res, out); err != nil {
		return nil, err
	}
	for _, s := range plan.Sessions {
		res.Sessions = append(res.Sessions, seedSession{
			User: res.Users[s.Group], Group: res.Groups[s.Group], Tone: s.Tone, File: res.FilesByTone[s.Tone],
		})
	}
	fmt.Fprintf(out, "seeded %d accounts, %d speakers in %d groups, %d library files\n",
		len(res.Users)+1, len(speakers), len(res.Groups), len(res.FilesByTone))
	return res, nil
}

// seedCheckFresh refuses a stack that holds anything the seed would make.
func seedCheckFresh(ctx context.Context, admin *appapi.ClientWithResponses, sim *simclient.Client) error {
	users, err := admin.ListUsersWithResponse(ctx)
	if err := seedExpect(users, err, http.StatusOK, "list users"); err != nil {
		return err
	}
	if n := len(users.JSON200.Items); n != 1 {
		return fmt.Errorf("%w: %d accounts, want only the administrator (run `task load:down`, then start again)", errNotFresh, n)
	}
	sp, err := admin.ListSpeakersWithResponse(ctx)
	if err := seedExpect(sp, err, http.StatusOK, "list speakers"); err != nil {
		return err
	}
	groups, err := admin.ListSpeakerGroupsWithResponse(ctx)
	if err := seedExpect(groups, err, http.StatusOK, "list speaker groups"); err != nil {
		return err
	}
	ug, err := admin.ListUserGroupsWithResponse(ctx)
	if err := seedExpect(ug, err, http.StatusOK, "list user groups"); err != nil {
		return err
	}
	libs, err := admin.ListLibrariesWithResponse(ctx)
	if err := seedExpect(libs, err, http.StatusOK, "list libraries"); err != nil {
		return err
	}
	// The first migration creates the default user group (FR-PERM-009): it is there on a fresh stack.
	ownGroups := 0
	for _, g := range ug.JSON200.Items {
		if !g.IsDefault {
			ownGroups++
		}
	}
	if len(sp.JSON200.Items)+len(groups.JSON200.Items)+ownGroups+len(libs.JSON200.Items) != 0 {
		return fmt.Errorf("%w: it holds speakers, groups or libraries (run `task load:down`, then start again)", errNotFresh)
	}
	nodes, err := sim.List(ctx)
	if err != nil {
		return fmt.Errorf("list node-sim nodes (is the sim profile running?): %w", err)
	}
	if len(nodes) != 0 {
		return fmt.Errorf("%w: node-sim already holds %d nodes", errNotFresh, len(nodes))
	}
	return nil
}

// seedUsers invites and signs up the 19 users.
func seedUsers(ctx context.Context, admin, anon *appapi.ClientWithResponses, plan seedPlan, res *seedResult, out io.Writer) error {
	for _, name := range plan.Users {
		inv, err := admin.CreateInvitationWithResponse(ctx, appapi.CreateInvitationJSONRequestBody{})
		if err := seedExpect(inv, err, http.StatusCreated, "create an invitation"); err != nil {
			return err
		}
		token, err := appclient.LinkToken(inv.JSON201.Link)
		if err != nil {
			return err
		}
		pw := seedPassword
		signup, err := anon.SignupWithResponse(ctx, appapi.SignupJSONRequestBody{Token: &token, Username: name, Password: &pw})
		if err := seedExpect(signup, err, http.StatusCreated, "sign up "+name); err != nil {
			return err
		}
		res.Users = append(res.Users, seededAccount{Username: name, Password: seedPassword, UserID: signup.JSON201.User.Id})
	}
	fmt.Fprintf(out, "created %d users\n", len(res.Users))
	return nil
}

// seedAdopt adopts the first 32 nodes one at a time and then creates the 33rd,
// which stays pending. It returns the adopted speakers in the order of
// plan.Speakers and the pending 33rd node.
//
// One at a time because every simulated node reaches the server from the one
// address of the node-sim container, and the server allows 60 requests a
// minute per source address before adoption (client-api.yaml, "Request
// rules"): 33 pending nodes at once drain that and are answered 429 for
// minutes. Real nodes have their own addresses. A node is adopted and online
// (its credential issued) before the next one registers.
func seedAdopt(ctx context.Context, admin *appapi.ClientWithResponses, sim *simclient.Client, plan seedPlan, out io.Writer) ([]seededSpeaker, seededSpeaker, error) {
	adopted := make([]seededSpeaker, 0, len(plan.Speakers))
	for _, name := range plan.Speakers {
		n, err := sim.Create(ctx, simclient.CreateRequest{})
		if err != nil {
			return nil, seededSpeaker{}, fmt.Errorf("create a node-sim node for %s: %w", name, err)
		}
		// The node registers and shows a pairing code before it can be adopted.
		st, err := sim.Wait(ctx, n.SimID, simclient.StatePairingCode, 2*time.Minute)
		if err != nil {
			return nil, seededSpeaker{}, fmt.Errorf("node-sim node %s shows no pairing code: %w", n.SimID, err)
		}
		if st.PairingCode == nil {
			return nil, seededSpeaker{}, fmt.Errorf("node-sim node %s shows no pairing code", n.SimID)
		}
		code := st.PairingCode.Code
		pending, err := admin.ListPendingSpeakersWithResponse(ctx)
		if err := seedExpect(pending, err, http.StatusOK, "list pending speakers"); err != nil {
			return nil, seededSpeaker{}, err
		}
		var id common.Id
		found := false
		for _, p := range pending.JSON200.Items {
			if p.NodeIdentity == st.Identity {
				id, found = p.Id, true
			}
		}
		if !found {
			return nil, seededSpeaker{}, fmt.Errorf("node-sim node %s is not among the pending speakers", n.SimID)
		}
		resp, err := admin.AdoptSpeakerWithResponse(ctx, id, appapi.AdoptSpeakerJSONRequestBody{Name: name, PairingCode: &code})
		if err := seedExpect(resp, err, http.StatusOK, "adopt speaker "+name); err != nil {
			return nil, seededSpeaker{}, err
		}
		if _, err := sim.Wait(ctx, n.SimID, simclient.StateOnline, 2*time.Minute); err != nil {
			return nil, seededSpeaker{}, fmt.Errorf("node-sim node %s of %s does not come online: %w", n.SimID, name, err)
		}
		adopted = append(adopted, seededSpeaker{Name: name, SpeakerID: resp.JSON200.Id, SimID: n.SimID, Identity: st.Identity})
	}
	fmt.Fprintf(out, "adopted %d speakers\n", len(adopted))
	spare, err := sim.Create(ctx, simclient.CreateRequest{})
	if err != nil {
		return nil, seededSpeaker{}, fmt.Errorf("create the spare node-sim node: %w", err)
	}
	fmt.Fprintf(out, "created %d simulated nodes, one left pending\n", seedNodes)
	return adopted, seededSpeaker{Name: "load-speaker-spare", SimID: spare.SimID, Identity: spare.Identity}, nil
}

// seedGroups creates the 8 speaker groups.
func seedGroups(ctx context.Context, admin *appapi.ClientWithResponses, plan seedPlan, speakers []seededSpeaker, res *seedResult, out io.Writer) error {
	for _, pg := range plan.Groups {
		g := seededGroup{Name: pg.Name}
		ids := make([]common.Id, 0, len(pg.Speakers))
		for _, i := range pg.Speakers {
			g.Speakers = append(g.Speakers, speakers[i])
			ids = append(ids, speakers[i].SpeakerID)
		}
		resp, err := admin.CreateSpeakerGroupWithResponse(ctx, appapi.CreateSpeakerGroupJSONRequestBody{Name: pg.Name, SpeakerIds: &ids})
		if err := seedExpect(resp, err, http.StatusCreated, "create speaker group "+pg.Name); err != nil {
			return err
		}
		g.ID = resp.JSON201.Id
		res.Groups = append(res.Groups, g)
	}
	fmt.Fprintf(out, "created %d speaker groups\n", len(res.Groups))
	return nil
}

// seedPermissions makes one user group of the 19 users with Use (not Manage)
// on the 8 speaker groups.
func seedPermissions(ctx context.Context, admin *appapi.ClientWithResponses, plan seedPlan, res *seedResult, out io.Writer) error {
	ug, err := admin.CreateUserGroupWithResponse(ctx, appapi.CreateUserGroupJSONRequestBody{Name: plan.UserGroup})
	if err := seedExpect(ug, err, http.StatusCreated, "create user group "+plan.UserGroup); err != nil {
		return err
	}
	res.UserGroupID = ug.JSON201.Id
	members := make([]common.Id, 0, len(res.Users))
	for _, u := range res.Users {
		members = append(members, u.UserID)
	}
	mr, err := admin.ReplaceUserGroupMembersWithResponse(ctx, res.UserGroupID, appapi.ReplaceUserGroupMembersJSONRequestBody{UserIds: members})
	if err := seedExpect(mr, err, http.StatusOK, "set the members of "+plan.UserGroup); err != nil {
		return err
	}
	grants := appapi.ReplaceUserGroupGrantsJSONRequestBody{Grants: []appapi.Grant{}}
	for _, g := range res.Groups {
		grants.Grants = append(grants.Grants, appapi.Grant{ItemId: g.ID, Manage: false})
	}
	gr, err := admin.ReplaceUserGroupGrantsWithResponse(ctx, res.UserGroupID, appapi.SpeakerGroups, grants)
	if err := seedExpect(gr, err, http.StatusOK, "set the speaker group grants of "+plan.UserGroup); err != nil {
		return err
	}
	fmt.Fprintf(out, "user group %q: %d members, Use on %d speaker groups\n", plan.UserGroup, len(members), len(grants.Grants))
	return nil
}

// seedToneLibrary creates the server_folder library on the mounted folder,
// publishes it, waits until it is available and lists the eight files.
func seedToneLibrary(ctx context.Context, admin *appapi.ClientWithResponses, root string, res *seedResult, out io.Writer) error {
	created, err := admin.CreateLibraryWithResponse(ctx, appapi.CreateLibraryJSONRequestBody{
		Name: seedLibraryName, Kind: appapi.LibraryCreateKindServerFolder, RootPath: &root,
	})
	if err := seedExpect(created, err, http.StatusCreated, "create the library"); err != nil {
		return err
	}
	res.LibraryID = created.JSON201.Id
	pub, err := admin.PublishLibraryWithResponse(ctx, res.LibraryID, appapi.PublishLibraryJSONRequestBody{AudienceAcknowledged: true})
	if err := seedExpect(pub, err, http.StatusOK, "publish the library"); err != nil {
		return err
	}
	// The library has no scan to wait for: it is read on demand. "Finished"
	// is the folder listing showing every generated file as supported.
	deadline := time.Now().Add(time.Minute)
	for {
		list, err := admin.BrowseLibraryWithResponse(ctx, res.LibraryID, &appapi.BrowseLibraryParams{})
		if err == nil && list.StatusCode() == http.StatusOK {
			if files, ok := seedToneFiles(list.JSON200.Entries); ok {
				res.FilesByTone = files
				break
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the library lists no complete set of %d supported tone files within a minute (is the folder mounted and generated?)", len(libraryTones))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	fmt.Fprintf(out, "library %q published with %d files\n", seedLibraryName, len(res.FilesByTone))
	return nil
}

// seedToneFiles maps a listing to item IDs by tone; ok is true when every
// tone's file is there and supported.
func seedToneFiles(entries []appapi.LibraryEntry) (map[int]string, bool) {
	files := map[int]string{}
	for _, tone := range libraryTones {
		for _, e := range entries {
			if e.Name == libraryFileName(tone) && e.Type == appapi.LibraryEntryTypeFile && (e.Supported == nil || *e.Supported) {
				files[tone] = e.ItemId
			}
		}
	}
	return files, len(files) == len(libraryTones)
}

// seedExpect checks a call's error and status and describes a failure; resp
// is a generated response with StatusCode, Body and HTTPResponse.
func seedExpect(resp interface {
	StatusCode() int
}, err error, status int, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if got := resp.StatusCode(); got != status {
		return fmt.Errorf("%s: answer %d, want %d%s", what, got, status, seedBody(resp))
	}
	return nil
}

// seedBody adds the (error) body of a generated response, cut to 300 bytes.
func seedBody(resp any) string {
	v := reflect.ValueOf(resp)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		if b, ok := v.Elem().FieldByName("Body").Interface().([]byte); ok && len(b) > 0 {
			if len(b) > 300 {
				b = b[:300]
			}
			return ": " + string(b)
		}
	}
	return ""
}
