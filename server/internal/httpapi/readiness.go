package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

func init() { implementApp("getReadiness") }

// Pinger reports whether the database is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// ReadinessTimeout bounds the database ping of getReadiness.
const ReadinessTimeout = 2 * time.Second

// GetReadiness reports whether the database answers a ping within
// ReadinessTimeout (FR-OPS-008). It reveals nothing else.
func (s *appServer) GetReadiness(ctx context.Context, _ appapi.GetReadinessRequestObject) (appapi.GetReadinessResponseObject, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadinessTimeout)
	defer cancel()
	if s.db == nil || s.db.Ping(ctx) != nil {
		return getReadiness503{appapi.GetReadiness503JSONResponse{Ready: false, Database: appapi.ReadinessDatabaseUnreachable}}, nil
	}
	return getReadiness200{appapi.GetReadiness200JSONResponse{Ready: true, Database: appapi.ReadinessDatabaseReachable}}, nil
}

// getReadiness200 and getReadiness503 add Cache-Control: no-store, so no
// cache keeps a stale readiness answer.
type getReadiness200 struct {
	appapi.GetReadiness200JSONResponse
}

func (r getReadiness200) VisitGetReadinessResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	return r.GetReadiness200JSONResponse.VisitGetReadinessResponse(w)
}

type getReadiness503 struct {
	appapi.GetReadiness503JSONResponse
}

func (r getReadiness503) VisitGetReadinessResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	return r.GetReadiness503JSONResponse.VisitGetReadinessResponse(w)
}
