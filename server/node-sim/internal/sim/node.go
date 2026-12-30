// Package sim implements the simulated speaker nodes of node-sim (ADR 0043):
// the node side of the Client API, the node registry and the control
// interface, the Node API listener of every node (nodeapi.go), fault injection
// (faults.go) and the node's own log lines (logs.go).
package sim

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	modeOnline  = "online"
	modeOffline = "offline"
	modeSilent  = "silent"

	maxJournal = 10000
)

// NodeOptions are the settings of one simulated node.
type NodeOptions struct {
	Outputs     []simclient.Output
	Bluetooth   bool
	NodeAPIPort int
	// MediaClientVersion is the media client release the node reports; empty means 0.31.0.
	MediaClientVersion string
}

// config is what the manager passes to every node.
type config struct {
	baseURL         string // Client API base, ending in /client/v1
	configuredPin   string // expected server fingerprint, may be empty
	unit            time.Duration
	defaultInterval int    // seconds, until the first server answer
	nodeAPIHost     string // bind address of Node API listeners whose address was not changed
	log             *slog.Logger
	// mediaReceiver is the base URL of the software receiver; empty means none.
	mediaReceiver string
	// receiverBackoff is the pause between tries of a receiver call (zero: default).
	receiverBackoff time.Duration
	// restartFirst, restartMax and stableAfter time an output fault episode (receiver.go).
	restartFirst, restartMax, stableAfter time.Duration
	// mediaTestRun is how long a media path test runs its client (mediapath.go).
	mediaTestRun time.Duration
	// mediaDial opens the media path test's connection; nil means a net.Dialer.
	mediaDial func(ctx context.Context, network, address string) (net.Conn, error)
	// phoneTimeout is how long a control waits for a silent phone (zero:
	// phoneConfirmTimeout). Only unit tests shorten it.
	phoneTimeout time.Duration
}

// Node is one simulated speaker node.
type Node struct {
	cfg config
	id  string

	mu        sync.Mutex
	epoch     int // bumped by fresh setup and address change; stale results are dropped
	ident     *identity
	localAddr string
	client    *clientapi.ClientWithResponses
	transport *http.Transport

	opts         NodeOptions
	selected     string
	mode         string
	adoption     string
	speakerID    string
	complete     bool
	credential   string
	pinned       string // server fingerprint, configured or recorded on first answer
	seen         string // fingerprint presented in the last handshake
	code         *simclient.PairingCode
	intervalSecs int
	online       bool
	heartbeats   int
	needsFresh   bool
	lastError    string
	journal      []simclient.JournalEntry
	received     []simclient.JournalEntry // Node API calls received
	faults       map[string]simclient.Fault
	volume       int
	sess         *localSession  // the held local session; nil when idle
	upload       *captureUpload // the running or last capture upload (capture.go)
	lines        []logLine      // what readNodeLogs serves
	pending      []logLine      // waiting for upload
	logSeq       int
	logSends     []time.Time
	retryAfter   time.Time
	batchMax     int
	wrongIdent   *identity    // key presented under the wrong_key fault
	srv          *http.Server // Node API listener; nil while closed
	ln           net.Listener
	quit         chan struct{} // closed when the listener closes
	seq          int
	wake         chan struct{}
	cancel       context.CancelFunc
	done         chan struct{}
	runCtx       context.Context // ends the node's loops; nil until start
	stopped      bool            // set by stop: no new authority loops
	authWG       sync.WaitGroup  // the authority loops
	lastCleared  *binding        // binding of the last session the node cleared (for local_session_cleared)
	created      time.Time       // creation time, persisted for the order of restored nodes
	store        *store          // the state dir; nil keeps the node in memory only
	saved        *nodeRecord     // the record last written to the store
	recvHave     *receiverTarget // what the software receiver holds for this node (receiver.go)
	recvBusy     bool            // a receiver worker is running
	recvErr      string          // the last failed receiver call
	recvJoinedAt time.Time       // when recvHave was joined
	recvTried    *receiverTarget // the last join tried, which may have started a client
	recvDone     chan struct{}   // closed when the running receiver worker ends
	mediaTesting bool            // a media path test is running (mediapath.go)
	events       []queuedEvent   // the node's own undelivered session events (eventqueue.go)
	phoneSilent  bool            // the simulated phone does not react ("Set phone", phone.go)
	songs        int             // songs the simulated phone made up on next
	phoneMu      sync.Mutex      // keeps an obeyed command and its event in order; taken before mu
	eventKick    chan struct{}
	eventWG      sync.WaitGroup // the event sender
}

func newNode(cfg config, id string, opts NodeOptions) (*Node, error) {
	n := newNodeState(cfg, id, opts)
	n.created = time.Now().UTC()
	n.selected = opts.Outputs[0].ID
	for _, o := range opts.Outputs {
		if o.ID == "analog" {
			n.selected = "analog"
		}
	}
	if err := n.resetIdentityLocked(); err != nil {
		return nil, err
	}
	return n, nil
}

// newNodeState is a node as after a boot, without identity: online mode, the
// default heartbeat period, no faults, journal or session.
func newNodeState(cfg config, id string, opts NodeOptions) *Node {
	return &Node{
		cfg:          cfg,
		id:           id,
		opts:         opts,
		mode:         modeOnline,
		pinned:       cfg.configuredPin,
		intervalSecs: cfg.defaultInterval,
		wake:         make(chan struct{}, 1),
		eventKick:    make(chan struct{}, 1),
		faults:       map[string]simclient.Fault{},
		volume:       100,
		batchMax:     maxBatchLines,
		done:         make(chan struct{}),
	}
}

// resetIdentityLocked creates a fresh key and certificate and the HTTP
// client that uses them. The caller holds n.mu or owns n exclusively.
func (n *Node) resetIdentityLocked() error {
	id, err := newIdentity()
	if err != nil {
		return err
	}
	n.ident = id
	return n.rebuildClientLocked()
}

func (n *Node) rebuildClientLocked() error {
	if n.transport != nil {
		n.transport.CloseIdleConnections()
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if n.localAddr != "" {
		ip := net.ParseIP(n.localAddr)
		if ip == nil {
			return fmt.Errorf("invalid local address %q", n.localAddr)
		}
		dialer.LocalAddr = &net.TCPAddr{IP: ip}
	}
	ident := n.ident
	tr := &http.Transport{
		DialContext: dialer.DialContext,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			// The server's certificate is not chain-verified: ADR 0015
			// pins its control key instead, in verifyServer.
			InsecureSkipVerify: true, //nolint:gosec // replaced by the key pin in VerifyConnection
			VerifyConnection:   n.verifyServer,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &ident.cert, nil
			},
		},
		DisableKeepAlives: true, // one connection per call: the source address is always current
		// Only for a call that asks for it (expectContinue).
		ExpectContinueTimeout: 5 * time.Second,
	}
	c, err := clientapi.NewClientWithResponses(n.cfg.baseURL, clientapi.WithHTTPClient(&http.Client{Transport: tr}))
	if err != nil {
		return err
	}
	n.transport, n.client = tr, c
	return nil
}

// verifyServer pins the server's control key (ADR 0015, FR-DISC-003).
func (n *Node) verifyServer(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("server presented no certificate")
	}
	fp := fingerprintSPKI(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pinned != "" && n.pinned != fp {
		return fmt.Errorf("server control key %s does not match the pinned %s", fp, n.pinned)
	}
	n.seen = fp
	return nil
}

// ID returns the simulator ID.
func (n *Node) ID() string { return n.id }

func (n *Node) start(ctx context.Context) {
	ctx, n.cancel = context.WithCancel(ctx)
	n.mu.Lock()
	n.runCtx = ctx
	n.startEventSenderLocked(ctx)
	n.mu.Unlock()
	go func() {
		defer close(n.done)
		n.run(ctx)
	}()
}

func (n *Node) stop() {
	n.cancel()
	<-n.done
	n.mu.Lock()
	n.stopped = true
	n.closeListenerLocked()
	if n.transport != nil {
		n.transport.CloseIdleConnections()
	}
	n.mu.Unlock()
	n.authWG.Wait()
	n.eventWG.Wait()
	n.killReceiverNow()
}

func (n *Node) poke() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *Node) run(ctx context.Context) {
	for {
		// Fixed cadence (NFR-DISC-005): the next call starts one period after
		// this one started, however long it took (a hung heartbeat ends at one period).
		start := time.Now()
		n.step(ctx)
		n.mu.Lock()
		period := time.Duration(n.intervalSecs) * n.cfg.unit
		n.mu.Unlock()
		t := time.NewTimer(max(0, period-time.Since(start)))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-n.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// snap is the immutable view one step works on.
type snap struct {
	epoch      int
	client     *clientapi.ClientWithResponses
	period     time.Duration
	adoption   string
	credential string
	code       *simclient.PairingCode
	port       int
}

func (n *Node) snapshot() (snap, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.mode != modeOnline || n.needsFresh || n.adoption == string(clientapi.AdoptionStateRejected) {
		return snap{}, false
	}
	return snap{
		epoch:      n.epoch,
		client:     n.client,
		period:     time.Duration(n.intervalSecs) * n.cfg.unit,
		adoption:   n.adoption,
		credential: n.credential,
		code:       n.code,
		port:       n.opts.NodeAPIPort,
	}, true
}

// step does one period's work: register, request a pairing code, run the
// pairing exchange, or send a heartbeat (FR-DISC-001, FR-DISC-002,
// IR-DISC-001, NFR-DISC-001, NFR-DISC-005). Each call is bounded (call, callF);
// any failure is recorded and retried at the next period.
func (n *Node) step(ctx context.Context) {
	s, ok := n.snapshot()
	if !ok {
		return
	}
	switch {
	case s.adoption == string(clientapi.AdoptionStateAdopted) && s.credential != "":
		// Upload only after an answered heartbeat: a failed or hung heartbeat
		// must not push the next one back by a second bounded call (NFR-DISC-005).
		if n.heartbeat(ctx, s) {
			n.uploadLogs(ctx, s)
		}
		return
	case s.adoption == string(clientapi.AdoptionStateAdopted):
		n.issueCredential(ctx, s)
		return
	}
	if !n.register(ctx, s) {
		return
	}
	epoch := s.epoch
	s, ok = n.snapshot()
	if !ok || s.epoch != epoch {
		return
	}
	switch s.adoption {
	case string(clientapi.AdoptionStatePending):
		if s.code == nil || !s.code.ExpiresAt.After(time.Now()) {
			n.requestCode(ctx, s)
		}
	case string(clientapi.AdoptionStateAdopted):
		n.issueCredential(ctx, s)
	}
}

// call runs fn, a call on the way to the first heartbeat, and journals it. It
// is bounded by one period, but never by less than callTimeout allows.
func (n *Node) call(ctx context.Context, s snap, op string, fn func(context.Context) (int, error)) (int, error) {
	return n.callWithin(ctx, callTimeout(s.period), s, op, "", fn)
}

// callF is call for an adopted node, bounded by exactly one period, so that a
// hung call never delays the next heartbeat (NFR-DISC-005); fault is the kind
// of the fault rule applied, for the journal.
func (n *Node) callF(ctx context.Context, s snap, op, fault string, fn func(context.Context) (int, error)) (int, error) {
	return n.callWithin(ctx, s.period, s, op, fault, fn)
}

func (n *Node) callWithin(ctx context.Context, limit time.Duration, s snap, op, fault string, fn func(context.Context) (int, error)) (int, error) {
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	status, err := fn(cctx)
	n.record(s.epoch, op, fault, status, err)
	return status, err
}

func (n *Node) record(epoch int, op, fault string, status int, err error) {
	n.recordSession(epoch, op, fault, status, err, nil)
}

// recordSession is record for a session-scoped call: the journal entry names
// the session binding the call carried.
func (n *Node) recordSession(epoch int, op, fault string, status int, err error, ref *simclient.SessionRef) {
	n.recordEntry(epoch, op, fault, status, err, ref, nil, "")
}

// recordEntry is recordSession with the facts of a capture upload or the
// type of a session event.
func (n *Node) recordEntry(epoch int, op, fault string, status int, err error, ref *simclient.SessionRef, up *simclient.UploadInfo, event string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seq++
	e := simclient.JournalEntry{Seq: n.seq, Direction: "sent", Operation: op, Time: time.Now().UTC(), Status: status, Fault: fault, Session: ref, Upload: up, Event: event}
	if err != nil {
		e.Error = err.Error()
	}
	n.journal = append(n.journal, e)
	if len(n.journal) > maxJournal {
		n.journal = append([]simclient.JournalEntry(nil), n.journal[len(n.journal)-maxJournal:]...)
	}
	if epoch == n.epoch {
		switch {
		case err != nil:
			n.lastError = op + ": " + err.Error()
		case status/100 != 2:
			n.lastError = fmt.Sprintf("%s: status %d", op, status)
		default:
			n.lastError = ""
		}
	}
}

// apply runs f under the lock if the identity epoch is unchanged.
func (n *Node) apply(epoch int, f func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if epoch == n.epoch {
		f()
		n.persistLocked() // registration, pairing and the credential are durable
	}
}

func (n *Node) register(ctx context.Context, s snap) bool {
	var res *clientapi.RegistrationResult
	status, err := n.call(ctx, s, "registerNode", func(c context.Context) (int, error) {
		r, err := s.client.RegisterNodeWithResponse(c, clientapi.RegistrationRequest{NodeApiPort: s.port})
		if err != nil {
			return 0, err
		}
		res = r.JSON200
		return r.StatusCode(), nil
	})
	if err != nil || status != http.StatusOK || res == nil {
		return false
	}
	n.apply(s.epoch, func() {
		// The first answer fixes the server key (ADR 0015).
		if n.pinned == "" {
			n.pinned = n.seen
		}
		if n.adoption != string(res.AdoptionState) {
			n.logLocked("info", "registered: adoption state "+string(res.AdoptionState))
		}
		n.speakerID = res.SpeakerId.String()
		n.adoption = string(res.AdoptionState)
		n.intervalSecs = res.HeartbeatIntervalSeconds
		n.complete = res.PairingComplete != nil && *res.PairingComplete
		if res.AdoptionState != clientapi.AdoptionStatePending {
			n.code = nil
		}
	})
	return true
}

func (n *Node) requestCode(ctx context.Context, s snap) {
	var pc *clientapi.PairingCode
	status, err := n.call(ctx, s, "requestPairingCode", func(c context.Context) (int, error) {
		r, err := s.client.RequestPairingCodeWithResponse(c)
		if err != nil {
			return 0, err
		}
		pc = r.JSON201
		return r.StatusCode(), nil
	})
	if err != nil {
		return
	}
	n.apply(s.epoch, func() {
		switch {
		case status == http.StatusCreated && pc != nil:
			n.code = &simclient.PairingCode{Code: pc.Code, ExpiresAt: pc.ExpiresAt}
			// To the process log only: a code never reaches the node's own
			// log lines, their upload or the journal (README).
			n.cfg.log.Info("pairing code", "simId", n.id, "identity", identityPrefix(n.ident.fingerprint),
				"code", pc.Code, "expiresAt", pc.ExpiresAt.UTC().Format(time.RFC3339))
		case status == http.StatusConflict:
			n.adoption = "" // no longer pending: register again at the next period
		}
	})
}

func (n *Node) issueCredential(ctx context.Context, s snap) {
	var ic *clientapi.IssuedCredential
	status, err := n.call(ctx, s, "issueNodeCredential", func(c context.Context) (int, error) {
		r, err := s.client.IssueNodeCredentialWithResponse(c)
		if err != nil {
			return 0, err
		}
		ic = r.JSON201
		return r.StatusCode(), nil
	})
	if err != nil {
		return
	}
	n.apply(s.epoch, func() {
		switch {
		case status == http.StatusCreated && ic != nil:
			n.credential = ic.Credential
			n.intervalSecs = ic.HeartbeatIntervalSeconds
			n.logLocked("info", "adopted: node credential stored")
		case status == http.StatusConflict:
			// speaker_not_adopted: register again. credential_already_claimed:
			// the credential is lost and only fresh setup helps (D-028); the
			// next registration shows which of the two it is.
			n.adoption = ""
			if n.complete {
				n.needsFresh = true
			}
		}
	})
}

func (n *Node) heartbeat(ctx context.Context, s snap) bool {
	bearer, fault := n.bearer("sendHeartbeat", s.credential)
	var res *clientapi.HeartbeatResult
	status, err := n.callF(ctx, s, "sendHeartbeat", fault, func(c context.Context) (int, error) {
		r, err := s.client.SendHeartbeatWithResponse(c, clientapi.HeartbeatRequest{}, bearer)
		if err != nil {
			return 0, err
		}
		res = r.JSON200
		return r.StatusCode(), nil
	})
	ok := err == nil && status == http.StatusOK && res != nil
	n.apply(s.epoch, func() {
		if ok {
			n.online = true
			n.heartbeats++
			n.intervalSecs = res.HeartbeatIntervalSeconds
			return
		}
		if n.online || n.heartbeats == 0 {
			n.logLocked("warning", fmt.Sprintf("heartbeat failed (status %d)", status))
		}
		n.online = false
	})
	return ok
}

// Lifecycle applies a lifecycle action (contracts/node-sim.md).
func (n *Node) Lifecycle(req simclient.LifecycleRequest, nextAddr func() string) error {
	var held *binding // the session a graceful restart reports as cleared
	n.mu.Lock()
	switch req.Action {
	case simclient.ActionOffline:
		// Offline closes the Node API listener: connections are refused.
		n.mode = req.Action
		n.online = false
		n.closeListenerLocked()
		n.endUploadLocked(simclient.UploadOffline) // the network is gone: so is the audio upload
		n.logLocked("info", "went offline")
		n.syncReceiverLocked() // a lost node vanishes from the receiver
	case simclient.ActionSilent:
		// Silent stops heartbeats only; the Node API keeps answering.
		n.mode = req.Action
		n.online = false
		if err := n.listenLocked(); err != nil {
			n.mu.Unlock()
			return err
		}
	case simclient.ActionOnline:
		if err := n.listenLocked(); err != nil {
			n.mu.Unlock()
			return err
		}
		n.mode = modeOnline
		n.logLocked("info", "came back online")
		n.syncReceiverLocked() // rejoins only while the authority is still current
	case simclient.ActionRestart, simclient.ActionCrash:
		// A reboot clears the in-memory local session (and with it a failed
		// cleanup) and the queued events, and reopens the listener; outputs,
		// the saved volume and identity persist. The media client dies with
		// the node either way. A graceful one then reports the session it
		// held, as the agent's shutdown does (session.Manager.Close).
		if s := n.sess; s != nil && req.Action == simclient.ActionRestart {
			held = &binding{s.sessionID, s.runtimeID, s.incarnation}
		}
		n.clearSessionLocked()
		n.dropEventsLocked("")
		listening := n.srv != nil
		if listening {
			n.closeListenerLocked()
		}
		n.mu.Unlock()
		n.endReceiverNow()
		if held != nil {
			n.reportClearedAtRestart(*held)
		}
		n.mu.Lock()
		if n.stopped {
			// Deleted or closed while the lock was free: a stopped node
			// opens no listener and writes no state.
			n.mu.Unlock()
			return nil
		}
		// An offline in the window closed the network again: it stays closed.
		if listening && n.mode != modeOffline {
			if err := n.listenLocked(); err != nil {
				n.mu.Unlock()
				return err
			}
		}
		n.logLocked("info", req.Action+": restarted")
	case simclient.ActionChangeAddress:
		addr := req.Address
		if addr == "" {
			addr = nextAddr()
		}
		if net.ParseIP(addr) == nil {
			n.mu.Unlock()
			return fmt.Errorf("invalid address %q", addr)
		}
		old := n.localAddr
		n.localAddr = addr
		if err := n.rebuildClientLocked(); err != nil {
			n.localAddr = old
			n.mu.Unlock()
			return err
		}
		if n.srv != nil { // the listener moves with the node
			n.closeListenerLocked()
			if err := n.listenLocked(); err != nil {
				n.localAddr = old
				_ = n.rebuildClientLocked()
				_ = n.listenLocked()
				n.mu.Unlock()
				return err
			}
		}
		n.epoch++
		n.online = false
		n.logLocked("info", "address changed")
	case simclient.ActionFreshSetup:
		// New key, no credential, no pins beyond the configured one (D-028).
		if err := n.resetIdentityLocked(); err != nil {
			n.mu.Unlock()
			return err
		}
		n.epoch++
		n.adoption, n.speakerID, n.credential, n.code = "", "", "", nil
		n.complete, n.online, n.needsFresh, n.lastError = false, false, false, ""
		n.pinned, n.seen = n.cfg.configuredPin, ""
		n.intervalSecs = n.cfg.defaultInterval
		n.heartbeats = 0
		n.clearSessionLocked()
		n.dropEventsLocked("") // they carry the old credential's sessions
		n.mode = modeOnline
		if err := n.listenLocked(); err != nil {
			n.mu.Unlock()
			return err
		}
		n.lines, n.pending = nil, nil
		n.logLocked("info", "fresh setup: new identity")
	default:
		n.mu.Unlock()
		return fmt.Errorf("unknown lifecycle action %q", req.Action)
	}
	n.persistLocked() // fresh setup and restart change durable state
	n.mu.Unlock()
	n.poke()
	return nil
}

// SetSettings changes the selected output or the saved volume without the
// server, as a person at the node would. Both are checked before either
// changes; the change is logged and persisted.
func (n *Node) SetSettings(s simclient.Settings) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if s.SelectedOutput != nil && !slices.ContainsFunc(n.opts.Outputs, func(o simclient.Output) bool { return o.ID == *s.SelectedOutput }) {
		return fmt.Errorf("the node does not offer output %q", *s.SelectedOutput)
	}
	if s.Volume != nil && (*s.Volume < common.RulePercentMinimum || *s.Volume > common.RulePercentMaximum) {
		return fmt.Errorf("volume %d is outside 0..100", *s.Volume)
	}
	if s.SelectedOutput != nil {
		n.selected = *s.SelectedOutput
		n.logLocked("info", "output selected locally: "+n.selected)
	}
	if s.Volume != nil {
		n.volume = *s.Volume
		n.logLocked("info", fmt.Sprintf("volume set locally to %d", n.volume))
	}
	n.persistLocked()
	return nil
}

// State returns the node's full state.
func (n *Node) State() simclient.State {
	n.mu.Lock()
	defer n.mu.Unlock()
	st := simclient.State{
		SimID:                    n.id,
		Identity:                 n.ident.fingerprint,
		Mode:                     n.mode,
		Address:                  n.localAddr,
		AdoptionState:            n.adoption,
		SpeakerID:                n.speakerID,
		PairingComplete:          n.complete,
		CredentialPresent:        n.credential != "",
		ServerFingerprint:        n.pinned,
		HeartbeatIntervalSeconds: n.intervalSecs,
		HeartbeatsSent:           n.heartbeats,
		Online:                   n.online && n.mode == modeOnline,
		NeedsFreshSetup:          n.needsFresh,
		LastError:                n.lastError,
		NodeAPIPort:              n.opts.NodeAPIPort,
		Outputs:                  append([]simclient.Output(nil), n.opts.Outputs...),
		SelectedOutput:           n.selected,
		Volume:                   n.volume,
		Bluetooth:                n.opts.Bluetooth,
		MediaClientVersion:       n.mediaClientVersionLocked(),
		Phone:                    n.phoneModeLocked(),
		SentCalls:                append([]simclient.JournalEntry{}, n.journal...),
		ReceivedCalls:            append([]simclient.JournalEntry{}, n.received...),
	}
	if n.code != nil {
		c := *n.code
		st.PairingCode = &c
	}
	if n.sess != nil {
		st.LocalSession = n.sess.snapshot()
	}
	st.MediaReceiver = n.mediaReceiverStateLocked()
	if n.upload != nil {
		st.CaptureUpload = n.upload.snapshot()
	}
	return st
}

// Reached reports whether the node is in the named wait state.
func (n *Node) Reached(state string) (bool, error) {
	st := n.State()
	switch state {
	case simclient.StatePending, simclient.StateAdopted, simclient.StateRejected:
		return st.AdoptionState == state, nil
	case simclient.StatePairingCode:
		return st.PairingCode != nil && st.PairingCode.ExpiresAt.After(time.Now()), nil
	case simclient.StateCredential:
		return st.CredentialPresent, nil
	case simclient.StateOnline:
		return st.Online, nil
	case simclient.StateOffline, simclient.StateSilent:
		return st.Mode == state, nil
	}
	return false, fmt.Errorf("unknown state %q", state)
}
