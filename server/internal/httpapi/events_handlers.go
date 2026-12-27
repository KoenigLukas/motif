package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/events"
)

// The live-update stream, streamEvents (ADR 0012, CON-APP-002): one
// Server-Sent Events stream per browser tab on the event hub (package
// events).
//
// # Framing
//
// The answer is 200 text/event-stream with Cache-Control: no-store and
// X-Accel-Buffering: no, so neither the browser nor a proxy buffers or
// stores it. Each event is one frame, flushed at once:
//
//	id: <event ID>
//	event: <ChangeEvent.type>
//	data: <ChangeEvent JSON>
//	<blank line>
//
// signed_out is a frame of the same shape without an id line. A keep-alive
// comment ": keep-alive" follows every events.KeepAlive.
//
// # Event IDs
//
// The browser must always hold an ID, or after a restart or a network blip
// EventSource reconnects without Last-Event-ID and gets neither replay nor
// resync. So a stream never starts without one. The ID is the hub's cursor
// (Subscription.Cursor: the newest event ID at Subscribe, boot-1 before the
// run's first event):
//
//   - a stream that starts with resync carries the cursor as the id of the
//     resync frame (D-209);
//   - a stream that starts without Last-Event-ID sends an id-only frame,
//     "id: <cursor>" and a blank line, which sets EventSource's
//     Last-Event-ID and dispatches no event;
//   - a stream resumed with a valid Last-Event-ID needs neither: the browser
//     keeps its ID until the first replayed or live event.
//
// Reconnecting with the cursor replays what the stream missed on the same
// hub and resyncs on a restarted one; every later event the caller may see
// is delivered on the stream, so it never skips one. signed_out carries no
// id: the stream ends there, and an empty id line would clear the ID.
//
// # Lifetime
//
// The stream starts with resync (which carries the cursor), the cursor alone, or the
// replay of Last-Event-ID, then sends live events until one of these ends
// it:
//
//   - the client goes away (request context): the subscription is closed;
//   - the session or device token ends (hub.EndSessions,
//     hub.EndUserSessions): signed_out, then the stream closes;
//   - the keep-alive re-check finds the session deleted or past its refresh
//     idle lifetime, or the device token deleted: signed_out, then close. The
//     re-check only reads (GetStreamSession), so an open stream never extends
//     the session. An open stream does count as use of a device token, which
//     has no lifetime to extend: a program that only listens is not the least
//     recently used one (GetStreamDeviceToken, deviceTokenUse);
//   - a frame cannot be written within streamWriteTimeout (a vanished peer);
//   - the subscriber fell behind (overflow) or the server shuts down: the
//     stream closes without a frame and the browser reconnects with
//     Last-Event-ID.
//
// The keep-alive re-check and every rights event about the caller's own user
// also re-read the caller's administrator grant into the subscription
// (FR-PERM-011), so audiences follow a changed grant even without
// hub.SetUserAdmin. The re-read is applied only if no SetUserAdmin for the
// user landed while it ran (SetAdminIf), so a stale read never undoes a
// demotion. The re-check has its own streamRecheckTimeout, so a slow
// database delays events by at most that. A database that cannot be reached
// at a re-check keeps the stream open; the next keep-alive checks again.
//
// # Limits
//
// The router admitted the request with a session (or a device token, which
// counts like one here), and the authenticator took
// one request from the session's NFR-SEC-001 bucket for it; the stream takes
// nothing more while it is open. The eleventh open stream of a session (the
// hub's MaxStreamsPerSession) answers 429 too_many_streams with Retry-After
// of one keep-alive interval, the time in which the stream of a closed tab is
// noticed at the latest. The stream clears any read deadline, so a listener
// read timeout cannot end an HTTP/1.1 stream, and sets a write deadline of
// streamWriteTimeout before every write: a peer that vanished without closing
// blocks a write at most that long before the stream ends and frees its
// slot. Two keep-alive intervals keep the deadline clear of a healthy
// stream's writes.

func init() { implementApp("streamEvents") }

const (
	// streamWriteTimeout bounds each write of the stream.
	streamWriteTimeout = 2 * events.KeepAlive
	// streamRecheckTimeout bounds the session re-check, well inside the
	// 5 seconds of FR-PLAY-010 for the event it may delay.
	streamRecheckTimeout = 2 * time.Second
)

// tickerFunc returns the ticks of the keep-alive and a function that stops
// them.
type tickerFunc func(time.Duration) (<-chan time.Time, func())

// keepAliveTicker holds the tickerFunc of new streams. Tests replace it, so
// they need not wait events.KeepAlive; it is atomic because a stream
// handler of an earlier test may still be starting when a test replaces it.
var keepAliveTicker atomic.Pointer[tickerFunc]

func init() {
	standard := tickerFunc(func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	})
	keepAliveTicker.Store(&standard)
}

// errTooManyStreams answers a session that already has the hub's maximum of
// open streams (ADR 0012).
var errTooManyStreams = apiError{
	code:       errcode.TooManyStreams,
	msg:        "Too many open event streams for this session. Close another tab or try again later.",
	retryAfter: events.KeepAlive,
}

func (e apiError) VisitStreamEventsResponse(w http.ResponseWriter) error { return e.write(w) }

// StreamEvents implements streamEvents (rule authenticated).
func (s *appServer) StreamEvents(ctx context.Context, req appapi.StreamEventsRequestObject) (appapi.StreamEventsResponseObject, error) {
	caller, ok := CallerFrom(ctx)
	if !ok {
		return errUnauthenticated, nil
	}
	var last string
	if req.Params.LastEventID != nil {
		last = *req.Params.LastEventID
	}
	sub, err := s.events.Subscribe(events.Identity{
		UserID:    uuid.UUID(caller.UserID.Bytes),
		SessionID: uuid.UUID(caller.SessionID.Bytes),
		Admin:     caller.IsAdmin,
	}, last)
	switch {
	case errors.Is(err, events.ErrTooManyStreams):
		return errTooManyStreams, nil
	case errors.Is(err, events.ErrClosed):
		// Shutting down: an empty stream that closes at once makes the
		// browser reconnect, to this server once it is back. An error
		// status would make EventSource give up.
		return &eventStream{ctx: ctx}, nil
	case err != nil:
		return nil, err
	}
	return &eventStream{ctx: ctx, s: s, sub: sub, caller: caller, resumed: last != ""}, nil
}

// eventStream is the 200 answer of streamEvents. Its Visit method runs the
// stream until it ends; a nil sub is the empty stream of a closed hub.
type eventStream struct {
	ctx    context.Context
	s      *appServer
	sub    *events.Subscription
	caller Caller
	// resumed: the request carried a Last-Event-ID.
	resumed bool
}

// VisitStreamEventsResponse writes the stream. It returns nil even when a
// write fails: the answer has started, so the strict handler's error
// answer could not be sent any more.
func (st *eventStream) VisitStreamEventsResponse(w http.ResponseWriter) error {
	if st.sub != nil {
		defer st.sub.Close() // frees the session's stream slot
	}
	rc := http.NewResponseController(w)
	// Deadlines are ignored where the writer does not support them.
	_ = rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Accel-Buffering", "no")
	_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil || st.sub == nil {
		return nil
	}
	if err := st.run(w, rc); err != nil {
		st.s.log.LogAttrs(st.ctx, slog.LevelDebug, "event stream write failed", slog.String("error", err.Error()))
	}
	return nil
}

// run sends the backlog and then live events until the stream ends. It
// returns the error of a failed write.
func (st *eventStream) run(w io.Writer, rc *http.ResponseController) error {
	ticks, stop := (*keepAliveTicker.Load())(events.KeepAlive)
	defer stop()
	// write writes b within streamWriteTimeout and flushes it. The deadline
	// uses the real clock: it is a network timeout, not server time.
	write := func(b []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if _, err := w.Write(b); err != nil {
			return err
		}
		return rc.Flush()
	}
	send := func(id string, ev events.ChangeEvent) error {
		frame, err := eventFrame(id, ev)
		if err != nil {
			return err
		}
		return write(frame)
	}
	signOut := func() error { return send("", events.ChangeEvent{Type: events.TypeSignedOut}) }

	cursor := strconv.FormatUint(st.sub.Cursor(), 10)
	if st.sub.Resync() {
		if err := send(cursor, events.ChangeEvent{Type: events.TypeResync}); err != nil {
			return err
		}
	} else if !st.resumed {
		if err := write([]byte("id: " + cursor + "\n\n")); err != nil {
			return err
		}
	}
	for _, ev := range st.sub.Replay() {
		if err := send(ev.IDString(), ev.Change); err != nil {
			return err
		}
	}
	for {
		select {
		case <-st.ctx.Done():
			return nil
		case <-st.sub.Done():
			if st.sub.Reason() == events.ReasonSignedOut {
				// select picks at random between a ready event and the end, so
				// the events queued before the end go out first: signed_out is
				// always the last frame.
				for drained := false; !drained; {
					select {
					case ev := <-st.sub.Events():
						if err := send(ev.IDString(), ev.Change); err != nil {
							return err
						}
					default:
						drained = true
					}
				}
				return signOut()
			}
			return nil // overflow or shutdown: the browser reconnects
		case ev := <-st.sub.Events():
			// Re-read the grant before the frame goes out, so the client
			// that sees the rights event already gets events of its new
			// audience.
			if st.aboutOwnRights(ev.Change) && !st.recheck() {
				return signOut()
			}
			if err := send(ev.IDString(), ev.Change); err != nil {
				return err
			}
		case <-ticks:
			if !st.recheck() {
				return signOut()
			}
			if err := write([]byte(": keep-alive\n\n")); err != nil {
				return err
			}
		}
	}
}

// aboutOwnRights reports whether ev is a rights event for the caller's user.
func (st *eventStream) aboutOwnRights(ev events.ChangeEvent) bool {
	return ev.ResourceType != nil && *ev.ResourceType == events.ResourceRights &&
		ev.ResourceId != nil && [16]byte(*ev.ResourceId) == st.caller.UserID.Bytes
}

// recheck reads the stream's session or device token. It returns false when
// it is gone or past its refresh idle lifetime, and otherwise refreshes the
// caller's administrator flag, unless SetUserAdmin changed it during the
// read. Without a database (unit tests) and when the database cannot be
// read in time, the session counts as alive.
func (st *eventStream) recheck() bool {
	if st.s.queries == nil {
		return true
	}
	gen := st.sub.AdminGeneration()
	ctx, cancel := context.WithTimeout(st.ctx, streamRecheckTimeout)
	defer cancel()
	alive, isAdmin, err := st.credential(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false
	case err != nil:
		level := slog.LevelWarn
		if st.ctx.Err() != nil { // the client has gone
			level = slog.LevelDebug
		}
		st.s.log.LogAttrs(st.ctx, level, "event stream session re-check failed",
			slog.String("code", string(storeErrorCode(st.ctx, err))), slog.String("error", err.Error()))
		return true
	case !alive:
		return false
	}
	st.sub.SetAdminIf(gen, isAdmin)
	return true
}

// credential reads the stream's session or device token: whether it is still
// within its lifetime, and its user's administrator grant. pgx.ErrNoRows
// means it is gone.
func (st *eventStream) credential(ctx context.Context) (alive, isAdmin bool, err error) {
	if st.caller.DeviceToken {
		row, err := st.s.queries.GetStreamDeviceToken(ctx, st.caller.SessionID)
		if err != nil {
			return false, false, err
		}
		st.s.tokenUse.record(ctx, st.caller.SessionID, row.LastUsedAt)
		return true, row.IsAdmin, nil
	}
	row, err := st.s.queries.GetStreamSession(ctx, st.caller.SessionID)
	if err != nil {
		return false, false, err
	}
	return st.s.now().Before(row.RefreshIdleExpiresAt), row.IsAdmin, nil
}

// eventFrame is one SSE frame: the id line when id is not empty, the event
// name (ChangeEvent.type) and the ChangeEvent as one JSON data line. The
// JSON of a ChangeEvent never contains a line break.
func eventFrame(id string, ev events.ChangeEvent) ([]byte, error) {
	data, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len(data)+64)
	if id != "" {
		frame = append(frame, "id: "+id+"\n"...)
	}
	frame = append(frame, "event: "+string(ev.Type)+"\n"...)
	frame = append(frame, "data: "...)
	frame = append(frame, data...)
	frame = append(frame, "\n\n"...)
	return frame, nil
}
