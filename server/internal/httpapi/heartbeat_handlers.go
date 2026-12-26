package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

func init() { implement(operations.Client, clientImplemented, []string{"sendHeartbeat"}) }

// heartbeatError answers sendHeartbeat with an error envelope.
type heartbeatError struct{ apiError }

func (e heartbeatError) VisitSendHeartbeatResponse(w http.ResponseWriter) error { return e.write(w) }

// SendHeartbeat records a heartbeat of the authenticated, adopted node
// (FR-DISC-004). The router has verified the node key and credential, so
// this request is the node's own and may update its address (FR-DISC-003);
// a request without the credential never reaches this handler and changes
// nothing (nodeAuthenticator). The liveness tracker records the heartbeat on
// the monotonic clock (NFR-DISC-002) and publishes a change of the online
// state. The database is written only when the tracker says so
// (nodes.PersistInterval: first heartbeat since the start, return from
// offline, new address, or a minute since the last write), so a 10 s
// heartbeat does not cause a write every period; last_heartbeat_at is
// display only.
func (s *clientServer) SendHeartbeat(ctx context.Context, _ clientapi.SendHeartbeatRequestObject) (clientapi.SendHeartbeatResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return heartbeatError{apiError{code: errcode.Unauthenticated, msg: "Authentication is required."}}, nil
	}
	id := uuid.UUID(node.SpeakerID.Bytes)
	persisted := false
	if s.queries != nil && s.liveness.NeedsPersist(id, node.Address) {
		dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
		defer cancel()
		n, err := s.queries.RecordHeartbeat(dctx, db.RecordHeartbeatParams{At: s.now(), Address: node.Address, ID: node.SpeakerID})
		if err != nil {
			code := logStoreFailure(ctx, s.log, "heartbeat not stored", "sendHeartbeat", err)
			return heartbeatError{apiError{code: code, msg: "The heartbeat could not be stored."}}, nil
		}
		if n == 0 { // removed (or no longer adopted) since the lookup
			s.liveness.Forget(id)
			// Gone: 404 (IR-DISC-001). Still there but no longer adopted
			// (rejected meanwhile): 401, like any non-adopted speaker.
			state, err := s.queries.SpeakerAdoptionState(dctx, node.SpeakerID)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return heartbeatError{apiError{code: errcode.NotFound, msg: "No speaker has this node key."}}, nil
			case err != nil:
				s.log.LogAttrs(ctx, slog.LevelError, "heartbeat state not read", slog.String("error", err.Error()))
				return heartbeatError{apiError{code: storeErrorCode(ctx, err), msg: "The heartbeat could not be stored."}}, nil
			case state != "adopted":
				return heartbeatError{apiError{code: errcode.Unauthenticated, msg: "Authentication is required."}}, nil
			}
			// Adopted again between the two statements: ask the node to retry.
			return heartbeatError{apiError{code: errcode.Unauthenticated, msg: "Authentication is required."}}, nil
		}
		persisted = true
	}
	s.liveness.Beat(id, node.Address, persisted)
	return clientapi.SendHeartbeat200JSONResponse{
		SpeakerId:                id,
		AdoptionState:            clientapi.HeartbeatResultAdoptionStateAdopted,
		HeartbeatIntervalSeconds: int(s.nodes.HeartbeatInterval.Std().Seconds()),
	}, nil
}
