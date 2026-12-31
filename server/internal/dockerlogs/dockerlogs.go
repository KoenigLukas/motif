// Package dockerlogs stands between the log collector and the Docker socket
// (ADR 0187). Whoever may use that socket controls the machine; behind this
// filter one can only read, and only what the containers of one Compose project
// print: which of them there are, when they start and stop, and their output.
package dockerlogs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"slices"
	"time"
)

const (
	projectLabel = "com.docker.compose.project"
	// answerTimeout bounds the short questions; the output of a container and the
	// events go on for as long as the collector listens.
	answerTimeout = 10 * time.Second
	maxAnswer     = 4 << 20
	// socketMode lets the collector's user connect. Only the two containers have
	// the folder of the socket.
	socketMode = 0o666
)

// path is a request of the Docker API: a version, which the client chooses, and
// one of the few things that can be asked here.
var path = regexp.MustCompile(`^(/v[0-9]+\.[0-9]+)?(/_ping|/version|/events|/containers/json|/containers/([a-zA-Z0-9][a-zA-Z0-9_.-]*)/(json|logs))$`)

// Filter answers the questions of a log collector.
type Filter struct {
	project string
	log     *slog.Logger
	docker  http.RoundTripper
	proxy   *httputil.ReverseProxy
}

// New returns a filter for the containers of a Compose project that asks the
// Docker socket at docker.
func New(docker, project string, log *slog.Logger) *Filter {
	t := unixTransport(docker)
	return &Filter{project: project, log: log, docker: t, proxy: &httputil.ReverseProxy{
		Transport:     t,
		FlushInterval: -1, // each line at once
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.Header = http.Header{} // nothing that would turn the answer into a connection to Docker
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "http", "docker", "docker"
		},
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}}
}

func unixTransport(socket string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
}

func (f *Filter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m := path.FindStringSubmatch(r.URL.Path)
	if m == nil || r.Method != http.MethodGet && (r.Method != http.MethodHead || m[2] != "/_ping") {
		f.log.LogAttrs(r.Context(), slog.LevelWarn, "request refused", slog.String("method", r.Method), slog.String("path", r.URL.Path))
		refuse(w, http.StatusForbidden, "only the logs of motif can be read here")
		return
	}
	r.Body, r.ContentLength = http.NoBody, 0
	version, container, what := m[1], m[3], m[4]
	switch {
	case container != "":
		about, status, err := f.inspect(r.Context(), version, container)
		switch {
		case err != nil:
			f.log.LogAttrs(r.Context(), slog.LevelWarn, "docker did not answer", slog.String("error", err.Error()))
			refuse(w, http.StatusBadGateway, "Docker did not answer")
			return
		case status != http.StatusOK || about.Config.Labels[projectLabel] != f.project:
			refuse(w, http.StatusNotFound, "No such container: "+container)
			return
		case what == "json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(about) // the collector is gone
			return
		}
	case m[2] == "/events", m[2] == "/containers/json":
		query, err := f.ownOnly(r.URL.Query())
		if err != nil {
			refuse(w, http.StatusBadRequest, err.Error())
			return
		}
		r.URL.RawQuery = query.Encode()
	}
	f.proxy.ServeHTTP(w, r)
}

// described is what the collector learns about one. Docker also tells how it
// was started, with the values of its environment, which can hold secrets.
type described struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Created string `json:"Created"`
	Image   string `json:"Image"`
	Config  struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
		TTY    bool              `json:"Tty"`
	} `json:"Config"`
}

func (f *Filter) inspect(ctx context.Context, version, id string) (c described, status int, err error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+version+"/containers/"+id+"/json", http.NoBody) //nolint:gosec // G704: the host is a fixed socket, and the ID is letters and digits (paths)
	if err != nil {
		return c, 0, fmt.Errorf("ask about a container: %w", err)
	}
	resp, err := f.docker.RoundTrip(req)
	if err != nil {
		return c, 0, fmt.Errorf("ask about a container: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return c, resp.StatusCode, nil
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxAnswer)).Decode(&c); err != nil {
		return c, 0, fmt.Errorf("read about a container: %w", err)
	}
	return c, resp.StatusCode, nil
}

// ownOnly adds the project to the filters of a question about containers.
func (f *Filter) ownOnly(query url.Values) (url.Values, error) {
	filters := map[string][]string{}
	if given := query.Get("filters"); given != "" {
		if err := json.Unmarshal([]byte(given), &filters); err != nil || filters == nil {
			return nil, errors.New("the filters are not lists of texts")
		}
	}
	filters["label"] = append(slices.Clone(filters["label"]), projectLabel+"="+f.project)
	text, err := json.Marshal(filters)
	if err != nil {
		return nil, fmt.Errorf("write the filters: %w", err)
	}
	query.Set("filters", string(text))
	return query, nil
}

func refuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message}) // as Docker answers
}

// Serve answers at a socket until ctx ends.
func (f *Filter) Serve(ctx context.Context, socket string) error {
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) { // one that a crash left
		return fmt.Errorf("remove the old socket: %w", err)
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if err := os.Chmod(socket, socketMode); err != nil {
		_ = l.Close()
		return fmt.Errorf("open the socket to the collector: %w", err)
	}
	srv := &http.Server{Handler: f, ReadHeaderTimeout: answerTimeout, ErrorLog: slog.NewLogLogger(f.log.Handler(), slog.LevelDebug)}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// Answers asks the filter at socket whether it reaches Docker.
func Answers(ctx context.Context, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/_ping", http.NoBody)
	if err != nil {
		return fmt.Errorf("ask: %w", err)
	}
	resp, err := unixTransport(socket).RoundTrip(req)
	if err != nil {
		return fmt.Errorf("ask: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker did not answer: %s", resp.Status)
	}
	return nil
}
