// Package nodeserver is the agent's Node API listener (node-api.yaml,
// ADR 0013, ADR 0015): HTTPS with TLS 1.3, the node identity as the server
// certificate, and only the pinned server control key as a caller.
//
// The request pipeline, outermost first:
//
//  1. TLS 1.3; the client certificate is requested, not required, so a
//     missing or foreign key gets the documented JSON answer.
//  2. limit: requests per source address and minute, the controller's
//     rate for the pinned server control key and the others' rate for any
//     other caller (429 rate_limited with Retry-After, NFR-SEC-001).
//  3. authenticate: the peer's SPKI fingerprint must equal the pinned
//     controller fingerprint of Status(), read per request (401
//     unauthenticated otherwise, also before a pin exists).
//  4. routing by the generated std-http server under /node/v1; an unknown
//     route is 404 not_found.
//  5. the operation's x-motif-authorization rule (guard): a node that holds
//     no node credential answers everything but controller_any operations
//     with 403 forbidden.
//  6. request rules: bodies of at most 64 KiB (413 body_too_large),
//     Content-Type application/json (400 invalid_content_type), strict
//     decoding with unknown members rejected (400 validation_failed).
//  7. the operation's own field checks (the session binding, the prepare
//     request with its transport), 400 validation_failed naming the field.
//  8. the strict handler: status, outputs, volume and logs answer from the
//     node's state and settings; the session operations and the volume in
//     a session go through Sessions (FEAT-041), and so does
//     answerBluetoothPairing and controlBluetoothPlayback on a capture
//     session (FEAT-044, ADR 0077, ADR 0125).
//     testNodeMediaPath runs the media path test beside any session
//     (FEAT-042, ADR 0120).
package nodeserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/logging"
	"github.com/KoenigLukas/motif/node-agent/internal/session"
	"github.com/KoenigLukas/motif/node-agent/internal/settings"
)

// BaseURL is the path prefix of the Node API (node-api.yaml "servers").
const BaseURL = "/node/v1"

// MaxBodyBytes is the request body limit of node-api.yaml "Request rules".
const MaxBodyBytes = 64 << 10

// Listener timeouts. The server ends each call within 5 s (NFR-PLAY-002),
// so these only bound slow or idle peers. writeTimeout stays above the 3 s
// controlBluetoothPlayback waits for the phone.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 16 << 10
	shutdownTimeout   = 5 * time.Second
)

// Status is the node state the listener answers from, read per request.
type Status struct {
	// SpeakerID is the speaker ID from registration, "" before it.
	SpeakerID string
	// Paired is true once the node holds a node credential.
	Paired bool
	// PinnedControllerFingerprint is the pinned server control key
	// ("sha256:<hex>" of its SPKI), "" until pinned.
	PinnedControllerFingerprint string
}

// Options configures a Server.
type Options struct {
	// Identity is the node key, served as the TLS server certificate.
	Identity *identity.Identity
	// Status returns the current node state. It is called on every request
	// and must be safe for concurrent use.
	Status func() Status
	// Settings holds the selected output and the volume. It must be set.
	Settings *settings.Store
	// Outputs is the /proc/asound tree the outputs are listed from on every
	// call (os.DirFS("/proc/asound")); nil lists none.
	Outputs fs.FS
	// Sessions holds the node's local session (*session.Manager). nil: the
	// node is always idle and prepareNodeSession and stopNodeSession answer
	// 500 internal_error as not available.
	Sessions Sessions
	// CheckMediaClient confirms that the installed media client is the
	// release the agent supports (media.Supervisor.CheckVersion, ADR 0076
	// point 3); prepareNodeSession runs it each time. nil makes
	// prepareNodeSession not available.
	CheckMediaClient func(ctx context.Context) error
	// TestMediaPath runs testNodeMediaPath (media.Supervisor.TestPath,
	// ADR 0120); nil makes the operation not available.
	TestMediaPath func(ctx context.Context, t nodeapi.MediaPathTestRequest) (nodeapi.MediaPathTestResult, error)
	// Logs holds the recent log lines readNodeLogs serves; nil serves none.
	Logs *logging.Sink
	// AgentVersion is reported by getNodeStatus (at most 64 characters).
	AgentVersion string
	// Logger receives request failures; nil discards them.
	Logger *slog.Logger
	// ControllerPerMinute and OthersPerMinute are the request rates per
	// source address and minute of the pinned server control key and of
	// every other caller (NFR-SEC-001); 0 means DefaultControllerPerMinute
	// and DefaultOthersPerMinute.
	ControllerPerMinute, OthersPerMinute int

	// now is the limiters' clock; nil is time.Now (tests set it).
	now func() time.Time
}

// Sessions is the session part of the agent the handlers drive;
// *session.Manager implements it.
type Sessions interface {
	Prepare(req session.Request) (nodeapi.LocalSession, error)
	// Repeat answers req as Prepare when the node holds req's session
	// (same sessionId and runtimeId), else reports !held.
	Repeat(req session.Request) (ls nodeapi.LocalSession, held bool, err error)
	Stop(sessionID common.Id, idleVolume *int) error
	SetVolume(binding *common.SessionBinding, level int) (int, error)
	Holds() bool
	Status() session.Status
	// CaptureSupported reports whether the node has a Bluetooth controller
	// for the capture role (ADR 0077).
	CaptureSupported() bool
	// AnswerPairing applies answerBluetoothPairing (FR-AUDIO-002).
	AnswerPairing(sessionID common.Id, b common.SessionBinding, attempt common.Id, accept bool) error
	// ControlPlayback applies controlBluetoothPlayback (FR-AUDIO-023).
	ControlPlayback(ctx context.Context, sessionID common.Id, b common.SessionBinding, action nodeapi.BluetoothControl) error
}

var _ Sessions = (*session.Manager)(nil)

// Server is the Node API listener.
type Server struct {
	opts    Options
	log     *slog.Logger
	handler http.Handler

	controller, others *sourceLimiter
}

// New builds a Server. Identity and Status must be set.
func New(opts Options) *Server {
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	now := opts.now
	if now == nil {
		now = time.Now
	}
	s := &Server{
		opts: opts, log: log,
		controller: newSourceLimiter(orDefault(opts.ControllerPerMinute, DefaultControllerPerMinute), now),
		others:     newSourceLimiter(orDefault(opts.OthersPerMinute, DefaultOthersPerMinute), now),
	}
	s.handler = s.buildHandler()
	return s
}

// TLSConfig is the listener's TLS configuration: TLS 1.3 only, the node
// identity as the certificate, the client certificate requested but not
// verified at the TLS layer (authenticate checks the pin).
func (s *Server) TLSConfig() *tls.Config {
	cert := s.opts.Identity.TLSCertificate()
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequestClientCert,
	}
}

// Handler is the HTTP handler behind TLS. It expects r.TLS to be set by
// the TLS listener; a request without it is unauthenticated.
func (s *Server) Handler() http.Handler { return s.handler }

// Serve listens on addr and serves until ctx ends, then shuts down
// gracefully. It returns nil after a shutdown caused by ctx.
func (s *Server) Serve(ctx context.Context, addr string) error {
	var lc net.ListenConfig
	// ctx ends the serving, not the listen call.
	ln, err := lc.Listen(context.WithoutCancel(ctx), "tcp", addr)
	if err != nil {
		return fmt.Errorf("node api listener: %w", err)
	}
	return s.ServeListener(ctx, ln)
}

// ServeListener is Serve on an open TCP listener, which it closes.
func (s *Server) ServeListener(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.handler,
		TLSConfig:         s.TLSConfig(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		// Failed handshakes (scanners, foreign keys) are routine.
		ErrorLog:    slog.NewLogLogger(s.log.Handler(), slog.LevelDebug),
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(ln, "", "") }()
	select {
	case err := <-done:
		return fmt.Errorf("node api: %w", err)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
		if serr := <-done; serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			s.log.Debug("node api serve after close", "err", serr)
		}
		return fmt.Errorf("node api shutdown: %w", err)
	}
	if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("node api: %w", err)
	}
	return nil
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		s.writeError(w, codeNotFound, "No such operation.", true)
	})
	strict := nodeapi.NewStrictHandlerWithOptions(&handlers{s: s}, nil, nodeapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			s.log.Debug("node api request rejected", "err", err)
			s.writeError(w, codeInvalidRequest, "The request is malformed.", true)
		},
		ResponseErrorHandlerFunc: s.responseError,
	})
	nodeapi.HandlerWithOptions(&guard{s: s, next: strict}, nodeapi.StdHTTPServerOptions{
		BaseURL:    BaseURL,
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			s.log.Debug("node api parameter rejected", "err", err)
			s.writeError(w, codeInvalidRequest, "A path or query parameter is malformed.", true)
		},
	})
	return s.limit(s.authenticate(mux))
}

// orDefault is n when positive, else def.
func orDefault(n, def int) int {
	if n > 0 {
		return n
	}
	return def
}

// authenticate lets through only the pinned server control key
// (ADR 0015, FR-SEC-003, NFR-AUDIO-003).
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.controllerAllowed(r) {
			s.writeError(w, codeUnauthenticated, "No valid controller key.", false)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) controllerAllowed(r *http.Request) bool {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return false
	}
	pin := s.opts.Status().PinnedControllerFingerprint
	return pin != "" && identity.SPKIFingerprint(r.TLS.PeerCertificates[0]) == pin
}
