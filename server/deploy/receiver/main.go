// Command receiver (image motif-receiver) runs several snapclient instances on
// demand, each writing what it receives to a capture file, controlled over a
// small HTTP test interface (FEAT-040.7, ADR 0073 point 8). node-sim stands in
// for a real node's audio through it, and end-to-end tests read the captures.
//
// Test infrastructure only: never shipped, no authentication. It listens
// inside the integration stack's network and is not published.
//
//	receiver -listen :9091 -captures /captures -snapclient snapclient
//
// Interface:
//
//	POST   /clients            {"hostId":"<32 hex>","host":"audio","port":1704}  201, 200 if running, 400
//	DELETE /clients/{hostId}   SIGKILL the process, keep the capture             204, 404
//	GET    /clients            [{hostId, running, startedAt, captureBytes}]
//	GET    /captures/{hostId}  raw capture bytes                                 200, 404
//	DELETE /captures/{hostId}  truncate the capture                              204, 404
//	GET    /healthz            200
//
// A crashed snapclient is not restarted: it shows running:false and the test
// decides. A POST for a client that is not running starts it again.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
)

// hostIDRe is SessionTransport.mediaClientId of node-api.yaml.
var hostIDRe = nodeapi.RuleSessionTransportMediaClientId

// validHost reports whether h is a SessionTransport.host of node-api.yaml
// that starts with a letter or digit, so it can never be read as an option.
func validHost(h string) bool {
	return len(h) >= nodeapi.RuleSessionTransportHostMinLength &&
		len(h) <= nodeapi.RuleSessionTransportHostMaxLength &&
		nodeapi.RuleSessionTransportHost.MatchString(h) &&
		h[0] != '-' && h[0] != '.'
}

// Process is a running snapclient.
type Process interface {
	// Kill sends SIGKILL.
	Kill() error
	// Done is closed when the process has exited.
	Done() <-chan struct{}
}

// Starter starts snapclient for one client. captureFile is the file it writes.
type Starter func(hostID, host string, port int, captureFile string) (Process, error)

type client struct {
	proc      Process
	startedAt time.Time
}

// Server is the HTTP test interface.
type Server struct {
	dir   string
	start Starter
	now   func() time.Time

	mu      sync.Mutex
	clients map[string]*client
}

// NewServer returns a server writing captures into dir.
func NewServer(dir string, start Starter) *Server {
	return &Server{dir: dir, start: start, now: time.Now, clients: map[string]*client{}}
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /clients", s.startClient)
	mux.HandleFunc("GET /clients", s.listClients)
	mux.HandleFunc("DELETE /clients/{hostId}", s.killClient)
	mux.HandleFunc("GET /captures/{hostId}", s.readCapture)
	mux.HandleFunc("DELETE /captures/{hostId}", s.truncateCapture)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux
}

// Shutdown kills every child process.
func (s *Server) Shutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.clients {
		_ = c.proc.Kill()
	}
}

func (s *Server) capturePath(hostID string) string { return filepath.Join(s.dir, hostID+".pcm") }

func running(p Process) bool {
	select {
	case <-p.Done():
		return false
	default:
		return true
	}
}

func (s *Server) startClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostID string `json:"hostId"`
		Host   string `json:"host"`
		Port   int    `json:"port"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "bad JSON body", http.StatusBadRequest)
		return
	}
	if req.Host == "" {
		req.Host = "audio"
	}
	if req.Port == 0 {
		req.Port = 1704
	}
	if !hostIDRe.MatchString(req.HostID) {
		http.Error(w, "hostId must match ^[0-9a-f]{32}$", http.StatusBadRequest)
		return
	}
	if !validHost(req.Host) || req.Port < nodeapi.RuleSessionTransportPortMinimum || req.Port > nodeapi.RuleSessionTransportPortMaximum {
		http.Error(w, "bad host or port", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.clients[req.HostID]; ok && running(c.proc) {
		w.WriteHeader(http.StatusOK)
		return
	}
	p, err := s.start(req.HostID, req.Host, req.Port, s.capturePath(req.HostID))
	if err != nil {
		slog.Error("start snapclient", "hostId", req.HostID, "err", err)
		http.Error(w, "cannot start snapclient", http.StatusInternalServerError)
		return
	}
	s.clients[req.HostID] = &client{proc: p, startedAt: s.now().UTC()}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) killClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hostId")
	s.mu.Lock()
	c, ok := s.clients[id]
	s.mu.Unlock()
	if !ok {
		http.Error(w, "unknown client", http.StatusNotFound)
		return
	}
	_ = c.proc.Kill()
	w.WriteHeader(http.StatusNoContent)
}

type clientInfo struct {
	HostID       string    `json:"hostId"`
	Running      bool      `json:"running"`
	StartedAt    time.Time `json:"startedAt"`
	CaptureBytes int64     `json:"captureBytes"`
}

func (s *Server) listClients(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := make([]clientInfo, 0, len(s.clients))
	for id, c := range s.clients {
		info := clientInfo{HostID: id, Running: running(c.proc), StartedAt: c.startedAt}
		if fi, err := os.Stat(s.capturePath(id)); err == nil {
			info.CaptureBytes = fi.Size()
		}
		out = append(out, info)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) readCapture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hostId")
	if !hostIDRe.MatchString(id) {
		http.Error(w, "no capture", http.StatusNotFound)
		return
	}
	f, err := os.Open(s.capturePath(id))
	if err != nil {
		http.Error(w, "no capture", http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, f)
}

func (s *Server) truncateCapture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("hostId")
	if !hostIDRe.MatchString(id) {
		http.Error(w, "no capture", http.StatusNotFound)
		return
	}
	if err := os.Truncate(s.capturePath(id), 0); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "no capture", http.StatusNotFound)
			return
		}
		http.Error(w, "cannot truncate", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type execProc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *execProc) Kill() error           { return p.cmd.Process.Kill() }
func (p *execProc) Done() <-chan struct{} { return p.done }

// execStarter runs the snapclient binary. The arguments are built from values
// already validated by the handler. mode=a keeps the file open for appending,
// so truncating a capture while a client runs does not leave a hole.
func execStarter(bin string) Starter {
	return func(hostID, host string, port int, captureFile string) (Process, error) {
		cmd := exec.Command(bin, //nolint:gosec // bin is the -snapclient flag of a test tool; the other arguments are validated by the handler
			"--hostID", hostID,
			"-h", host,
			"-p", strconv.Itoa(port),
			"--player", "file:filename="+captureFile+",mode=a",
			"--mixer", "software:poly:2", // the Pi's volume curve (ADR 0076)
			"--logsink", "stderr")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		p := &execProc{cmd: cmd, done: make(chan struct{})}
		go func() {
			err := cmd.Wait()
			slog.Info("snapclient exited", "hostId", hostID, "err", err)
			close(p.done)
		}()
		return p, nil
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "receiver:", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", ":9091", "address of the HTTP test interface")
	dir := flag.String("captures", "/captures", "directory of the capture files")
	bin := flag.String("snapclient", "snapclient", "snapclient binary")
	flag.Parse()

	if err := os.MkdirAll(*dir, 0o750); err != nil {
		return err
	}
	s := NewServer(*dir, execStarter(*bin))
	srv := &http.Server{Addr: *listen, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("receiver listening", "addr", *listen)

	select {
	case err := <-errc:
		s.Shutdown()
		return err
	case <-ctx.Done():
	}
	sc, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(sc)
	s.Shutdown()
	return nil
}
