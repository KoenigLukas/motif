package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
)

// pipeListener joins a client and a server in memory, so that both live in a
// synctest bubble and the real timeouts pass at once.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error   { close(l.closed); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "unix"} }

// serve runs h until stop and returns a client for it. After stop, the client
// finds nobody.
func serve(h http.Handler) (client *Client, stop func()) {
	l := &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: time.Minute,
		ErrorLog:          slog.NewLogLogger(slog.DiscardHandler, slog.LevelError),
	}
	go func() { _ = srv.Serve(l) }()
	return newClient(l.dial), func() {
		_ = srv.Close()
		// The server lingers half a second on a connection it closes, and the
		// bubble must not end before it.
		time.Sleep(time.Second)
	}
}

func (l *pipeListener) dial(ctx context.Context) (net.Conn, error) {
	ours, theirs := net.Pipe()
	select {
	case l.conns <- theirs:
		return ours, nil
	case <-l.closed:
		return nil, errors.New("connection refused")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Verifies: FR-OPS-002
func TestClientMapsBadAnswers(t *testing.T) {
	const secret = "s3cret-key"
	id := uuid.MustParse(testID)
	echo := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.WriteHeader(status)
			_, _ = w.Write(body)
		}
	}
	picture := func(data []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }
	}
	garbled := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		_, _ = conn.Write(append(body, "\r\n\r\n"...))
		_ = conn.Close()
	}
	putKey := func(ctx context.Context, c *Client) error { return c.PutKey(ctx, secret) }
	cover := func(ctx context.Context, c *Client) error { _, err := c.Cover(ctx, id); return err }
	for name, tc := range map[string]struct {
		answer http.HandlerFunc
		call   func(context.Context, *Client) error
		want   error
	}{
		"failure":         {echo(500), putKey, ErrFailed},
		"refusal":         {echo(400), putKey, ErrInvalid},
		"redirect":        {echo(302), putKey, ErrFailed},
		"unknown":         {echo(404), func(ctx context.Context, c *Client) error { return c.Forget(ctx, id) }, ErrNotFound},
		"not HTTP":        {garbled, putKey, ErrUnavailable},
		"silence":         {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, func(ctx context.Context, c *Client) error { return c.DeleteKey(ctx) }, ErrUnavailable},
		"cover too large": {picture(append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, MaxCoverBytes)...)), cover, ErrFailed},
		"cover is a page": {picture([]byte("<html>")), cover, ErrFailed},
		"malformed key":   {echo(204), func(ctx context.Context, c *Client) error { return c.PutKey(ctx, secret+" ") }, ErrInvalid},
		"volume of 101":   {echo(204), func(ctx context.Context, c *Client) error { return c.Command(ctx, id, VolumeCommand(101)) }, ErrInvalid},
		"receiver twice": {echo(204), func(ctx context.Context, c *Client) error {
			return c.PutReceivers(ctx, []WantedReceiver{{id, "a"}, {id, "b"}}, nil)
		}, ErrInvalid},
		"too many kept": {echo(204), func(ctx context.Context, c *Client) error {
			return c.PutReceivers(ctx, nil, slices.Repeat([]uuid.UUID{id}, MaxKept+1))
		}, ErrInvalid},
		"the largest set": {echo(204), func(ctx context.Context, c *Client) error {
			set := make([]WantedReceiver, MaxReceivers)
			for i := range set {
				set[i] = WantedReceiver{uuid.New(), strings.Repeat("<", 200)}
			}
			err := c.PutReceivers(ctx, set, slices.Repeat([]uuid.UUID{id}, MaxKept))
			body, _ := json.Marshal(receiversRequest{Receivers: set, Keep: slices.Repeat([]uuid.UUID{id}, MaxKept)})
			if len(body) > maxReceiversBytes {
				return errors.New("above the limit of the handler")
			}
			return err
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, stop := serve(tc.answer)
				defer stop()
				err := tc.call(t.Context(), client)
				if !errors.Is(err, tc.want) {
					t.Errorf("got %v, want %v", err, tc.want)
				}
				if err != nil && strings.Contains(err.Error(), secret) {
					t.Errorf("the key is in the error %q", err)
				}
			})
		})
	}
	t.Run("caller gives up", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		client := ClientFor("/nonexistent/service.sock")
		if err := client.DeleteKey(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnavailable) {
			t.Errorf("got %v, want the caller's cancellation", err)
		}
		if err := client.DeleteKey(t.Context()); !errors.Is(err, ErrUnavailable) {
			t.Errorf("no socket: got %v, want ErrUnavailable", err)
		}
	})
}

// failing is a service whose every request fails with the key in the error.
type failing struct {
	*Publisher
	reached int
}

func (f *failing) fail() error {
	f.reached++
	return errors.New("soloist said s3cret-key")
}
func (f *failing) PutReceivers(context.Context, []WantedReceiver, []uuid.UUID) error { return f.fail() }
func (f *failing) PutKey(context.Context, Key) error                                 { return f.fail() }
func (f *failing) DeleteKey(context.Context) error                                   { return f.fail() }
func (f *failing) Command(context.Context, uuid.UUID, Command) error                 { return f.fail() }
func (f *failing) Forget(context.Context, uuid.UUID) error                           { return f.fail() }
func (f *failing) Cover(context.Context, uuid.UUID) (Cover, error)                   { return Cover{}, f.fail() }

// Verifies: FR-OPS-002
func TestHandlerRefusesBeforeTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		service := &failing{Publisher: NewPublisher(Snapshot{})}
		client, stop := serve(NewHandler(service, slog.New(slog.NewJSONHandler(&log, nil))))
		defer stop()
		for _, tc := range []struct {
			method, path, body string
			status             int
		}{
			{"PUT", "/receivers", `{}`, 400},
			{"PUT", "/receivers", `{"receivers":[]}`, 400}, // would remove every sign-in
			{"PUT", "/receivers", `{"receivers":[],"keep":null}`, 400},
			{"PUT", "/receivers", `{"keep":[]}`, 400},
			{"PUT", "/receivers", `{"receivers":[],"keep":["` + uuid.Nil.String() + `"]}`, 400},
			{"PUT", "/receivers", `{"receivers":[{"id":"` + testID + `","name":""}],"keep":[]}`, 400},
			{"PUT", "/receivers", strings.Repeat(" ", maxReceiversBytes+1), 413},
			{"PUT", "/key", `{"key":"s3cret-key"`, 400},
			{"PUT", "/key", `{"key":"s3cret-key with spaces"}`, 400},
			{"PUT", "/key", strings.Repeat(" ", maxSmallBytes+1), 413},
			{"POST", "/receivers/x/commands", `{"command":"play"}`, 400},
			{"POST", "/receivers/" + testID + "/commands", `{"command":"dance"}`, 400},
			{"POST", "/receivers/" + testID + "/commands", `{"command":"set_volume"}`, 400},
			{"POST", "/receivers/" + testID + "/commands", `{"command":"play","volume":3}`, 400},
			{"POST", "/receivers/x/forget", ``, 400},
			{"GET", "/covers/x", ``, 400},
			{"GET", "/key", ``, 405},
		} {
			req, err := http.NewRequestWithContext(t.Context(), tc.method, "http://spotify"+tc.path, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.http.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Errorf("%s %s %.60s: status %d, want %d", tc.method, tc.path, tc.body, resp.StatusCode, tc.status)
			}
		}
		if service.reached != 0 {
			t.Errorf("%d refused requests reached the service", service.reached)
		}
		if err := client.PutKey(t.Context(), "s3cret-key"); !errors.Is(err, ErrFailed) {
			t.Errorf("a failing service: got %v, want ErrFailed", err)
		}
		if service.reached != 1 || log.Len() == 0 || strings.Contains(log.String(), "s3cret-key") {
			t.Errorf("reached %d times, log: %s", service.reached, log.String())
		}
	})
}
