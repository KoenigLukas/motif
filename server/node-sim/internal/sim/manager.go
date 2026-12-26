package sim

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

// ErrNotFound is returned for an unknown simulator ID.
var ErrNotFound = errors.New("simulated node not found")

// ManagerConfig configures a [Manager].
type ManagerConfig struct {
	// ServerURL is the server's Client API address, for example
	// "https://127.0.0.1:8443". "/client/v1" is appended when missing.
	ServerURL string
	// ServerFingerprint is the expected server control-key fingerprint
	// ("sha256:<hex>"). Empty pins the key presented on first registration.
	ServerFingerprint string
	// IntervalUnit is the length of one "second" of the server's heartbeat
	// period. Zero means one second; tests shorten it.
	IntervalUnit time.Duration
	// DefaultIntervalSeconds is the period used until the first server
	// answer. Zero means 10 (client-api.yaml, settled point 4).
	DefaultIntervalSeconds int
	// NodeAPIPortBase is the first Node API port handed out to nodes
	// created without one. Zero means 18000; a negative value lets the
	// operating system choose a free port per node (tests).
	NodeAPIPortBase int
	// NodeAPIHost is the address Node API listeners bind to, for example
	// "0.0.0.0" in a container, so the server reaches the node at the
	// container address it recorded. Empty means 127.0.0.1. A node moved by
	// change_address binds to its new address instead.
	NodeAPIHost string
	// StateDir is the directory that keeps each node's durable state
	// (store.go). NewManager restores the nodes found there. Empty keeps
	// nodes in memory only.
	StateDir string
	// MediaReceiver is the base URL of the software receiver (for example
	// "http://receiver:9091"). When set, a node joins the receiver to its
	// session's media stream while it holds playback authority. Empty: none.
	MediaReceiver string
	// ReceiverBackoff is the pause between tries of a receiver call; zero
	// means 200 ms (tests shorten it).
	ReceiverBackoff time.Duration
	// ReceiverWatch is how often the receiver's client list is read to see a
	// media client that exited; zero means 500 ms (tests shorten it).
	ReceiverWatch time.Duration
	// OutputRestartFirst, OutputRestartMax and OutputStableAfter time the
	// output fault episode as the agent's session timings do; zero means
	// 500 ms, 10 s and 10 s (tests shorten them).
	OutputRestartFirst, OutputRestartMax, OutputStableAfter time.Duration
	// MediaTestRun is how long a media path test runs its media client; zero
	// means 2.5 s (tests shorten it).
	MediaTestRun time.Duration
	Logger       *slog.Logger
}

// Manager hosts many simulated nodes in one process (ADR 0043).
type Manager struct {
	cfg   config
	store *store // nil without a state dir

	ctx    context.Context
	cancel context.CancelFunc

	watchWG sync.WaitGroup // the receiver watch
	watch   time.Duration

	mu       sync.Mutex
	nodes    map[string]*Node
	nextPort int
	nextAddr int
}

// NewManager returns a manager; its nodes run until Close. With a state dir
// it restores and starts the nodes saved there; an unreadable or corrupt node
// file is an error naming the file.
func NewManager(c ManagerConfig) (*Manager, error) {
	if c.ServerURL == "" {
		return nil, errors.New("server URL is required")
	}
	if !strings.HasPrefix(c.ServerURL, "https://") {
		return nil, errors.New("server URL must start with https:// (TLS 1.3 only, no insecure mode)")
	}
	if c.ServerFingerprint != "" && !strings.HasPrefix(c.ServerFingerprint, "sha256:") {
		return nil, errors.New(`server fingerprint must look like "sha256:<hex>"`)
	}
	if c.NodeAPIHost != "" && net.ParseIP(c.NodeAPIHost) == nil {
		return nil, fmt.Errorf("node API bind address %q is not an IP address", c.NodeAPIHost)
	}
	if c.MediaReceiver != "" {
		if u, err := url.Parse(c.MediaReceiver); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("media receiver %q is not an http(s) URL", c.MediaReceiver)
		}
	}
	if c.IntervalUnit <= 0 {
		c.IntervalUnit = time.Second
	}
	if c.DefaultIntervalSeconds <= 0 {
		c.DefaultIntervalSeconds = 10
	}
	if c.NodeAPIPortBase == 0 {
		c.NodeAPIPortBase = 18000
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	orDefault := func(d *time.Duration, def time.Duration) {
		if *d <= 0 {
			*d = def
		}
	}
	orDefault(&c.ReceiverWatch, receiverWatch)
	orDefault(&c.OutputRestartFirst, outputRestartFirst)
	orDefault(&c.OutputRestartMax, outputRestartMax)
	orDefault(&c.OutputStableAfter, outputStableAfter)
	orDefault(&c.MediaTestRun, mediaTestRun)
	u := strings.TrimRight(c.ServerURL, "/")
	if !strings.HasSuffix(u, "/client/v1") {
		u += "/client/v1"
	}
	var st *store
	var recs []nodeRecord
	if c.StateDir != "" {
		var err error
		if st, err = openStore(c.StateDir); err != nil {
			return nil, err
		}
		if recs, err = st.load(); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		cfg: config{
			baseURL:         u,
			configuredPin:   c.ServerFingerprint,
			unit:            c.IntervalUnit,
			defaultInterval: c.DefaultIntervalSeconds,
			nodeAPIHost:     c.NodeAPIHost,
			log:             c.Logger,
			mediaReceiver:   strings.TrimRight(c.MediaReceiver, "/"),
			receiverBackoff: c.ReceiverBackoff,
			restartFirst:    c.OutputRestartFirst,
			restartMax:      c.OutputRestartMax,
			stableAfter:     c.OutputStableAfter,
			mediaTestRun:    c.MediaTestRun,
		},
		watch: c.ReceiverWatch,
		store: st,
		ctx:   ctx, cancel: cancel,
		nodes:    map[string]*Node{},
		nextPort: c.NodeAPIPortBase,
		nextAddr: 1,
	}
	if err := m.restore(recs); err != nil {
		m.Close()
		return nil, err
	}
	if m.cfg.mediaReceiver != "" {
		m.watchWG.Add(1)
		go func() {
			defer m.watchWG.Done()
			m.watchReceiver()
		}()
	}
	return m, nil
}

// watchReceiver reads the receiver's client list while any node holds a
// media client, so a client that exits on its own becomes the node's output
// fault (the agent's media supervisor sees its child exit). One read serves
// every node.
func (m *Manager) watchReceiver() {
	t := time.NewTicker(m.watch)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
		var watched []*Node
		for _, n := range m.List() {
			if n.watchesReceiver() {
				watched = append(watched, n)
			}
		}
		if len(watched) == 0 {
			continue
		}
		fetchedAt := time.Now()
		running, err := listReceiverClients(m.ctx, m.cfg.mediaReceiver)
		if err != nil {
			running = nil // an unreadable list says nothing about the clients
			if m.ctx.Err() == nil {
				m.cfg.log.Warn("media receiver list failed", "error", err)
			}
		}
		now := time.Now()
		for _, n := range watched {
			n.receiverTick(running, fetchedAt, now)
		}
	}
}

// restore starts the saved nodes in creation order and moves the port counter
// past their ports.
func (m *Manager) restore(recs []nodeRecord) error {
	for _, r := range recs {
		n, err := restoreNode(m.cfg, m.store, r)
		if err != nil {
			return fmt.Errorf("state file %s: %w", m.store.path(r.SimID), err)
		}
		if err := n.openListener(); err != nil {
			return fmt.Errorf("restore node %s: %w", r.SimID, err)
		}
		n.start(m.ctx)
		m.mu.Lock()
		m.nodes[n.id] = n
		if m.nextPort > 0 && r.NodeAPIPort >= m.nextPort {
			m.nextPort = r.NodeAPIPort + 1
		}
		m.mu.Unlock()
		m.cfg.log.Info("node restored", "simId", n.id, "identity", n.ident.fingerprint, "adoptionState", r.AdoptionState)
	}
	return nil
}

// HasNodes reports whether the manager hosts any node, for example restored
// ones.
func (m *Manager) HasNodes() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.nodes) > 0
}

// Create makes and starts one simulated node.
func (m *Manager) Create(o NodeOptions) (*Node, error) {
	if len(o.Outputs) == 0 {
		o.Outputs = []simclient.Output{{ID: "analog", Name: "Analog jack"}, {ID: "hdmi", Name: "HDMI"}}
	}
	seen := map[string]bool{}
	for _, out := range o.Outputs {
		if out.ID == "" || out.Name == "" || seen[out.ID] {
			return nil, errors.New("outputs need a unique id and a name")
		}
		seen[out.ID] = true
	}
	if o.NodeAPIPort < 0 || o.NodeAPIPort > 65535 {
		return nil, errors.New("nodeApiPort out of range")
	}
	m.mu.Lock()
	if o.NodeAPIPort == 0 && m.nextPort > 0 {
		o.NodeAPIPort = m.nextPort
		m.nextPort++
	}
	m.mu.Unlock()
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	n, err := newNode(m.cfg, id.String(), o)
	if err != nil {
		return nil, fmt.Errorf("create node: %w", err)
	}
	if err := n.openListener(); err != nil {
		return nil, err
	}
	n.mu.Lock()
	n.store = m.store
	n.persistLocked() // with the resolved Node API port
	n.mu.Unlock()
	// Start before inserting: a concurrent Delete or Close only sees nodes
	// whose cancel and done are set.
	n.start(m.ctx)
	m.mu.Lock()
	m.nodes[n.id] = n
	m.mu.Unlock()
	m.cfg.log.Info("node created", "simId", n.id, "identity", n.State().Identity)
	return n, nil
}

// Get returns a node by simulator ID.
func (m *Manager) Get(id string) (*Node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.nodes[id]
	if !ok {
		return nil, ErrNotFound
	}
	return n, nil
}

// List returns all nodes ordered by creation (IDs are UUIDv7).
func (m *Manager) List() []*Node {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// Delete stops and removes a node.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	n, ok := m.nodes[id]
	delete(m.nodes, id)
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	n.stop() // no write after this: persistLocked skips stopped nodes
	if m.store != nil {
		if err := m.store.remove(id); err != nil {
			return fmt.Errorf("remove state file: %w", err)
		}
	}
	return nil
}

// NextAddress returns the next unused loopback source address for
// "change address" (127.0.1.1, 127.0.1.2, ...).
func (m *Manager) NextAddress() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := fmt.Sprintf("127.0.1.%d", m.nextAddr)
	m.nextAddr = m.nextAddr%254 + 1
	return a
}

// Close stops all nodes.
func (m *Manager) Close() {
	m.cancel()
	m.watchWG.Wait()
	m.mu.Lock()
	ns := make([]*Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		ns = append(ns, n)
	}
	m.mu.Unlock()
	for _, n := range ns {
		n.stop()
	}
}
