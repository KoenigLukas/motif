package spotifyd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

const (
	testKey  spotify.Key = "dummy-key-0123456789"
	otherKey spotify.Key = "other-key-9876543210"
)

// world is a service with fake programs, on a socket of its own.
type world struct {
	t      *testing.T
	root   string
	s      *Service
	client *spotify.Client
	logs   *syncBuffer
	end    func()
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(d []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(d)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// newRoot makes the folder with the fake programs. It is short, because a
// socket's path must be (TI-045).
func newRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "sp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"soloist", "pipewire", "wireplumber", "service"} {
		if err := os.Symlink(self, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	recording, err := os.ReadFile("../../e2e/testdata/spotify/soloist.json")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := os.ReadFile("../../deploy/spotify/pipewire.conf.in")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"soloist.json": recording, "pipewire.conf.in": conf} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"run", "data"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func fakeConfig(root string, log io.Writer) Config {
	return Config{
		RunDir: filepath.Join(root, "run"), DataDir: filepath.Join(root, "data"),
		PipeWire: filepath.Join(root, "pipewire"), WirePlumber: filepath.Join(root, "wireplumber"),
		PipeWireConfig: filepath.Join(root, "pipewire.conf.in"),
		Binary:         FixedBinary(context.Background(), filepath.Join(root, "soloist")),
		Logger:         slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
}

func serveOn(ctx context.Context, s *Service, root string) error {
	ln, err := net.Listen("unix", filepath.Join(root, "run", spotify.SocketName))
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// awaitSocket waits until the service takes connections. Its socket's file is
// there a moment earlier, and a connection is refused until then.
func awaitSocket(t *testing.T, root string) {
	t.Helper()
	eventually(t, "service on the socket", func() bool {
		c, err := net.Dial("unix", filepath.Join(root, "run", spotify.SocketName))
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	})
}

// newWorld starts a service. At the end every process must be gone, and the
// key nowhere to be seen.
func newWorld(t *testing.T, root string, change func(*Config)) *world {
	t.Helper()
	w := &world{t: t, root: root, logs: &syncBuffer{}, client: spotify.ClientFor(filepath.Join(root, "run", spotify.SocketName))}
	cfg := fakeConfig(root, w.logs)
	if change != nil {
		change(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w.s = s
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveOn(ctx, s, root) }()
	awaitSocket(t, root)
	w.end = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Error("Serve does not end")
		}
		for _, p := range w.starts("") {
			if alive(p.PID) {
				t.Errorf("%s (%d) outlives the service", p.Name, p.PID)
			}
			if text := strings.Join(append(p.Args, p.Env...), " "); holdsKey(text) {
				t.Errorf("the key is in the arguments or environment of %s", p.Name)
			}
		}
		if holdsKey(w.logs.String()) {
			t.Error("the key is in the log")
		}
		if t.Failed() {
			t.Log(w.logs.String())
		}
	})
	t.Cleanup(w.end)
	return w
}

func holdsKey(s string) bool {
	return strings.Contains(s, string(testKey)) || strings.Contains(s, string(otherKey))
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// await waits for a snapshot and returns it.
func (w *world) await(what string, ok func(spotify.Snapshot) bool) spotify.Snapshot {
	w.t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		snap, changed := w.s.Snapshot()
		if ok(snap) {
			return snap
		}
		select {
		case <-changed:
		case <-timeout:
			w.t.Fatalf("no %s; snapshot %+v", what, snap)
		}
	}
}

func (w *world) awaitReceiver(id uuid.UUID, what string, ok func(spotify.Receiver) bool) spotify.Receiver {
	w.t.Helper()
	snap := w.await(what, func(s spotify.Snapshot) bool {
		r, found := s.Receiver(id)
		return found && ok(r)
	})
	r, _ := snap.Receiver(id)
	return r
}

func running(r spotify.Receiver) bool { return r.Running }

func allRun(n int) func(spotify.Snapshot) bool {
	return func(s spotify.Snapshot) bool {
		return len(s.Receivers) == n && !slices.ContainsFunc(s.Receivers, func(r spotify.Receiver) bool { return !r.Running })
	}
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// want sends the set of receivers.
func (w *world) want(set ...spotify.WantedReceiver) {
	w.t.Helper()
	w.must(w.client.PutReceivers(w.t.Context(), set, nil))
}

// starts lists the started programs with this text in their arguments or
// environment, without the calls that end by themselves.
func (w *world) starts(with string) []started {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.root, "starts"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.t.Fatal(err)
	}
	var out []started
	for line := range bytes.Lines(b) {
		var p started
		w.must(json.Unmarshal(line, &p))
		if strings.Contains(string(line), with) && p.Args[0] != "--version" && p.Args[0] != "setup-api-key" {
			out = append(out, p)
		}
	}
	return out
}

// group is the last start of the receiver's three programs, by name.
func (w *world) group(id uuid.UUID) map[string]started {
	out := map[string]started{}
	for _, p := range w.starts(id.String()) {
		out[p.Name] = p
	}
	return out
}

func alive(pid int) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	return !strings.Contains(string(b[bytes.LastIndexByte(b, ')'):]), ") Z")
}

func (w *world) data(id uuid.UUID, file string) string {
	return filepath.Join(w.root, "data", "receivers", id.String(), "data", file)
}

// phone gives the fake Soloist orders.
func (w *world) phone(id uuid.UUID, orders ...fakeOrder) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(w.t.Context(), 20*time.Second)
	defer cancel()
	port, err := os.ReadFile(w.data(id, "ws.port"))
	w.must(err)
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+string(port), nil)
	w.must(err)
	defer func() { _ = c.CloseNow() }()
	for _, o := range orders {
		o.Type = "fake"
		w.must(wsjson.Write(ctx, c, o))
		if o.Exit != 0 {
			return
		}
	}
	// Its own message shows that the orders before it have been carried out.
	w.must(wsjson.Write(ctx, c, fakeOrder{Type: "fake", Send: json.RawMessage(`{"type":"done"}`)}))
	for {
		_, msg, err := c.Read(ctx)
		w.must(err)
		if string(bytes.TrimSpace(msg)) == `{"type":"done"}` {
			return
		}
	}
}

func sending(events ...any) []fakeOrder {
	var out []fakeOrder
	for _, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			panic(err)
		}
		out = append(out, fakeOrder{Send: b})
	}
	return out
}

func (w *world) signIn(id uuid.UUID, in bool) {
	w.t.Helper()
	w.phone(id, fakeOrder{SignIn: &in})
	w.awaitReceiver(id, "sign-in or sign-out", func(r spotify.Receiver) bool { return r.LoggedIn == in })
}

func wanted(name string) spotify.WantedReceiver {
	return spotify.WantedReceiver{ID: uuid.New(), Name: name}
}

// oneSignedIn starts a service with one receiver that has a listener.
func oneSignedIn(t *testing.T, change func(*Config)) (*world, uuid.UUID) {
	t.Helper()
	w := newWorld(t, newRoot(t), change)
	kitchen := wanted("Kitchen")
	w.must(w.client.PutKey(t.Context(), testKey))
	w.want(kitchen)
	w.awaitReceiver(kitchen.ID, "running receiver", running)
	w.signIn(kitchen.ID, true)
	return w, kitchen.ID
}

// Two receivers run side by side, each with its own processes and folders. A
// new name restarts one with its sign-in kept, and a removed one leaves
// nothing in the shared folder, without disturbing the other.
//
// Verifies: FR-AUDIO-004
func TestReceiverLifeCycle(t *testing.T) {
	t.Parallel()
	w := newWorld(t, newRoot(t), nil)
	kitchen, bath := wanted("Kitchen"), wanted("-Bath")
	run := filepath.Join(w.root, "run")

	w.want(kitchen, bath)
	if snap, _ := w.s.Snapshot(); len(snap.Receivers) != 2 || snap.Soloist.KeySet || len(w.starts("")) != 0 {
		t.Fatalf("without a key: %+v", snap)
	}
	w.must(w.client.PutKey(t.Context(), testKey))
	snap := w.await("two running receivers", allRun(2))
	if !snap.Soloist.KeySet || snap.Soloist.State != spotify.SoloistReady || snap.Soloist.Version != "2.1.1.16" {
		t.Errorf("soloist %+v", snap.Soloist)
	}
	for i, x := range []spotify.WantedReceiver{kitchen, bath} {
		if r := snap.Receivers[i]; r.ID != x.ID || r.LoggedIn || r.Active || r.Status != spotify.StatusIdle || r.Track != nil {
			t.Errorf("receiver %d is %+v", i, r)
		}
	}

	before := w.group(kitchen.ID)
	home := filepath.Join(w.root, "data", "receivers", kitchen.ID.String())
	wantArgs := []string{
		"--device-name", "Kitchen", "--data-dir", home + "/data", "--cache-dir", home + "/cache", "--cache-size", "100",
		"--audio-device", "motif", "--ws", "127.0.0.1:0", "--volume-passthrough", "--volume-normalization", "auto", "--integrator-name", "motif",
	}
	if got := before["soloist"].Args; !slices.Equal(got, wantArgs) {
		t.Errorf("soloist's arguments %q, want %q", got, wantArgs)
	}
	runtime := filepath.Join(run, kitchen.ID.String())
	wantEnv := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + runtime, "XDG_RUNTIME_DIR=" + runtime}
	for name, p := range before {
		env := slices.DeleteFunc(slices.Clone(p.Env), func(v string) bool { return strings.HasPrefix(v, "PWD=") })
		if !slices.Equal(env, wantEnv) {
			t.Errorf("environment of %s: %q, want %q", name, env, wantEnv)
		}
	}
	for path, mode := range map[string]os.FileMode{
		filepath.Join(w.root, "data", "api-key"): 0o600, home: os.ModeDir | 0o700, runtime: os.ModeDir | 0o700,
		filepath.Join(run, spotify.PCMName(kitchen.ID)): os.ModeNamedPipe | 0o600,
	} {
		if fi, err := os.Stat(path); err != nil || fi.Mode() != mode {
			t.Errorf("%s: %v %v, want mode %v", path, fi, err, mode)
		}
	}

	w.signIn(kitchen.ID, true)
	other := w.group(bath.ID)
	kitchen.Name = "Küche"
	w.want(bath, kitchen)
	w.awaitReceiver(kitchen.ID, "renamed receiver with its sign-in", func(r spotify.Receiver) bool { return r.Running && r.LoggedIn })
	after := w.group(kitchen.ID)
	if after["soloist"].Args[1] != "Küche" || alive(before["soloist"].PID) || after["pipewire"].PID == before["pipewire"].PID {
		t.Errorf("after a new name: %+v", after)
	}

	w.must(w.client.PutReceivers(t.Context(), []spotify.WantedReceiver{bath}, []uuid.UUID{kitchen.ID}))
	if snap, _ := w.s.Snapshot(); len(snap.Receivers) != 1 {
		t.Errorf("after the removal: %+v", snap)
	}
	for name, p := range after {
		if alive(p.PID) {
			t.Errorf("%s of the removed receiver runs", name)
		}
	}
	if exists(runtime) || exists(filepath.Join(run, spotify.PCMName(kitchen.ID))) {
		t.Error("the removed receiver left files in the shared folder")
	}
	if now := w.group(bath.ID); now["soloist"].PID != other["soloist"].PID || !alive(now["soloist"].PID) {
		t.Error("the other receiver was disturbed")
	}

	// A busy speaker comes back with its sign-in.
	w.want(bath, kitchen)
	w.awaitReceiver(kitchen.ID, "the receiver with its sign-in", func(r spotify.Receiver) bool { return r.LoggedIn })
	w.end()
	if exists(filepath.Join(run, spotify.SocketName)) {
		t.Error("the socket is left")
	}
}

// Whichever process of a group ends, the group starts again as a whole, with
// the volume the listener had.
//
// Verifies: FR-AUDIO-004
func TestGroupRestartsAfterCrash(t *testing.T) {
	t.Parallel()
	w, id := oneSignedIn(t, nil)
	calm := wanted("Calm")
	w.want(spotify.WantedReceiver{ID: id, Name: "Kitchen"}, calm)
	w.awaitReceiver(calm.ID, "running receiver", running)
	calmPID := w.group(calm.ID)["pipewire"].PID
	w.must(w.client.Command(t.Context(), id, spotify.VolumeCommand(17)))

	for _, name := range []string{"pipewire", "wireplumber", "soloist"} {
		before := w.group(id)
		w.must(syscall.Kill(before[name].PID, syscall.SIGKILL))
		w.await("stopped receiver after the end of "+name, func(s spotify.Snapshot) bool {
			r, _ := s.Receiver(id)
			return !r.Running && r.Volume == nil && !r.LoggedIn
		})
		w.awaitReceiver(id, "new start after the end of "+name, func(r spotify.Receiver) bool { return r.Running && r.LoggedIn && r.Volume != nil && *r.Volume == 17 })
		// The receiver can run a moment before the last fake has noted its start.
		eventually(t, "new start of all three after the end of "+name, func() bool {
			for other, p := range w.group(id) {
				if p.PID == before[other].PID {
					return false
				}
			}
			return true
		})
		for other, p := range before {
			if alive(p.PID) {
				t.Errorf("%s went on after the end of %s", other, name)
			}
		}
	}
	// The exit code reaches the log with Soloist's last words.
	w.phone(id, fakeOrder{Exit: 3})
	eventually(t, "log of the end", func() bool { return strings.Contains(w.logs.String(), "soloist ended: exit status 3") })
	if w.group(calm.ID)["pipewire"].PID != calmPID || !alive(calmPID) {
		t.Error("the other receiver was disturbed")
	}
}

// After a crash of the whole service its files are still there.
//
// Verifies: FR-OPS-002
func TestLeftoverFiles(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	kitchen, gone := wanted("Kitchen"), wanted("Gone")
	// Someone else listens on the old port: the service must not talk to it.
	old, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	asked := make(chan struct{})
	go func() {
		if c, err := old.Accept(); err == nil {
			_ = c.Close()
			close(asked)
		}
	}()
	_, port, _ := net.SplitHostPort(old.Addr().String())
	data := filepath.Join(root, "data", "receivers", kitchen.ID.String(), "data")
	run := filepath.Join(root, "run")
	for _, dir := range []string{data, filepath.Join(run, kitchen.ID.String()), filepath.Join(run, gone.ID.String())} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(data, "ws.port"): port, filepath.Join(data, "ws.addr"): "127.0.0.1", filepath.Join(data, "soloist.pid"): "1",
		filepath.Join(run, kitchen.ID.String(), "pipewire-0"): "", filepath.Join(run, spotify.PCMName(gone.ID)): "",
		filepath.Join(run, spotify.PCMName(kitchen.ID)): "not a pipe", filepath.Join(run, "other"): "",
		filepath.Join(root, "data", "api-key"): string(testKey), filepath.Join(root, "slow"): "",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := newWorld(t, root, nil)
	w.want(kitchen)
	if exists(filepath.Join(run, gone.ID.String())) || exists(filepath.Join(run, spotify.PCMName(gone.ID))) || !exists(filepath.Join(run, "other")) {
		t.Error("want the files of unwanted receivers removed, and only those")
	}
	w.awaitReceiver(kitchen.ID, "running receiver", running)
	select {
	case <-asked:
		t.Error("the service used the port of a former run")
	default:
	}
}

// Verifies: FR-AUDIO-004
func TestPlaybackReports(t *testing.T) {
	t.Parallel()
	w, id := oneSignedIn(t, nil)
	const trackID, episodeID = "2JRo0gjbX4GrCqBYdRohoo", "4rOoJ6Egrf8K2IrywzwOMk"
	song := playItem("track", "spotify:track:"+trackID, "My\nSong", "Album", []string{"One", "", "Two"})
	songTrack := &spotify.Track{Title: "MySong", Artist: "One, Two", Album: "Album", URL: "https://open.spotify.com/track/" + trackID}
	all := spotify.Controls{Toggle: true, Next: true, Previous: true}
	some := playbackState("paused", song, 43, true)
	some["available_actions"] = map[string]any{"play": map[string]any{}, "seek": map[string]any{}, "tomorrow": 1}
	none := playbackState("paused", song, 43, true)
	none["available_actions"] = []any{"play"}
	vol := func(v int) *int { return &v }
	type state = spotify.Receiver
	for _, step := range []struct {
		name string
		send []any
		want state
	}{
		{"full state", []any{playbackState("playing", song, 65, true)},
			state{Active: true, Status: spotify.StatusPlaying, Volume: vol(65), Track: songTrack, Controls: all}},
		{"other actions, which only the queue announces", []any{
			map[string]any{"type": "tomorrow", "available_actions": map[string]any{"pause": map[string]any{}}},
			map[string]any{"type": "queue_changed"},
		}, state{Active: true, Status: spotify.StatusPlaying, Volume: vol(65), Track: songTrack, Controls: spotify.Controls{Toggle: true}}},
		{"small changes", []any{playbackState("playing", song, 65, true), playbackChanged("paused"), volumeChanged(42), deviceChanged(false)},
			state{Status: spotify.StatusPaused, Volume: vol(42), Track: songTrack, Controls: all}},
		{"unknown events, fields and values", []any{
			map[string]any{"type": "tomorrow", "volume": 1, "is_active": true},
			map[string]any{"type": "position_sync", "position": map[string]any{"position_ms": 1}},
			map[string]any{"type": "lyrics_changed", "upcoming": []any{map[string]any{"item": song}}},
			map[string]any{"type": "error", "message": "for nobody"},
			[]any{"no object"}, "text", map[string]any{"volume": 3},
			playbackChanged("dancing"), volumeChanged(101), volumeChanged("loud"), volumeChanged(nil),
			map[string]any{"type": "volume_changed", "volume": 43.4, "muted": map[string]any{"by": "nobody"}},
		}, state{Status: spotify.StatusPaused, Volume: vol(43), Track: songTrack, Controls: all}},
		{"an episode names its show", []any{trackChanged(playItem("episode", "spotify:episode:"+episodeID, "Part 1", "The show", nil))},
			state{Status: spotify.StatusPaused, Volume: vol(43), Track: &spotify.Track{Title: "Part 1", Artist: "The show", URL: "https://open.spotify.com/episode/" + episodeID}, Controls: all}},
		{"an advertisement has no link", []any{trackChanged(playItem("ad", "spotify:ad:"+trackID, "Buy", "", nil))},
			state{Status: spotify.StatusPaused, Volume: vol(43), Track: &spotify.Track{Title: "Buy"}, Controls: all}},
		{"an advertisement that calls itself a track has none either", []any{playbackChanged("buffering"), trackChanged(playItem("ad", "spotify:track:"+trackID, "Buy", "", nil))},
			state{Status: spotify.StatusBuffering, Volume: vol(43), Track: &spotify.Track{Title: "Buy"}, Controls: all}},
		{"an address in place of an ID is no link", []any{trackChanged(playItem("track", "spotify:track:"+trackID+"/../../evil", "Odd", "", nil))},
			state{Status: spotify.StatusBuffering, Volume: vol(43), Track: &spotify.Track{Title: "Odd"}, Controls: all}},
		{"some actions", []any{some}, state{Active: true, Status: spotify.StatusPaused, Volume: vol(43), Track: songTrack, Controls: spotify.Controls{Toggle: true}}},
		{"actions of another form", []any{none}, state{Active: true, Status: spotify.StatusPaused, Volume: vol(43), Track: songTrack}},
		{"nothing", []any{playbackState("idle", emptyItem, 43, true)},
			state{Active: true, Status: spotify.StatusIdle, Volume: vol(43)}},
	} {
		w.phone(id, sending(step.send...)...)
		step.want.ID, step.want.Running, step.want.LoggedIn = id, true, true
		want, err := json.Marshal(step.want)
		w.must(err)
		w.awaitReceiver(id, step.name+" "+string(want), func(r spotify.Receiver) bool {
			got, err := json.Marshal(r)
			return err == nil && bytes.Equal(got, want)
		})
	}

	// The end of the sign-in ends everything but the volume.
	w.phone(id, sending(playbackState("playing", song, 20, true))...)
	w.awaitReceiver(id, "song", func(r spotify.Receiver) bool { return r.Track != nil })
	w.signIn(id, false)
	r := w.awaitReceiver(id, "signed-out receiver", func(r spotify.Receiver) bool { return !r.LoggedIn })
	if r.Active || r.Track != nil || r.Status != spotify.StatusIdle || !r.Running || r.Volume == nil {
		t.Errorf("after the sign-out: %+v", r)
	}
}

// Verifies: FR-AUDIO-004
func TestReceiverCommands(t *testing.T) {
	t.Parallel()
	w, id := oneSignedIn(t, nil)
	w.phone(id, sending(playbackState("playing", emptyItem, 65, true))...)
	for _, c := range []struct {
		cmd  spotify.Command
		done func(spotify.Receiver) bool
	}{
		{spotify.Command{Name: spotify.CommandPause}, func(r spotify.Receiver) bool { return r.Status == spotify.StatusPaused }},
		{spotify.Command{Name: spotify.CommandPlay}, func(r spotify.Receiver) bool { return r.Status == spotify.StatusPlaying }},
		{spotify.Command{Name: spotify.CommandNext}, func(r spotify.Receiver) bool { return r.Track != nil && r.Track.Title == "Next song" }},
		{spotify.Command{Name: spotify.CommandPrevious}, func(r spotify.Receiver) bool { return r.Track != nil && r.Track.Title == "Previous song" }},
		{spotify.VolumeCommand(0), func(r spotify.Receiver) bool { return r.Volume != nil && *r.Volume == 0 }},
		{spotify.Command{Name: spotify.CommandDeactivate}, func(r spotify.Receiver) bool { return !r.Active }},
	} {
		w.must(w.client.Command(t.Context(), id, c.cmd))
		w.awaitReceiver(id, "effect of "+string(c.cmd.Name), c.done)
	}
	// As recorded: before a sign-in only the volume can be set.
	w.signIn(id, false)
	if err := w.client.Command(t.Context(), id, spotify.Command{Name: spotify.CommandPause}); !errors.Is(err, spotify.ErrFailed) {
		t.Errorf("pause without a listener: %v", err)
	}
	w.must(w.client.Command(t.Context(), id, spotify.VolumeCommand(30)))
	if err := w.client.Command(t.Context(), uuid.New(), spotify.VolumeCommand(30)); !errors.Is(err, spotify.ErrNotFound) {
		t.Errorf("command to an unknown receiver: %v", err)
	}
}

// coverHosts answers cover requests in place of the network.
type coverHosts func(*http.Request) (*http.Response, error)

func (f coverHosts) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A new song loses the old cover at once and gets its own when it has arrived,
// even when the old one's arrives last. Covers come from Spotify's picture host
// only.
//
// Verifies: FR-AUDIO-004
func TestCovers(t *testing.T) {
	t.Parallel()
	picture := func(n byte) []byte { return append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{n}, 100)...) }
	const host = "https://i.scdn.co/image/"
	lateAsked, lateGo := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	fetches, most := 0, 0
	var asked []string
	hosts := coverHosts(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		asked = append(asked, r.URL.String())
		fetches++
		most = max(most, fetches)
		mu.Unlock()
		defer func() {
			mu.Lock()
			fetches--
			mu.Unlock()
		}()
		answer := func(status int, body []byte, header ...string) (*http.Response, error) {
			h := http.Header{}
			if len(header) == 2 {
				h.Set(header[0], header[1])
			}
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
		}
		switch r.URL.String() {
		case host + "late": // deaf to the end of its request
			close(lateAsked)
			<-lateGo
			return answer(200, picture(1))
		case host + "two":
			return answer(200, picture(2))
		case host + "away":
			return answer(302, nil, "Location", "https://evil.example/image/two")
		case host + "moved":
			return answer(302, nil, "Location", host+"two")
		case host + "large":
			return answer(200, append(picture(3), make([]byte, spotify.MaxCoverBytes)...))
		case host + "page":
			return answer(200, []byte("<html>"))
		}
		return answer(404, nil)
	})
	w, id := oneSignedIn(t, func(c *Config) { c.CoverTransport = hosts })
	play := func(title, address string) {
		t.Helper()
		item := playItem("track", "spotify:track:"+title, title, "", nil, coverOf("small", host+"small"), coverOf("large", address))
		w.phone(id, sending(trackChanged(item))...)
	}
	track := func(title string, cover bool) uuid.UUID {
		t.Helper()
		return w.awaitReceiver(id, title, func(r spotify.Receiver) bool {
			return r.Track != nil && r.Track.Title == title && (r.Track.CoverID != uuid.Nil) == cover
		}).Track.CoverID
	}

	play("late", host+"late")
	track("late", false)
	<-lateAsked
	play("two", host+"two")
	track("two", false)
	close(lateGo)
	second := track("two", true)
	if c, err := w.client.Cover(t.Context(), second); err != nil || !bytes.Equal(c.Data, picture(2)) || c.MediaType != "image/jpeg" {
		t.Errorf("cover %v %q", err, c.MediaType)
	}
	// The next song of the album has the same picture.
	play("three", host+"two")
	if got := track("three", true); got != second {
		t.Error("the same picture got another ID")
	}

	for _, bad := range []string{
		"https://evil.example/image/two", "http://i.scdn.co/image/two", "https://i.scdn.co:444/image/two", "https://i.scdn.co@evil.example/two",
		"file:///etc/passwd", ":", host + "away", host + "large", host + "page", host + "missing",
	} {
		seen := strings.Count(w.logs.String(), "no cover")
		play("bad", bad)
		eventually(t, "refusal of "+bad, func() bool { return strings.Count(w.logs.String(), "no cover") > seen })
		track("bad", false)
	}
	if _, err := w.client.Cover(t.Context(), second); !errors.Is(err, spotify.ErrNotFound) {
		t.Errorf("the cover of an old song: %v", err)
	}
	play("moved", host+"moved")
	if third := track("moved", true); third == second {
		t.Error("a new cover kept the old ID")
	}
	mu.Lock()
	defer mu.Unlock()
	if most != 1 {
		t.Errorf("%d fetches at once", most)
	}
	for _, a := range asked {
		if !strings.HasPrefix(a, host) {
			t.Errorf("asked %s", a)
		}
	}
}

// Verifies: FR-AUDIO-004
func TestKeyAndSignIns(t *testing.T) {
	t.Parallel()
	w, id := oneSignedIn(t, nil)
	other := wanted("Other")
	kitchen := spotify.WantedReceiver{ID: id, Name: "Kitchen"}
	w.want(kitchen, other)
	w.awaitReceiver(other.ID, "running receiver", running)
	w.signIn(other.ID, true)

	// Forget takes one sign-in only, also that of a receiver that is not
	// wanted now.
	first := w.group(id)["soloist"].PID
	w.must(w.client.Forget(t.Context(), id))
	w.awaitReceiver(id, "running receiver without a sign-in", func(r spotify.Receiver) bool { return r.Running && !r.LoggedIn })
	if r, _ := w.await("other", allRun(2)).Receiver(other.ID); !r.LoggedIn || w.group(id)["soloist"].PID == first {
		t.Errorf("after forget the other receiver is %+v", r)
	}
	w.must(w.client.PutReceivers(t.Context(), []spotify.WantedReceiver{kitchen}, []uuid.UUID{other.ID}))
	w.must(w.client.Forget(t.Context(), other.ID))
	if err := w.client.Forget(t.Context(), other.ID); !errors.Is(err, spotify.ErrNotFound) {
		t.Errorf("forget without a sign-in: %v", err)
	}

	// Another key restarts with the sign-in kept, the same one changes nothing.
	w.signIn(id, true)
	before := w.group(id)["soloist"].PID
	w.must(w.client.PutKey(t.Context(), testKey))
	if now := w.group(id)["soloist"].PID; now != before || !alive(now) {
		t.Error("the same key restarted the receiver")
	}
	w.must(w.client.PutKey(t.Context(), otherKey))
	w.awaitReceiver(id, "receiver with its sign-in", func(r spotify.Receiver) bool { return r.Running && r.LoggedIn })
	if b, err := os.ReadFile(filepath.Join(w.root, "data", "api-key")); err != nil || string(b) != string(otherKey) {
		t.Errorf("the stored key was not replaced: %v", err)
	}

	// The end of everything, also of a process that ignores SIGTERM.
	w.must(os.WriteFile(filepath.Join(w.root, "stubborn"), nil, 0o600))
	w.must(syscall.Kill(w.group(id)["pipewire"].PID, syscall.SIGKILL))
	w.awaitReceiver(id, "end", func(r spotify.Receiver) bool { return !r.Running })
	w.awaitReceiver(id, "running receiver", running)
	w.must(w.client.DeleteKey(t.Context()))
	snap := w.await("snapshot", func(spotify.Snapshot) bool { return true })
	if snap.Soloist.KeySet || len(snap.Receivers) != 1 || snap.Receivers[0].Running {
		t.Errorf("after the key was deleted: %+v", snap)
	}
	for _, p := range w.starts("") {
		if alive(p.PID) {
			t.Errorf("%s runs without a key", p.Name)
		}
	}
	left, err := filepath.Glob(filepath.Join(w.root, "data", "*", "*"))
	if err != nil || len(left) > 0 || exists(filepath.Join(w.root, "data", "api-key")) {
		t.Errorf("left after the key was deleted: %v %v", left, err)
	}
}

// A receiver that is neither wanted nor kept loses its sign-in, also one that a
// former run left. What is no receiver's folder stays, and a removal that fails
// is tried again.
//
// Verifies: FR-AUDIO-004, FR-OPS-002
func TestSignInsOfHiddenTargetsAreRemoved(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	folder := func(name string) string { return filepath.Join(root, "data", "receivers", name) }
	busy, hidden, before := uuid.New(), wanted("Hidden"), uuid.New()
	odd := uuid.NewString()
	others := []string{"notes", strings.ToUpper(odd), "{" + odd + "}", strings.ReplaceAll(odd, "-", ""), odd + ".pcm"}
	for _, name := range append(others, busy.String(), before.String()) {
		if err := os.MkdirAll(filepath.Join(folder(name), "data"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var refused, early atomic.Int32
	var w *world
	w = newWorld(t, root, func(c *Config) {
		c.remove = func(path string) error {
			if filepath.Dir(path) == folder("") {
				if filepath.Base(path) == hidden.ID.String() && slices.ContainsFunc(w.starts(hidden.ID.String()), func(p started) bool { return alive(p.PID) }) {
					early.Add(1)
				}
				if refused.Add(1) <= 2 {
					return errors.New("not now")
				}
			}
			return os.RemoveAll(path)
		}
	})
	if !exists(folder(before.String())) {
		t.Error("removed before the server said what stays")
	}
	watcher := spotify.NewWatcher(w.client, slog.New(slog.DiscardHandler), nil)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); watcher.Run(ctx) }()
	defer func() { stop(); <-done }()

	w.must(w.client.PutKey(t.Context(), testKey))
	w.must(watcher.SetReceivers([]spotify.WantedReceiver{hidden}, []uuid.UUID{busy}))
	eventually(t, "removal of what a former run left", func() bool { return !exists(folder(before.String())) })
	w.awaitReceiver(hidden.ID, "running receiver", running)
	w.signIn(hidden.ID, true)
	refused.Store(0)
	w.must(watcher.SetReceivers(nil, []uuid.UUID{busy}))
	eventually(t, "removal of the hidden one", func() bool { return !exists(folder(hidden.ID.String())) })
	if n := refused.Load(); n != 3 {
		t.Errorf("%d tries, want 3", n)
	}
	if early.Load() != 0 {
		t.Error("removed under a running receiver")
	}
	for _, name := range append(others, busy.String()) {
		if !exists(filepath.Join(folder(name), "data")) {
			t.Errorf("%s was removed", name)
		}
	}
}

// A new build stops a receiver only after a quiet minute, also when someone has
// connected after the build was chosen. At its end the old build has to go.
//
// Verifies: FR-AUDIO-004
func TestNewBuildStopsOnlyUnusedReceivers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		build := func(n int, life time.Duration) Build {
			return Build{Path: fmt.Sprint(n), ExpiresAt: time.Now().Add(life)}
		}
		old := build(1, 25*day)
		binary := &laterBinary{now: fixedBinary{build: old}, changed: make(chan struct{})}
		// Without a key nothing starts, so a stopped receiver stays stopped.
		s := &Service{cfg: Config{Binary: binary}, clk: clock.Real{}, Publisher: spotify.NewPublisher(spotify.Snapshot{})}
		all := map[string]*receiver{}
		stopped := func() (names []string) {
			for name, r := range all {
				select {
				case <-r.done:
					names = append(names, name)
				default:
				}
			}
			slices.Sort(names)
			return names
		}
		add := func(name string, b Build, active bool) *receiver {
			r := &receiver{s: s, id: uuid.New(), build: b, done: make(chan struct{})}
			r.cancel = sync.OnceFunc(func() { close(r.done) })
			all[name] = r
			s.update(func() { s.receivers = append(s.receivers, r) })
			s.update(func() {
				r.live = spotify.Receiver{ID: r.id, Running: true, Active: active, Status: spotify.StatusPlaying}
			})
			if !active {
				s.update(func() { r.live.Status = spotify.StatusIdle })
			}
			return r
		}
		add("free", old, false)
		add("ending", build(0, day+time.Hour), true)
		kitchen := add("kitchen", old, true)
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); s.followBinary(ctx) }()
		time.Sleep(2 * quietTime)
		if got := stopped(); slices.Contains(got, "free") || slices.Contains(got, "kitchen") {
			t.Fatalf("stopped although the build is the same: %q", got)
		}
		binary.set(fixedBinary{build: build(2, 90*day)})
		check := func(when string, after time.Duration, want ...string) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			if got := stopped(); !slices.Equal(got, want) {
				t.Errorf("%s: stopped %q, want %q", when, got, want)
			}
		}
		set := func(active bool, status spotify.Status) {
			s.update(func() { kitchen.live.Active, kitchen.live.Status = active, status })
		}
		check("music", time.Minute, "free")
		check("an old build in its last day", 2*time.Hour, "ending", "free")
		for range 50 { // so that a look falls into a gap
			set(false, spotify.StatusIdle)
			check("another account takes over", 5*time.Second, "ending", "free")
			set(true, spotify.StatusPlaying)
			check("music again", 8*time.Second, "ending", "free")
		}
		set(true, spotify.StatusIdle)
		check("chosen and idle", time.Hour, "ending", "free")
		set(false, spotify.StatusIdle)
		check("not yet quiet", quietTime-time.Second, "ending", "free")
		check("quiet", quietTime, "ending", "free", "kitchen")
		stop()
		<-done
	})
}

// A Soloist that prints its key cannot put it into the log.
//
// Verifies: FR-OPS-002
func TestPrintedKeyIsHidden(t *testing.T) {
	t.Parallel()
	w := newWorld(t, newRoot(t), nil)
	w.must(os.WriteFile(filepath.Join(w.root, "print-key"), nil, 0o600))
	w.must(w.client.PutKey(t.Context(), testKey))
	w.want(wanted("Kitchen"))
	eventually(t, "log of the failure", func() bool { return strings.Contains(w.logs.String(), `bad key [key]`) })

	// Nor can a key that cannot be stored.
	w.must(os.RemoveAll(filepath.Join(w.root, "data")))
	if err := w.client.PutKey(t.Context(), otherKey); !errors.Is(err, spotify.ErrFailed) || holdsKey(err.Error()) {
		t.Errorf("PutKey without a folder: %v", err)
	}
}

// laterBinary is a Binary that changes.
type laterBinary struct {
	mu      sync.Mutex
	now     Binary
	changed chan struct{}
}

func (l *laterBinary) Current() (spotify.SoloistState, Build, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	state, build, _ := l.now.Current()
	return state, build, l.changed
}

func (l *laterBinary) set(b Binary) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = b
	close(l.changed)
	l.changed = make(chan struct{})
}

// Without a usable build no receiver runs and the state says why. A new build
// starts them.
//
// Verifies: FR-AUDIO-004
func TestSoloistBuilds(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	soloist := filepath.Join(root, "soloist")
	good := FixedBinary(t.Context(), soloist)
	_, build, _ := good.Current()
	if left := time.Until(build.ExpiresAt); left < 89*24*time.Hour || left > 90*24*time.Hour {
		t.Errorf("a build of today expires in %s", left)
	}
	mark := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	oldMark := mark("old-build")
	old := FixedBinary(t.Context(), soloist)
	_ = os.Remove(oldMark)

	binary := &laterBinary{now: FixedBinary(t.Context(), ""), changed: make(chan struct{})}
	w := newWorld(t, root, func(c *Config) { c.Binary = binary })
	w.must(w.client.PutKey(t.Context(), testKey))
	w.want(wanted("Kitchen"))
	stopped := func(state spotify.SoloistState) {
		t.Helper()
		w.await("stopped receiver, state "+string(state), func(s spotify.Snapshot) bool {
			return s.Soloist.State == state && len(s.Receivers) == 1 && !s.Receivers[0].Running
		})
	}
	stopped(spotify.SoloistNone)
	binary.set(FixedBinary(t.Context(), filepath.Join(root, "missing")))
	stopped(spotify.SoloistError)
	binary.set(old)
	stopped(spotify.SoloistExpired)
	if n := len(w.starts("")); n != 0 {
		t.Errorf("%d processes started without a usable build", n)
	}
	binary.set(good)
	w.await("running receiver", allRun(1))
	binary.set(FixedBinary(t.Context(), ""))
	stopped(spotify.SoloistNone)

	// Soloist itself says that it has expired: no more tries with this build.
	expired := mark("expired")
	binary.set(good)
	stopped(spotify.SoloistExpired)
	_ = os.Remove(expired)
	tries := len(w.starts(""))
	w.want(wanted("Another"))
	stopped(spotify.SoloistExpired)
	if n := len(w.starts("")); n != tries {
		t.Error("an expired build was started again")
	}
	binary.set(fixedBinary{state: spotify.SoloistReady, build: Build{Path: soloist, Version: "2.1.2"}})
	w.await("running receiver with a new build", allRun(1))
}

// serviceProcess is the service as a process of its own.
func serviceProcess(root string) int {
	s, err := New(fakeConfig(root, os.Stderr))
	if err == nil {
		err = serveOn(context.Background(), s, root)
	}
	if err != nil {
		return 1
	}
	return 0
}

// Verifies: FR-OPS-002
func TestNoProcessOutlivesKilledService(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	cmd := exec.Command(filepath.Join(root, "service"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	awaitSocket(t, root)
	w := &world{t: t, root: root, client: spotify.ClientFor(filepath.Join(root, "run", spotify.SocketName))}
	kitchen := wanted("Kitchen")
	w.must(w.client.PutKey(t.Context(), testKey))
	w.want(kitchen)
	eventually(t, "group", func() bool { return exists(w.data(kitchen.ID, "ws.port")) && len(w.group(kitchen.ID)) == 3 })
	w.must(cmd.Process.Signal(syscall.SIGKILL))
	eventually(t, "end of all processes", func() bool {
		return !slices.ContainsFunc(w.starts(""), func(p started) bool { return alive(p.PID) })
	})
}
