package playback

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// PreparationDelay is the wait between a change of a session and the
// preparation of its next item: the item just started goes first, and quick
// changes in a row (Next pressed three times) lead to one preparation.
const PreparationDelay = time.Second

// NothingToPrepare is a PrepareFunc's answer for a session that ended: its
// preparation ends as after Forget.
const NothingToPrepare time.Duration = -1

// PrepareFunc brings a session's prepared item in line with its queue and
// returns when to look again without a change; 0: not before the next Kick;
// NothingToPrepare: never. It ends soon after ctx does.
type PrepareFunc func(ctx context.Context, sessionID uuid.UUID) time.Duration

// Preparations is the job that keeps the next item of every playing file
// session opened ahead (ADR 0165). Kick names a session that changed, Forget
// one that ended, Run serves them until its context ends. Each session has a
// routine of its own, so a file that hangs holds up no other session. Kick
// and Forget never block and are safe on a nil *Preparations, which prepares
// nothing.
type Preparations struct {
	delay time.Duration

	mu      sync.Mutex
	prepare PrepareFunc
	release func(uuid.UUID)
	// ctx and log are Run's; ctx is nil before Run.
	ctx context.Context
	log *slog.Logger
	wg  sync.WaitGroup
	m   map[uuid.UUID]*preparation
}

type preparation struct {
	kick   chan struct{}
	cancel context.CancelFunc // nil until its routine runs
}

// NewPreparations returns an unbound job whose routines wait delay after a
// change (PreparationDelay in the server).
func NewPreparations(delay time.Duration) *Preparations {
	return &Preparations{delay: delay, m: map[uuid.UUID]*preparation{}}
}

// Bind sets the routine and what gives up a session's prepared item once
// nothing prepares it any more. Call it before Run.
func (p *Preparations) Bind(prepare PrepareFunc, release func(uuid.UUID)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prepare, p.release = prepare, release
}

// Kick asks for a look at the session.
func (p *Preparations) Kick(id uuid.UUID) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.m[id]
	if s == nil {
		s = &preparation{kick: make(chan struct{}, 1)}
		p.m[id] = s
		p.begin(id, s)
	}
	select {
	case s.kick <- struct{}{}:
	default: // one is waiting already
	}
}

// Forget ends the session's preparation; its item is released once the
// routine has returned.
func (p *Preparations) Forget(id uuid.UUID) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.m[id]; s != nil {
		delete(p.m, id)
		if s.cancel != nil {
			s.cancel()
		}
	}
}

// Run serves the sessions until ctx ends and returns once every routine has
// returned and released its item.
func (p *Preparations) Run(ctx context.Context, log *slog.Logger) {
	p.mu.Lock()
	p.ctx, p.log = ctx, log
	for id, s := range p.m {
		p.begin(id, s)
	}
	p.mu.Unlock()
	<-ctx.Done()
	p.wg.Wait()
}

// begin starts the routine of s once Run runs. Call with mu held.
func (p *Preparations) begin(id uuid.UUID, s *preparation) {
	if p.ctx == nil || p.ctx.Err() != nil || p.prepare == nil {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel = cancel
	prepare, release, log := p.prepare, p.release, p.log
	p.wg.Go(func() {
		defer cancel()
		defer release(id)
		var again <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.kick:
			case <-again:
			}
			if (clock.Real{}).Sleep(ctx, p.delay) != nil {
				return
			}
			select { // changes during the delay are covered by this look
			case <-s.kick:
			default:
			}
			again = nil
			ended := false
			_ = supervise.Recover(log, "next item", func() error {
				switch wait := prepare(ctx, id); {
				case wait == NothingToPrepare:
					ended = true
				case wait > 0:
					again = time.After(wait)
				}
				return nil
			})
			if ended && p.end(id, s) {
				return
			}
		}
	})
}

// end takes s out for a session that ended, so that a Kick after Forget
// leaves nothing behind; false: a Kick came meanwhile.
func (p *Preparations) end(id uuid.UUID, s *preparation) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(s.kick) > 0 {
		return false
	}
	if p.m[id] == s {
		delete(p.m, id)
	}
	return true
}
