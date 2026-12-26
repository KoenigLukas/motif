// Package phones keeps the record of the phones remembered on this speaker
// (FR-AUDIO-024, ADR 0143): the random phone ID the server knows and the
// Bluetooth address only this node knows. The address is personal data and
// never goes to a log or an error text.
package phones

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/KoenigLukas/motif/node-agent/internal/atomicfile"
	"github.com/KoenigLukas/motif/node-agent/internal/bluetooth"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

// File is the record's name in the state directory, mode 0600.
const File = "phones.json"

// Store reads and writes the record. It holds no copy, so a new speaker ID
// counts at once.
type Store struct {
	path      string
	speakerID func() string
	log       *slog.Logger
}

var _ bluetooth.PhoneStore = (*Store)(nil)

// Open returns the store of the state directory dir. speakerID is the node's
// speaker ID now, "" before its adoption. log may be nil.
func Open(dir string, speakerID func() string, log *slog.Logger) *Store {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Store{path: filepath.Join(dir, File), speakerID: speakerID, log: log}
}

// savedPhones is the file's content.
type savedPhones struct {
	SpeakerID string               `json:"speakerId"`
	Phones    map[common.Id]string `json:"phones"`
}

// Load returns the remembered phones with their addresses. A missing or
// damaged record and one of another speaker ID count as empty, so every
// phone has to pair again.
func (s *Store) Load() map[bluetooth.PhoneID]string {
	rec, err := s.read()
	if errors.Is(err, fs.ErrNotExist) {
		return map[bluetooth.PhoneID]string{}
	}
	if err != nil {
		s.log.Warn("the remembered phones are not readable; none is remembered", "error", err)
		return map[bluetooth.PhoneID]string{}
	}
	out := map[bluetooth.PhoneID]string{}
	if speaker := s.speakerID(); speaker == "" || rec.SpeakerID != speaker {
		return out
	}
	for id, addr := range rec.Phones {
		out[bluetooth.PhoneID(id)] = addr
	}
	return out
}

func (s *Store) read() (savedPhones, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return savedPhones{}, err
	}
	var rec savedPhones
	if json.Unmarshal(raw, &rec) != nil { // its error could quote the content
		return savedPhones{}, fmt.Errorf("%s: damaged", File)
	}
	for _, addr := range rec.Phones {
		if !validAddress(addr) {
			return savedPhones{}, fmt.Errorf("%s: damaged", File)
		}
	}
	return rec, nil
}

// Save replaces the record.
func (s *Store) Save(all map[bluetooth.PhoneID]string) error {
	rec := savedPhones{SpeakerID: s.speakerID(), Phones: map[common.Id]string{}}
	if rec.SpeakerID == "" {
		return errors.New("save the remembered phones: the node has no speaker ID")
	}
	for id, addr := range all {
		if !validAddress(addr) {
			return errors.New("save the remembered phones: not a Bluetooth address")
		}
		rec.Phones[common.Id(id)] = addr
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("save the remembered phones: %w", err)
	}
	return atomicfile.WriteFile(s.path, append(raw, '\n'), 0o600)
}

// validAddress accepts the form BlueZ gives: six bytes, upper case, colons.
func validAddress(s string) bool {
	addr, err := net.ParseMAC(s)
	return err == nil && len(addr) == 6 && s == strings.ToUpper(addr.String())
}
