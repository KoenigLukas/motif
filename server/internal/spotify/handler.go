package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// keepAlive is how often the event stream sends a blank line.
	keepAlive = 15 * time.Second
	// writeTimeout ends the event stream of a reader that takes nothing.
	writeTimeout = 30 * time.Second
)

// Service is what the Handler needs from the program behind it. It gets only
// requests that passed the checks. ErrNotFound and ErrInvalid reach the
// client as such; every other error is ErrFailed there and logged here.
type Service interface {
	// Snapshot returns the current state and a channel that is closed when it
	// is no longer the current one. Publisher implements it.
	Snapshot() (Snapshot, <-chan struct{})
	// PutReceivers is never called twice at a time. A receiver in neither list
	// loses its sign-in; after an error the client asks again.
	PutReceivers(ctx context.Context, set []WantedReceiver, keep []uuid.UUID) error
	// PutKey returns once the key is stored; the download goes on after it. Its
	// error may quote the key, so it is neither logged nor sent: log the cause
	// inside.
	PutKey(ctx context.Context, key Key) error
	DeleteKey(ctx context.Context) error
	Command(ctx context.Context, receiver uuid.UUID, cmd Command) error
	Forget(ctx context.Context, receiver uuid.UUID) error
	Cover(ctx context.Context, id uuid.UUID) (Cover, error)
}

// Publisher holds the current snapshot of a service. A reader gets the newest
// one whenever it is ready for it, so a slow reader delays nobody and gets no
// backlog.
type Publisher struct {
	mu      sync.Mutex
	current Snapshot
	changed chan struct{}
}

// NewPublisher returns a publisher with a first snapshot.
func NewPublisher(first Snapshot) *Publisher {
	return &Publisher{current: first, changed: make(chan struct{})}
}

// Publish replaces the snapshot, which must not change afterwards. It never
// waits for a reader.
func (p *Publisher) Publish(s Snapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current = s
	close(p.changed)
	p.changed = make(chan struct{})
}

// Snapshot implements Service.
func (p *Publisher) Snapshot() (Snapshot, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current, p.changed
}

type endpoints struct {
	service Service
	log     *slog.Logger
	// receivers keeps a request that its client gave up from finishing after
	// the one that replaced it.
	receivers sync.Mutex
}

// NewHandler returns the service's side of the protocol. Its answers are 204,
// 200 for the event stream and a cover, and 400, 404, 413 or 500 without
// detail. The log never gets the key. log may be nil (slog.Default).
func NewHandler(service Service, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	h := &endpoints{service: service, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /events", h.events)
	mux.HandleFunc("PUT /receivers", h.putReceivers)
	mux.HandleFunc("PUT /key", h.putKey)
	mux.HandleFunc("DELETE /key", func(w http.ResponseWriter, r *http.Request) {
		h.finish(w, r, service.DeleteKey(r.Context()))
	})
	mux.HandleFunc("POST /receivers/{id}/commands", h.command)
	mux.HandleFunc("POST /receivers/{id}/forget", func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err == nil {
			err = service.Forget(r.Context(), id)
		}
		h.finish(w, r, err)
	})
	mux.HandleFunc("GET /covers/{id}", h.cover)
	return mux
}

func (h *endpoints) events(w http.ResponseWriter, r *http.Request) {
	conn := http.NewResponseController(w)
	send := func(line []byte) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout)) // a connection without deadlines still works
		_, err := w.Write(append(line, '\n'))
		return err == nil && conn.Flush() == nil
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	idle := time.NewTicker(keepAlive)
	defer idle.Stop()
	for {
		snap, changed := h.service.Snapshot()
		if snap.Receivers == nil {
			snap.Receivers = []Receiver{}
		}
		line, err := json.Marshal(snap)
		if err != nil {
			h.log.ErrorContext(r.Context(), "spotify snapshot cannot be written", "error", err)
			return
		}
		if !send(line) {
			return
		}
		idle.Reset(keepAlive)
		for current := true; current; {
			select {
			case <-r.Context().Done():
				return
			case <-changed:
				current = false
			case <-idle.C:
				if !send(nil) {
					return
				}
			}
		}
	}
}

func (h *endpoints) putReceivers(w http.ResponseWriter, r *http.Request) {
	var req receiversRequest
	err := readBody(w, r, maxReceiversBytes, &req)
	if err == nil && (req.Receivers == nil || req.Keep == nil) {
		// Empty lists stop everything and remove all sign-ins, so they have to
		// be said.
		err = fmt.Errorf("%w: no receivers or no keep member", ErrInvalid)
	}
	if err == nil {
		req, err = req.check()
	}
	if err == nil {
		h.receivers.Lock()
		defer h.receivers.Unlock()
		err = h.service.PutReceivers(r.Context(), req.Receivers, req.Keep)
	}
	h.finish(w, r, err)
}

func (h *endpoints) putKey(w http.ResponseWriter, r *http.Request) {
	var req keyRequest
	err := readBody(w, r, maxSmallBytes, &req)
	if err == nil {
		err = Key(req.Key).check()
	}
	if err == nil && h.service.PutKey(r.Context(), Key(req.Key)) != nil {
		err = errors.New("the key was not stored")
	}
	h.finish(w, r, err)
}

func (h *endpoints) command(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var cmd Command
	if err == nil {
		err = readBody(w, r, maxSmallBytes, &cmd)
	}
	if err == nil {
		err = cmd.check()
	}
	if err == nil {
		err = h.service.Command(r.Context(), id, cmd)
	}
	h.finish(w, r, err)
}

func (h *endpoints) cover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var c Cover
	if err == nil {
		c, err = h.service.Cover(r.Context(), id)
	}
	if err == nil {
		c, err = NewCover(c.Data)
	}
	if err != nil {
		h.finish(w, r, err)
		return
	}
	w.Header().Set("Content-Type", c.MediaType)
	_, _ = w.Write(c.Data) // the client is gone
}

// finish answers a request that returns no content.
func (h *endpoints) finish(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	status := http.StatusInternalServerError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
		return
	case errors.As(err, &tooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
	case r.Context().Err() == nil:
		h.log.ErrorContext(r.Context(), "spotify request failed", "request", r.Pattern, "error", err)
	}
	http.Error(w, http.StatusText(status), status)
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: malformed ID", ErrInvalid)
	}
	return id, nil
}

// readBody reads one JSON value of at most limit bytes. Its errors never quote
// the body.
func readBody(w http.ResponseWriter, r *http.Request, limit int64, into any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return err
	}
	if json.Unmarshal(body, into) != nil {
		return fmt.Errorf("%w: malformed JSON", ErrInvalid)
	}
	return nil
}
