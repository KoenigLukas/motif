// Package soloistfake answers as Spotify Soloist does, without Spotify: the
// command line, the files and the WebSocket. Before a sign-in it repeats what
// the real program answered (e2e/testdata/spotify); after one it follows
// Spotify's documentation (documented.go). The tests of internal/spotifyd and
// the program deploy/fakesoloist share it. Test infrastructure, never shipped.
package soloistfake

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ControlPath is the start of the paths that Config.Control answers, on the
// port of the WebSocket.
const ControlPath = "/fake/"

// Config is what a user of the fake adds to it.
type Config struct {
	// Recording is the path of soloist.json.
	Recording string
	// Built is the date of the build that --version prints.
	Built time.Time
	// Before runs once the arguments are read, with the data directory. A code
	// of zero or more ends the program with it.
	Before func(data string) int
	// Control returns what answers under ControlPath.
	Control func(*Fake) http.Handler
	// Changed gets every new state, one after the other. It must not block.
	Changed func(State)
}

// State is what a Spotify app would see of the device.
type State struct {
	Name     string `json:"name"`
	Account  string `json:"account"`
	SignedIn bool   `json:"signedIn"`
	// Active: a Spotify app has chosen the device.
	Active bool   `json:"active"`
	Status string `json:"status"`
	Volume int    `json:"volume"`
	Title  string `json:"title"`
}

// Playing tells whether sound comes out.
func (s State) Playing() bool { return s.SignedIn && s.Active && s.Status == "playing" }

// Order is what happens on the phone. Over the WebSocket its type is "fake".
type Order struct {
	Type    string `json:"type"`
	SignIn  *bool  `json:"sign_in,omitempty"`
	Account string `json:"account,omitempty"`
	// Send goes to every client as it is.
	Send json.RawMessage `json:"send,omitempty"`
	Exit int             `json:"exit,omitempty"`
}

// Fake is a running fake Soloist.
type Fake struct {
	data, name string
	recorded   map[string][]map[string]any
	control    http.Handler
	changed    func(State)
	exit       chan int

	mu      sync.Mutex
	clients map[*websocket.Conn]bool
	signed  bool
	account string
	state   map[string]any // the last playback_state
}

// Run is the program: it returns the exit code.
func Run(args []string, cfg Config) int {
	if slices.Equal(args, []string{"--version"}) {
		fmt.Printf("soloist 2.1.1.16 build %d (%s) (gf827bc67b2) (linux/x86_64)\n", cfg.Built.Unix(), cfg.Built.Format("20060102"))
		return 0
	}
	fl := flag.NewFlagSet("soloist", flag.ExitOnError)
	data := fl.String("data-dir", "", "")
	if len(args) > 0 && args[0] == "setup-api-key" {
		_ = fl.Parse(args[1:])
		return setupKey(*data)
	}
	name := fl.String("device-name", "", "")
	cache := fl.String("cache-dir", "", "")
	ws := fl.String("ws", "", "")
	passthrough := fl.Bool("volume-passthrough", false, "")
	volume := fl.Int("initial-volume", 40, "")
	fl.Int("cache-size", 0, "")
	fl.String("audio-device", "", "")
	fl.String("volume-normalization", "", "")
	fl.String("integrator-name", "", "")
	_ = fl.Parse(args)
	if cfg.Before != nil {
		if code := cfg.Before(*data); code >= 0 {
			return code
		}
	}
	if _, err := os.Stat(KeyFile(*data)); err != nil {
		fmt.Println("Error: API key setup is incomplete. Run soloist setup-api-key with the same --data-dir, or supply --api-key.")
		return 1
	}
	lock, err := os.OpenFile(filepath.Join(*data, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		fmt.Printf("Error: another session is running for data directory %q.\n", *data)
		return 1
	}
	defer lock.Close()
	if os.MkdirAll(*cache, 0o700) != nil || !*passthrough {
		return 1
	}
	account, err := os.ReadFile(filepath.Join(*data, "session"))
	s := &Fake{
		data: *data, name: *name, exit: make(chan int, 1), clients: map[*websocket.Conn]bool{},
		signed: err == nil, account: string(account), recorded: recordedAnswers(cfg.Recording), changed: cfg.Changed,
	}
	s.state = PlaybackState("idle", EmptyItem, *volume, false)
	if cfg.Control != nil {
		s.control = cfg.Control(s)
	}
	ln, err := net.Listen("tcp", *ws)
	if err != nil {
		return 1
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	files := map[string]string{"soloist.pid": strconv.Itoa(os.Getpid()), "ws.addr": host, "ws.port": port}
	for f, content := range files {
		_ = os.WriteFile(filepath.Join(*data, f), []byte(content), 0o600)
	}
	go func() { _ = (&http.Server{Handler: s, ReadHeaderTimeout: time.Second}).Serve(ln) }()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	select {
	case code := <-s.exit:
		return code
	case <-ctx.Done():
	}
	for f := range files {
		_ = os.Remove(filepath.Join(*data, f))
	}
	return 0
}

// KeyFile is where Soloist keeps the key of a data directory.
func KeyFile(data string) string { return filepath.Join(data, "credentials", "api_key") }

func setupKey(data string) int {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	key := strings.TrimSpace(line)
	if key == "" {
		fmt.Println("Error: cannot read API key. Supply one nonempty line without spaces (at most 4096 characters).")
		return 1
	}
	// The mode is what the umask leaves, as with the real one.
	if os.MkdirAll(filepath.Dir(KeyFile(data)), 0o777) != nil || // #nosec G301 -- as Soloist does.
		os.WriteFile(KeyFile(data), []byte(base64.StdEncoding.EncodeToString([]byte(key))), 0o666) != nil { // #nosec G306 -- as Soloist does.
		return 1
	}
	fmt.Println("API key saved.")
	return 0
}

// recordedAnswers are the real Soloist's answers before a sign-in, by message.
func recordedAnswers(path string) map[string][]map[string]any {
	var file struct {
		Relied struct {
			Talk []struct {
				Send    string
				Receive []map[string]any
			} `json:"websocketBeforeSignInVolumePassthrough"`
		}
	}
	b, err := os.ReadFile(path) // #nosec G304 -- the recording beside the program.
	if err != nil || json.Unmarshal(b, &file) != nil || len(file.Relied.Talk) == 0 {
		panic("no recording")
	}
	answers := map[string][]map[string]any{}
	for _, x := range file.Relied.Talk {
		answers[x.Send] = x.Receive
	}
	return answers
}

func (s *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.control != nil && strings.HasPrefix(r.URL.Path, ControlPath) {
		s.control.ServeHTTP(w, r)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	s.mu.Lock()
	s.clients[c] = true
	s.greet(c)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
	}()
	for {
		_, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		s.mu.Lock()
		s.receive(c, msg)
		s.tell()
		s.mu.Unlock()
	}
}

// Do carries out orders, with nothing in between.
func (s *Fake) Do(orders ...Order) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range orders {
		s.do(o)
	}
	s.tell()
	return s.now()
}

// State returns the current state.
func (s *Fake) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now()
}

func (s *Fake) now() State {
	st := State{Name: s.name, Account: s.account, SignedIn: s.signed}
	st.Active, _ = s.state["is_active"].(bool)
	st.Status, _ = s.state["status"].(string)
	switch v := s.state["volume"].(type) {
	case int:
		st.Volume = v
	case float64:
		st.Volume = int(v)
	}
	st.Title = titleOf(s.state["item"])
	return st
}

func (s *Fake) tell() {
	if s.changed != nil {
		s.changed(s.now())
	}
}

func say(c *websocket.Conn, v any) { _ = wsjson.Write(context.Background(), c, v) }

func (s *Fake) all(v any) {
	for c := range s.clients {
		say(c, v)
	}
}

func (s *Fake) authState() map[string]any {
	return map[string]any{"type": "auth_state", "logged_in": s.signed, "is_active": false, "device_name": s.name}
}

func (s *Fake) greet(c *websocket.Conn) {
	say(c, s.authState())
	if s.signed {
		say(c, s.state)
	}
}

func (s *Fake) do(order Order) {
	switch {
	case order.SignIn != nil:
		s.signed, s.account = *order.SignIn, order.Account
		if s.signed {
			_ = os.WriteFile(filepath.Join(s.data, "session"), []byte(s.account), 0o600)
		} else {
			_ = os.Remove(filepath.Join(s.data, "session"))
		}
		s.all(s.authState())
	case order.Send != nil:
		// What get_state says next.
		var event map[string]any
		_ = json.Unmarshal(order.Send, &event)
		for _, k := range []string{"status", "item", "volume", "is_active", "available_actions"} {
			if v, ok := event[k]; ok {
				s.state[k] = v
			}
		}
		s.all(order.Send)
	default:
		s.exit <- order.Exit
	}
}

// serviceCommand is a message of the service.
type serviceCommand struct {
	Command string `json:"command"`
	Volume  *int   `json:"volume"`
}

func (s *Fake) receive(c *websocket.Conn, msg []byte) {
	var order Order
	if json.Unmarshal(msg, &order) == nil && order.Type == "fake" {
		s.do(order)
		return
	}
	var cmd serviceCommand
	_ = json.Unmarshal(msg, &cmd)
	if s.signed {
		s.signedIn(c, cmd)
		return
	}
	answers, ok := s.recorded[string(msg)]
	if !ok && cmd.Command == "set_volume" && cmd.Volume != nil && *cmd.Volume >= 0 && *cmd.Volume <= 100 {
		// One level was recorded.
		answers, ok = s.recorded[`{"type":"command","command":"set_volume","volume":30}`]
	}
	if !ok {
		panic("no recorded answer to " + string(msg))
	}
	for _, a := range answers {
		if a["device_name"] != nil {
			a["device_name"] = s.name
		}
		if a["volume"] != nil {
			a["volume"] = *cmd.Volume
		}
		say(c, a)
	}
}
