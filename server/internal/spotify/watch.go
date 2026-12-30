package spotify

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

const (
	// stallTimeout is how long the event stream may stay without a line, three
	// missed keep-alives, before the connection counts as lost.
	stallTimeout = 3 * keepAlive
	// The wait before the next try starts at minRetry and doubles up to
	// maxRetry. A connection that lasted maxRetry starts it again.
	minRetry = 500 * time.Millisecond
	maxRetry = 15 * time.Second
)

// errStalled ends a connection without a line for too long.
var errStalled = errors.New("no line for too long")

// View is what the server knows of the service.
type View struct {
	// Available is false while the service is not connected. Snapshot is then
	// the last one it sent, or empty when there was none.
	Available bool
	Snapshot  Snapshot
}

// Watcher keeps the event stream open, holds the latest snapshot and makes
// sure the service knows which receivers should run. It is safe for concurrent
// use.
type Watcher struct {
	client *Client
	log    *slog.Logger
	notify func(View)
	clk    clock.Clock

	mu     sync.Mutex
	view   View
	wanted receiversRequest // without lists until SetReceivers
	// wantedChanged is closed and replaced when wanted changes.
	wantedChanged chan struct{}
}

// NewWatcher returns a watcher that calls notify, which may be nil, with every
// snapshot and once when the connection is lost. The calls come one after the
// other; while one runs, no snapshot is read, and the next is then the newest.
// log may be nil (slog.Default).
func NewWatcher(client *Client, log *slog.Logger, notify func(View)) *Watcher {
	if log == nil {
		log = slog.Default()
	}
	if notify == nil {
		notify = func(View) {}
	}
	return &Watcher{client: client, log: log, notify: notify, clk: clock.Real{}, wantedChanged: make(chan struct{})}
}

// Latest returns the latest snapshot and whether the service is connected.
func (w *Watcher) Latest() View {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.view
}

// SetReceivers sets the complete set of receivers that should run and those that
// keep their sign-in although they do not (Client.PutReceivers), and returns at
// once. Run sends it, tries again when that fails, and sends it again after
// every reconnect. Until the first call it sends nothing, so a server that has
// just started stops no receiver. The error is ErrInvalid only.
func (w *Watcher) SetReceivers(set []WantedReceiver, keep []uuid.UUID) error {
	next, err := receiversRequest{Receivers: set, Keep: keep}.check()
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wanted.Receivers != nil && slices.Equal(w.wanted.Receivers, next.Receivers) && slices.Equal(w.wanted.Keep, next.Keep) {
		return nil
	}
	w.wanted = next
	close(w.wantedChanged)
	w.wantedChanged = make(chan struct{})
	return nil
}

// Run watches the service until ctx ends. It survives a panic.
func (w *Watcher) Run(ctx context.Context) {
	supervise.Loop(ctx, w.log, "spotify watch", w.run)
}

func (w *Watcher) run(ctx context.Context) {
	retry := minRetry
	failing := false
	for {
		start := w.clk.Now()
		connected, err := w.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		if w.clk.Now().Sub(start) >= maxRetry && connected {
			retry = minRetry
		}
		// One warning per outage; a service that stays away is no news.
		level := slog.LevelDebug
		if connected || !failing {
			level = slog.LevelWarn
		}
		failing = true
		w.log.Log(ctx, level, "spotify service not connected", "error", err, "retry_in", retry)
		if w.clk.Sleep(ctx, retry) != nil {
			return
		}
		retry = min(2*retry, maxRetry)
	}
}

// connect opens the event stream and reads it until it ends. connected tells
// whether a snapshot came.
func (w *Watcher) connect(ctx context.Context) (connected bool, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	var sender sync.WaitGroup
	defer func() {
		cancel(nil)
		sender.Wait()
		w.lost()
	}()

	stall := time.AfterFunc(requestTimeout, func() { cancel(errStalled) })
	defer stall.Stop()
	resp, err := w.client.open(ctx, http.MethodGet, "/events", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, maxSnapshotBytes)
	for lines.Scan() {
		stall.Stop()
		if len(lines.Bytes()) > 0 {
			snap, err := parseSnapshot(lines.Bytes())
			if err != nil {
				return connected, err
			}
			w.set(View{Available: true, Snapshot: snap})
			if !connected {
				connected = true
				w.log.InfoContext(ctx, "spotify service connected")
				sender.Go(func() { supervise.Loop(ctx, w.log, "spotify receivers", w.sendReceivers) })
			}
		}
		stall.Reset(stallTimeout)
	}
	switch {
	case context.Cause(ctx) != nil:
		return connected, unavailable(context.Cause(ctx))
	case lines.Err() != nil:
		return connected, unavailable(lines.Err())
	}
	return connected, unavailable(errors.New("the event stream ended"))
}

// set stores a view and hands it on.
func (w *Watcher) set(v View) {
	w.mu.Lock()
	w.view = v
	w.mu.Unlock()
	w.notify(v)
}

// lost marks the snapshot as unavailable and says so once.
func (w *Watcher) lost() {
	v := w.Latest()
	if v.Available {
		v.Available = false
		w.set(v)
	}
}

// sendReceivers sends the wanted receivers once per connection and again with
// every change. It is the only sender, so an older set never follows a newer.
func (w *Watcher) sendReceivers(ctx context.Context) {
	retry := minRetry
	for {
		w.mu.Lock()
		wanted, changed := w.wanted, w.wantedChanged
		w.mu.Unlock()
		if wanted.Receivers != nil {
			err := w.client.PutReceivers(ctx, wanted.Receivers, wanted.Keep)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				w.log.WarnContext(ctx, "spotify receivers not sent", "error", err, "retry_in", retry)
				// A newer set does not wait: it may hide a target that is busy now.
				wait, stop := context.WithCancel(ctx)
				go func() {
					select {
					case <-changed:
						stop()
					case <-wait.Done():
					}
				}()
				_ = w.clk.Sleep(wait, retry)
				stop()
				if ctx.Err() != nil {
					return
				}
				retry = min(2*retry, maxRetry)
				continue
			}
			retry = minRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}
