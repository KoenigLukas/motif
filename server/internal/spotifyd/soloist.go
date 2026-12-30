package spotifyd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

const (
	// soloistTimeout bounds the connection to Soloist's WebSocket with its
	// first message, and the answer to a command.
	soloistTimeout = 5 * time.Second
	// soloistPatience is how long a running Soloist may be without a WebSocket
	// before its group restarts. Soloist starts without one when it cannot
	// listen.
	soloistPatience = 30 * time.Second
	// soloistRetry is the wait between two tries to connect.
	soloistRetry = 100 * time.Millisecond
	// maxSoloistMessage bounds a message; a queue of 20 songs is a long one.
	maxSoloistMessage = 4 << 20
)

// soloistEvent is every message of Soloist's WebSocket that the service reads.
// A field another version adds or leaves out changes nothing, except that
// without AvailableActions no control is offered.
type soloistEvent struct {
	Type     string   `json:"type"`
	LoggedIn bool     `json:"logged_in"`
	IsActive *bool    `json:"is_active"`
	Status   string   `json:"status"`
	Volume   *float64 `json:"volume"`
	Item     *entity  `json:"item"`
	Command  string   `json:"command"`
	Message  string   `json:"message"`
	// AvailableActions is only in playback_state; its keys are the actions.
	AvailableActions map[string]json.RawMessage `json:"available_actions"`
}

// entity is Soloist's envelope for a song and what belongs to it.
type entity struct {
	URI         string `json:"uri"`
	EntityType  string `json:"entity_type"`
	Decorations struct {
		Identity struct {
			Name string `json:"name"`
		} `json:"identity"`
		VisualIdentity struct {
			Cover []coverSource `json:"cover"`
		} `json:"visual_identity"`
		Parent   related   `json:"parent"`
		Creators []related `json:"creators"`
	} `json:"decorations"`
}

type related struct {
	Entity struct {
		Decorations struct {
			Identity struct {
				Name string `json:"name"`
			} `json:"identity"`
		} `json:"decorations"`
	} `json:"entity"`
}

func (r related) name() string { return library.TagText(r.Entity.Decorations.Identity.Name) }

type coverSource struct {
	URL  string `json:"url"`
	Size string `json:"size"`
}

// itemURI is a URI of an item that has a page at Spotify.
var itemURI = regexp.MustCompile(`^spotify:(track|episode|chapter):([0-9A-Za-z]{22})$`)

func (e *entity) uri() string {
	if e == nil {
		return ""
	}
	return e.URI
}

// track is what motif shows of the item and the address of its cover. It is
// nil without a title. The link comes from the item's URI only, so an
// advertisement has none.
func (e *entity) track() (*spotify.Track, string) {
	if e == nil {
		return nil, ""
	}
	d := e.Decorations
	t := spotify.Track{Title: library.TagText(d.Identity.Name)}
	if t.Title == "" {
		return nil, ""
	}
	var artists []string
	for _, c := range d.Creators {
		if n := c.name(); n != "" {
			artists = append(artists, n)
		}
	}
	t.Artist, t.Album = library.TagText(strings.Join(artists, ", ")), d.Parent.name()
	if t.Artist == "" && e.EntityType != "track" {
		t.Artist, t.Album = t.Album, "" // the show of an episode
	}
	if m := itemURI.FindStringSubmatch(e.URI); m != nil && e.EntityType != "ad" {
		t.URL = "https://open.spotify.com/" + m[1] + "/" + m[2]
	}
	return &t, bestCover(d.VisualIdentity.Cover)
}

// bestCover is the address of the picture to show, empty without one.
func bestCover(covers []coverSource) string {
	for _, size := range []string{"large", "default", "xlarge", "small"} {
		for _, c := range covers {
			if c.Size == size && c.URL != "" {
				return c.URL
			}
		}
	}
	for _, c := range covers {
		if c.URL != "" {
			return c.URL
		}
	}
	return ""
}

// soloistConn is a connection to a running Soloist.
type soloistConn struct {
	ws *websocket.Conn
	// turn holds a token while a command waits for its answer: an error does
	// not say which command it belongs to.
	turn    chan struct{}
	answers chan soloistEvent
	closed  chan struct{}
}

type soloistCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Volume  *int   `json:"volume,omitempty"`
}

func (c *soloistConn) write(ctx context.Context, command string, volume *int) error {
	b, err := json.Marshal(soloistCommand{Type: "command", Command: command, Volume: volume})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, soloistTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, b)
}

var errNotConnected = errors.New("soloist is not connected")

// command sends a command and waits until Soloist has taken or refused it.
func (c *soloistConn) command(cmd spotify.Command) error {
	timeout := time.NewTimer(soloistTimeout)
	defer timeout.Stop()
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-timeout.C:
		return errors.New("soloist is busy with another command")
	}
	select {
	case <-c.answers: // to nobody's question, get_state's for example
	default:
	}
	if err := c.write(context.Background(), string(cmd.Name), cmd.Volume); err != nil {
		return fmt.Errorf("send %s to soloist: %w", cmd.Name, err)
	}
	for {
		select {
		case a := <-c.answers:
			switch {
			case a.Type == "error":
				return fmt.Errorf("soloist refused %s: %q", cmd.Name, library.TagText(a.Message))
			case a.Command == string(cmd.Name):
				return nil
			}
		case <-c.closed:
			return errNotConnected
		case <-timeout.C:
			// Its answer could be taken for the next command's.
			_ = c.ws.CloseNow()
			return fmt.Errorf("soloist did not answer %s", cmd.Name)
		}
	}
}

// follow keeps the connection to the group's Soloist until ctx ends, and takes
// over what it reports. It gives up when Soloist stays away.
func (r *receiver) follow(ctx context.Context) error {
	last := r.s.clk.Now()
	for {
		connected, err := r.connect(ctx)
		if connected {
			last = r.s.clk.Now()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if r.s.clk.Now().Sub(last) >= soloistPatience {
			return fmt.Errorf("soloist has no WebSocket: %w", err)
		}
		if err := r.s.clk.Sleep(ctx, soloistRetry); err != nil {
			return err
		}
	}
}

// connect opens the connection and reads it until it ends. connected tells
// whether a message came.
func (r *receiver) connect(ctx context.Context) (connected bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Soloist removes the file at its end, and the service before each start.
	b, err := os.ReadFile(filepath.Join(r.dataDir(), "ws.port"))
	if err != nil {
		return false, err
	}
	port, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 16)
	if err != nil {
		return false, errors.New("ws.port holds no port")
	}
	first := time.AfterFunc(soloistTimeout, cancel)
	defer first.Stop()
	ws, _, err := websocket.Dial(ctx, "ws://"+net.JoinHostPort("127.0.0.1", strconv.FormatUint(port, 10)), nil)
	if err != nil {
		return false, err
	}
	ws.SetReadLimit(maxSoloistMessage)
	c := &soloistConn{ws: ws, turn: make(chan struct{}, 1), answers: make(chan soloistEvent, 1), closed: make(chan struct{})}
	defer func() {
		r.s.update(func() { r.conn = nil })
		close(c.closed)
		_ = ws.CloseNow()
	}()
	for {
		_, msg, err := ws.Read(ctx)
		if err != nil {
			return connected, err
		}
		first.Stop()
		connected = true
		r.handle(ctx, c, msg)
	}
}

// handle takes over one message. What it does not know it leaves alone: a
// later Soloist may say more.
func (r *receiver) handle(ctx context.Context, c *soloistConn, msg []byte) {
	var e soloistEvent
	var wrongType *json.UnmarshalTypeError
	// A field of another type is left out; the others count.
	if err := json.Unmarshal(msg, &e); err != nil && !errors.As(err, &wrongType) {
		r.log.Debug("soloist sent no JSON object")
		return
	}
	switch e.Type {
	case "auth_state":
		r.s.update(func() {
			r.conn = c
			r.live.Running, r.live.LoggedIn = true, e.LoggedIn
			r.setActive(e.IsActive)
			if !e.LoggedIn {
				r.live.Active, r.live.Status = false, spotify.StatusIdle
				r.live.Controls = spotify.Controls{}
				r.setTrack(ctx, nil)
			}
		})
		if e.LoggedIn {
			r.askState(ctx, c) // after a sign-in only changes are announced
		}
	case "queue_changed", "context_changed", "options_changed":
		r.askState(ctx, c) // the actions may be others, which nothing announces
	case "playback_state":
		r.s.update(func() {
			r.setStatus(e.Status)
			r.setVolume(e.Volume)
			r.setActive(e.IsActive)
			r.setControls(e.AvailableActions)
			r.setTrack(ctx, e.Item)
		})
	case "track_changed":
		r.s.update(func() { r.setTrack(ctx, e.Item) })
	case "playback_changed":
		r.s.update(func() { r.setStatus(e.Status) })
	case "volume_changed":
		r.s.update(func() { r.setVolume(e.Volume) })
	case "device_changed":
		r.s.update(func() { r.setActive(e.IsActive) })
	case "command_result", "error":
		select {
		case c.answers <- e:
		default: // nobody waits
		}
	}
}

// askState asks for a playback_state, which arrives like any other.
func (r *receiver) askState(ctx context.Context, c *soloistConn) {
	if err := c.write(ctx, "get_state", nil); err != nil {
		r.log.Debug("soloist not asked for its state", "error", err)
	}
}

func (r *receiver) setActive(active *bool) {
	if active != nil {
		r.live.Active = *active
	}
}

// setControls takes pause and play as one: only the one of the present status is
// named, and a changed status can arrive before the actions that go with it.
func (r *receiver) setControls(actions map[string]json.RawMessage) {
	has := func(action string) bool {
		v, ok := actions[action]
		return ok && string(v) != "false" && string(v) != "null"
	}
	r.live.Controls = spotify.Controls{Toggle: has("pause") || has("play"), Next: has("skip_next"), Previous: has("skip_prev")}
}

func (r *receiver) setStatus(status string) {
	switch s := spotify.Status(status); s {
	case spotify.StatusIdle, spotify.StatusBuffering, spotify.StatusPlaying, spotify.StatusPaused:
		r.live.Status = s
	}
}

func (r *receiver) setVolume(volume *float64) {
	if volume != nil && *volume >= 0 && *volume <= 100 {
		v := int(math.Round(*volume))
		r.live.Volume, r.volume = &v, &v
	}
}
