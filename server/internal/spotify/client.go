package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// requestTimeout bounds each request, and the wait for the first snapshot of
// the event stream. Deleting the key and forgetting a sign-in wait until
// receivers have stopped.
const requestTimeout = 10 * time.Second

// Client sends the server's requests to the service. It is safe for
// concurrent use. Its errors are those of the protocol, tested with
// errors.Is; none contains the key.
type Client struct {
	http *http.Client
}

// ClientFor returns a client for the service's socket. It connects with each
// request, so the service may start later and restart.
func ClientFor(socketPath string) *Client {
	return newClient(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	})
}

func newClient(dial func(context.Context) (net.Conn, error)) *Client {
	return &Client{http: &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
			// A kept connection would fail the first request after a restart.
			DisableKeepAlives:      true,
			DisableCompression:     true,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// PutReceivers sends the complete set of receivers that should run; the others
// stop, and lose their sign-in unless keep names them. The server uses
// Watcher.SetReceivers, which repeats it when needed.
func (c *Client) PutReceivers(ctx context.Context, set []WantedReceiver, keep []uuid.UUID) error {
	req, err := receiversRequest{Receivers: set, Keep: keep}.check()
	if err != nil {
		return err
	}
	return c.send(ctx, http.MethodPut, "/receivers", req)
}

// PutKey stores the key and starts the download of the receiver software. Call
// it only once the administrator has accepted Spotify's terms.
func (c *Client) PutKey(ctx context.Context, key Key) error {
	if err := key.check(); err != nil {
		return err
	}
	err := c.send(ctx, http.MethodPut, "/key", keyRequest{Key: string(key)})
	if errors.Is(err, ErrUnavailable) {
		// The cause may quote a garbled answer, which could echo the key.
		return ErrUnavailable
	}
	return err
}

// DeleteKey stops every receiver and removes the key and all sign-ins.
func (c *Client) DeleteKey(ctx context.Context) error {
	return c.send(ctx, http.MethodDelete, "/key", nil)
}

// Command sends one command to a receiver.
func (c *Client) Command(ctx context.Context, receiver uuid.UUID, cmd Command) error {
	if err := cmd.check(); err != nil {
		return err
	}
	return c.send(ctx, http.MethodPost, "/receivers/"+receiver.String()+"/commands", cmd)
}

// Forget removes the sign-in of a receiver and restarts it.
func (c *Client) Forget(ctx context.Context, receiver uuid.UUID) error {
	return c.send(ctx, http.MethodPost, "/receivers/"+receiver.String()+"/forget", nil)
}

// Cover reads the cover of a track.
func (c *Client) Cover(ctx context.Context, id uuid.UUID) (Cover, error) {
	callerCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	resp, err := c.open(ctx, http.MethodGet, "/covers/"+id.String(), nil)
	if err != nil {
		return Cover{}, callError(callerCtx, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxCoverBytes+1))
	if err != nil {
		return Cover{}, callError(callerCtx, unavailable(err))
	}
	return NewCover(data)
}

// send makes a request whose answer has no content.
func (c *Client) send(ctx context.Context, method, path string, body any) error {
	callerCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	resp, err := c.open(ctx, method, path, body)
	if err != nil {
		return callError(callerCtx, err)
	}
	return resp.Body.Close()
}

// open makes a request and returns its answer when it is a success. What the
// service writes in a refusal is never read: it would end up in a log.
func (c *Client) open(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var content io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("%w: cannot be written as JSON", ErrInvalid)
		}
		content = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://spotify"+path, content)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed request", ErrInvalid)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, unavailable(err)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return resp, nil
	}
	_ = resp.Body.Close()
	kind := ErrFailed
	switch resp.StatusCode {
	case http.StatusNotFound:
		kind = ErrNotFound
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		kind = ErrInvalid
	}
	return nil, fmt.Errorf("%w: %s %s: status %d", kind, method, path, resp.StatusCode)
}

// unavailable keeps only the text of the cause, so a timeout inside the client
// is never mistaken for one of the caller.
func unavailable(cause error) error { return fmt.Errorf("%w: %s", ErrUnavailable, cause.Error()) }

// callError is err, or the caller's own cancellation when that ended the
// request.
func callError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	return err
}
