package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// maxLibraryChecks bounds how many library roots one pass checks at once, so
// one hung NAS delays no other library beyond the check timeout.
const maxLibraryChecks = 4

// LibraryJobOptions configures LibraryJob.
type LibraryJobOptions struct {
	Pool *pgxpool.Pool
	// Events is the hub of the browser listener (ADR 0012).
	Events *events.Hub
	// Library is the file access configuration, the same as the browser
	// listener's (library.check_timeout, mount table).
	Library library.Options
	// Interval is library.check_interval.
	Interval time.Duration
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// LibraryJob keeps the stored availability of every library current
// (FR-AUDIO-015, ADR 0054). Every Interval it checks every library, enabled
// or not (a disabled library's state is shown to administrators and is
// current when it is enabled again), with refreshLibraryAvailability, which
// publishes a `library` event only when the availability changed. Passes
// never overlap: Run does one at a time.
type LibraryJob struct {
	srv      *appServer
	interval time.Duration
}

// NewLibraryJob returns the job; Run starts it.
func NewLibraryJob(o LibraryJobOptions) *LibraryJob {
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Logger = logging.OrDiscard(o.Logger)
	return &LibraryJob{
		interval: o.Interval,
		srv: &appServer{
			queries: db.New(o.Pool), events: o.Events, library: o.Library, now: o.Now, log: o.Logger,
		},
	}
}

// Run checks every library each interval until ctx ends. The first pass runs
// one interval after the start, since creating and listing already check.
func (j *LibraryJob) Run(ctx context.Context) {
	if j.interval <= 0 {
		return
	}
	t := time.NewTicker(j.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			j.Pass(ctx)
		}
	}
}

// Pass checks every library once and returns when all checks ended. A failed
// check is logged and does not stop the others.
func (j *LibraryJob) Pass(ctx context.Context) {
	s := j.srv
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	libs, err := s.queries.ListLibraries(dctx)
	cancel()
	if err != nil {
		s.storeFailure(ctx, "library availability job", err)
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxLibraryChecks)
loop:
	for _, l := range libs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			// A panic is logged by supervise.Recover; the next pass checks
			// the library again.
			err := supervise.Recover(s.log, "library availability check", func() error {
				_, err := s.refreshLibraryAvailability(ctx, "library availability job", l)
				return err
			})
			switch {
			case err == nil, errors.Is(err, errLibraryGone), errors.Is(err, supervise.ErrPanicked):
			case ctx.Err() != nil:
			default:
				s.storeFailure(ctx, "library availability job", err)
			}
		}()
	}
	wg.Wait()
}
