package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// seedPassword is the password of every seeded user on a loopback-only
// staging (ADR 0059), like its admin / adminadmin login. With a bind beyond
// this machine the seed takes the administrator's own password instead
// (-password, ADR 0111).
const seedPassword = "password"

// The kinds of seed password the marker file records (first line), so
// staging:up can refuse a LAN bind over users with the fixed one.
const (
	seededFixed = "fixed"
	seededOwn   = "own"
)

// seedPasswordFor returns the password of every seeded user and its kind for
// the marker: seedPassword ("fixed") when own is empty, else own ("own"),
// which must meet the password policy (FR-AUTH-010: at least 8 characters)
// and hold no blank. An error never contains the password.
func seedPasswordFor(own string) (password, kind string, err error) {
	switch {
	case own == "":
		return seedPassword, seededFixed, nil
	case len([]rune(own)) < 8 || strings.ContainsAny(own, " \t\r\n"):
		return "", "", errors.New("-password needs at least 8 characters and no blanks")
	}
	return own, seededOwn, nil
}

// ownSeedRefusal decides whether a seed with an own password (kind) may run
// over the users that exist already (existing, any case). Users are only
// created, never changed, so an existing seeded user keeps whatever password
// it got before, perhaps the fixed one; the marker could then not say "own"
// truthfully. With kind "own" any seeded user that exists refuses the whole
// run, before anything is written; the error names those users and
// staging:reset, never a password. Kind "fixed" is never refused: its marker
// claims nothing an older user could contradict.
func ownSeedRefusal(kind string, existing []string) error {
	if kind != seededOwn {
		return nil
	}
	have := map[string]bool{}
	for _, n := range existing {
		have[strings.ToLower(n)] = true
	}
	var found []string
	for _, u := range seedUsers {
		if have[strings.ToLower(u.Username)] {
			found = append(found, u.Username)
		}
	}
	if len(found) == 0 {
		return nil
	}
	return fmt.Errorf("seeded users exist already (%s) and keep their earlier passwords, so -password cannot apply to them; run task staging:reset to seed again with an own password", strings.Join(found, ", "))
}

// seedPending is how many simulated nodes stay pending for adoption by hand.
const seedPending = 4

type seedRoom struct {
	Name        string
	Description string
	Plan        *appapi.RoomPlanSize // nil: no plan
}

type seedSpeaker struct {
	Name     string
	Room     string               // "": unassigned
	Position *appapi.PlanPosition // nil: not placed on the room's plan
}

type seedSpeakerGroup struct {
	Name        string
	Description string
	Speakers    []string
}

type seedLibrary struct {
	Name        string
	Kind        appapi.LibraryCreateKind
	RootPath    string // empty: the server creates the folder (server_folder only)
	MountSource string // nas_mount only
	Disabled    bool
	Publish     bool
}

type seedUser struct {
	Username string
	Admin    bool
}

type seedGrant struct {
	Item   string
	Manage bool // false: Use only
}

type seedUserGroup struct {
	Name          string
	Members       []string
	Rooms         []seedGrant
	Speakers      []seedGrant
	SpeakerGroups []seedGrant
}

func plan(w, h int) *appapi.RoomPlanSize { return &appapi.RoomPlanSize{Width: w, Height: h} }
func at(x, y int) *appapi.PlanPosition   { return &appapi.PlanPosition{X: x, Y: y} }

// The rooms: three with a plan, three without (one of them empty).
var seedRooms = []seedRoom{
	{Name: "Living room", Description: "Ground floor, facing the garden", Plan: plan(650, 480)},
	{Name: "Kitchen", Plan: plan(420, 360)},
	{Name: "Bedroom", Description: "First floor", Plan: plan(450, 400)},
	{Name: "Office"},
	{Name: "Garden", Description: "Terrace and lawn"},
	{Name: "Bathroom"},
}

// The adopted speakers. "Bedroom" stays unplaced on its plan and "Portable"
// has no room, so both of those states are on staging too.
var seedSpeakers = []seedSpeaker{
	{Name: "Living room left", Room: "Living room", Position: at(80, 60)},
	{Name: "Living room right", Room: "Living room", Position: at(570, 60)},
	{Name: "Living room sub", Room: "Living room", Position: at(325, 430)},
	{Name: "Kitchen ceiling", Room: "Kitchen", Position: at(210, 180)},
	{Name: "Bedside", Room: "Bedroom", Position: at(60, 340)},
	{Name: "Bedroom", Room: "Bedroom"},
	{Name: "Office desk", Room: "Office"},
	{Name: "Patio", Room: "Garden"},
	{Name: "Portable"},
}

var seedSpeakerGroups = []seedSpeakerGroup{
	{Name: "Downstairs", Description: "Living room and kitchen", Speakers: []string{"Living room left", "Living room right", "Living room sub", "Kitchen ceiling"}},
	{Name: "Party", Speakers: []string{"Living room left", "Living room right", "Living room sub", "Kitchen ceiling", "Patio", "Portable"}},
	{Name: "Night", Description: "Quiet speakers for the evening", Speakers: []string{"Bedside", "Bedroom"}},
}

var seedUsers = []seedUser{
	{Username: "anna"},
	{Username: "ben"},
	{Username: "clara"},
	{Username: "david"},
	{Username: "emma", Admin: true},
	{Username: "guest"},
}

// The user groups besides the server's default group. "guest" is in none of
// them, so it has only what the default group grants.
var seedUserGroups = []seedUserGroup{
	{
		Name:          "Family",
		Members:       []string{"anna", "ben", "clara"},
		Rooms:         []seedGrant{{Item: "Living room", Manage: true}, {Item: "Kitchen", Manage: true}, {Item: "Garden"}},
		SpeakerGroups: []seedGrant{{Item: "Downstairs", Manage: true}, {Item: "Party"}},
	},
	{
		Name:          "Parents",
		Members:       []string{"anna", "ben"},
		Rooms:         []seedGrant{{Item: "Bedroom", Manage: true}},
		Speakers:      []seedGrant{{Item: "Portable", Manage: true}},
		SpeakerGroups: []seedGrant{{Item: "Night", Manage: true}},
	},
	{
		Name:    "Home office",
		Members: []string{"ben"},
		Rooms:   []seedGrant{{Item: "Office", Manage: true}},
	},
	{
		Name:    "Guests",
		Members: []string{"david"},
		Rooms:   []seedGrant{{Item: "Living room"}, {Item: "Garden"}},
	},
}

// The libraries, all but "Uploads" on the fixture folder deploy/library-fixture/music,
// which the staging server mounts read-only at /srv/motif-library
// (compose.staging.yaml). There is no nas_mount library: createLibrary refuses
// one unless its share is really mounted on the server.
var seedLibraries = []seedLibrary{
	{Name: "Music", Kind: appapi.LibraryCreateKindServerFolder, RootPath: "/srv/motif-library", Publish: true},
	{Name: "Album", Kind: appapi.LibraryCreateKindServerFolder, RootPath: "/srv/motif-library/Album"},
	{Name: "Old collection", Kind: appapi.LibraryCreateKindServerFolder, RootPath: "/srv/motif-library", Disabled: true},
	// Created without a path: the server makes its folder in its data root, so
	// staging has a library that is writable and takes uploads (FR-AUDIO-014).
	{Name: "Uploads", Kind: appapi.LibraryCreateKindServerFolder, Publish: true},
}

// seedNodeShapes are the outputs of the simulated nodes stackseed creates,
// taken in turn.
var seedNodeShapes = []simclient.CreateRequest{
	{Bluetooth: true},
	{Outputs: []simclient.Output{{ID: "analog", Name: "Analog jack"}, {ID: "hdmi", Name: "HDMI"}, {ID: "usb", Name: "USB DAC"}}, Bluetooth: true},
	{Outputs: []simclient.Output{{ID: "analog", Name: "Analog jack"}}},
	{Outputs: []simclient.Output{{ID: "optical", Name: "Optical"}, {ID: "analog", Name: "Analog jack"}}, Bluetooth: true},
}
