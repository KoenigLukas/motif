// Package state is the agent's state directory (ADR 0072 points 4 and 5):
// the node identity's files, the persisted adoption state in state.json and
// the lock that keeps `motif-node setup` and `motif-node run` apart. The
// directory is 0700 and owned by the agent's user; Open refuses one that
// others can read, so the node key and the credential stay the agent's own.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/KoenigLukas/motif/node-agent/internal/atomicfile"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
)

// The files of the state directory.
const (
	// StateFile holds State as JSON, mode 0600.
	StateFile = "state.json"
	// LockFile is flocked by Lock; it is never removed.
	LockFile = "lock"
	// SettingsFile holds the stored output and volume (internal/settings), mode 0600.
	SettingsFile = "settings.json"
	// PhonesFile holds the remembered phones (internal/phones), mode 0600.
	PhonesFile = "phones.json"
)

// redacted stands in for a secret in String and LogValue.
const redacted = "[redacted]"

// ErrBusy reports that another process holds the state directory's lock.
var ErrBusy = errors.New("another motif-node setup or run holds the state directory")

// ErrInsecure matches every *InsecureError.
var ErrInsecure = errors.New("state directory is not private to the agent's user")

// InsecureError reports a state directory or secret file that the group or
// others can access, or that another user owns. The agent refuses to start
// on it (ADR 0072 point 4).
type InsecureError struct {
	Path    string
	Problem string
}

func (e *InsecureError) Error() string {
	return fmt.Sprintf("%s: %s (it must be private to the agent's user)", e.Path, e.Problem)
}

// Unwrap makes errors.Is(err, ErrInsecure) hold.
func (e *InsecureError) Unwrap() error { return ErrInsecure }

// AdoptionState is the node's adoption state as the server last reported it
// (the Client API's adoption states); empty before the first registration.
type AdoptionState string

// The adoption states.
const (
	AdoptionNone     AdoptionState = ""
	AdoptionPending  AdoptionState = "pending"
	AdoptionAdopted  AdoptionState = "adopted"
	AdoptionRejected AdoptionState = "rejected"
)

func (a AdoptionState) valid() bool {
	switch a {
	case AdoptionNone, AdoptionPending, AdoptionAdopted, AdoptionRejected:
		return true
	}
	return false
}

// State is the persisted node state. Credential is the Client API bearer
// secret: String, GoString and LogValue redact it, so the state can be
// logged; json.Marshal does not, as it writes state.json.
type State struct {
	// ServerURL is the server's base URL, setup input (FR-DISC-006).
	ServerURL string `json:"serverURL"`
	// ServerFingerprint is the pinned server control key, empty until
	// pinned; only a fresh setup clears it (ADR 0072 point 2).
	ServerFingerprint string        `json:"serverFingerprint"`
	SpeakerID         string        `json:"speakerId"`
	AdoptionState     AdoptionState `json:"adoptionState"`
	// Credential is the bearer secret claimed after adoption.
	Credential               string `json:"credential"`
	HeartbeatIntervalSeconds int    `json:"heartbeatIntervalSeconds"`
	// Paired is true once the credential is claimed.
	Paired bool `json:"paired"`
	// NeedsSetup marks a terminal state (ADR 0072 point 5): the node never
	// registers again until a fresh setup.
	NeedsSetup       bool   `json:"needsSetup"`
	NeedsSetupReason string `json:"needsSetupReason"`
}

// plain has State's fields but none of its methods.
type plain State

func (s State) redactedCopy() plain {
	p := plain(s)
	if p.Credential != "" {
		p.Credential = redacted
	}
	return p
}

// String formats the state with the credential redacted.
func (s State) String() string { return fmt.Sprintf("%+v", s.redactedCopy()) }

// GoString is String for %#v.
func (s State) GoString() string { return fmt.Sprintf("%#v", s.redactedCopy()) }

// LogValue logs the state without the credential, only whether one is set.
func (s State) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("serverURL", s.ServerURL),
		slog.String("serverFingerprint", s.ServerFingerprint),
		slog.String("speakerId", s.SpeakerID),
		slog.String("adoptionState", string(s.AdoptionState)),
		slog.Bool("credentialSet", s.Credential != ""),
		slog.Int("heartbeatIntervalSeconds", s.HeartbeatIntervalSeconds),
		slog.Bool("paired", s.Paired),
		slog.Bool("needsSetup", s.NeedsSetup),
		slog.String("needsSetupReason", s.NeedsSetupReason),
	)
}

// owners finds file owners; tests replace it, so the foreign-owner check
// runs without root.
type owners struct {
	// current is the agent's user id.
	current func() int
	// of returns a file's owner, false where the platform has none.
	of func(fs.FileInfo) (int, bool)
}

// Dir is an opened state directory.
type Dir struct {
	path string
}

// Open opens the state directory at path, creating it with mode 0700 when
// it is missing. It refuses (an *InsecureError) a directory that the group
// or others can access or that another user owns, and a node.key or
// state.json that the group or others can read or that another user owns.
func Open(path string) (*Dir, error) {
	return open(path, systemOwners())
}

func open(path string, o owners) (*Dir, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, fmt.Errorf("state directory: %w", err)
		}
		st, err = os.Stat(path)
	}
	if err != nil {
		return nil, fmt.Errorf("state directory: %w", err)
	}
	if !st.IsDir() {
		return nil, &InsecureError{Path: path, Problem: "not a directory"}
	}
	if err := checkPrivate(path, st, o); err != nil {
		return nil, err
	}
	for _, name := range []string{identity.KeyFile, StateFile} {
		p := filepath.Join(path, name)
		st, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("state directory: %w", err)
		}
		if !st.Mode().IsRegular() {
			return nil, &InsecureError{Path: p, Problem: "not a regular file"}
		}
		if err := checkPrivate(p, st, o); err != nil {
			return nil, err
		}
	}
	return &Dir{path: path}, nil
}

func checkPrivate(path string, st fs.FileInfo, o owners) error {
	if perm := st.Mode().Perm(); perm&0o077 != 0 {
		return &InsecureError{Path: path, Problem: fmt.Sprintf("mode %04o gives the group or others access", perm)}
	}
	if uid, ok := o.of(st); ok && uid != o.current() {
		return &InsecureError{Path: path, Problem: fmt.Sprintf("owned by uid %d, not by the agent's uid %d", uid, o.current())}
	}
	return nil
}

// Path is the directory's path.
func (d *Dir) Path() string { return d.path }

// Lock takes the directory's exclusive lock without waiting, or returns
// ErrBusy while another setup or run holds it. The returned function
// releases it; calling it twice is harmless.
func (d *Dir) Lock() (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(d.path, LockFile), os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // the agent's own state directory
	if err != nil {
		return nil, fmt.Errorf("state lock: %w", err)
	}
	if err := tryLock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			unlockFile(f)
			_ = f.Close()
		})
	}, nil
}

// Load reads state.json. found is false, with no error, when it does not
// exist (before the first setup, or after Wipe).
func (d *Dir) Load() (s State, found bool, err error) {
	raw, err := os.ReadFile(filepath.Join(d.path, StateFile)) //nolint:gosec // the agent's own state directory
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, fmt.Errorf("read %s: %w", StateFile, err)
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return State{}, false, fmt.Errorf("%s: %w", StateFile, err)
	}
	if !s.AdoptionState.valid() {
		return State{}, false, fmt.Errorf("%s: unknown adoptionState %q", StateFile, s.AdoptionState)
	}
	return s, true, nil
}

// Save writes state.json (0600) atomically: a temporary file in the
// directory, fsync, rename, fsync of the directory. The caller holds Lock.
func (d *Dir) Save(s State) error {
	if !s.AdoptionState.valid() {
		return fmt.Errorf("save state: unknown adoptionState %q", s.AdoptionState)
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return atomicfile.WriteFile(filepath.Join(d.path, StateFile), append(raw, '\n'), 0o600)
}

// Wipe deletes the identity and the state for a fresh setup (D-028), and
// any temporary file a crash left behind. The directory and its lock stay.
func (d *Dir) Wipe() error {
	for _, name := range []string{identity.KeyFile, identity.CertFile, StateFile, SettingsFile, PhonesFile} {
		if err := os.Remove(filepath.Join(d.path, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("wipe: %w", err)
		}
	}
	tmps, err := filepath.Glob(filepath.Join(d.path, ".*.tmp-*"))
	if err != nil {
		return fmt.Errorf("wipe: %w", err)
	}
	for _, t := range tmps {
		if err := os.Remove(t); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("wipe: %w", err)
		}
	}
	return atomicfile.SyncDir(d.path)
}
