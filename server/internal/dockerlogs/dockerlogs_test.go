package dockerlogs

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// docker is a Docker socket with a container of motif and one of another project.
type docker struct {
	mu    sync.Mutex
	asked []string
}

func (d *docker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.asked = append(d.asked, r.Method+" "+r.URL.Path+" "+r.URL.Query().Get("filters"))
	d.mu.Unlock()
	if r.Header.Get("Upgrade") != "" {
		w.WriteHeader(http.StatusTeapot)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/v1.51") {
	case "/containers/ours/json":
		_, _ = io.WriteString(w, `{"Id":"ours","Name":"/motif-server-1","Path":"/motif-server","Config":{"Image":"motif-server","Env":["PASSWORD=secret"],"Labels":{"com.docker.compose.project":"motif","com.docker.compose.service":"server"}}}`)
	case "/containers/other/json":
		_, _ = io.WriteString(w, `{"Id":"other","Config":{"Labels":{"com.docker.compose.project":"bank"}}}`)
	case "/containers/ours/logs":
		_, _ = io.WriteString(w, "a line")
		w.(http.Flusher).Flush() //nolint:forcetypeassert // the server's
		<-r.Context().Done()     // the container runs on
	case "/_ping", "/version", "/events", "/containers/json":
		_, _ = io.WriteString(w, "[]")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// filter returns a client of a filter for the project motif.
func filter(t *testing.T, d *docker) (client *http.Client, socket string) {
	t.Helper()
	dir := t.TempDir()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(dir, "docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: d, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	socket = filepath.Join(dir, "logs.sock")
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() {
		ended <- New(filepath.Join(dir, "docker.sock"), "motif", slog.New(slog.DiscardHandler)).Serve(ctx, socket)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	for Answers(ctx, socket) != nil {
		if ctx.Err() != nil {
			t.Fatal("the filter does not answer")
		}
		time.Sleep(time.Millisecond)
	}
	return &http.Client{Transport: unixTransport(socket)}, socket
}

func ask(t *testing.T, c *http.Client, method, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://docker"+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if strings.HasSuffix(path, "/logs") && resp.StatusCode == http.StatusOK {
		line := make([]byte, len("a line")) // it must come although the answer goes on
		_, err := io.ReadFull(resp.Body, line)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(line)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// Verifies: NFR-SEC-005 (the log collector can read the containers of motif and their output; nothing of
// others, nothing that changes something, and no value of an environment)
func TestOnlyTheLogsOfTheProject(t *testing.T) {
	t.Parallel()
	d := &docker{}
	c, _ := filter(t, d)
	for path, want := range map[string]string{
		"/_ping": "[]", "/v1.51/version": "[]", "/v1.51/containers/json": "[]", "/containers/ours/logs": "a line", "/v1.51/containers/ours/logs": "a line",
	} {
		if status, body := ask(t, c, http.MethodGet, path); status != http.StatusOK || body != want {
			t.Errorf("%s: %d %q", path, status, body)
		}
	}
	status, body := ask(t, c, http.MethodGet, "/v1.51/containers/ours/json")
	var about described
	if err := json.Unmarshal([]byte(body), &about); err != nil || status != http.StatusOK {
		t.Fatalf("a container of motif: %d %v", status, err)
	}
	if about.Name != "/motif-server-1" || about.Config.Labels["com.docker.compose.service"] != "server" || strings.Contains(body, "secret") {
		t.Errorf("a container of motif: %s", body)
	}
	for _, path := range []string{"/containers/other/json", "/v1.51/containers/other/logs", "/containers/none/json"} {
		if status, _ := ask(t, c, http.MethodGet, path); status != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, status)
		}
	}
	d.mu.Lock()
	d.asked = nil
	d.mu.Unlock()
	for _, request := range [][2]string{
		{http.MethodPost, "/containers/create"}, {http.MethodPost, "/containers/ours/exec"}, {http.MethodDelete, "/containers/ours"},
		{http.MethodPost, "/containers/ours/logs"}, {http.MethodGet, "/images/json"}, {http.MethodGet, "/containers/ours/archive"},
		{http.MethodGet, "/containers/ours/../other/logs"}, {http.MethodGet, "/containers/..%2Fours/json"}, {http.MethodGet, "/v1.51//containers/json"}, {http.MethodGet, "/"},
	} {
		if status, _ := ask(t, c, request[0], request[1]); status != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", request, status)
		}
	}
	if len(d.asked) != 0 {
		t.Errorf("refused requests reached Docker: %q", d.asked)
	}
}

// Verifies: NFR-SEC-005 (a list or an event is only of motif's containers, whatever else is asked for)
func TestListsAreLimitedToTheProject(t *testing.T) {
	t.Parallel()
	d := &docker{}
	c, _ := filter(t, d)
	for _, path := range []string{"/containers/json", "/v1.51/events?filters=%7B%22label%22%3A%5B%22a%3Db%22%5D%7D", "/containers/json?filters=null", "/events?filters=1&filters=%7B%7D"} {
		status, _ := ask(t, c, http.MethodGet, path)
		if strings.Contains(path, "filters=null") || strings.Contains(path, "filters=1") {
			if status != http.StatusBadRequest {
				t.Errorf("%s: %d, want 400", path, status)
			}
			continue
		}
		if status != http.StatusOK {
			t.Errorf("%s: %d", path, status)
		}
	}
	for _, want := range []string{
		`GET /containers/json {"label":["com.docker.compose.project=motif"]}`,
		`GET /v1.51/events {"label":["a=b","com.docker.compose.project=motif"]}`,
	} {
		if !slices.Contains(d.asked, want) {
			t.Errorf("Docker was not asked %s, but %q", want, d.asked)
		}
	}
}

// Verifies: NFR-OPS-002 (without Docker the check fails, and a socket that a crash left does not matter)
func TestCheckNeedsDocker(t *testing.T) {
	t.Parallel()
	_, socket := filter(t, &docker{})
	if err := Answers(t.Context(), socket); err != nil {
		t.Error(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	socket = filepath.Join(dir, "logs.sock")
	old, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	old.SetUnlinkOnClose(false)
	_ = old.Close()
	ended := make(chan error, 1)
	go func() {
		ended <- New(filepath.Join(dir, "missing.sock"), "motif", slog.New(slog.DiscardHandler)).Serve(ctx, socket)
	}()
	for {
		err := Answers(ctx, socket)
		if err == nil {
			t.Fatal("the check passes without Docker")
		}
		if strings.Contains(err.Error(), "502") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
