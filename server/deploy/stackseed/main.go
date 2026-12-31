// Command stackseed fills the local staging stack with test data (`task
// staging:up`, after stackadmin): rooms (some with a plan and placed
// speakers), adopted speakers, speaker groups, users, an extra administrator,
// user groups with members and grants, audio libraries on the fixture folder
// (published, unpublished and disabled), playlists and favourites when the
// build has them, and a few pending speakers left to adopt by hand. Everything goes through the App API as the staging
// administrator, and through the node-sim control interface for the nodes,
// so the data is what a person clicking through the web interface would make.
//
//	stackseed -dir .staging -server https://localhost:28443 -sim http://127.0.0.1:29090
//
// It runs once per staging database: after a complete run it writes the
// marker file seeded into -dir (removed by `task staging:reset` and `task staging:refill`), and a rerun
// does nothing, so later changes by hand are never overwritten. Within a run
// every item is looked up by name first and only created when it is missing,
// so a run that failed half-way can simply be repeated (with -password only
// after task staging:reset once a seeded user exists).
//
// Every seeded user has the password in seedPassword, or the one -password
// gives (staging:up passes MOTIF_STAGING_ADMIN_PASSWORD when staging is bound
// beyond this machine, ADR 0111). With -password it refuses to run while any
// seeded user exists already (ownSeedRefusal). The marker's first line says
// which kind the seeded users have:
// "fixed" or "own"; the password itself is never written or printed. The
// users are listed in the seed data below and in the description of `task
// staging:up`.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/internal/appclient"
	"github.com/KoenigLukas/motif/server/deploy/internal/stackfiles"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "stackseed: %v\n", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: stackseed -dir <folder> -server <https url> -sim <node-sim control url> [-origin <url>] [-password <password>]")

func run(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("stackseed", flag.ContinueOnError)
	dir := flags.String("dir", "", "staging secrets folder: browser.crt, the administrator's credential files, the marker (required)")
	server := flags.String("server", "", "URL of the staging browser listener (required)")
	sim := flags.String("sim", "", "URL of the node-sim control interface (required)")
	origin := flags.String("origin", "", "Origin header of state-changing calls (default: -server)")
	program := flags.String("samples", "dist/samplemusic/samplemusic", "the program deploy/samplemusic, built for the containers")
	project := flags.String("project", "", "Compose project of the stack; a music folder of this machine that its server mounts becomes the library My music")
	own := flags.String("password", "", "password of every seeded user (default: the fixed seedPassword)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *server == "" || *sim == "" || flags.NArg() > 0 {
		return errUsage
	}
	if *origin == "" {
		*origin = *server
	}
	marker := filepath.Join(*dir, stackfiles.SeededFile)
	if _, err := os.Stat(marker); err == nil {
		fmt.Fprintf(stdout, "test data already seeded (delete %s to seed again)\n", marker)
		return nil
	}
	seedPW, kind, err := seedPasswordFor(*own)
	if err != nil {
		return err
	}
	username, err := readTrimmed(filepath.Join(*dir, stackfiles.AdminUsernameFile))
	if err != nil {
		return err
	}
	password, err := readTrimmed(filepath.Join(*dir, stackfiles.AdminPasswordFile))
	if err != nil {
		return err
	}
	httpClient, err := trustingClient(filepath.Join(*dir, "browser.crt"))
	if err != nil {
		return err
	}
	s := &seeder{
		out:       stdout,
		password:  seedPW,
		project:   *project,
		program:   *program,
		origin:    *origin,
		clients:   map[string]*appapi.ClientWithResponses{},
		adminName: username, adminPassword: password,
		sim: simclient.New(strings.TrimRight(*sim, "/"), &http.Client{Timeout: 6 * time.Minute}),
	}
	s.newClient = func() (*appapi.ClientWithResponses, error) { return appclient.New(*server, *origin, httpClient, true) }
	// Two clients: the administrator's keeps its session cookie in a jar; the
	// sign-up one has none, so a signup never replaces that session.
	if s.anon, err = appclient.New(*server, *origin, httpClient, false); err != nil {
		return err
	}
	if s.admin, err = s.signIn(ctx, username, password); err != nil {
		return err
	}
	defer func() { _, _ = s.admin.LogoutWithResponse(context.WithoutCancel(ctx)) }()

	// ADR 0111: an own password needs every seeded user to be created now, so
	// the marker's kind is the kind the users have (ownSeedRefusal).
	if kind == seededOwn {
		list, err := s.admin.ListUsersWithResponse(ctx)
		if err := expect(list, err, http.StatusOK, "list users"); err != nil {
			return err
		}
		names := make([]string, 0, len(list.JSON200.Items))
		for _, u := range list.JSON200.Items {
			names = append(names, u.Username)
		}
		if err := ownSeedRefusal(kind, names); err != nil {
			return err
		}
	}
	// The marker follows the users step, so it is written only once every
	// seeded user exists.
	for _, step := range []func(context.Context) error{s.rooms, s.speakers, s.plans, s.floors, s.speakerGroups, s.users, s.libraries, s.userGroups, s.userGrants, s.account, s.music, s.ownMusic, s.online, s.offline} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	if err := os.WriteFile(marker, []byte(kind+"\nseeded "+time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		return err
	}
	if kind == seededOwn {
		fmt.Fprintln(stdout, "test data seeded; every seeded user has the staging administrator's password (MOTIF_STAGING_ADMIN_PASSWORD)")
	} else {
		fmt.Fprintf(stdout, "test data seeded; every seeded user's password is %q\n", seedPassword)
	}
	return nil
}

// seeder holds the clients and the IDs found or created so far, by name.
type seeder struct {
	out                      io.Writer
	password                 string // of every seeded user (seedPasswordFor)
	adminName, adminPassword string
	clients                  map[string]*appapi.ClientWithResponses // of the seeded users
	project                  string                                 // of Compose
	program                  string                                 // deploy/samplemusic
	origin                   string
	newClient                func() (*appapi.ClientWithResponses, error)
	admin, anon              *appapi.ClientWithResponses
	sim                      *simclient.Client
	roomIDs                  map[string]common.Id
	speakerIDs               map[string]common.Id
	groupIDs                 map[string]common.Id
	userIDs                  map[string]common.Id
	libraryIDs               map[string]common.Id
	samples                  string // the folder of the library with the sample music, when this run made it
}

// signIn returns a client with a session of its own.
func (s *seeder) signIn(ctx context.Context, username, password string) (*appapi.ClientWithResponses, error) {
	client, err := s.newClient()
	if err != nil {
		return nil, err
	}
	login, err := client.LoginWithResponse(ctx, appapi.LoginJSONRequestBody{Username: username, Password: &password})
	if err := expect(login, err, http.StatusOK, fmt.Sprintf("sign in as %q", username)); err != nil {
		return nil, err
	}
	return client, nil
}

func (s *seeder) rooms(ctx context.Context) error {
	list, err := s.admin.ListRoomsWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list rooms"); err != nil {
		return err
	}
	s.roomIDs = map[string]common.Id{}
	for _, r := range list.JSON200.Items {
		s.roomIDs[strings.ToLower(r.Name)] = r.Id
	}
	for _, r := range seedRooms {
		if _, ok := s.roomIDs[strings.ToLower(r.Name)]; ok {
			continue
		}
		body := appapi.CreateRoomJSONRequestBody{Name: r.Name}
		if r.Description != "" {
			body.Description = &r.Description
		}
		resp, err := s.admin.CreateRoomWithResponse(ctx, body)
		if err := expect(resp, err, http.StatusCreated, "create room "+r.Name); err != nil {
			return err
		}
		s.roomIDs[strings.ToLower(r.Name)] = resp.JSON201.Id
		fmt.Fprintf(s.out, "created room %q\n", r.Name)
	}
	return nil
}

// speakers adopts one node-sim node per seeded speaker that does not exist
// yet, creating nodes as needed, and leaves seedPending nodes pending.
func (s *seeder) speakers(ctx context.Context) error {
	list, err := s.admin.ListSpeakersWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list speakers"); err != nil {
		return err
	}
	s.speakerIDs = map[string]common.Id{}
	for _, sp := range list.JSON200.Items {
		s.speakerIDs[strings.ToLower(sp.Name)] = sp.Id
	}
	var missing []seedSpeaker
	for _, sp := range seedSpeakers {
		if _, ok := s.speakerIDs[strings.ToLower(sp.Name)]; !ok {
			missing = append(missing, sp)
		}
	}

	nodes, err := s.sim.List(ctx)
	if err != nil {
		return fmt.Errorf("list node-sim nodes (is the sim profile running?): %w", err)
	}
	var pending []simclient.State
	for _, n := range nodes {
		if n.AdoptionState != "adopted" && n.AdoptionState != "rejected" && !n.NeedsFreshSetup {
			pending = append(pending, n)
		}
	}
	for i := len(pending); i < len(missing)+seedPending; i++ {
		n, err := s.sim.Create(ctx, seedNodeShapes[i%len(seedNodeShapes)])
		if err != nil {
			return fmt.Errorf("create a node-sim node: %w", err)
		}
		pending = append(pending, n)
		fmt.Fprintf(s.out, "created simulated node %s\n", n.SimID)
	}
	if len(missing) == 0 {
		return nil
	}

	// Each node must have registered and shown a pairing code before it can
	// be adopted; node-sim asks the server for a new code when one expires.
	codes := map[string]string{}
	for _, n := range pending[:len(missing)] {
		st, err := s.sim.Wait(ctx, n.SimID, simclient.StatePairingCode, time.Minute)
		if err != nil {
			return fmt.Errorf("node-sim node %s shows no pairing code: %w", n.SimID, err)
		}
		if st.PairingCode == nil {
			return fmt.Errorf("node-sim node %s shows no pairing code", n.SimID)
		}
		codes[st.Identity] = st.PairingCode.Code
	}
	ps, err := s.admin.ListPendingSpeakersWithResponse(ctx)
	if err := expect(ps, err, http.StatusOK, "list pending speakers"); err != nil {
		return err
	}
	byIdentity := map[string]common.Id{}
	for _, p := range ps.JSON200.Items {
		byIdentity[p.NodeIdentity] = p.Id
	}
	for i, sp := range missing {
		n := pending[i]
		id, ok := byIdentity[n.Identity]
		if !ok {
			return fmt.Errorf("node-sim node %s is not among the pending speakers", n.SimID)
		}
		code := codes[n.Identity]
		body := appapi.AdoptSpeakerJSONRequestBody{Name: sp.Name, PairingCode: &code}
		if sp.Room != "" {
			room := s.roomIDs[strings.ToLower(sp.Room)]
			body.RoomId = &room
		}
		resp, err := s.admin.AdoptSpeakerWithResponse(ctx, id, body)
		if err := expect(resp, err, http.StatusOK, "adopt speaker "+sp.Name); err != nil {
			return err
		}
		s.speakerIDs[strings.ToLower(sp.Name)] = resp.JSON200.Id
		fmt.Fprintf(s.out, "adopted speaker %q\n", sp.Name)
	}
	return nil
}

// online waits until the seeded speakers have reported to the server, so staging
// is ready to play when the seed ends.
func (s *seeder) online(ctx context.Context) error {
	for end := time.Now().Add(time.Minute); ; {
		list, err := s.admin.ListSpeakersWithResponse(ctx)
		if err := expect(list, err, http.StatusOK, "list speakers"); err != nil {
			return err
		}
		online := map[string]bool{}
		for _, sp := range list.JSON200.Items {
			online[strings.ToLower(sp.Name)] = sp.Online
		}
		missing := slices.DeleteFunc(slices.Clone(seedSpeakers), func(sp seedSpeaker) bool { return sp.Gone || online[strings.ToLower(sp.Name)] })
		if len(missing) == 0 {
			fmt.Fprintln(s.out, "the speakers are online")
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("%d speakers are not online, %q among them", len(missing), missing[0].Name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// offline writes the lines of seedLogs and then removes the simulated nodes of
// the speakers that are to be offline.
func (s *seeder) offline(ctx context.Context) error {
	list, err := s.admin.ListSpeakersWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list speakers"); err != nil {
		return err
	}
	nodes, err := s.sim.List(ctx)
	if err != nil {
		return err
	}
	simIDs := map[string]string{}
	for _, sp := range list.JSON200.Items {
		for _, n := range nodes {
			if n.SpeakerID == sp.Id.String() {
				simIDs[strings.ToLower(sp.Name)] = n.SimID
			}
		}
	}
	for _, l := range seedLogs {
		if id := simIDs[strings.ToLower(l.Speaker)]; id != "" {
			if err := s.sim.SubmitLog(ctx, id, simclient.LogRequest{Level: l.Level, Text: l.Text}); err != nil {
				return err
			}
		}
	}
	for _, sp := range seedSpeakers {
		if id := simIDs[strings.ToLower(sp.Name)]; sp.Gone && id != "" {
			if err := s.sim.Delete(ctx, id); err != nil {
				return err
			}
			fmt.Fprintf(s.out, "removed the simulated node of %q\n", sp.Name)
		}
	}
	return nil
}

// plans puts each room plan and places the speakers given a position. It
// repeats safely: putRoomPlan with the same size keeps the positions.
func (s *seeder) plans(ctx context.Context) error {
	for _, r := range seedRooms {
		if r.Plan == nil {
			continue
		}
		room := s.roomIDs[strings.ToLower(r.Name)]
		resp, err := s.admin.PutRoomPlanWithResponse(ctx, room, *r.Plan)
		if err := expect(resp, err, http.StatusOK, "put the plan of "+r.Name); err != nil {
			return err
		}
	}
	for _, sp := range seedSpeakers {
		if sp.Position == nil {
			continue
		}
		resp, err := s.admin.SetRoomSpeakerPositionWithResponse(ctx, s.roomIDs[strings.ToLower(sp.Room)], s.speakerIDs[strings.ToLower(sp.Name)], *sp.Position)
		if err := expect(resp, err, http.StatusOK, "place speaker "+sp.Name); err != nil {
			return err
		}
	}
	fmt.Fprintln(s.out, "room plans set")
	return nil
}

// floors makes the floors that are missing and puts the rooms that are on none
// in their places. A room that has a floor stays where it is.
func (s *seeder) floors(ctx context.Context) error {
	return s.skipped(s.houseFloors(ctx), "floors")
}

func (s *seeder) houseFloors(ctx context.Context) error {
	type floor struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var have struct {
		Items []floor `json:"items"`
	}
	if err := s.call(ctx, s.admin, http.MethodGet, "/floors", nil, http.StatusOK, &have); err != nil {
		return err
	}
	ids := map[string]string{}
	for _, f := range have.Items {
		ids[strings.ToLower(f.Name)] = f.ID
	}
	for _, name := range seedFloors {
		if ids[strings.ToLower(name)] != "" {
			continue
		}
		var made floor
		if err := s.call(ctx, s.admin, http.MethodPost, "/floors", map[string]any{"name": name}, http.StatusCreated, &made); err != nil {
			return fmt.Errorf("floor %s: %w", name, err)
		}
		ids[strings.ToLower(name)] = made.ID
		fmt.Fprintf(s.out, "created floor %q\n", name)
	}
	for _, r := range seedRooms {
		id, floorID := s.roomIDs[strings.ToLower(r.Name)].String(), ids[strings.ToLower(r.Floor)]
		var room struct {
			FloorID *string `json:"floorId"`
		}
		if err := s.call(ctx, s.admin, http.MethodGet, "/rooms/"+id, nil, http.StatusOK, &room); err != nil {
			return fmt.Errorf("room %s: %w", r.Name, err)
		}
		if room.FloorID != nil {
			continue
		}
		if err := s.call(ctx, s.admin, http.MethodPatch, "/rooms/"+id, map[string]any{"floorId": floorID}, http.StatusOK, nil); err != nil {
			return fmt.Errorf("floor of %s: %w", r.Name, err)
		}
		place := map[string]any{"floorId": floorID, "places": []any{map[string]any{"roomId": id, "place": r.Place}}}
		if err := s.call(ctx, s.admin, http.MethodPatch, "/house/places", place, http.StatusOK, nil); err != nil {
			return fmt.Errorf("place of %s: %w", r.Name, err)
		}
	}
	fmt.Fprintln(s.out, "rooms put on their floors")
	return nil
}

func (s *seeder) speakerGroups(ctx context.Context) error {
	list, err := s.admin.ListSpeakerGroupsWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list speaker groups"); err != nil {
		return err
	}
	s.groupIDs = map[string]common.Id{}
	for _, g := range list.JSON200.Items {
		s.groupIDs[strings.ToLower(g.Name)] = g.Id
	}
	for _, g := range seedSpeakerGroups {
		if _, ok := s.groupIDs[strings.ToLower(g.Name)]; ok {
			continue
		}
		ids := make([]common.Id, 0, len(g.Speakers))
		for _, name := range g.Speakers {
			ids = append(ids, s.speakerIDs[strings.ToLower(name)])
		}
		body := appapi.CreateSpeakerGroupJSONRequestBody{Name: g.Name, SpeakerIds: &ids}
		if g.Description != "" {
			body.Description = &g.Description
		}
		resp, err := s.admin.CreateSpeakerGroupWithResponse(ctx, body)
		if err := expect(resp, err, http.StatusCreated, "create speaker group "+g.Name); err != nil {
			return err
		}
		s.groupIDs[strings.ToLower(g.Name)] = resp.JSON201.Id
		fmt.Fprintf(s.out, "created speaker group %q\n", g.Name)
	}
	return nil
}

// users signs each missing user up with an invitation, then makes the
// administrators administrators.
func (s *seeder) users(ctx context.Context) error {
	list, err := s.admin.ListUsersWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list users"); err != nil {
		return err
	}
	s.userIDs = map[string]common.Id{}
	admins := map[string]bool{}
	for _, u := range list.JSON200.Items {
		s.userIDs[strings.ToLower(u.Username)] = u.Id
		admins[strings.ToLower(u.Username)] = u.IsAdmin
	}
	for _, u := range seedUsers {
		key := strings.ToLower(u.Username)
		if _, ok := s.userIDs[key]; !ok {
			inv, err := s.admin.CreateInvitationWithResponse(ctx, appapi.CreateInvitationJSONRequestBody{})
			if err := expect(inv, err, http.StatusCreated, "create an invitation"); err != nil {
				return err
			}
			token, err := appclient.LinkToken(inv.JSON201.Link)
			if err != nil {
				return err
			}
			pw := s.password
			signup, err := s.anon.SignupWithResponse(ctx, appapi.SignupJSONRequestBody{Token: &token, Username: u.Username, Password: &pw})
			if err := expect(signup, err, http.StatusCreated, "sign up "+u.Username); err != nil {
				return err
			}
			s.userIDs[key] = signup.JSON201.User.Id
			fmt.Fprintf(s.out, "created user %q\n", u.Username)
		}
		if u.Admin && !admins[key] {
			resp, err := s.admin.SetAdministratorStatusWithResponse(ctx, s.userIDs[key], appapi.SetAdministratorStatusJSONRequestBody{IsAdmin: true})
			if err := expect(resp, err, http.StatusOK, "make "+u.Username+" an administrator"); err != nil {
				return err
			}
			fmt.Fprintf(s.out, "made %q an administrator\n", u.Username)
		}
	}
	return nil
}

// userGroups creates the missing user groups and sets every seeded group's
// members and grants (replacing them, so a rerun converges).
func (s *seeder) userGroups(ctx context.Context) error {
	list, err := s.admin.ListUserGroupsWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list user groups"); err != nil {
		return err
	}
	ids := map[string]common.Id{}
	for _, g := range list.JSON200.Items {
		ids[strings.ToLower(g.Name)] = g.Id
	}
	for _, g := range seedUserGroups {
		id, ok := ids[strings.ToLower(g.Name)]
		if !ok {
			resp, err := s.admin.CreateUserGroupWithResponse(ctx, appapi.CreateUserGroupJSONRequestBody{Name: g.Name})
			if err := expect(resp, err, http.StatusCreated, "create user group "+g.Name); err != nil {
				return err
			}
			id = resp.JSON201.Id
			fmt.Fprintf(s.out, "created user group %q\n", g.Name)
		}
		members := make([]common.Id, 0, len(g.Members))
		for _, m := range g.Members {
			members = append(members, s.userIDs[strings.ToLower(m)])
		}
		mr, err := s.admin.ReplaceUserGroupMembersWithResponse(ctx, id, appapi.ReplaceUserGroupMembersJSONRequestBody{UserIds: members})
		if err := expect(mr, err, http.StatusOK, "set the members of "+g.Name); err != nil {
			return err
		}
		for _, k := range []struct {
			kind   appapi.ItemKind
			grants []seedGrant
			ids    map[string]common.Id
		}{
			{appapi.Rooms, g.Rooms, s.roomIDs},
			{appapi.Speakers, g.Speakers, s.speakerIDs},
			{appapi.SpeakerGroups, g.SpeakerGroups, s.groupIDs},
			{appapi.Libraries, g.Libraries, s.libraryIDs},
		} {
			resp, err := s.admin.ReplaceUserGroupGrantsWithResponse(ctx, id, k.kind, grantSet(k.grants, k.ids))
			if err := expect(resp, err, http.StatusOK, fmt.Sprintf("set the %s grants of %s", k.kind, g.Name)); err != nil {
				return err
			}
		}
	}
	fmt.Fprintln(s.out, "user group members and grants set")
	return nil
}

func grantSet(grants []seedGrant, ids map[string]common.Id) appapi.GrantSet {
	set := appapi.GrantSet{Grants: []appapi.Grant{}}
	for _, g := range grants {
		set.Grants = append(set.Grants, appapi.Grant{ItemId: ids[strings.ToLower(g.Item)], Manage: g.Manage})
	}
	return set
}

func (s *seeder) userGrants(ctx context.Context) error {
	for _, u := range seedGrantsOfUsers {
		id := s.userIDs[strings.ToLower(u.User)]
		sp, err := s.admin.ReplaceUserGrantsWithResponse(ctx, id, appapi.Speakers, grantSet(u.Speakers, s.speakerIDs))
		if err := expect(sp, err, http.StatusOK, "set the speakers of "+u.User); err != nil {
			return err
		}
		lib, err := s.admin.ReplaceUserGrantsWithResponse(ctx, id, appapi.Libraries, grantSet(u.Libraries, s.libraryIDs))
		if err := expect(lib, err, http.StatusOK, "set the libraries of "+u.User); err != nil {
			return err
		}
	}
	return nil
}

// account gives the users their pictures and the administrator an open
// invitation and a program that is signed in.
func (s *seeder) account(ctx context.Context) error {
	avatars, err := s.admin.ListAvatarsWithResponse(ctx)
	if err := expect(avatars, err, http.StatusOK, "list avatars"); err != nil {
		return err
	}
	for i, u := range seedUsers {
		client, err := s.userClient(ctx, u.Username)
		if err != nil {
			return err
		}
		avatar := avatars.JSON200.Items[i%len(avatars.JSON200.Items)].Key
		me, err := client.UpdateMeWithResponse(ctx, appapi.MeUpdate{Avatar: &avatar})
		if err := expect(me, err, http.StatusOK, "set the picture of "+u.Username); err != nil {
			return err
		}
	}
	invitations, err := s.admin.ListInvitationsWithResponse(ctx)
	if err := expect(invitations, err, http.StatusOK, "list invitations"); err != nil {
		return err
	}
	if !slices.ContainsFunc(invitations.JSON200.Items, func(i appapi.Invitation) bool { return i.Note != nil && *i.Note == seedInvitation }) {
		note := seedInvitation
		inv, err := s.admin.CreateInvitationWithResponse(ctx, appapi.CreateInvitationJSONRequestBody{Note: &note})
		if err := expect(inv, err, http.StatusCreated, "create the open invitation"); err != nil {
			return err
		}
	}
	tokens, err := s.admin.ListMyDeviceTokensWithResponse(ctx)
	if err := expect(tokens, err, http.StatusOK, "list device tokens"); err != nil {
		return err
	}
	if len(tokens.JSON200.Items) == 0 {
		token, err := s.anon.CreateDeviceTokenWithResponse(ctx, appapi.DeviceTokenRequest{Name: seedToken, Username: s.adminName, Password: &s.adminPassword})
		if err := expect(token, err, http.StatusCreated, "sign a program in"); err != nil {
			return err
		}
	}
	return nil
}

// userClient returns the client of a seeded user, or of the administrator for
// adminUser. Each signs in once.
func (s *seeder) userClient(ctx context.Context, username string) (*appapi.ClientWithResponses, error) {
	if username == adminUser {
		return s.admin, nil
	}
	if c, ok := s.clients[username]; ok {
		return c, nil
	}
	c, err := s.signIn(ctx, username, s.password)
	if err == nil {
		s.clients[username] = c
	}
	return c, err
}

// libraries configures the missing libraries and publishes those marked so.
// Existing ones are left as they are.
func (s *seeder) libraries(ctx context.Context) error { return s.createLibraries(ctx, seedLibraries) }

func (s *seeder) createLibraries(ctx context.Context, libraries []seedLibrary) error {
	list, err := s.admin.ListLibrariesWithResponse(ctx)
	if err := expect(list, err, http.StatusOK, "list libraries"); err != nil {
		return err
	}
	s.libraryIDs = map[string]common.Id{}
	for _, l := range list.JSON200.Items {
		s.libraryIDs[strings.ToLower(l.Name)] = l.Id
	}
	for _, l := range libraries {
		if _, ok := s.libraryIDs[strings.ToLower(l.Name)]; ok {
			continue
		}
		body := appapi.CreateLibraryJSONRequestBody{Name: l.Name, Kind: l.Kind}
		if l.RootPath != "" { // none: the server creates the folder in its data root
			body.RootPath = &l.RootPath
		}
		if l.MountSource != "" {
			body.ExpectedMountSource = &l.MountSource
		}
		if l.Disabled {
			off := false
			body.Enabled = &off
		}
		resp, err := s.admin.CreateLibraryWithResponse(ctx, body)
		if err := expect(resp, err, http.StatusCreated, "create library "+l.Name); err != nil {
			return err
		}
		s.libraryIDs[strings.ToLower(l.Name)] = resp.JSON201.Id
		fmt.Fprintf(s.out, "created library %q\n", l.Name)
		if l.Samples {
			if err := s.makeSamples(ctx, *resp.JSON201.RootPath); err != nil {
				return err
			}
		}
		if l.Publish {
			pub, err := s.admin.PublishLibraryWithResponse(ctx, resp.JSON201.Id, appapi.PublishLibraryJSONRequestBody{AudienceAcknowledged: true})
			if err := expect(pub, err, http.StatusOK, "publish library "+l.Name); err != nil {
				return err
			}
			fmt.Fprintf(s.out, "published library %q\n", l.Name)
		}
	}
	return nil
}

// expect checks a call's error and status and describes a failure. resp is
// a generated response (a pointer to a struct with Body and HTTPResponse).
func expect(resp any, err error, status int, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	v := reflect.ValueOf(resp).Elem()
	hr, _ := v.FieldByName("HTTPResponse").Interface().(*http.Response)
	body, _ := v.FieldByName("Body").Interface().([]byte)
	if hr == nil {
		return fmt.Errorf("%s: no answer", what)
	}
	if hr.StatusCode != status {
		return fmt.Errorf("%s: %s", what, failure(hr, body))
	}
	return nil
}

// failure describes an unexpected answer.
func failure(resp *http.Response, body []byte) string {
	var e common.ErrorResponse
	if json.Unmarshal(body, &e) == nil && len(e.Error.Code) > 0 {
		return fmt.Sprintf("%d %s: %s", resp.StatusCode, e.Error.Code, e.Error.Message)
	}
	return fmt.Sprintf("unexpected answer %d", resp.StatusCode)
}

// trustingClient trusts only the staging browser certificate, the home CA that
// signs what the server presents (ADR 0149).
func trustingClient(certFile string) (*http.Client, error) {
	pem, err := os.ReadFile(certFile) // #nosec G304 -- the task names the staging folder.
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no PEM certificate", certFile)
	}
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
	}, nil
}

func readTrimmed(path string) (string, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the task names the staging folder.
	if err != nil {
		return "", fmt.Errorf("%w (run stackadmin first)", err)
	}
	return strings.TrimSpace(string(b)), nil
}
