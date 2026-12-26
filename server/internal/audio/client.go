package audio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// callTimeout bounds every call when the caller's context has no earlier deadline.
const callTimeout = 5 * time.Second

// maxResponse bounds how much of a response is read.
const maxResponse = 4 << 20

// defaultHTTP is the HTTP client of a Client without one: it never keeps a
// connection alive. snapserver 0.31.0 executes a second request on a kept-alive
// HTTP connection but answers it with an empty 200 (Content-Length 0), and it
// closes idle connections, so a reused one fails with EOF (FEAT-040.17,
// recorded against the real snapserver 0.31.0).
var defaultHTTP = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableKeepAlives = true
	return &http.Client{Transport: t}
}()

// errEmptyResponse is a response without a body: on a fresh connection
// snapserver always answers a request with an id, so the call is worth one retry.
var errEmptyResponse = errors.New("empty response")

// noRetry are the calls not sent again after a transport failure or an empty
// answer, because snapserver may have executed them: a second Stream.AddStream
// is refused with "already exists", which the Manager checks by status.
var noRetry = map[string]bool{"Stream.AddStream": true}

// RPCError is a JSON-RPC error response of snapserver.
type RPCError struct {
	Code    int
	Message string
	// Data is snapserver's detail, for example "Stream with name \"x\" already exists";
	// snapserver 0.31.0 answers most failures with -32603 "Internal error".
	Data string
}

func (e *RPCError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("snapserver rpc error %d: %s: %s", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("snapserver rpc error %d: %s", e.Code, e.Message)
}

// Client talks to the snapserver JSON-RPC API over HTTP (POST /jsonrpc).
type Client struct {
	// BaseURL is the control endpoint, for example http://audio:1780.
	BaseURL string
	// HTTP is the HTTP client; nil means http.DefaultClient.
	HTTP *http.Client

	id atomic.Int64
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

// transientError is a failure before snapserver's answer was read: the
// connection failed or the answer was empty.
type transientError struct{ err error }

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

// call sends one JSON-RPC request on a connection of its own. A call that
// failed transiently is sent once more, unless it is in noRetry or the
// context ended.
func (c *Client) call(ctx context.Context, method string, params, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := c.callOnce(ctx, method, params, out)
	var te *transientError
	if errors.As(err, &te) && !noRetry[method] && ctx.Err() == nil {
		err = c.callOnce(ctx, method, params, out)
	}
	return err
}

func (c *Client) callOnce(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: c.id.Add(1), Method: method, Params: params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.BaseURL, "/")+"/jsonrpc", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	// Connection: close also with a caller's HTTP client (see defaultHTTP).
	req.Close = true
	hc := c.HTTP
	if hc == nil {
		hc = defaultHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		return &transientError{fmt.Errorf("snapserver %s: %w", method, err)}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return &transientError{fmt.Errorf("snapserver %s: %w", method, err)}
	}
	if len(bytes.TrimSpace(raw)) == 0 && resp.StatusCode == http.StatusOK {
		return &transientError{fmt.Errorf("snapserver %s: %w", method, errEmptyResponse)}
	}
	var r rpcResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("snapserver %s: HTTP %d", method, resp.StatusCode)
		}
		return fmt.Errorf("snapserver %s: bad response: %w", method, err)
	}
	if r.Error != nil {
		return &RPCError{Code: r.Error.Code, Message: r.Error.Message, Data: rpcData(r.Error.Data)}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("snapserver %s: HTTP %d", method, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if len(r.Result) == 0 {
		return fmt.Errorf("snapserver %s: response has no result", method)
	}
	if err := json.Unmarshal(r.Result, out); err != nil {
		return fmt.Errorf("snapserver %s: bad result: %w", method, err)
	}
	return nil
}

// RPCVersion returns the version of the control API (Server.GetRPCVersion).
func (c *Client) RPCVersion(ctx context.Context) (major, minor, patch int, err error) {
	var res struct {
		Major int `json:"major"`
		Minor int `json:"minor"`
		Patch int `json:"patch"`
	}
	if err := c.call(ctx, "Server.GetRPCVersion", nil, &res); err != nil {
		return 0, 0, 0, err
	}
	return res.Major, res.Minor, res.Patch, nil
}

// ServerStatus is the part of Server.GetStatus the server uses.
type ServerStatus struct {
	Server  ServerInfo `json:"server"`
	Groups  []Group    `json:"groups"`
	Streams []Stream   `json:"streams"`
}

// ServerInfo describes the snapserver. The server version is at
// server.snapserver.version in the response.
type ServerInfo struct {
	Snapserver struct {
		Version string `json:"version"`
	} `json:"snapserver"`
}

// Group is a snapserver group of clients playing one stream.
type Group struct {
	ID       string       `json:"id"`
	StreamID string       `json:"stream_id"`
	Clients  []SnapClient `json:"clients"`
}

// SnapClient is a snapclient known to the snapserver.
type SnapClient struct {
	ID        string `json:"id"`
	Connected bool   `json:"connected"`
	Host      struct {
		Name string `json:"name"`
		IP   string `json:"ip"`
	} `json:"host"`
	Config struct {
		Volume Volume `json:"volume"`
	} `json:"config"`
	Snapclient struct {
		Version string `json:"version"`
	} `json:"snapclient"`
}

// Volume is a snapclient's volume.
type Volume struct {
	Percent int  `json:"percent"`
	Muted   bool `json:"muted"`
}

// Stream is a snapserver stream (source).
type Stream struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	URI    struct {
		Raw string `json:"raw"`
	} `json:"uri"`
}

// Status returns the server status (Server.GetStatus). The response nests the
// status under result.server; the server version is server.snapserver.version.
func (c *Client) Status(ctx context.Context) (*ServerStatus, error) {
	var res struct {
		Server struct {
			Server  ServerInfo `json:"server"`
			Groups  []Group    `json:"groups"`
			Streams []Stream   `json:"streams"`
		} `json:"server"`
	}
	if err := c.call(ctx, "Server.GetStatus", nil, &res); err != nil {
		return nil, err
	}
	return &ServerStatus{Server: res.Server.Server, Groups: res.Server.Groups, Streams: res.Server.Streams}, nil
}

// AddStream adds a stream source and returns its ID (Stream.AddStream).
func (c *Client) AddStream(ctx context.Context, uri string) (string, error) {
	var res struct {
		StreamID string `json:"id"` // snapserver 0.31.0 answers {"id": "<name>"}
	}
	if err := c.call(ctx, "Stream.AddStream", map[string]any{"streamUri": uri}, &res); err != nil {
		return "", err
	}
	if res.StreamID == "" {
		return "", errors.New("snapserver Stream.AddStream: no stream id in result")
	}
	return res.StreamID, nil
}

// RemoveStream removes a stream (Stream.RemoveStream).
func (c *Client) RemoveStream(ctx context.Context, id string) error {
	return c.call(ctx, "Stream.RemoveStream", map[string]any{"id": id}, nil)
}

// SetGroupStream makes a group play a stream (Group.SetStream).
func (c *Client) SetGroupStream(ctx context.Context, groupID, streamID string) error {
	return c.call(ctx, "Group.SetStream", map[string]any{"id": groupID, "stream_id": streamID}, nil)
}

// SetGroupClients makes a group hold exactly the given clients (Group.SetClients).
// snapserver 0.31.0 moves each client it takes out of the group into a new group
// of its own on the group's stream, and drops a group left empty.
func (c *Client) SetGroupClients(ctx context.Context, groupID string, clientIDs []string) error {
	if clientIDs == nil {
		clientIDs = []string{}
	}
	return c.call(ctx, "Group.SetClients", map[string]any{"id": groupID, "clients": clientIDs}, nil)
}

// SetClientVolume sets a snapclient's volume (Client.SetVolume), NFR-AUDIO-005.
func (c *Client) SetClientVolume(ctx context.Context, clientID string, percent int, muted bool) error {
	return c.call(ctx, "Client.SetVolume", map[string]any{
		"id":     clientID,
		"volume": map[string]any{"percent": percent, "muted": muted},
	}, nil)
}

// DeleteClient forgets a snapclient (Server.DeleteClient).
func (c *Client) DeleteClient(ctx context.Context, clientID string) error {
	return c.call(ctx, "Server.DeleteClient", map[string]any{"id": clientID}, nil)
}

// StreamName is the snapserver stream name of a session.
func StreamName(sessionID string) string { return "session-" + sessionID }

// PipeStreamURI is the pipe source URI of a session: a FIFO the server creates
// in fifoDir, 48 kHz 16-bit stereo (ADR 0073).
func PipeStreamURI(fifoDir, sessionID string) string {
	name := StreamName(sessionID)
	u := url.URL{Path: "/" + strings.Trim(fifoDir, "/") + "/" + name}
	return "pipe://" + u.EscapedPath() + "?name=" + url.QueryEscape(name) + "&mode=create&sampleformat=48000:16:2"
}

// rpcData renders a JSON-RPC error's data member: a string as is, anything
// else as its JSON text.
func rpcData(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}
