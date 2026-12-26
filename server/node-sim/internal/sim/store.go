package sim

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// storeFormat is the version of the node files; a file of another version
// stops the start.
const storeFormat = 1

// store keeps one <simId>.json per node in a directory (-state-dir), so the
// nodes survive a restart of node-sim (FEAT-019). Only the durable state is
// kept: what a real node keeps over a reboot.
type store struct {
	dir string
}

// nodeRecord is the file of one node. It holds the node's private key and
// credential, so files are 0600 and never logged.
type nodeRecord struct {
	Format             int                `json:"format"`
	SimID              string             `json:"simId"`
	CreatedAt          time.Time          `json:"createdAt"`
	CertPEM            string             `json:"certPem"`
	KeyPEM             string             `json:"keyPem"`
	AdoptionState      string             `json:"adoptionState,omitempty"`
	SpeakerID          string             `json:"speakerId,omitempty"`
	PairingComplete    bool               `json:"pairingComplete,omitempty"`
	Credential         string             `json:"credential,omitempty"`
	ServerFingerprint  string             `json:"serverFingerprint,omitempty"`
	NeedsFreshSetup    bool               `json:"needsFreshSetup,omitempty"`
	Outputs            []simclient.Output `json:"outputs"`
	Bluetooth          bool               `json:"bluetooth,omitempty"`
	NodeAPIPort        int                `json:"nodeApiPort"`
	MediaClientVersion string             `json:"mediaClientVersion,omitempty"`
	SelectedOutput     string             `json:"selectedOutput"`
	Volume             int                `json:"volume"`
}

// openStore creates the directory when missing, makes it 0700 also when it
// already existed (a Compose volume comes from the image's 0755 directory) and
// deletes the temp files an interrupted write left behind.
func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("state dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory: 0700 is owner-only
		return nil, fmt.Errorf("state dir: %w", err)
	}
	tmps, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if err != nil {
		return nil, fmt.Errorf("state dir: %w", err)
	}
	for _, t := range tmps {
		if err := os.Remove(t); err != nil {
			return nil, fmt.Errorf("state dir: %w", err)
		}
	}
	return &store{dir: dir}, nil
}

func (s *store) path(simID string) string { return filepath.Join(s.dir, simID+".json") }

// load reads every node file, ordered by creation. A file that cannot be read
// or parsed is an error naming it.
func (s *store) load() ([]nodeRecord, error) {
	files, err := filepath.Glob(filepath.Join(s.dir, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("state dir: %w", err)
	}
	recs := make([]nodeRecord, 0, len(files))
	for _, f := range files {
		r, err := readRecord(f)
		if err != nil {
			return nil, fmt.Errorf("state file %s: %w", f, err)
		}
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool {
		if !recs[i].CreatedAt.Equal(recs[j].CreatedAt) {
			return recs[i].CreatedAt.Before(recs[j].CreatedAt)
		}
		return recs[i].SimID < recs[j].SimID
	})
	return recs, nil
}

func readRecord(path string) (nodeRecord, error) {
	var r nodeRecord
	raw, err := os.ReadFile(path) //nolint:gosec // a file of the operator's state dir
	if err != nil {
		return r, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("corrupt: %w", err)
	}
	switch {
	case r.Format != storeFormat:
		return r, fmt.Errorf("format %d, want %d", r.Format, storeFormat)
	case r.SimID+".json" != filepath.Base(path):
		return r, fmt.Errorf("simId %q does not match the file name", r.SimID)
	case uuid.Validate(r.SimID) != nil:
		return r, fmt.Errorf("simId %q is not a UUID", r.SimID)
	case len(r.Outputs) == 0:
		return r, errors.New("no outputs")
	case r.NodeAPIPort <= 0 || r.NodeAPIPort > 65535:
		return r, fmt.Errorf("nodeApiPort %d out of range", r.NodeAPIPort)
	case r.Volume < 0 || r.Volume > 100:
		return r, fmt.Errorf("volume %d out of range", r.Volume)
	}
	return r, nil
}

// write replaces the node's file atomically: a temp file in the same
// directory, fsync, rename.
func (s *store) write(r nodeRecord) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, r.SimID+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name) //nolint:gosec // the temp file CreateTemp made in the state dir
		return err
	}
	// CreateTemp creates the file 0600; Chmod keeps it so whatever the umask.
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	// name is the temp file CreateTemp made in the state dir; the simId is a
	// UUID node-sim generated or checked on load.
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name) //nolint:gosec // see above
		return err
	}
	if err := os.Rename(name, s.path(r.SimID)); err != nil { //nolint:gosec // see above
		_ = os.Remove(name) //nolint:gosec // see above
		return err
	}
	// Sync the directory so the rename itself survives a power loss.
	d, err := os.Open(s.dir) //nolint:gosec // the configured state dir
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// remove deletes the node's file; a missing file is not an error.
func (s *store) remove(simID string) error {
	if err := os.Remove(s.path(simID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// recordLocked is the node's durable state. While a session is held the saved
// volume is the one the session restores, not the session's. The caller holds
// n.mu.
func (n *Node) recordLocked() nodeRecord {
	vol := n.volume
	if n.sess != nil {
		vol = n.sess.preVolume
	}
	return nodeRecord{
		Format:             storeFormat,
		SimID:              n.id,
		CreatedAt:          n.created,
		CertPEM:            n.ident.certPEM,
		KeyPEM:             n.ident.keyPEM,
		AdoptionState:      n.adoption,
		SpeakerID:          n.speakerID,
		PairingComplete:    n.complete,
		Credential:         n.credential,
		ServerFingerprint:  n.pinned,
		NeedsFreshSetup:    n.needsFresh,
		Outputs:            append([]simclient.Output(nil), n.opts.Outputs...),
		Bluetooth:          n.opts.Bluetooth,
		NodeAPIPort:        n.opts.NodeAPIPort,
		MediaClientVersion: n.opts.MediaClientVersion,
		SelectedOutput:     n.selected,
		Volume:             vol,
	}
}

// persistLocked writes the node's file when its durable state changed since
// the last write. Without a state dir, and once the node is stopped (Delete
// removes the file after stop), it does nothing. A failed write is logged and
// retried at the next change. The caller holds n.mu.
func (n *Node) persistLocked() {
	if n.store == nil || n.stopped {
		return
	}
	r := n.recordLocked()
	if n.saved != nil && recordsEqual(*n.saved, r) {
		return
	}
	if err := n.store.write(r); err != nil {
		n.cfg.log.Warn("node state not saved", "simId", n.id, "error", err.Error())
		return
	}
	n.saved = &r
}

func recordsEqual(a, b nodeRecord) bool {
	if !slices.Equal(a.Outputs, b.Outputs) {
		return false
	}
	ac, bc := a, b
	ac.Outputs, bc.Outputs = nil, nil
	return reflect.DeepEqual(ac, bc)
}

// restoreNode builds a node from its file, as after a reboot: online mode,
// default heartbeat period, no pairing code, journal, faults, session or log
// lines.
func restoreNode(cfg config, st *store, r nodeRecord) (*Node, error) {
	id, err := identityFromPEM(r.CertPEM, r.KeyPEM)
	if err != nil {
		return nil, err
	}
	known := false
	for _, o := range r.Outputs {
		if o.ID == "" || o.Name == "" {
			return nil, errors.New("outputs need an id and a name")
		}
		known = known || o.ID == r.SelectedOutput
	}
	if !known {
		return nil, fmt.Errorf("selected output %q is not offered", r.SelectedOutput)
	}
	n := newNodeState(cfg, r.SimID, NodeOptions{Outputs: r.Outputs, Bluetooth: r.Bluetooth, NodeAPIPort: r.NodeAPIPort, MediaClientVersion: r.MediaClientVersion})
	n.created = r.CreatedAt
	n.ident = id
	n.adoption, n.speakerID, n.complete, n.credential = r.AdoptionState, r.SpeakerID, r.PairingComplete, r.Credential
	n.needsFresh = r.NeedsFreshSetup
	if cfg.configuredPin == "" && r.ServerFingerprint != "" {
		n.pinned = r.ServerFingerprint
	}
	n.selected, n.volume = r.SelectedOutput, r.Volume
	if err := n.rebuildClientLocked(); err != nil {
		return nil, err
	}
	n.store = st
	n.saved = &r
	return n, nil
}

// identityPrefix is the start of an identity fingerprint for log lines.
func identityPrefix(fp string) string {
	h := strings.TrimPrefix(fp, "sha256:")
	if len(h) > 16 {
		h = h[:16]
	}
	return h
}
