// Package bluetooth drives the capture node's Bluetooth controller for one
// Bluetooth session (ADR 0077): it unblocks and powers the controller, is
// the BlueZ pairing agent (DisplayYesNo, numeric comparison only), opens and
// closes the pairing window, watches the phone's A2DP transport, pages the
// bonded phone during the grace and opens the decoded PCM through BlueALSA's
// D-Bus API. It talks to bluetoothd and bluealsa over the system bus in pure
// Go (godbus), so the static, cgo-free agent needs neither libbluetooth nor
// libasound.
//
// Everything the package relies on, the method signatures, error names,
// property names and types, the transport states and the PCM format, was
// recorded by the contact test on the lab Pi (testdata/contact, ADR 0074);
// the fakes of the tests replay those recordings. The package knows nothing
// of sessions, HTTP or the contracts: the session manager drives it and
// turns its events into session events.
package bluetooth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// D-Bus names the package uses; all were seen in the contact test.
const (
	bluezName   = "org.bluez"
	alsaName    = "org.bluealsa"
	busName     = "org.freedesktop.DBus"
	busPath     = dbus.ObjectPath("/org/freedesktop/DBus")
	bluezRoot   = dbus.ObjectPath("/")
	alsaRoot    = dbus.ObjectPath("/org/bluealsa")
	managerPath = dbus.ObjectPath("/org/bluez")

	adapterIface   = "org.bluez.Adapter1"
	deviceIface    = "org.bluez.Device1"
	transportIface = "org.bluez.MediaTransport1"
	agentMgrIface  = "org.bluez.AgentManager1"
	agentIface     = "org.bluez.Agent1"
	pcmIface       = "org.bluealsa.PCM1"
	propsIface     = "org.freedesktop.DBus.Properties"
	objMgrIface    = "org.freedesktop.DBus.ObjectManager"

	sigPropsChanged = propsIface + ".PropertiesChanged"
	sigIfacesAdded  = objMgrIface + ".InterfacesAdded"
	sigIfacesRemove = objMgrIface + ".InterfacesRemoved"
	sigNameOwner    = busName + ".NameOwnerChanged"

	// capability is the agent's IO capability: the node shows a code and
	// the starter answers yes or no (numeric comparison, FR-AUDIO-002).
	capability = "DisplayYesNo"
	// a2dpSink is the UUID of the transport of a phone playing to the node
	// (transport.json "uuid").
	a2dpSink = "0000110b-0000-1000-8000-00805f9b34fb"

	errRejected     = "org.bluez.Error.Rejected"
	errInProgress   = "org.bluez.Error.InProgress"
	errDoesNotExist = "org.bluez.Error.DoesNotExist"
)

// Defaults of Options.
const (
	DefaultAdapter   = dbus.ObjectPath("/org/bluez/hci0")
	DefaultAgentPath = dbus.ObjectPath("/motif/bluetooth/agent")
)

// Timing holds the package's bounds. A zero field takes its default.
type Timing struct {
	// CallTimeout bounds one ordinary D-Bus call (default 10 s; the slowest
	// recorded, RemoveDevice, took 2.2 s).
	CallTimeout time.Duration
	// PowerRetry is how long Powered=true is retried after the unblock
	// (default 5 s; BlueZ answered Busy for about 200 ms on the lab Pi).
	PowerRetry time.Duration
	// PowerPause is the pause between two power attempts (default 100 ms).
	PowerPause time.Duration
	// PropertyWait bounds the wait for a property change that confirms a
	// Set, for Powered and Alias (default 5 s).
	PropertyWait time.Duration
	// AttemptLimit is how long a pairing attempt waits for the starter's
	// answer (default 30 s, ADR 0077 point 2).
	AttemptLimit time.Duration
	// PairBound is how long an accepted attempt may take until the device
	// is paired before it counts as failed (default 60 s).
	PairBound time.Duration
	// ConnectBound bounds one connect of the phone's audio while paging (default 25 s;
	// a recorded failing attempt took 20.9 s).
	ConnectBound time.Duration
	// PagePause is the pause between two paging attempts (default 2 s).
	PagePause time.Duration
	// CallPause is the pause between two calls to remembered phones, in
	// which a new phone reaches the node undisturbed (default 5 s).
	CallPause time.Duration
	// CommandPending is how long a command the phone has not reported
	// counts as under way (default 10 s).
	CommandPending time.Duration
	// CoverWait is how long a song may stay without a cover handle, with
	// the cover connection open, until the phone's controls are reconnected
	// (default 2 s, ADR 0125 point 2).
	CoverWait time.Duration
	// CoverReturn bounds how long the reported song and state stay while
	// the player is gone for that (default 3 s).
	CoverReturn time.Duration
	// CoverSettle is how long a returned player has to report its members,
	// and the pause between two connects of the controls (default 500 ms;
	// the iPhone took 250 ms).
	CoverSettle time.Duration
	// CoverRetry is the first slow pause between two connects of the
	// controls once the quick ones failed; the next are three and then
	// twelve times it (default 5 s).
	CoverRetry time.Duration
}

func (t Timing) withDefaults() Timing {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&t.CallTimeout, 10*time.Second)
	def(&t.PowerRetry, 5*time.Second)
	def(&t.PowerPause, 100*time.Millisecond)
	def(&t.PropertyWait, 5*time.Second)
	def(&t.AttemptLimit, 30*time.Second)
	def(&t.PairBound, 60*time.Second)
	def(&t.ConnectBound, 25*time.Second)
	def(&t.PagePause, 2*time.Second)
	def(&t.CallPause, 5*time.Second)
	def(&t.CommandPending, 10*time.Second)
	def(&t.CoverWait, 2*time.Second)
	def(&t.CoverReturn, 3*time.Second)
	def(&t.CoverSettle, 500*time.Millisecond)
	def(&t.CoverRetry, 5*time.Second)
	return t
}

// Config is what one session needs from the controller.
type Config struct {
	// DeviceName is the name phones see (the adapter's Alias).
	DeviceName string
	// Phones are the remembered phones (FR-AUDIO-024). Nil: no bond is kept
	// and no phone is named, whatever the store holds.
	Phones *Phones
}

// AttemptID identifies a pairing attempt. It is a random (version 4) UUID,
// the same 16 bytes as the contracts' Id.
type AttemptID [16]byte

func newAttemptID() AttemptID {
	var id AttemptID
	_, _ = rand.Read(id[:]) // crypto/rand.Read does not fail (Go 1.24)
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

// String is the canonical UUID text.
func (id AttemptID) String() string {
	var b [36]byte
	hex.Encode(b[0:8], id[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], id[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], id[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], id[8:10])
	b[23] = '-'
	hex.Encode(b[24:], id[10:])
	return string(b[:])
}

// Attempt is one pairing request of a phone: the six-digit comparison code
// the starter compares with the phone's.
type Attempt struct {
	ID   AttemptID
	Code string // six digits, zero-padded
	// Device is the BlueZ object of the phone; it holds the phone's
	// address, so it is not for logs or reports.
	Device     dbus.ObjectPath
	DetectedAt time.Time // with the monotonic reading
}

// Outcome is how an attempt ended, the values of the Client API's
// pairingOutcome.outcome.
type Outcome string

// The outcomes of an attempt.
const (
	// OutcomePaired: the starter accepted, the phone confirmed too and the
	// bond exists.
	OutcomePaired Outcome = "paired"
	// OutcomeFailed: the starter declined, or the bond did not follow an
	// accept (the phone declined or gave up, the device went away, or
	// PairBound passed).
	OutcomeFailed Outcome = "failed"
	// OutcomeExpired: nobody answered within AttemptLimit, a newer attempt
	// replaced it, a remembered phone connected first, or BlueZ cancelled
	// the request.
	OutcomeExpired Outcome = "expired"
)

// EventKind says what an Event reports.
type EventKind int

// The kinds of events.
const (
	// PairingRequested: a phone asks to pair; Event.Attempt holds the code.
	PairingRequested EventKind = iota + 1
	// PairingEnded: an attempt is over; Event.Attempt.ID and Event.Outcome.
	PairingEnded
	// SourceConnected: the A2DP transport of the session's phone appeared.
	// Audio need not flow yet (ADR 0077 point 3).
	SourceConnected
	// SourceActive: the transport went active (audio flows).
	SourceActive
	// SourceIdle: the transport went idle, a paused phone; no grace and no
	// fault (FR-AUDIO-016).
	SourceIdle
	// SourceDisconnected: the phone's link or transport went away; the
	// grace starts at Event.At (FR-AUDIO-016).
	SourceDisconnected
	// ControllerLost: bluetoothd restarted or left the bus during the
	// session. The new daemon has neither the session's agent nor its
	// settings, so the session's source is gone for good; the controller
	// is not brought up again. Stop still brings it to rest. A
	// SourceDisconnected for a connected source and the end of any open
	// attempt (failed) come before it.
	ControllerLost
	// TrackChanged: the connected phone names another song, or none any
	// more, or only gives its cover another handle (Track.SameSong);
	// Event.Track. It comes after SourceConnected only.
	TrackChanged
	// PlaybackChanged: the connected phone plays or pauses, or takes other
	// commands than before; Event.Playback is the whole state. It comes
	// after SourceConnected, once with the current state and then on each
	// change; of several still waiting only the latest is delivered.
	PlaybackChanged
)

func (k EventKind) String() string {
	switch k {
	case PairingRequested:
		return "pairing_requested"
	case PairingEnded:
		return "pairing_ended"
	case SourceConnected:
		return "source_connected"
	case SourceActive:
		return "source_active"
	case SourceIdle:
		return "source_idle"
	case SourceDisconnected:
		return "source_disconnected"
	case ControllerLost:
		return "controller_lost"
	case TrackChanged:
		return "track_changed"
	case PlaybackChanged:
		return "playback_changed"
	}
	return fmt.Sprintf("event(%d)", int(k))
}

// Event is something the controller detected, at At (monotonic).
type Event struct {
	Kind    EventKind
	Attempt Attempt // PairingRequested: all fields; PairingEnded: ID and Device
	Outcome Outcome // PairingEnded only
	Track   Track   // TrackChanged only
	// Phone is set for SourceConnected of a session with Config.Phones; nil
	// when the phone could not be recorded.
	Phone *Phone
	// PlaybackChanged only.
	Playback Playback
	At       time.Time
}

// Errors of the package.
var (
	// ErrAttemptUnknown: Answer names an attempt this session never
	// reported (answerBluetoothPairing 404).
	ErrAttemptUnknown = errors.New("bluetooth: pairing attempt unknown")
	// ErrAttemptOver: the attempt expired, was replaced or was already
	// answered (answerBluetoothPairing 409 pairing_attempt_expired).
	ErrAttemptOver = errors.New("bluetooth: pairing attempt is over")
	// ErrNotStarted: the controller is not between Start and Stop.
	ErrNotStarted = errors.New("bluetooth: controller not started")
	// ErrStarted: Start was called twice without Stop.
	ErrStarted = errors.New("bluetooth: controller already started")
	// ErrNoSource: no phone is bonded in this session.
	ErrNoSource = errors.New("bluetooth: no bonded source")
	// ErrStopped: Stop ended the call.
	ErrStopped = errors.New("bluetooth: controller stopped")
	// ErrNotAtRest: a failed Start could not bring the controller back to
	// the rest state either; it may be unblocked, powered, pairable or
	// bonded. Stop then does nothing (no session), so the caller has to
	// start and stop it again, or Reset it, to reach the rest state.
	ErrNotAtRest = errors.New("bluetooth: controller not at rest")
)

// FormatError is returned by OpenPCM when BlueALSA offers a PCM the agent
// cannot send: not a capture source, or not S16_LE stereo at 44.1 or 48 kHz.
type FormatError struct {
	Mode     string
	Format   uint16
	Channels uint8
	Rate     uint32
}

func (e *FormatError) Error() string {
	return fmt.Sprintf("bluetooth: unsupported PCM (mode %q, format %#04x, %d channels, %d Hz)",
		e.Mode, e.Format, e.Channels, e.Rate)
}

// Format is the PCM the reader of OpenPCM delivers: interleaved samples.
type Format struct {
	Rate         int    // 44100 or 48000
	Channels     int    // 2
	SampleFormat string // "s16le"
}

// BlueALSA's PCM format code of signed 16-bit little-endian samples
// (transport.json pcm_values.Format 33296 = 0x8210: signed, 16 bits).
const formatS16LE = 0x8210

// errName is the D-Bus error name of err, "" when it has none.
func errName(err error) string {
	var de dbus.Error
	if errors.As(err, &de) {
		return de.Name
	}
	var pde *dbus.Error
	if errors.As(err, &pde) && pde != nil {
		return pde.Name
	}
	return ""
}

func rejected() *dbus.Error { return dbus.NewError(errRejected, nil) }
