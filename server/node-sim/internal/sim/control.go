package sim

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/KoenigLukas/motif/server/node-sim/simclient"
)

const (
	defaultWait = 10 * time.Second
	maxWait     = 5 * time.Minute
	pollEvery   = 20 * time.Millisecond
)

// ControlHandler returns the control interface (/sim/v1/...). It has no
// authentication (ADR 0043): bind it to loopback or the test network only.
// Sub-resources: faults, foreign-controller, journal and events.
func ControlHandler(m *Manager) http.Handler {
	c := &control{m: m}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sim/v1/nodes", c.create)
	mux.HandleFunc("GET /sim/v1/nodes", c.list)
	mux.HandleFunc("GET /sim/v1/nodes/{simId}", c.get)
	mux.HandleFunc("GET /sim/v1/nodes/{simId}/wait", c.wait)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/lifecycle", c.lifecycle)
	mux.HandleFunc("DELETE /sim/v1/nodes/{simId}", c.delete)
	mux.HandleFunc("GET /sim/v1/nodes/{simId}/faults", c.faults)
	mux.HandleFunc("PUT /sim/v1/nodes/{simId}/faults/{operationId}", c.setFault)
	mux.HandleFunc("DELETE /sim/v1/nodes/{simId}/faults/{operationId}", c.clearFault)
	mux.HandleFunc("DELETE /sim/v1/nodes/{simId}/faults", c.clearFaults)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/foreign-controller", c.foreign)
	mux.HandleFunc("GET /sim/v1/nodes/{simId}/journal", c.journal)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/events", c.events)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/logs", c.logLine)
	mux.HandleFunc("PUT /sim/v1/nodes/{simId}/settings", c.settings)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/pairing/end", c.endAttempt)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/capture-stream", c.captureStream)
	mux.HandleFunc("PUT /sim/v1/nodes/{simId}/phone", c.phone)
	mux.HandleFunc("POST /sim/v1/nodes/{simId}/cover", c.cover)
	return mux
}

// endAttempt is "End attempt": body {"attemptId"}; 200 with the state, 404 for
// an attempt the node never reported, 409 when there is no session or the
// attempt is not pending.
func (c *control) endAttempt(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.EndAttemptRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c.answer(w, n, n.EndAttempt(req.AttemptID))
}

// captureStream is "Stream capture": body {"action": "start"|"stop", "rate"?,
// "frequencyHz"?, "pause"?: {"afterMs","forMs"}, "endAfterMs"?}; 200 with the
// state (stop returns once the upload ended), 400 for bad options, 409 when
// the node cannot upload (no capture session, offline, no authority).
func (c *control) captureStream(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.CaptureStreamRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c.answer(w, n, n.StreamCapture(req))
}

// phone is "Set phone": body {"mode": "obey"|"silent"}; 200 with the state,
// 400 for another mode.
func (c *control) phone(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.PhoneRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c.answer(w, n, n.SetPhone(req.Mode))
}

// cover is "Upload cover": body {"picture": "jpeg"|"png"|"gif"|"too_large",
// "trackId"?}; 200 with what the server answered, 400 for a bad request, 409
// when the node cannot upload (no capture session, offline, no credential,
// no trackId).
func (c *control) cover(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.CoverRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := n.UploadCover(req)
	var ce *ControlError
	if errors.As(err, &ce) {
		writeErr(w, ce.Status, ce.Msg)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (c *control) answer(w http.ResponseWriter, n *Node, err error) {
	var ce *ControlError
	if errors.As(err, &ce) {
		writeErr(w, ce.Status, ce.Msg)
		return
	}
	writeJSON(w, http.StatusOK, n.State())
}

// settings changes the node's selected output or saved volume behind the
// server's back (ADR 0075 point 6: the server reconciles on the node's
// return). 400 for an output the node does not offer or a volume outside
// 0..100.
func (c *control) settings(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.Settings
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := n.SetSettings(req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, n.State())
}

type control struct{ m *Manager }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, simclient.ErrorBody{Error: msg})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (c *control) node(w http.ResponseWriter, r *http.Request) (*Node, bool) {
	n, err := c.m.Get(r.PathValue("simId"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return nil, false
	}
	return n, true
}

func (c *control) create(w http.ResponseWriter, r *http.Request) {
	var req simclient.CreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n, err := c.m.Create(NodeOptions{Outputs: req.Outputs, Bluetooth: req.Bluetooth, NodeAPIPort: req.NodeAPIPort, MediaClientVersion: req.MediaClientVersion})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, n.State())
}

func (c *control) list(w http.ResponseWriter, _ *http.Request) {
	out := []simclient.State{}
	for _, n := range c.m.List() {
		out = append(out, n.State())
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *control) get(w http.ResponseWriter, r *http.Request) {
	if n, ok := c.node(w, r); ok {
		writeJSON(w, http.StatusOK, n.State())
	}
}

func (c *control) delete(w http.ResponseWriter, r *http.Request) {
	if err := c.m.Delete(r.PathValue("simId")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *control) faults(w http.ResponseWriter, r *http.Request) {
	if n, ok := c.node(w, r); ok {
		writeJSON(w, http.StatusOK, n.Faults())
	}
}

func (c *control) setFault(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var f simclient.Fault
	if err := decode(r, &f); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := n.SetFault(r.PathValue("operationId"), f); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (c *control) clearFault(w http.ResponseWriter, r *http.Request) {
	if n, ok := c.node(w, r); ok {
		n.ClearFault(r.PathValue("operationId"))
		w.WriteHeader(http.StatusNoContent)
	}
}

func (c *control) clearFaults(w http.ResponseWriter, r *http.Request) {
	if n, ok := c.node(w, r); ok {
		n.ClearFaults()
		w.WriteHeader(http.StatusNoContent)
	}
}

func (c *control) foreign(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.ForeignResult
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Operation == "" {
		req.Operation = "getNodeStatus"
	}
	status, err := n.ForeignController(req.Operation)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, simclient.ForeignResult{Operation: req.Operation, Status: status})
}

func (c *control) journal(w http.ResponseWriter, r *http.Request) {
	if n, ok := c.node(w, r); ok {
		st := n.State()
		writeJSON(w, http.StatusOK, simclient.Journal{Sent: st.SentCalls, Received: st.ReceivedCalls})
	}
}

// logLine adds one line with the given text to the node's own log (readable
// through readNodeLogs; uploaded after the next heartbeat, FR-OPS-013).
// Levels: debug, info, warning, error; default info.
func (c *control) logLine(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.LogRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Level == "" {
		req.Level = "info"
	}
	switch req.Level {
	case "debug", "info", "warning", "error":
	default:
		writeErr(w, http.StatusBadRequest, "unknown level "+req.Level)
		return
	}
	if req.Text == "" {
		writeErr(w, http.StatusBadRequest, "text is required")
		return
	}
	n.mu.Lock()
	n.logLocked(req.Level, req.Text)
	n.mu.Unlock()
	writeJSON(w, http.StatusOK, n.State())
}

// events sends one session event for the node's current session (IR-PLAY-003)
// and answers 200 with what the server answered; 400 for a bad event, 409
// when the node holds no session or is offline.
func (c *control) events(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.Event
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := n.EmitEvent(req)
	var ce *ControlError
	if errors.As(err, &ce) {
		writeErr(w, ce.Status, ce.Msg)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (c *control) lifecycle(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	var req simclient.LifecycleRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := n.Lifecycle(req, c.m.NextAddress); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, n.State())
}

// wait polls until the state is reached: 200 with the state, 408 with the
// last state on timeout, 400 for an unknown state name.
func (c *control) wait(w http.ResponseWriter, r *http.Request) {
	n, ok := c.node(w, r)
	if !ok {
		return
	}
	state := r.URL.Query().Get("state")
	timeout := defaultWait
	if t := r.URL.Query().Get("timeout"); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil {
			secs, err2 := strconv.ParseFloat(t, 64)
			if err2 != nil {
				writeErr(w, http.StatusBadRequest, "timeout must be a duration such as 5s or a number of seconds")
				return
			}
			d = time.Duration(secs * float64(time.Second))
		}
		timeout = min(max(d, 0), maxWait)
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		reached, err := n.Reached(state)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if reached {
			writeJSON(w, http.StatusOK, n.State())
			return
		}
		select {
		case <-ctx.Done():
			writeJSON(w, http.StatusRequestTimeout, n.State())
			return
		case <-tick.C:
		}
	}
}
