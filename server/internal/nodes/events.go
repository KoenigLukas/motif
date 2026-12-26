package nodes

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/events"
)

// audienceTimeout bounds the database read of one event audience.
const audienceTimeout = 5 * time.Second

// AudienceFunc builds the event audience of a speaker (audience.Speaker
// on the database). It may do I/O.
type AudienceFunc func(ctx context.Context, speakerID uuid.UUID) (events.Audience, error)

// Publisher returns the Options.Changed callback that publishes a speaker
// resource_changed event to the users who may use the speaker and to the
// administrators when its online state changes (ADR 0012). A failure is
// logged; a lost event is repaired by the clients' next re-read.
func Publisher(hub *events.Hub, audience AudienceFunc, log *slog.Logger) func(uuid.UUID, bool) {
	return func(id uuid.UUID, online bool) {
		ctx, cancel := context.WithTimeout(context.Background(), audienceTimeout)
		defer cancel()
		aud, err := audience(ctx, id)
		if err != nil {
			log.LogAttrs(ctx, slog.LevelWarn, "speaker online event not published: audience failed",
				slog.String("speaker_id", id.String()), slog.String("error", err.Error()))
			return
		}
		if _, err := hub.Publish(events.Changed(events.ResourceSpeaker, id), aud); err != nil && !errors.Is(err, events.ErrClosed) {
			log.LogAttrs(ctx, slog.LevelWarn, "speaker online event not published",
				slog.String("speaker_id", id.String()), slog.Bool("online", online), slog.String("error", err.Error()))
		}
	}
}
