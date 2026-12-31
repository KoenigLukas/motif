package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/internal/dockercli"
	"github.com/KoenigLukas/motif/server/deploy/internal/samples"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// What needs the library by songs (`/music`) or alarms: a server that does not
// know them answers 404, and staging is seeded without. The requests are written
// by hand because the contract of this branch does not describe them yet.

const adminUser = "" // whoever the seed is signed in as

type seedPlaylist struct {
	Owner  string // adminUser or one of seedUsers
	Name   string
	Shared bool
	Songs  []string       // titles of the sample music
	Rules  map[string]any // instead of Songs: it fills itself
}

type seedAlarm struct {
	Room    string
	Time    string
	Days    []int // 1 is Monday; none: once
	Volume  int
	AlbumOf string // plays the album of this song
	Name    string // of that album
	Enabled bool
}

// seedListening is what one user heard and likes.
type seedListening struct {
	User       string
	Favourites []string
	Heard      []seedHeard
}

// seedHeard is one song and how many days ago it was played, each time.
type seedHeard struct {
	Title string
	Days  []int
}

var seedPlaylists = []seedPlaylist{
	{Owner: adminUser, Name: "Breakfast", Shared: true, Songs: []string{"Second Cup", "Early Kitchen", "Paper Boats", "Bicycle Weather", "Honey & Static", "Kites"}},
	{Owner: adminUser, Name: "Quiet evening", Songs: []string{"Moss", "Turn the Lamp Down", "Étude in Blue", "Window Seat", "What the Rain Said"}},
	{Owner: adminUser, Name: "Ideas for the party"},
	{Owner: adminUser, Name: "Dance floor", Shared: true, Rules: map[string]any{"genres": []string{"Techno", "Pop", "Electronic"}, "yearFrom": 2020, "order": "artist", "most": 30}},
	{Owner: adminUser, Name: "Not heard for a while", Rules: map[string]any{"unheardDays": 60, "order": "longestUnheard", "most": 25}},
	{Owner: "anna", Name: "Garden party", Shared: true, Songs: []string{"Calle Azul", "Golden Balcony", "Silver Carousel", "Grid", "Tell It to the Tide", "Orbit", "Night Bus Home"}},
	{Owner: "anna", Name: "Homework", Songs: []string{"Rain on Copper", "Ordinary Magic", "Late Compass"}},
	{Owner: "anna", Name: "My favourites, mixed", Rules: map[string]any{"favourites": true, "order": "mixed", "most": 50}},
	{Owner: "ben", Name: "Road trip", Shared: true, Songs: []string{"Cinder", "Roof of the World", "Burning Parade", "Two Trains Leaving", "Last One Out"}},
}

var seedAlarms = []seedAlarm{
	{Room: "Bedroom", Time: "07:00", Days: []int{1, 2, 3, 4, 5}, Volume: 30, AlbumOf: "Paper Boats", Name: "Paper Harbour", Enabled: true},
	{Room: "Kitchen", Time: "09:30", Days: []int{6, 7}, Volume: 25, AlbumOf: "Kites", Name: "Calle Azul"},
}

// The listening: songs heard often and lately, some only long ago ("forgotten"),
// over a year, and many never.
var seedListened = []seedListening{
	{User: adminUser,
		Favourites: []string{"Orbit", "Night Bus Home", "Paper Boats", "Tuesday Rooms", "Moss", "Cinder", "Étude in Blue", "Kites"},
		Heard: []seedHeard{
			{"Orbit", []int{1, 2, 3, 5, 8, 13, 21, 34, 55, 89}}, {"Night Bus Home", []int{1, 2, 4, 9, 16, 25, 36, 64}}, {"Half Past Blue", []int{1, 4, 16, 64}},
			{"Paper Boats", []int{2, 6, 12, 20, 30, 42}}, {"Tuesday Rooms", []int{3, 10, 24, 50, 100, 200}}, {"Moss", []int{4, 11, 18, 25, 32}},
			{"Calle Azul", []int{5, 40, 120}}, {"Grid", []int{6, 7, 70, 140}}, {"Cinder", []int{7, 90, 180, 270}}, {"Rain on Copper", []int{8, 15, 22, 29}},
			{"Étude in Blue", []int{75, 150, 300}}, {"Maps We Lost", []int{80, 160}}, {"Red Interval", []int{95, 190, 285}}, {"Honey & Static", []int{110, 220}}, {"Say It Twice", []int{130, 330}},
		}},
	{User: "anna",
		Favourites: []string{"Calle Azul", "Silver Carousel", "Soft Launch", "Window Seat"},
		Heard: []seedHeard{
			{"Calle Azul", []int{1, 2, 3, 4, 6, 10, 15}}, {"Silver Carousel", []int{1, 3, 9, 27}}, {"Window Seat", []int{2, 14, 28}}, {"Golden Balcony", []int{5, 35, 65, 95}}, {"The Long Light", []int{70, 140}},
		}},
	{User: "ben",
		Favourites: []string{"Cinder", "Fruit of the Machine"},
		Heard:      []seedHeard{{"Cinder", []int{1, 2, 5, 9, 14}}, {"Roof of the World", []int{2, 12, 40}}, {"Grid", []int{3, 33, 93}}},
	},
}

// seedSong is one of the sample music as the server names it.
type seedSong struct {
	LibraryID string `json:"libraryId"`
	ItemID    string `json:"itemId"`
	Title     string `json:"title"`
	AlbumID   string `json:"albumId"`
}

func (s seedSong) ref() map[string]string {
	return map[string]string{"libraryId": s.LibraryID, "itemId": s.ItemID}
}

func refs(songs []seedSong) []map[string]string {
	out := []map[string]string{}
	for _, s := range songs {
		out = append(out, s.ref())
	}
	return out
}

// errUnknown says that this build has no such operation.
var errUnknown = errors.New("not in this build")

// skipped ends a step without an error when the build does not know it.
func (s *seeder) skipped(err error, what string) error {
	if errors.Is(err, errUnknown) {
		fmt.Fprintf(s.out, "no %s: this build does not have them\n", what)
		return nil
	}
	return err
}

// makeSamples lets deploy/samplemusic write the sample music into the folder of
// a library that the server just made.
func (s *seeder) makeSamples(ctx context.Context, folder string) error {
	program, err := filepath.Abs(s.program)
	if err != nil {
		return err
	}
	image, err := s.stackImage("audio")
	if err != nil {
		return err
	}
	volume, below, err := s.libraryVolume(folder)
	if err != nil {
		return err
	}
	fmt.Fprintln(s.out, "making the sample music, about a minute")
	out, err := dockercli.Run("run", "--rm", "--network", "none", "--user", "0:0", "--volume", volume+":/data", "--volume", program+":/samplemusic:ro",
		"--entrypoint", "/samplemusic", image, "-out", path.Join("/data", below))
	if err != nil {
		return err
	}
	s.samples = folder
	fmt.Fprint(s.out, out)
	return ctx.Err()
}

func (s *seeder) container(service string) (string, error) {
	id, err := dockercli.Run("ps", "-q", "--filter", "label="+dockercli.ProjectLabel+"="+s.project, "--filter", "label="+dockercli.ServiceLabel+"="+service)
	if err != nil {
		return "", err
	}
	if id = strings.TrimSpace(id); id == "" || strings.Contains(id, "\n") {
		return "", fmt.Errorf("%s has no container %s", s.project, service)
	}
	return id, nil
}

func (s *seeder) stackImage(service string) (string, error) {
	id, err := s.container(service)
	if err != nil {
		return "", err
	}
	image, err := dockercli.Run("inspect", "--format", "{{.Config.Image}}", id)
	return strings.TrimSpace(image), err
}

type mount struct {
	Type, Name, Destination string
	RW                      bool
}

func (s *seeder) serverMounts() ([]mount, error) {
	id, err := s.container("server")
	if err != nil {
		return nil, err
	}
	out, err := dockercli.Run("inspect", "--format", "{{json .Mounts}}", id)
	if err != nil {
		return nil, err
	}
	var all []mount
	if err := json.Unmarshal([]byte(out), &all); err != nil {
		return nil, fmt.Errorf("docker inspect output: %w", err)
	}
	return all, nil
}

// libraryVolume finds the volume of the server that holds folder, and where in it.
func (s *seeder) libraryVolume(folder string) (volume, below string, err error) {
	mounts, err := s.serverMounts()
	if err != nil {
		return "", "", err
	}
	for _, m := range mounts {
		if rest, ok := strings.CutPrefix(folder, m.Destination+"/"); ok && m.Type == "volume" {
			return m.Name, rest, nil
		}
	}
	return "", "", fmt.Errorf("%s is in no volume of the server", folder)
}

// music makes everything that belongs to the songs: it waits until the server
// knows them, takes away the files that are to be missing and fills in
// playlists, favourites, listening and alarms.
func (s *seeder) rescan(ctx context.Context) error {
	return s.call(ctx, s.admin, http.MethodPost, "/music/rescan", nil, http.StatusNoContent, nil)
}

func (s *seeder) music(ctx context.Context) error {
	if !slices.ContainsFunc(seedLibraries, func(l seedLibrary) bool { return l.Samples }) {
		return nil // another stack's music, without the songs named above
	}
	// The server looked at the new library before its files were there, and looks
	// again only after some minutes.
	err := s.rescan(ctx)
	var songs map[string][]seedSong
	if err == nil {
		songs, err = s.songs(ctx, 2*time.Minute)
	}
	if errors.Is(err, errUnknown) {
		if goneErr := s.removeGone(); goneErr != nil {
			return goneErr
		}
		return s.skipped(err, "playlists, favourites and listening")
	}
	if err != nil {
		return err
	}
	if err := s.hideCopy(ctx, songs); err != nil {
		return err
	}
	if err := s.removeGone(); err != nil {
		return err
	}
	if err := s.rescan(ctx); err != nil {
		return err
	}
	for _, l := range seedListened {
		client, err := s.userClient(ctx, l.User)
		if err != nil {
			return err
		}
		body := map[string]any{"favourite": true, "songs": refs(byTitle(songs, l.Favourites))}
		if err := s.call(ctx, client, http.MethodPut, "/music/favourites", body, http.StatusNoContent, nil); err != nil {
			return err
		}
	}
	if err := s.playlists(ctx, songs); err != nil {
		return err
	}
	if err := s.listening(ctx, songs); err != nil {
		return err
	}
	return s.skipped(s.alarms(ctx, songs), "alarms")
}

func byTitle(songs map[string][]seedSong, titles []string) []seedSong {
	var out []seedSong
	for _, t := range titles {
		out = append(out, songs[t][0])
	}
	return out
}

// songs waits until the server has read the sample music, and returns its
// songs by title.
func (s *seeder) songs(ctx context.Context, limit time.Duration) (map[string][]seedSong, error) {
	library := s.libraryIDs[strings.ToLower(sampleLibrary())].String()
	want := 0
	for _, f := range samples.Songs() {
		if !f.Junk {
			want++
		}
	}
	if s.samples == "" { // an earlier run took some away and hid one
		want -= len(samples.Gone) + 1
	}
	for end := time.Now().Add(limit); ; {
		var state struct {
			Reading bool `json:"reading"`
		}
		if err := s.call(ctx, s.admin, http.MethodGet, "/music", nil, http.StatusOK, &state); err != nil {
			return nil, err
		}
		songs, n := map[string][]seedSong{}, 0
		for offset := 0; ; offset += 500 {
			var page struct {
				Items []seedSong `json:"items"`
			}
			if err := s.call(ctx, s.admin, http.MethodGet, fmt.Sprintf("/music/songs?limit=500&sort=title&offset=%d", offset), nil, http.StatusOK, &page); err != nil {
				return nil, err
			}
			for _, song := range page.Items {
				if song.LibraryID == library {
					songs[song.Title] = append(songs[song.Title], song)
					n++
				}
			}
			if len(page.Items) < 500 {
				break
			}
		}
		if n >= want && !state.Reading {
			for _, title := range seedSongTitles() {
				if len(songs[title]) == 0 {
					return nil, fmt.Errorf("the server does not list the sample song %q", title)
				}
			}
			for _, same := range songs {
				slices.SortFunc(same, func(a, b seedSong) int { return strings.Compare(a.ItemID, b.ItemID) })
			}
			return songs, nil
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("the server found only %d of the %d songs of the library %s", n, want, sampleLibrary())
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func sampleLibrary() string {
	return seedLibraries[slices.IndexFunc(seedLibraries, func(l seedLibrary) bool { return l.Samples })].Name
}

// seedSongTitles are the titles the data above names, each once.
func seedSongTitles() []string {
	var titles []string
	for _, p := range seedPlaylists {
		titles = append(titles, p.Songs...)
	}
	for _, a := range seedAlarms {
		titles = append(titles, a.AlbumOf)
	}
	for _, l := range seedListened {
		titles = append(titles, l.Favourites...)
		for _, h := range l.Heard {
			titles = append(titles, h.Title)
		}
	}
	slices.Sort(titles)
	return slices.Compact(titles)
}

// hideCopy hides one copy of samples.Hidden behind the other.
func (s *seeder) hideCopy(ctx context.Context, songs map[string][]seedSong) error {
	same := songs[samples.Hidden]
	if len(same) < 2 {
		return nil // hidden by an earlier run
	}
	body := map[string]any{"groups": []any{map[string]any{"libraryId": same[0].LibraryID, "keep": same[0].ItemID, "copies": []string{same[1].ItemID}}}}
	return s.skipped(s.call(ctx, s.admin, http.MethodPut, "/music/copies", body, http.StatusNoContent, nil), "hidden copies")
}

// removeGone deletes the files of samples.Gone behind the server's back.
func (s *seeder) removeGone() error {
	if s.samples == "" {
		return nil // made by an earlier run
	}
	image, err := s.stackImage("audio")
	if err != nil {
		return err
	}
	volume, below, err := s.libraryVolume(s.samples)
	if err != nil {
		return err
	}
	args := []string{"run", "--rm", "--network", "none", "--user", "0:0", "--volume", volume + ":/data", "--entrypoint", "rm", image, "-f", "--"}
	for _, title := range samples.Gone {
		args = append(args, path.Join("/data", below, samples.Find(samples.Songs(), title).Path))
	}
	_, err = dockercli.Run(args...)
	return err
}

func (s *seeder) playlists(ctx context.Context, songs map[string][]seedSong) error {
	for _, p := range seedPlaylists {
		client, err := s.userClient(ctx, p.Owner)
		if err != nil {
			return err
		}
		var have struct {
			Items []struct {
				Name string `json:"name"`
				Own  bool   `json:"own"`
			} `json:"items"`
		}
		if err := s.call(ctx, client, http.MethodGet, "/music/playlists", nil, http.StatusOK, &have); err != nil {
			return err
		}
		exists := false
		for _, h := range have.Items {
			exists = exists || h.Own && h.Name == p.Name
		}
		if exists {
			continue
		}
		body := map[string]any{"name": p.Name, "shared": p.Shared}
		if p.Rules != nil {
			body["rules"] = p.Rules
		} else if len(p.Songs) > 0 {
			body["selection"] = map[string]any{"view": "songs", "songs": refs(byTitle(songs, p.Songs))}
		}
		if err := s.call(ctx, client, http.MethodPost, "/music/playlists", body, http.StatusCreated, nil); err != nil {
			return fmt.Errorf("playlist %s: %w", p.Name, err)
		}
		fmt.Fprintf(s.out, "created playlist %q\n", p.Name)
	}
	return nil
}

func (s *seeder) alarms(ctx context.Context, songs map[string][]seedSong) error {
	var have struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := s.call(ctx, s.admin, http.MethodGet, "/alarms", nil, http.StatusOK, &have); err != nil || len(have.Items) > 0 {
		return err
	}
	for _, a := range seedAlarms {
		days := a.Days
		if days == nil {
			days = []int{}
		}
		body := map[string]any{
			"target": map[string]any{"kind": "room", "id": s.roomIDs[strings.ToLower(a.Room)].String()}, "time": a.Time, "timeZone": "Europe/Berlin", "days": days, "volume": a.Volume,
			"selection": map[string]any{"view": "album", "key": songs[a.AlbumOf][0].AlbumID}, "shuffle": false, "musicName": a.Name, "enabled": a.Enabled,
		}
		if err := s.call(ctx, s.admin, http.MethodPost, "/alarms", body, http.StatusCreated, nil); err != nil {
			return fmt.Errorf("alarm of %s: %w", a.Room, err)
		}
		fmt.Fprintf(s.out, "created the alarm of %q\n", a.Room)
	}
	return nil
}

// listening writes what the users heard into the database: the App API takes
// only what plays now (ADR 0190). A user who heard something already is left
// alone.
func (s *seeder) listening(ctx context.Context, songs map[string][]seedSong) error {
	me, err := s.admin.GetMeWithResponse(ctx)
	if err := expect(me, err, http.StatusOK, "read the administrator"); err != nil {
		return err
	}
	var rows []string
	for _, l := range seedListened {
		id := me.JSON200.Id.String()
		if l.User != adminUser {
			id = s.userIDs[strings.ToLower(l.User)].String()
		}
		for i, h := range l.Heard {
			song := songs[h.Title][0]
			if !itemID.MatchString(song.ItemID) || !itemID.MatchString(song.LibraryID) {
				return fmt.Errorf("unexpected ID of the song %q", h.Title)
			}
			for _, day := range h.Days {
				rows = append(rows, fmt.Sprintf("('%s'::uuid,'%s'::uuid,'%s',%d,%d)", id, song.LibraryID, song.ItemID, day, 7+(i*3+day)%15))
			}
		}
	}
	db, err := s.container("db")
	if err != nil {
		return err
	}
	_, err = dockercli.Run("exec", db, "psql", "-U", "motif", "-d", "motif", "-q", "-v", "ON_ERROR_STOP=1", "-c",
		`INSERT INTO music_plays (id, user_id, library_id, item_id, played_at)
 SELECT gen_random_uuid(), u, l, i, date_trunc('day', now()) - make_interval(days => d) + make_interval(hours => h)
 FROM (VALUES `+strings.Join(rows, ",")+`) v (u, l, i, d, h) WHERE NOT EXISTS (SELECT FROM music_plays p WHERE p.user_id = u)`)
	if err == nil {
		fmt.Fprintf(s.out, "%d songs heard by %d users\n", len(rows), len(seedListened))
	}
	return err
}

var itemID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// call sends one request with the session of client. A 404 is errUnknown.
func (s *seeder) call(ctx context.Context, client *appapi.ClientWithResponses, method, call string, body any, status int, into any) error {
	c, ok := client.ClientInterface.(*appapi.Client)
	if !ok {
		return errors.New("not the generated client")
	}
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Server, "/")+call, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Origin", s.origin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return errUnknown
	}
	if resp.StatusCode != status {
		return fmt.Errorf("%s %s: %s", method, call, failure(resp, answer))
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(answer, into)
}

// ownMusic makes a published library "My music" of the folder that the
// staging server of this machine mounts besides the sample music, if it does
// (.staging/compose.music.yaml).
func (s *seeder) ownMusic(ctx context.Context) error {
	if s.project == "" {
		return nil
	}
	mounts, err := s.serverMounts()
	if err != nil {
		return err
	}
	folder := pickOwnMusic(mounts)
	if folder == "" {
		return nil
	}
	return s.createLibraries(ctx, []seedLibrary{{Name: "My music", Kind: appapi.LibraryCreateKindServerFolder, RootPath: folder, Publish: true}})
}

// pickOwnMusic finds the read-only folder of the host under /srv that is not
// the fixture folder.
func pickOwnMusic(mounts []mount) string {
	for _, m := range mounts {
		if m.Type == "bind" && !m.RW && strings.HasPrefix(m.Destination, "/srv/") && m.Destination != testTones {
			return m.Destination
		}
	}
	return ""
}
