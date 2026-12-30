//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
	"github.com/KoenigLukas/motif/server/internal/spotify"
	"github.com/KoenigLukas/motif/server/internal/spotify/spotifytest"
)

// The Spotify settings against real PostgreSQL and the fake Spotify service,
// through the real HTTP stack with every request and answer validated against
// app-api.yaml.

const spotifyTestKey = "SoloistKey0123456789abcdefSecret"

// spotifyFixture is a startFixture whose browser listener has the experiment
// and logs everything into logs.
type spotifyFixture struct {
	*startFixture
	service *spotifytest.Service
	logs    *syncBuffer
}

func newSpotifyFixture(t *testing.T) *spotifyFixture {
	t.Helper()
	f := &spotifyFixture{startFixture: newStartFixture(t), service: spotifytest.New(t), logs: &syncBuffer{}}
	log := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc := NewSpotifyService(f.service.SocketPath(), log)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.Watcher.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	old := f.app
	h := newBrowser(BrowserOptions{
		DB: fakePinger{}, Pool: f.pool, Keyed: f.keyed, Hasher: f.hasher, Origin: testOrigin, Auth: testAuthConfig(),
		Requests: config.Requests{UnauthenticatedPerMinute: 1_000_000, AuthenticatedPerMinute: 1_000_000},
		Now:      f.clock.Now, Events: old.events, Liveness: old.liveness, NodeCaller: old.nodeCaller,
		Audio: old.audio, Media: f.media, Spotify: svc, Logger: log,
	}, appImplemented, func(s *appServer) appapi.StrictServerInterface {
		f.app = s
		return s
	})
	f.srv, f.c = tlsServer(t, h, "app-api.yaml", nil)
	f.loose = newClient(t, f.srv, "")
	f.loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, f.loose.Transport, contracttest.Answers)
	f.waitView("the first snapshot", func(v spotify.View) bool { return v.Available })
	return f
}

func (f *spotifyFixture) waitView(what string, cond func(spotify.View) bool) {
	f.t.Helper()
	waitFor(f.t, what, func() bool { return cond(f.app.spotify.Watcher.Latest()) })
}

func (f *spotifyFixture) ready() {
	f.t.Helper()
	f.service.Ready()
	f.waitView("a ready receiver", func(v spotify.View) bool { return v.Snapshot.Soloist.State == spotify.SoloistReady })
}

func (f *authFixture) spotifySettings(d device) appapi.SpotifySettings {
	f.t.Helper()
	resp := f.get("/spotify", d)
	checkAnswer(f.t, resp, 200, "")
	var v appapi.SpotifySettings
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		f.t.Fatal(err)
	}
	return v
}

// states are the targets as "kind name state", in the answer's order.
func (f *spotifyFixture) states() []string {
	f.t.Helper()
	out := []string{}
	for _, t := range f.spotifySettings(f.admin).Targets {
		out = append(out, string(t.Target.Kind)+" "+t.Name+" "+string(t.State))
	}
	return out
}

func (f *spotifyFixture) wantStates(what string, want ...string) {
	f.t.Helper()
	if got := f.states(); !slices.Equal(got, want) {
		f.t.Errorf("%s: targets %q, want %q", what, got, want)
	}
}

// runAll runs the receiver of every visible target, which is the job's part.
func (f *spotifyFixture) runAll() {
	f.t.Helper()
	var set []spotify.WantedReceiver
	for _, id := range f.spotifyRows() {
		set = append(set, spotify.WantedReceiver{ID: id, Name: "any"})
	}
	if err := f.app.spotify.Watcher.SetReceivers(set, nil); err != nil {
		f.t.Fatal(err)
	}
	f.waitView("the receivers", func(v spotify.View) bool {
		return len(v.Snapshot.Receivers) == len(set) && !slices.ContainsFunc(v.Snapshot.Receivers, func(r spotify.Receiver) bool { return !r.Running })
	})
}

func visibilityPath(kind string, id pgtype.UUID) string {
	return "/" + kind + "s/" + id.String() + "/spotify-visibility"
}

func (f *spotifyFixture) show(kind string, id pgtype.UUID, visible bool) {
	f.t.Helper()
	body := `{"visible":false}`
	if visible {
		body = `{"visible":true}`
	}
	resp := f.send("PUT", visibilityPath(kind, id), body, f.admin)
	checkAnswer(f.t, resp, 200, "")
	var got appapi.SpotifyVisibility
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || got.Visible != visible {
		f.t.Errorf("visibility answered %+v, %v, want %v", got, err, visible)
	}
}

func (f *authFixture) spotifyRows() (ids []uuid.UUID) {
	f.t.Helper()
	rows, err := f.app.queries.ListSpotifyTargets(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	for _, r := range rows {
		ids = append(ids, r.ID.Bytes)
	}
	return ids
}

// Verifies: FR-AUDIO-004 (off by default: the settings are empty and nothing
// else of the experiment exists)
func TestSpotifyOperationsWithoutTheExperiment(t *testing.T) {
	t.Parallel()
	f := newSpeakerFixture(t)
	room := f.rdb.room("Kitchen")
	speaker := f.rdb.speaker("Shelf", "adopted", room)
	got := f.spotifySettings(f.admin)
	if got.Enabled || got.KeySet || got.Receiver.State != "none" || got.Receiver.Version != nil || got.Receiver.ExpiresAt != nil || len(got.Targets) != 0 {
		t.Errorf("settings = %+v, want the empty ones", got)
	}
	for _, r := range []struct{ method, path, body string }{
		{"PUT", "/spotify/key", `{"key":"` + spotifyTestKey + `","acceptTerms":true}`},
		{"DELETE", "/spotify/key", ""},
		{"PUT", visibilityPath("speaker", speaker), `{"visible":true}`},
		{"PUT", visibilityPath("room", room), `{"visible":true}`},
	} {
		checkAnswer(t, f.send(r.method, r.path, r.body, f.admin), 404, errcode.NotFound)
	}
	if rows := f.spotifyRows(); len(rows) != 0 {
		t.Errorf("%d rows stored", len(rows))
	}
}

// Verifies: FR-AUDIO-004 (an administrator makes speakers and rooms visible;
// the choice is stored once, survives a repetition and goes with its target)
func TestSpotifyVisibilityWithPostgreSQL(t *testing.T) {
	t.Parallel()
	f := newSpotifyFixture(t)
	attic := f.rdb.room("attic")
	shelf := f.speaker("shelf", attic, true)
	deck := f.speaker("Deck", pgtype.UUID{}, false)
	pending := f.rdb.speaker("New", "pending", pgtype.UUID{})
	f.ready()

	f.show("room", attic, true)
	f.show("speaker", shelf, true)
	f.show("speaker", deck, true)
	f.runAll()
	f.wantStates("all shown", "speaker Deck offline", "speaker shelf visible", "room attic visible")
	before := f.spotifyRows()
	f.show("speaker", shelf, true)
	f.show("room", attic, true)
	if after := f.spotifyRows(); !slices.Equal(before, after) {
		t.Errorf("a repetition changed the receivers: %v, then %v", before, after)
	}
	f.show("speaker", deck, false)
	f.show("speaker", deck, false)
	f.wantStates("the deck hidden", "speaker shelf visible", "room attic visible")

	unknown := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	for _, path := range []string{visibilityPath("speaker", pending), visibilityPath("speaker", unknown), visibilityPath("room", unknown), visibilityPath("room", shelf)} {
		for _, body := range []string{`{"visible":true}`, `{"visible":false}`} {
			checkAnswer(t, f.send("PUT", path, body, f.admin), 404, errcode.NotFound)
		}
	}
	checkFields(t, f.plain("PUT", visibilityPath("room", attic), `{}`, f.admin), []fieldJSON{{"/visible", ProblemRequired}})
	for _, path := range []string{visibilityPath("speaker", shelf), visibilityPath("room", attic)} {
		checkAnswer(t, f.send("PUT", path, `{"visible":false}`, f.bert), 403, errcode.Forbidden)
		checkAnswer(t, f.send("PUT", path, `{"visible":false}`, device{}), 401, errcode.Unauthenticated)
	}
	f.wantStates("after the refusals", "speaker shelf visible", "room attic visible")

	checkAnswer(t, f.send("DELETE", "/rooms/"+attic.String(), "", f.admin), 200, "")
	f.wantStates("the room deleted", "speaker shelf visible")
}

// Verifies: FR-AUDIO-004 (a target that another session holds or overlaps is
// not offered; the service's absence shows and stops no other operation)
func TestSpotifySettingsFollowSessionsAndTheService(t *testing.T) {
	t.Parallel()
	f := newSpotifyFixture(t)
	room := f.rdb.room("Kitchen")
	shelf := f.speaker("Shelf", room, true)
	f.show("speaker", shelf, true)
	f.show("room", room, true)
	f.wantStates("no key yet", "speaker Shelf stopped", "room Kitchen stopped")
	f.ready()
	f.wantStates("ready, the receivers start", "speaker Shelf stopped", "room Kitchen stopped")
	f.runAll()
	f.wantStates("they run", "speaker Shelf visible", "room Kitchen visible")

	s := decodeStarted(t, f.start("speaker", shelf, f.admin))
	f.wantStates("a phone plays on the shelf", "speaker Shelf busy", "room Kitchen busy")
	f.rdb.exec(`UPDATE playback_sessions SET source = 'spotify' WHERE id = $1`, s.ID)
	f.wantStates("Spotify plays on the shelf", "speaker Shelf playing", "room Kitchen busy")

	got := f.spotifySettings(f.admin)
	if !got.Enabled || !got.KeySet || got.Receiver.State != "ready" || got.Receiver.Version == nil || got.Receiver.ExpiresAt == nil {
		t.Errorf("settings = %+v, want a ready receiver", got)
	}
	checkAnswer(t, f.get("/spotify", f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.get("/spotify", device{}), 401, errcode.Unauthenticated)

	f.service.Stop()
	f.waitView("the lost service", func(v spotify.View) bool { return !v.Available })
	if got := f.spotifySettings(f.admin); !got.Enabled || got.Receiver.State != "unavailable" {
		t.Errorf("settings = %+v, want an unavailable receiver", got)
	}
	f.wantStates("no service", "speaker Shelf stopped", "room Kitchen stopped")
	f.show("room", room, false)
	for _, r := range []struct{ method, body string }{{"PUT", `{"key":"` + spotifyTestKey + `","acceptTerms":true}`}, {"DELETE", ""}} {
		resp := f.send(r.method, "/spotify/key", r.body, f.admin)
		checkAnswer(t, resp, 503, errcode.SpotifyUnavailable)
		if resp.Header.Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", r.method)
		}
	}
	if strings.Contains(f.logs.String(), spotifyTestKey) {
		t.Error("the failed request put the key into the log")
	}
}

// Verifies: FR-OPS-002, NFR-AUTH-003 (the key reaches the service and is in no
// log line, answer, event or database row), FR-AUDIO-004 (only with the terms
// accepted; deleting it keeps the visibility choices)
func TestSpotifyKeyGoesOnlyToTheService(t *testing.T) {
	t.Parallel()
	f := newSpotifyFixture(t)
	f.show("speaker", f.speaker("Shelf", pgtype.UUID{}, true), true)
	received(f.adminSub)

	key := func(k, terms string) string { return `{"key":"` + k + `","acceptTerms":` + terms + `}` }
	for _, tc := range []struct {
		body string
		want []fieldJSON
	}{
		{key(spotifyTestKey, "false"), []fieldJSON{{"/acceptTerms", ProblemRequired}}},
		{`{"key":"` + spotifyTestKey + `"}`, []fieldJSON{{"/acceptTerms", ProblemRequired}}},
		{`{"acceptTerms":true}`, []fieldJSON{{"/key", ProblemRequired}}},
		{key("", "true"), []fieldJSON{{"/key", ProblemRequired}}},
		{key(spotifyTestKey+" x", "true"), []fieldJSON{{"/key", ProblemInvalidFormat}}},
		{key(repeat("k", 4097), "true"), []fieldJSON{{"/key", ProblemTooLong}}},
	} {
		checkFields(t, f.plain("PUT", "/spotify/key", tc.body, f.admin), tc.want)
	}
	checkAnswer(t, f.send("PUT", "/spotify/key", key(spotifyTestKey, "true"), f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("PUT", "/spotify/key", key(spotifyTestKey, "true"), device{}), 401, errcode.Unauthenticated)
	checkAnswer(t, f.send("DELETE", "/spotify/key", "", f.bert), 403, errcode.Forbidden)
	checkAnswer(t, f.send("DELETE", "/spotify/key", "", device{}), 401, errcode.Unauthenticated)
	if calls := f.service.Calls(); len(calls) != 0 {
		t.Fatalf("a refused request reached the service: %d calls", len(calls))
	}

	resp := f.send("PUT", "/spotify/key", key(spotifyTestKey, "true"), f.admin)
	checkAnswer(t, resp, 200, "")
	var raw json.RawMessage
	var got appapi.SpotifySettings
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil || !got.KeySet || got.Receiver.State != "ready" {
		t.Errorf("answer %+v, %v, want the key set and ready", got, err)
	}
	calls := f.service.Calls()
	if len(calls) != 1 || calls[0].Request != "PutKey" || string(calls[0].Key) != spotifyTestKey {
		t.Fatalf("the service got %d calls, want the key once", len(calls))
	}
	var dump string
	if err := f.pool.QueryRow(t.Context(), `SELECT schema_to_xml('public', true, false, '')::text`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dump, "Shelf") || !strings.Contains(f.logs.String(), `"operationId":"setSpotifyKey"`) {
		t.Fatal("the dump or the log lacks what it must hold, so its check proves nothing")
	}
	for where, text := range map[string]string{"answer": string(raw), "log": f.logs.String(), "database": dump} {
		if strings.Contains(text, spotifyTestKey) {
			t.Errorf("the %s holds the key", where)
		}
	}
	expect(t, "anna", f.adminSub)

	checkAnswer(t, f.send("DELETE", "/spotify/key", "", f.admin), 204, "")
	checkAnswer(t, f.send("DELETE", "/spotify/key", "", f.admin), 204, "")
	if got := f.spotifySettings(f.admin); got.KeySet || got.Receiver.State != "none" {
		t.Errorf("settings = %+v, want no key", got)
	}
	f.wantStates("the key deleted", "speaker Shelf stopped")
}
