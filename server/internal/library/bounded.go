package library

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// MaxCallsPerRoot is the most calls that run at once against one root path,
// across all Root values for it. Calls beyond it wait for a slot within
// their timeout. When every slot is held by a call that was already given
// up (a hung share), further calls return ErrHung at once without
// starting a goroutine, so a hung share holds at most this many goroutines
// and OS threads, however often it is asked (FR-AUDIO-015).
const MaxCallsPerRoot = 4

// ErrHung is the ErrUnavailable of a call that was refused at once because
// every slot of its root is held by an earlier call that still hangs: nothing
// was asked, so it says no more about the item than a timeout does.
var ErrHung = fmt.Errorf("%w: earlier calls still hang", ErrUnavailable)

// gate limits the calls against one root path.
type gate struct {
	slots chan struct{}
	users int // calls holding or waiting for a slot; the gate is dropped at 0
	stuck int // calls given up by their caller that are still running
}

var gates = struct {
	sync.Mutex
	m map[string]*gate
}{m: map[string]*gate{}}

// enter registers a call against key, or refuses it when every slot is
// held by a given-up call.
func enter(key string) (*gate, error) {
	gates.Lock()
	defer gates.Unlock()
	g := gates.m[key]
	if g == nil {
		g = &gate{slots: make(chan struct{}, MaxCallsPerRoot)}
		gates.m[key] = g
	}
	if g.stuck >= MaxCallsPerRoot {
		return nil, fmt.Errorf("%w: %d against %s", ErrHung, g.stuck, key)
	}
	g.users++
	return g, nil
}

func leave(key string, g *gate) {
	gates.Lock()
	defer gates.Unlock()
	g.users--
	if g.users == 0 {
		delete(gates.m, key)
	}
}

func addStuck(g *gate, n int) {
	gates.Lock()
	defer gates.Unlock()
	g.stuck += n
}

// bounded runs f in its own goroutine and waits at most timeout for it,
// including the wait for a slot of key's gate (FR-AUDIO-015 "Unresponsive
// share"). When the time runs out first, it returns ErrUnavailable at once;
// when ctx ends first, ctx's error.
//
// Go cannot interrupt a blocked system call, so a goroutine stuck on a hung
// share runs on until the call returns (for a hard NFS mount, possibly
// never). The gate caps such goroutines at MaxCallsPerRoot per root path.
// A result that arrives after the caller gave up is passed to cleanup (for
// example to close an open file), so no file descriptor leaks once the call
// returns.
//
// A panic in f (a parser on a malformed file) would end the whole server from
// that goroutine, where no caller can recover it. It is logged with its stack
// (supervise.Recover), also after the caller gave up, and is an error that
// wraps supervise.ErrPanicked, not ErrUnavailable: the share is fine. The slot
// is released as after any other error.
func bounded[T any](ctx context.Context, log *slog.Logger, key string, timeout time.Duration, f func() (T, error), cleanup func(T)) (T, error) {
	var zero T
	g, err := enter(key)
	if err != nil {
		return zero, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
	case <-timer.C:
		leave(key, g)
		return zero, fmt.Errorf("%w: no free slot for %s within %s", ErrUnavailable, key, timeout)
	case <-ctx.Done():
		leave(key, g)
		return zero, ctx.Err()
	}

	type result struct {
		v   T
		err error
	}
	var (
		mu        sync.Mutex
		abandoned bool
	)
	ch := make(chan result, 1)
	go func() {
		defer leave(key, g)
		defer func() { <-g.slots }()
		var v T
		err := supervise.Recover(log, "library file access", func() (err error) {
			v, err = f()
			return err
		})
		mu.Lock()
		defer mu.Unlock()
		if abandoned {
			if err == nil && cleanup != nil {
				cleanup(v)
			}
			addStuck(g, -1)
			return
		}
		ch <- result{v, err}
	}()

	var giveUp error
	select {
	case r := <-ch:
		return r.v, r.err
	case <-timer.C:
		giveUp = fmt.Errorf("%w: no answer within %s", ErrUnavailable, timeout)
	case <-ctx.Done():
		giveUp = ctx.Err()
	}
	mu.Lock()
	defer mu.Unlock()
	select {
	case r := <-ch: // arrived while giving up: release it
		if r.err == nil && cleanup != nil {
			cleanup(r.v)
		}
	default:
		abandoned = true
		addStuck(g, 1)
	}
	return zero, giveUp
}
