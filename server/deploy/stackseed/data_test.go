package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/deploy/internal/samples"
)

// TestSeedDataConsistent checks that every name the seed data refers to is
// seeded, that names are unique, and that placed speakers lie inside their
// room's plan, so a staging:up never fails half-way on a typo.
func TestSeedDataConsistent(t *testing.T) {
	unique := func(kind string, names []string) map[string]bool {
		set := map[string]bool{}
		for _, n := range names {
			k := strings.ToLower(n)
			if set[k] {
				t.Errorf("%s %q is seeded twice", kind, n)
			}
			set[k] = true
		}
		return set
	}
	var names []string
	rooms := map[string]seedRoom{}
	for _, r := range seedRooms {
		names = append(names, r.Name)
		rooms[strings.ToLower(r.Name)] = r
	}
	roomSet := unique("room", names)

	names = nil
	for _, sp := range seedSpeakers {
		names = append(names, sp.Name)
		if sp.Room == "" {
			if sp.Position != nil {
				t.Errorf("speaker %q has a position but no room", sp.Name)
			}
			continue
		}
		r, ok := rooms[strings.ToLower(sp.Room)]
		if !ok {
			t.Errorf("speaker %q: unknown room %q", sp.Name, sp.Room)
			continue
		}
		if p := sp.Position; p != nil {
			if r.Plan == nil {
				t.Errorf("speaker %q is placed, but room %q has no plan", sp.Name, sp.Room)
			} else if p.X < 0 || p.Y < 0 || p.X > r.Plan.Width || p.Y > r.Plan.Height {
				t.Errorf("speaker %q at (%d, %d) lies outside the %d x %d plan", sp.Name, p.X, p.Y, r.Plan.Width, r.Plan.Height)
			}
		}
	}
	speakerSet := unique("speaker", names)

	names = nil
	for _, g := range seedSpeakerGroups {
		names = append(names, g.Name)
		for _, sp := range g.Speakers {
			if !speakerSet[strings.ToLower(sp)] {
				t.Errorf("speaker group %q: unknown speaker %q", g.Name, sp)
			}
		}
	}
	groupSet := unique("speaker group", names)

	names = nil
	for _, u := range seedUsers {
		names = append(names, u.Username)
	}
	userSet := unique("user", names)
	if len(seedPassword) < 8 || strings.Contains(seedPassword, " ") {
		t.Errorf("seedPassword breaks FR-AUTH-010")
	}

	names = nil
	for _, g := range seedUserGroups {
		names = append(names, g.Name)
		for _, m := range g.Members {
			if !userSet[strings.ToLower(m)] {
				t.Errorf("user group %q: unknown member %q", g.Name, m)
			}
		}
		for _, c := range []struct {
			kind   string
			grants []seedGrant
			set    map[string]bool
		}{{"room", g.Rooms, roomSet}, {"speaker", g.Speakers, speakerSet}, {"speaker group", g.SpeakerGroups, groupSet}} {
			for _, gr := range c.grants {
				if !c.set[strings.ToLower(gr.Item)] {
					t.Errorf("user group %q: grant on unknown %s %q", g.Name, c.kind, gr.Item)
				}
			}
		}
	}
	unique("user group", names)

	names = nil
	for _, l := range seedLibraries {
		names = append(names, l.Name)
		if l.RootPath == "" && string(l.Kind) != "server_folder" {
			t.Errorf("library %q: only a server_folder library may omit its rootPath", l.Name)
		} else if l.RootPath != "" && !strings.HasPrefix(l.RootPath, "/") {
			t.Errorf("library %q: rootPath %q is not absolute", l.Name, l.RootPath)
		}
		if (l.Kind == "nas_mount") != (l.MountSource != "") {
			t.Errorf("library %q: a mount source belongs to nas_mount libraries only", l.Name)
		}
		if l.Publish && l.Disabled {
			t.Errorf("library %q is published but disabled", l.Name)
		}
	}
	unique("library", names)

	names = nil
	for _, p := range seedPlaylists {
		names = append(names, p.Owner+"/"+p.Name)
		if p.Owner != adminUser && !userSet[p.Owner] {
			t.Errorf("playlist %q: unknown owner %q", p.Name, p.Owner)
		}
	}
	unique("playlist", names)
}

// Verifies: ADR 0190 (what the seed plays, likes and heard is in the sample music, and stays there)
func TestSeedNamesSampleSongs(t *testing.T) {
	stays := map[string]bool{}
	for _, song := range samples.Songs() {
		stays[song.Title] = !slices.Contains(samples.Gone, song.Title)
	}
	for _, title := range seedSongTitles() {
		if !stays[title] {
			t.Errorf("no sample song %q", title)
		}
	}
	rooms := map[string]bool{}
	for _, r := range seedRooms {
		rooms[r.Name] = true
	}
	for _, a := range seedAlarms {
		if !rooms[a.Room] || samples.Find(samples.Songs(), a.AlbumOf).Album.Name != a.Name {
			t.Errorf("the alarm of %q names an unknown room or another album than %q", a.Room, a.Name)
		}
	}
}

// Verifies: ADR 0060 (only a folder of this machine, mounted read-only beside the sample music, becomes "My music")
func TestOwnMusicFolder(t *testing.T) {
	const sample = `{"Type":"bind","Destination":"/srv/motif-library","RW":false}`
	for want, mounts := range map[string]string{
		"":              `[` + sample + `,{"Type":"bind","Destination":"/run/secrets/db-password","RW":false},{"Type":"volume","Destination":"/srv/made","RW":false},{"Type":"bind","Destination":"/srv/writable","RW":true}]`,
		"/srv/my-music": `[` + sample + `,{"Type":"bind","Destination":"/srv/my-music","RW":false}]`,
	} {
		var all []mount
		if err := json.Unmarshal([]byte(mounts), &all); err != nil {
			t.Fatal(err)
		}
		if got := pickOwnMusic(all); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// Verifies: FR-AUTH-010 (an own seed password must meet the password policy;
// without one the seed keeps the fixed password and the marker says so, and a
// refusal never repeats the password)
func TestSeedCredentials(t *testing.T) {
	for _, tc := range []struct {
		own, wantPW, wantKind string
		wantErr               bool
	}{
		{"", seedPassword, seededFixed, false},
		{"S3cret-pw", "S3cret-pw", seededOwn, false},
		{"short7!", "", "", true},
		{"has a blank", "", "", true},
		{"tab\there!", "", "", true},
	} {
		pw, kind, err := seedPasswordFor(tc.own)
		if (err != nil) != tc.wantErr || pw != tc.wantPW || kind != tc.wantKind {
			t.Errorf("seedPasswordFor(%q) = %q, %q, %v; want %q, %q, error %v", tc.own, pw, kind, err, tc.wantPW, tc.wantKind, tc.wantErr)
		}
		if err != nil && tc.own != "" && strings.Contains(err.Error(), tc.own) {
			t.Errorf("the refusal names the password: %v", err)
		}
	}
}

// Verifies: FR-AUTH-010 (an own seed password is refused while any seeded user
// exists already, since that user keeps its earlier, perhaps fixed, password)
func TestOwnSeedRefusal(t *testing.T) {
	for _, tc := range []struct {
		name     string
		kind     string
		existing []string
		refused  bool
	}{
		{"own, only the administrator", seededOwn, []string{"admin"}, false},
		{"own, nobody", seededOwn, nil, false},
		{"own, emma exists", seededOwn, []string{"admin", "emma"}, true},
		{"own, other case", seededOwn, []string{"ANNA"}, true},
		{"fixed, all exist", seededFixed, []string{"anna", "emma"}, false},
	} {
		err := ownSeedRefusal(tc.kind, tc.existing)
		if (err != nil) != tc.refused {
			t.Errorf("%s: ownSeedRefusal = %v, want refused %v", tc.name, err, tc.refused)
		}
		if err != nil && !strings.Contains(err.Error(), "task staging:reset") {
			t.Errorf("%s: the refusal does not name task staging:reset: %v", tc.name, err)
		}
	}
}
