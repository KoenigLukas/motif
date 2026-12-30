// Package spotify is the protocol between the server and the Spotify service
// (ADR 0168): HTTP with JSON over a Unix socket that only these two share. It
// holds the wire types with their checks, the server's Client and Watcher, and
// the service's Handler. The package spotifytest has a fake service for tests.
//
// The server sends the set of receivers it wants, with those whose sign-ins stay
// although they do not run now, and the service reports what they do. Either side may restart at any time: every report is complete, and
// the Watcher sends the wanted set again after each reconnect.
package spotify

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// SocketName is the service's socket in the folder the two programs share.
const SocketName = "service.sock"

// PCMName is the pipe in the same folder that carries the sound of a
// receiver: signed 16-bit little-endian stereo at 48 kHz.
func PCMName(receiver uuid.UUID) string { return receiver.String() + ".pcm" }

// Limits of the protocol, checked by the side that receives.
const (
	// MaxReceivers is the most receivers one request or snapshot may name.
	MaxReceivers = 256
	// MaxKept is the most receivers one request may name as kept.
	MaxKept = 4096
	// MaxCoverBytes is the largest cover.
	MaxCoverBytes = 512 << 10
	// maxSnapshotBytes bounds one line of the event stream. MaxReceivers
	// tracks with every character escaped stay below it.
	maxSnapshotBytes = 2 << 20
	// maxReceiversBytes and maxSmallBytes bound the request bodies.
	maxReceiversBytes = 1 << 20
	maxSmallBytes     = 32 << 10 // a key of 4096 characters, each written as \u00xx
)

// The errors of the protocol. Everything Client returns is one of them or the
// end of the caller's context.
var (
	// ErrUnavailable: the service does not answer (503 spotify_unavailable).
	ErrUnavailable = errors.New("the Spotify service does not answer")
	// ErrNotFound: the service has no such receiver or cover (404).
	ErrNotFound = errors.New("not known to the Spotify service")
	// ErrInvalid: the request breaks the protocol (400, 413).
	ErrInvalid = errors.New("invalid request to the Spotify service")
	// ErrFailed: the service answered, but could not do it or answered with
	// something the protocol does not allow.
	ErrFailed = errors.New("the Spotify service failed")
)

// Key is the owner's Spotify key. It prints, logs and marshals as a
// placeholder; string(k) is the key itself.
type Key string

const hiddenKey = "[key]"

// Format implements fmt.Formatter for every verb.
func (Key) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(hiddenKey)) }

// LogValue implements slog.LogValuer.
func (Key) LogValue() slog.Value { return slog.StringValue(hiddenKey) }

// MarshalText implements encoding.TextMarshaler, for a Key inside a value that
// is logged as JSON. The request carries the key as a plain string.
func (Key) MarshalText() ([]byte, error) { return []byte(hiddenKey), nil }

func (k Key) check() error {
	if len(k) > appapi.RuleSpotifyKeyRequestKeyMaxLength || !appapi.RuleSpotifyKeyRequestKey.MatchString(string(k)) {
		return fmt.Errorf("%w: malformed key", ErrInvalid)
	}
	return nil
}

type keyRequest struct {
	Key string `json:"key"`
}

// WantedReceiver is a receiver that should run, under the name Spotify apps
// show.
type WantedReceiver struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type receiversRequest struct {
	Receivers []WantedReceiver `json:"receivers"`
	// Keep are the receivers that do not run and keep their sign-in. Every other
	// one loses it.
	Keep []uuid.UUID `json:"keep"`
}

// check returns a copy with cleaned names, whose lists are never nil.
func (r receiversRequest) check() (receiversRequest, error) {
	set, err := checkWanted(r.Receivers)
	if err != nil {
		return receiversRequest{}, err
	}
	if len(r.Keep) > MaxKept || slices.Contains(r.Keep, uuid.Nil) {
		return receiversRequest{}, fmt.Errorf("%w: %d kept receivers, at most %d, or one without an ID", ErrInvalid, len(r.Keep), MaxKept)
	}
	return receiversRequest{Receivers: set, Keep: append([]uuid.UUID{}, r.Keep...)}, nil
}

// checkWanted returns a copy of the set with cleaned names, never nil.
func checkWanted(set []WantedReceiver) ([]WantedReceiver, error) {
	if len(set) > MaxReceivers {
		return nil, fmt.Errorf("%w: %d receivers, at most %d", ErrInvalid, len(set), MaxReceivers)
	}
	out := make([]WantedReceiver, 0, len(set))
	seen := make(map[uuid.UUID]bool, len(set))
	for _, r := range set {
		r.Name = library.TagText(r.Name)
		if r.ID == uuid.Nil || seen[r.ID] || r.Name == "" {
			return nil, fmt.Errorf("%w: receiver %s has no name, no ID or is there twice", ErrInvalid, r.ID)
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out, nil
}

// CommandName is what a receiver should do.
type CommandName string

// The commands.
const (
	CommandPause CommandName = "pause"
	CommandPlay  CommandName = "play"
	CommandNext  CommandName = "skip_next"
	// CommandPrevious starts the song again or goes to the one before; Spotify
	// decides which.
	CommandPrevious CommandName = "skip_prev"
	// CommandDeactivate takes the receiver out of the listener's Spotify app.
	CommandDeactivate CommandName = "deactivate"
	CommandSetVolume  CommandName = "set_volume"
)

// Command is one command to a receiver.
type Command struct {
	Name CommandName `json:"command"`
	// Volume is 0 to 100, for CommandSetVolume only.
	Volume *int `json:"volume,omitempty"`
}

// VolumeCommand sets the volume of a receiver, 0 to 100.
func VolumeCommand(volume int) Command {
	return Command{Name: CommandSetVolume, Volume: &volume}
}

func (c Command) check() error {
	switch c.Name {
	case CommandPause, CommandPlay, CommandNext, CommandPrevious, CommandDeactivate:
		if c.Volume != nil {
			return fmt.Errorf("%w: a volume with another command", ErrInvalid)
		}
	case CommandSetVolume:
		if c.Volume == nil || !validVolume(*c.Volume) {
			return fmt.Errorf("%w: set_volume needs a volume from 0 to 100", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown command", ErrInvalid)
	}
	return nil
}

func validVolume(v int) bool { return v >= 0 && v <= 100 }

// SoloistState is the state of Spotify's receiver software.
type SoloistState string

// The states, as SpotifySettings.receiver.state describes them.
const (
	SoloistNone        SoloistState = "none"
	SoloistDownloading SoloistState = "downloading"
	SoloistReady       SoloistState = "ready"
	SoloistError       SoloistState = "error"
	SoloistExpired     SoloistState = "expired"
)

var soloistStates = []SoloistState{SoloistNone, SoloistDownloading, SoloistReady, SoloistError, SoloistExpired}

// Status is what a receiver plays.
type Status string

// The statuses.
const (
	StatusIdle      Status = "idle"
	StatusBuffering Status = "buffering"
	StatusPlaying   Status = "playing"
	StatusPaused    Status = "paused"
)

var statuses = []Status{StatusIdle, StatusBuffering, StatusPlaying, StatusPaused}

// Snapshot is the whole state of the service. Treat one that you were given
// as read-only: it is shared.
type Snapshot struct {
	Soloist   Soloist    `json:"soloist"`
	Receivers []Receiver `json:"receivers"`
}

// Receiver returns the receiver with this ID, or false.
func (s Snapshot) Receiver(id uuid.UUID) (Receiver, bool) {
	i := slices.IndexFunc(s.Receivers, func(r Receiver) bool { return r.ID == id })
	if i < 0 {
		return Receiver{}, false
	}
	return s.Receivers[i], true
}

// Soloist is Spotify's receiver software, which the service downloads.
type Soloist struct {
	KeySet bool         `json:"keySet"`
	State  SoloistState `json:"state"`
	// Version is empty and ExpiresAt zero while no build is installed.
	Version   string    `json:"version,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

// Receiver is what one receiver does.
type Receiver struct {
	ID uuid.UUID `json:"id"`
	// Running: its processes run, so Spotify apps can find it.
	Running bool `json:"running"`
	// LoggedIn: it holds a listener's sign-in.
	LoggedIn bool `json:"loggedIn"`
	// Active: a Spotify app has chosen it.
	Active bool   `json:"active"`
	Status Status `json:"status"`
	// Volume is 0 to 100, nil while Spotify names none.
	Volume *int `json:"volume,omitempty"`
	// Track is nil while Spotify names nothing.
	Track *Track `json:"track,omitempty"`
	// Controls is what the receiver takes now.
	Controls Controls `json:"controls,omitzero"`
}

// Controls are the commands that Spotify allows in the present state; the zero
// value is none.
type Controls struct {
	// Toggle: pause and play.
	Toggle   bool `json:"toggle,omitempty"`
	Next     bool `json:"next,omitempty"`
	Previous bool `json:"previous,omitempty"`
}

// Track is the song, episode or chapter a receiver plays. Only the title is
// always there; the other fields are empty when Spotify gives none.
type Track struct {
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	// URL is the item's page at Spotify.
	URL string `json:"url,omitempty"`
	// CoverID is a new random ID for every new cover, uuid.Nil without one.
	CoverID uuid.UUID `json:"coverId,omitzero"`
}

// parseSnapshot reads one line of the event stream. A state, volume, ID or
// size outside the protocol refuses the whole line. What Spotify names is
// cleaned instead: a track without a title and a link that is not a Spotify
// page are left out. The errors never quote the line.
func parseSnapshot(line []byte) (Snapshot, error) {
	bad := func(what string) (Snapshot, error) {
		return Snapshot{}, fmt.Errorf("%w: snapshot with %s", ErrFailed, what)
	}
	var s Snapshot
	if json.Unmarshal(line, &s) != nil {
		return bad("malformed JSON")
	}
	if !slices.Contains(soloistStates, s.Soloist.State) {
		return bad("an unknown receiver software state")
	}
	s.Soloist.Version = library.TagText(s.Soloist.Version)
	if len(s.Soloist.Version) > appapi.RuleSpotifySettingsReceiverVersionMaxLength {
		return bad("a too long version")
	}
	if len(s.Receivers) > MaxReceivers {
		return bad("too many receivers")
	}
	seen := make(map[uuid.UUID]bool, len(s.Receivers))
	for i := range s.Receivers {
		r := &s.Receivers[i]
		switch {
		case r.ID == uuid.Nil || seen[r.ID]:
			return bad("a receiver without an ID or there twice")
		case !slices.Contains(statuses, r.Status):
			return bad("an unknown status")
		case r.Volume != nil && !validVolume(*r.Volume):
			return bad("a volume outside 0 to 100")
		}
		seen[r.ID] = true
		r.Track = r.Track.clean()
	}
	return s, nil
}

// clean returns the track with cleaned text, or nil without a title.
func (t *Track) clean() *Track {
	if t == nil {
		return nil
	}
	c := Track{
		Title:   library.TagText(t.Title),
		Artist:  library.TagText(t.Artist),
		Album:   library.TagText(t.Album),
		CoverID: t.CoverID,
	}
	if c.Title == "" {
		return nil
	}
	if appapi.RuleSpotifyTrackUrl.MatchString(t.URL) {
		c.URL = t.URL
	}
	return &c
}

// Cover is the picture of a track.
type Cover struct {
	// MediaType is library.MediaJPEG or library.MediaPNG.
	MediaType string
	Data      []byte
}

// NewCover checks a picture: at most MaxCoverBytes, and JPEG or PNG by its
// first bytes.
func NewCover(data []byte) (Cover, error) {
	if len(data) > MaxCoverBytes {
		return Cover{}, fmt.Errorf("%w: cover above %d bytes", ErrFailed, MaxCoverBytes)
	}
	mediaType := library.ImageType(data)
	if mediaType == "" {
		return Cover{}, fmt.Errorf("%w: cover is neither JPEG nor PNG", ErrFailed)
	}
	return Cover{MediaType: mediaType, Data: data}, nil
}
