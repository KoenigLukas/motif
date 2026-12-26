package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/events"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// Timing and bound of the pending-speaker expiry sweep.
const (
	// PendingExpiryInterval is the period of the sweep after its first run
	// at start.
	PendingExpiryInterval = time.Hour
	// pendingExpiryBatch bounds the rows one run deletes; the rest go in
	// the next run.
	pendingExpiryBatch = 1000
	// pendingExpiryTimeout bounds one run.
	pendingExpiryTimeout = 30 * time.Second
)

// staleSpeakerDeleter is the query of the sweep; tests pass a fake.
type staleSpeakerDeleter interface {
	DeleteStalePendingSpeakers(ctx context.Context, arg db.DeleteStalePendingSpeakersParams) ([]pgtype.UUID, error)
}

// PendingExpiryOptions configures a PendingExpiry.
type PendingExpiryOptions struct {
	Pool *pgxpool.Pool
	// Events is the live-update hub; the deletion of a pending speaker goes
	// to it.
	Events *events.Hub
	// Expiry is nodes.pending_expiry: a pending speaker whose
	// last contact is older is deleted. Zero or less means the default
	// (config.DefaultPendingExpiry), never "now".
	Expiry time.Duration
	// Now is the clock of the cutoff; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// PendingExpiry is the expiry sweep of pending speakers (NFR-SEC-001,
// FR-DISC-001): at start and then every PendingExpiryInterval it deletes up
// to pendingExpiryBatch pending speakers whose last contact
// (speakers.updated_at: registration, a changed address, a pairing code, or
// a contact recorded by registerNode at most hourly) is older than Expiry.
// Adopted and rejected speakers are never deleted: a rejected node stays
// rejected until fresh setup (registerNode), and rejected rows come only
// from administrators. Each deleted pending speaker sends administrators the
// pendingSpeaker resource_deleted event that adoption and rejection send. A
// failed run is logged and retried at the next tick; it never stops the
// server.
type PendingExpiry struct {
	queries staleSpeakerDeleter
	events  *events.Hub
	expiry  time.Duration
	now     func() time.Time
	log     *slog.Logger
}

// NewPendingExpiry returns the sweep; it runs nothing before Run.
func NewPendingExpiry(o PendingExpiryOptions) *PendingExpiry {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Expiry <= 0 {
		o.Expiry = config.DefaultPendingExpiry
	}
	p := &PendingExpiry{events: o.Events, expiry: o.Expiry, now: o.Now, log: logging.OrDiscard(o.Logger)}
	if o.Pool != nil {
		p.queries = db.New(o.Pool)
	}
	return p
}

// Run sweeps once, then every PendingExpiryInterval until ctx ends.
func (p *PendingExpiry) Run(ctx context.Context) {
	if ctx.Err() != nil || p.queries == nil {
		return
	}
	p.sweepLogged(ctx)
	t := time.NewTicker(PendingExpiryInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.sweepLogged(ctx)
		}
	}
}

func (p *PendingExpiry) sweepLogged(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, pendingExpiryTimeout)
	defer cancel()
	deleted, err := p.Sweep(runCtx)
	switch {
	case err != nil && ctx.Err() == nil:
		p.log.LogAttrs(ctx, slog.LevelWarn, "pending speaker expiry failed", slog.String("error", err.Error()))
	case deleted > 0:
		p.log.LogAttrs(ctx, slog.LevelInfo, "expired pending speakers deleted",
			slog.Int("count", deleted), slog.Bool("more", deleted == pendingExpiryBatch))
	}
}

// Sweep runs one bounded deletion and publishes its events. It returns the
// number of pending speakers deleted.
func (p *PendingExpiry) Sweep(ctx context.Context) (int, error) {
	ids, err := p.queries.DeleteStalePendingSpeakers(ctx, db.DeleteStalePendingSpeakersParams{
		Cutoff: p.now().Add(-p.expiry), MaxRows: pendingExpiryBatch,
	})
	if err != nil {
		return 0, err
	}
	if p.events != nil {
		for _, id := range ids {
			p.events.PublishLogged(ctx, p.log, events.Deleted(events.ResourcePendingSpeaker, store.UUIDOf(id)), events.Administrators())
		}
	}
	return len(ids), nil
}
