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
	Floor       string               // one of seedFloors
	Place       appapi.RoomPlace     // its middle on the floor, in centimetres
}

type seedSpeaker struct {
	Name     string
	Room     string               // "": unassigned
	Position *appapi.PlanPosition // nil: not placed on the room's plan
	Gone     bool                 // adopted, then its simulated node is removed: offline for good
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
	Samples     bool // filled with the invented music (deploy/samplemusic)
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
	Libraries     []seedGrant
}

// seedUserGrants are rights of one user beside those of the user groups.
type seedUserGrants struct {
	User      string
	Speakers  []seedGrant
	Libraries []seedGrant
}

func plan(w, h int) *appapi.RoomPlanSize { return &appapi.RoomPlanSize{Width: w, Height: h} }
func at(x, y int) *appapi.PlanPosition   { return &appapi.PlanPosition{X: x, Y: y} }

// The floors of the house, the lowest first.
var seedFloors = []string{"Ground floor", "First floor", "Attic"}

// The rooms: all with a plan but the office. On their floor they stand wall to
// wall (26 cm apart, as the house draws them), and the floors lie above each
// other: the garden in front of the living room, the bedroom above that.
var seedRooms = []seedRoom{
	{Name: "Living room", Description: "Ground floor, facing the garden", Plan: plan(650, 480), Floor: "Ground floor", Place: appapi.RoomPlace{X: 0, Z: 0}},
	{Name: "Kitchen", Description: "Ground floor", Plan: plan(420, 360), Floor: "Ground floor", Place: appapi.RoomPlace{X: 561, Z: 60}},
	{Name: "Bedroom", Description: "First floor", Plan: plan(450, 400), Floor: "First floor", Place: appapi.RoomPlace{X: -100, Z: -40}},
	{Name: "Office", Floor: "Attic", Place: appapi.RoomPlace{X: -100, Z: -40}},
	{Name: "Garden", Description: "Terrace and lawn", Plan: plan(800, 420), Floor: "Ground floor", Place: appapi.RoomPlace{X: 75, Z: 476}},
	{Name: "Bathroom", Plan: plan(280, 260), Floor: "First floor", Place: appapi.RoomPlace{X: 291, Z: -110}},
}

// The adopted speakers. "Bedroom" stays unplaced on its plan, "Portable" has
// no room and "Bathroom" is offline, so those states are on staging too.
var seedSpeakers = []seedSpeaker{
	{Name: "Living room left", Room: "Living room", Position: at(80, 60)},
	{Name: "Living room right", Room: "Living room", Position: at(570, 60)},
	{Name: "Living room sub", Room: "Living room", Position: at(325, 430)},
	{Name: "Kitchen ceiling", Room: "Kitchen", Position: at(210, 180)},
	{Name: "Bedside", Room: "Bedroom", Position: at(60, 340)},
	{Name: "Bedroom", Room: "Bedroom"},
	{Name: "Office desk", Room: "Office"},
	{Name: "Patio", Room: "Garden", Position: at(120, 360)},
	{Name: "Bathroom", Room: "Bathroom", Position: at(220, 200), Gone: true},
	{Name: "Portable"},
}

// seedLogs are lines the simulated speakers write, for the logs of a speaker.
var seedLogs = []struct{ Speaker, Level, Text string }{
	{"Kitchen ceiling", "warning", "output buffer ran low, 3 times in the last minute"},
	{"Office desk", "error", "USB DAC does not answer, trying again"},
	{"Office desk", "info", "USB DAC is back"},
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
		Libraries:     []seedGrant{{Item: "Test tones"}},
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

// anna tidies the music without being an administrator.
var seedGrantsOfUsers = []seedUserGrants{
	{User: "anna", Libraries: []seedGrant{{Item: "Music", Manage: true}}},
	{User: "clara", Speakers: []seedGrant{{Item: "Office desk"}}},
}

// seedInvitation is the note of an invitation nobody used yet, and seedToken
// the name of a program signed in for the administrator.
const (
	seedInvitation = "For the neighbours"
	seedToken      = "Home Assistant"
)

// testTones is the fixture folder deploy/library-fixture/music in the staging
// server, mounted read-only (compose.staging.yaml).
const testTones = "/srv/motif-library"

// The libraries. There is no nas_mount library: createLibrary refuses one
// unless its share is really mounted on the server.
var seedLibraries = []seedLibrary{
	// Without a path the server makes the folder in its data root, so songs can
	// be uploaded, deleted and given a cover there (FR-AUDIO-014).
	{Name: "Music", Kind: appapi.LibraryCreateKindServerFolder, Publish: true, Samples: true},
	{Name: "Uploads", Kind: appapi.LibraryCreateKindServerFolder, Publish: true},
	// Only for administrators and those with a grant.
	{Name: "Test tones", Kind: appapi.LibraryCreateKindServerFolder, RootPath: testTones},
	{Name: "Old collection", Kind: appapi.LibraryCreateKindServerFolder, RootPath: testTones, Disabled: true},
}

// seedNodeShapes are the outputs of the simulated nodes stackseed creates,
// taken in turn.
var seedNodeShapes = []simclient.CreateRequest{
	{Bluetooth: true},
	{Outputs: []simclient.Output{{ID: "analog", Name: "Analog jack"}, {ID: "hdmi", Name: "HDMI"}, {ID: "usb", Name: "USB DAC"}}, Bluetooth: true},
	{Outputs: []simclient.Output{{ID: "analog", Name: "Analog jack"}}},
	{Outputs: []simclient.Output{{ID: "optical", Name: "Optical"}, {ID: "analog", Name: "Analog jack"}}, Bluetooth: true},
}
