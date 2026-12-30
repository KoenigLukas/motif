// Command stackcontrol is the stack-control sidecar of the integration stack
// (docs/integration.md, I0.1): a tiny HTTP service that lets the browser tests
// stop and start the database and restart the server, which no App API
// operation can do.
//
// It exists only in the Compose project motif-integration (compose.integration.yaml),
// listens on the project's own network and is never published. It has no
// authentication and mounts the Docker socket, so it must never run in
// staging or production. Test infrastructure only (ADR 0027).
//
//	POST /database/stop     stops the database container; returns once stopped
//	POST /database/start    starts it; returns once it is healthy
//	POST /server/restart    restarts the server container; returns once it
//	                        runs again (readiness may still be pending)
//	POST /library/folders, /library/files/remove, /library/folders/hide and
//	     /library/folders/unhide  library fixtures (library.go, I6.1)
//	/spotify/...            the phones of the fake Spotify service: the rest of
//	                        the path goes to its control (deploy/fakesoloist/phone.go),
//	                        which also gives the answer
//	GET  /health            200 {"ok":true}
//
// Every other answer is JSON: {"ok":true} or {"ok":false,"error":"..."}.
// `stackcontrol healthcheck` calls /health for the container health check.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"

	"github.com/KoenigLukas/motif/server/deploy/internal/envvar"
)

const (
	defaultProject = "motif-integration"
	defaultSocket  = "/var/run/docker.sock"
	listenAddr     = ":8080"
	stopGrace      = 10 // seconds the engine waits before it kills a container
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthcheck("http://127.0.0.1" + listenAddr + "/health"); err != nil {
			fmt.Fprintf(os.Stderr, "stackcontrol: %v\n", err)
			os.Exit(1)
		}
		return
	}
	project := envvar.Or("MOTIF_CONTROL_PROJECT", defaultProject)
	eng := &dockerEngine{
		project: project,
		client: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", envvar.Or("MOTIF_CONTROL_DOCKER_SOCKET", defaultSocket))
			},
		}},
	}
	lib := newLibrary(envvar.Or("MOTIF_CONTROL_LIBRARY_DIR", defaultLibraryDir))
	if err := lib.generate(); err != nil {
		fmt.Fprintf(os.Stderr, "stackcontrol: library fixtures: %v\n", err)
		os.Exit(1)
	}
	h, err := withSpotify(newHandlerWithLibrary(eng, time.Second, 120*time.Second, lib), os.Getenv("MOTIF_CONTROL_SPOTIFY_URL"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "stackcontrol: MOTIF_CONTROL_SPOTIFY_URL: %v\n", err)
		os.Exit(1)
	}
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "stackcontrol: %v\n", err)
		os.Exit(1)
	}
}

func healthcheck(target string) error {
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(target) //nolint:noctx // a one-shot check with a client timeout.
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health answered %d", resp.StatusCode)
	}
	return nil
}

// state is the part of a container's state the handlers wait on.
type state struct {
	Running    bool
	Restarting bool
	// Health is "healthy", "starting", "unhealthy", or "" without a health check.
	Health string
}

// engine is the part of the Docker Engine API the sidecar uses. The
// services are Compose service names of the project.
type engine interface {
	stop(ctx context.Context, service string) error
	start(ctx context.Context, service string) error
	restart(ctx context.Context, service string) error
	inspect(ctx context.Context, service string) (state, error)
}

type handler struct {
	eng      engine
	interval time.Duration // between two state polls
	timeout  time.Duration // how long a call waits for its end state
}

func newHandler(eng engine, interval, timeout time.Duration) http.Handler {
	return newHandlerWithLibrary(eng, interval, timeout, nil)
}

// newHandlerWithLibrary also serves the /library endpoints when lib is not nil.
func newHandlerWithLibrary(eng engine, interval, timeout time.Duration, lib *library) http.Handler {
	h := &handler{eng: eng, interval: interval, timeout: timeout}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { reply(w, http.StatusOK, nil) })
	mux.HandleFunc("POST /database/stop", h.databaseStop)
	mux.HandleFunc("POST /database/start", h.databaseStart)
	mux.HandleFunc("POST /server/restart", h.serverRestart)
	if lib != nil {
		libraryRoutes(mux, lib)
	}
	return mux
}

// withSpotify passes /spotify/... on to the control of the fake Spotify service at
// target. Without a target there is none.
func withSpotify(h http.Handler, target string) (http.Handler, error) {
	if target == "" {
		return h, nil
	}
	to, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/", h)
	mux.Handle("/spotify/", http.StripPrefix("/spotify", &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) { p.SetURL(to) }}))
	return mux, nil
}

func reply(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	body := map[string]any{"ok": err == nil}
	if err != nil {
		body["error"] = err.Error()
	}
	_ = json.NewEncoder(w).Encode(body)
}

func (h *handler) databaseStop(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	if err := h.eng.stop(ctx, "db"); err != nil {
		reply(w, http.StatusBadGateway, err)
		return
	}
	// The engine's stop call returns after the container exited; the poll
	// confirms the state the caller was promised.
	if err := h.wait(ctx, "db", func(s state) bool { return !s.Running && !s.Restarting }); err != nil {
		reply(w, http.StatusGatewayTimeout, err)
		return
	}
	reply(w, http.StatusOK, nil)
}

func (h *handler) databaseStart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	if err := h.eng.start(ctx, "db"); err != nil {
		reply(w, http.StatusBadGateway, err)
		return
	}
	if err := h.wait(ctx, "db", func(s state) bool { return s.Running && (s.Health == "" || s.Health == "healthy") }); err != nil {
		reply(w, http.StatusGatewayTimeout, err)
		return
	}
	reply(w, http.StatusOK, nil)
}

func (h *handler) serverRestart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	if err := h.eng.restart(ctx, "server"); err != nil {
		reply(w, http.StatusBadGateway, err)
		return
	}
	if err := h.wait(ctx, "server", func(s state) bool { return s.Running && !s.Restarting }); err != nil {
		reply(w, http.StatusGatewayTimeout, err)
		return
	}
	reply(w, http.StatusOK, nil)
}

// wait polls the service until done holds or ctx ends.
func (h *handler) wait(ctx context.Context, service string, done func(state) bool) error {
	t := time.NewTicker(h.interval)
	defer t.Stop()
	for {
		s, err := h.eng.inspect(ctx, service)
		if err != nil {
			return err
		}
		if done(s) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s did not reach the expected state in time (running=%t health=%q)", service, s.Running, s.Health)
		case <-t.C:
		}
	}
}

// dockerEngine talks to the Docker Engine API over the mounted socket.
type dockerEngine struct {
	project string
	client  *http.Client
}

func (d *dockerEngine) call(ctx context.Context, method, path string, query url.Values, okCodes ...int) ([]byte, error) {
	u := "http://docker" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	for _, c := range okCodes {
		if resp.StatusCode == c {
			return body, nil
		}
	}
	return nil, fmt.Errorf("docker %s %s: %d %s", method, path, resp.StatusCode, string(body))
}

// id finds the container of a Compose service of the project, stopped or not.
func (d *dockerEngine) id(ctx context.Context, service string) (string, error) {
	filters, err := json.Marshal(map[string][]string{"label": {
		"com.docker.compose.project=" + d.project,
		"com.docker.compose.service=" + service,
	}})
	if err != nil {
		return "", err
	}
	body, err := d.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}, "filters": {string(filters)}}, http.StatusOK)
	if err != nil {
		return "", err
	}
	var list []struct{ ID string }
	if err := json.Unmarshal(body, &list); err != nil {
		return "", err
	}
	if len(list) != 1 {
		return "", fmt.Errorf("found %d containers for service %s in project %s, want 1", len(list), service, d.project)
	}
	return list[0].ID, nil
}

func (d *dockerEngine) act(ctx context.Context, service, action string, query url.Values) error {
	id, err := d.id(ctx, service)
	if err != nil {
		return err
	}
	// 204 done; 304 already in that state.
	_, err = d.call(ctx, http.MethodPost, "/containers/"+id+"/"+action, query, http.StatusNoContent, http.StatusNotModified)
	return err
}

func (d *dockerEngine) stop(ctx context.Context, service string) error {
	return d.act(ctx, service, "stop", url.Values{"t": {fmt.Sprint(stopGrace)}})
}

func (d *dockerEngine) start(ctx context.Context, service string) error {
	return d.act(ctx, service, "start", nil)
}

func (d *dockerEngine) restart(ctx context.Context, service string) error {
	return d.act(ctx, service, "restart", url.Values{"t": {fmt.Sprint(stopGrace)}})
}

func (d *dockerEngine) inspect(ctx context.Context, service string) (state, error) {
	id, err := d.id(ctx, service)
	if err != nil {
		return state{}, err
	}
	body, err := d.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, http.StatusOK)
	if err != nil {
		return state{}, err
	}
	var v struct {
		State struct {
			Running    bool
			Restarting bool
			Health     *struct{ Status string }
		}
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return state{}, err
	}
	s := state{Running: v.State.Running, Restarting: v.State.Restarting}
	if v.State.Health != nil {
		s.Health = v.State.Health.Status
	}
	return s, nil
}
