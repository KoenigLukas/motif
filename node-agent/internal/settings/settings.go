// Package settings stores the node's selected output and volume in
// <state_dir>/settings.json (ADR 0075 point 4). The Store has its own lock,
// independent of the state directory's, so lifecycle writes do not race it.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/KoenigLukas/motif/node-agent/internal/atomicfile"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/state"
)

// Defaults of a fresh node.
const (
	DefaultOutputID = "analog"
	DefaultVolume   = 100
)

var idPattern = nodeapi.RuleOutputId

// Settings is the stored content.
type Settings struct {
	SelectedOutputID string `json:"selectedOutputId"`
	Volume           int    `json:"volume"`
}

func (s Settings) valid() bool {
	return idPattern.MatchString(s.SelectedOutputID) && s.Volume >= common.RulePercentMinimum && s.Volume <= common.RulePercentMaximum
}

// Store holds the settings in memory and on disk.
type Store struct {
	mu  sync.Mutex
	dir string
	cur Settings
}

// Open loads dir/settings.json. A missing file gives the defaults; a corrupt
// or invalid one gives the defaults and one warning. defaultOutput, if given
// and valid, replaces "analog" as the default output (a node without a jack).
func Open(dir string, log *slog.Logger, defaultOutput ...string) *Store {
	def := Settings{SelectedOutputID: DefaultOutputID, Volume: DefaultVolume}
	if len(defaultOutput) > 0 && idPattern.MatchString(defaultOutput[0]) {
		def.SelectedOutputID = defaultOutput[0]
	}
	s := &Store{dir: dir, cur: def}
	raw, err := os.ReadFile(filepath.Join(dir, state.SettingsFile)) //nolint:gosec // the agent's own state directory
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	if err != nil {
		warn(log, "settings unreadable, using defaults", err)
		return s
	}
	var got Settings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		warn(log, "settings corrupt, using defaults", err)
		return s
	}
	if !got.valid() {
		warn(log, "settings invalid, using defaults", errors.New("value out of range"))
		return s
	}
	s.cur = got
	return s
}

func warn(log *slog.Logger, msg string, err error) {
	if log != nil {
		log.Warn(msg, "error", err)
	}
}

// Get returns the current settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// SetOutput stores the selected output ID.
func (s *Store) SetOutput(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur
	next.SelectedOutputID = id
	return s.persist(next)
}

// SetVolume stores the volume level (0 to 100).
func (s *Store) SetVolume(v int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur
	next.Volume = v
	return s.persist(next)
}

// persist writes next and, only on success, makes it current. Caller holds mu.
func (s *Store) persist(next Settings) error {
	if !next.valid() {
		return fmt.Errorf("settings: invalid value %+v", next)
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if err := atomicfile.WriteFile(filepath.Join(s.dir, state.SettingsFile), append(raw, '\n'), 0o600); err != nil {
		return err
	}
	s.cur = next
	return nil
}
