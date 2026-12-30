// Package supervise keeps background goroutines alive: a panic in one is
// logged with its stack and, instead of ending the process and with it every
// playback session, a long-running loop runs again after a backoff (Loop)
// and one-shot work fails with an error its caller handles (Recover, and Each
// for many parts at once).
package supervise

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/clock"
)

// The restart backoff: it starts at MinBackoff, doubles with every panic up
// to MaxBackoff, and starts again at MinBackoff after a run that lasted
// MaxBackoff or longer.
const (
	MinBackoff = 100 * time.Millisecond
	MaxBackoff = 30 * time.Second
)

// ErrPanicked is wrapped by the error Recover returns for a panic.
var ErrPanicked = errors.New("panicked")

// panicRecord is the log message of every recovered panic.
const panicRecord = "background goroutine panicked"

// Recover runs fn once in the calling goroutine and returns its error. A
// panic in fn is recovered, logged at Error with its stack under name, and
// returned as an error that wraps ErrPanicked, so the caller's own failure
// handling (a retry, the next pass, ending an item) takes over. Use it for
// one-shot work that must not hold its slot forever; Loop is for long-running
// loops. log may be nil (slog.Default).
func Recover(log *slog.Logger, name string, fn func() error) error {
	var err error
	v, stack, panicked := runOnce(func() { err = fn() })
	if !panicked {
		return err
	}
	logPanic(context.Background(), log, name, v, stack)
	return fmt.Errorf("%s %w: %v", name, ErrPanicked, v)
}

// Loop runs fn(ctx) in the calling goroutine until fn returns. Use it only
// for a long-running loop whose state survives a restart. When fn panics,
// Loop logs the panic and its stack at Error under the goroutine's name and
// runs fn again after the backoff; it returns instead once ctx has ended. fn
// runs at least once, even on an ended ctx; fn itself watches ctx as before.
// log may be nil (slog.Default).
func Loop(ctx context.Context, log *slog.Logger, name string, fn func(context.Context)) {
	loop(ctx, log, name, fn, clock.Real{})
}

func loop(ctx context.Context, log *slog.Logger, name string, fn func(context.Context), clk clock.Clock) {
	backoff := MinBackoff
	for {
		start := clk.Now()
		v, stack, panicked := runOnce(func() { fn(ctx) })
		if !panicked {
			return
		}
		if clk.Now().Sub(start) >= MaxBackoff {
			backoff = MinBackoff
		}
		live := ctx.Err() == nil
		var restart []slog.Attr
		if live {
			restart = append(restart, slog.Duration("restart_in", backoff))
		}
		logPanic(context.WithoutCancel(ctx), log, name, v, stack, restart...)
		if !live || clk.Sleep(ctx, backoff) != nil {
			return
		}
		backoff = min(2*backoff, MaxBackoff)
	}
}

// logPanic logs a recovered panic with its stack. log may be nil.
func logPanic(ctx context.Context, log *slog.Logger, name string, v any, stack []byte, extra ...slog.Attr) {
	if log == nil {
		log = slog.Default()
	}
	attrs := append([]slog.Attr{
		slog.String("goroutine", name),
		slog.Any("panic", v),
		slog.String("stack", string(stack)),
	}, extra...)
	log.LogAttrs(ctx, slog.LevelError, panicRecord, attrs...)
}

// runOnce runs fn and reports a panic's value and stack.
func runOnce(fn func()) (v any, stack []byte, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			v, stack, panicked = r, debug.Stack(), true
		}
	}()
	fn()
	return nil, nil, false
}

// Each runs fn for every index from 0 to n-1, started in this order, on up to
// workers goroutines, and waits for them. After the first error no further
// index is started; that error is returned. A panic in fn becomes an error as
// in Recover.
func Each(log *slog.Logger, name string, n, workers int, fn func(i int) error) error {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		next  int
		first error
	)
	take := func() (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		if first != nil || next >= n {
			return 0, false
		}
		next++
		return next - 1, true
	}
	for range min(workers, n) {
		wg.Go(func() {
			for i, ok := take(); ok; i, ok = take() {
				if err := Recover(log, name, func() error { return fn(i) }); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	return first
}
