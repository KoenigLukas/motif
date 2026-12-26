package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/speakerlogs"
	"github.com/KoenigLukas/motif/server/internal/store"
)

func init() {
	implement(operations.Client, clientImplemented, []string{"uploadNodeLogs"})
	implementApp("getSpeakerLogs")
}

// Speaker logs (FR-OPS-012, FR-OPS-013, FR-APP-015, ADR 0044). The files live
// in package speakerlogs, which redacts every line before it is written
// (NFR-OPS-002, NFR-SEC-004).

// Log read limits of getSpeakerLogs (app-api.yaml).
const (
	defaultLogLimit = 200
	maxLogLimit     = 1000
)

func (e apiError) VisitGetSpeakerLogsResponse(w http.ResponseWriter) error { return e.write(w) }

func (a jsonOK) VisitGetSpeakerLogsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// logsError answers uploadNodeLogs with an error envelope.
type logsError struct{ apiError }

func (e logsError) VisitUploadNodeLogsResponse(w http.ResponseWriter) error { return e.write(w) }

// UploadNodeLogs stores the lines of the authenticated, adopted node under its
// own speaker ID, stamped with the server's receive time (FR-OPS-013); the
// node's wall-clock time is not stored, as its clock may be wrong (D-078).
// The router has verified the credential and applied the 64 KiB and
// 20-per-minute limits (FR-OPS-014). Either every line is stored or an
// error status answers.
func (s *clientServer) UploadNodeLogs(ctx context.Context, req clientapi.UploadNodeLogsRequestObject) (clientapi.UploadNodeLogsResponseObject, error) {
	node, ok := NodeFrom(ctx)
	if !ok || !node.Known {
		return logsError{apiError{code: errcode.Unauthenticated, msg: "Authentication is required."}}, nil
	}
	if req.Body == nil || len(req.Body.Lines) < clientapi.RuleLogBatchLinesMinItems || len(req.Body.Lines) > clientapi.RuleLogBatchLinesMaxItems {
		return logsError{apiError{code: errcode.InvalidRequest, msg: "A submission carries 1 to 1000 lines."}}, nil
	}
	lines := make([]speakerlogs.Line, 0, len(req.Body.Lines))
	for _, l := range req.Body.Lines {
		if l.Text == "" || utf8.RuneCountInString(l.Text) > clientapi.RuleNodeLogLineTextMaxLength || !validLogLevel(string(l.Level)) {
			return logsError{apiError{code: errcode.InvalidRequest, msg: "Every line needs a level and 1 to 4096 characters of text."}}, nil
		}
		lines = append(lines, speakerlogs.Line{Level: string(l.Level), Text: l.Text})
	}
	if s.speakerLogs == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "speaker logs are not configured")
		return logsError{apiError{code: errcode.InternalError, msg: "The log lines could not be stored."}}, nil
	}
	if err := s.speakerLogs.Append(uuid.UUID(node.SpeakerID.Bytes), s.now(), lines); err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "speaker logs not stored", slog.String("error", err.Error()))
		return logsError{apiError{code: errcode.InternalError, msg: "The log lines could not be stored."}}, nil
	}
	return clientapi.UploadNodeLogs204Response{}, nil
}

func validLogLevel(l string) bool {
	switch l {
	case "debug", "info", "warning", "error":
		return true
	}
	return false
}

// GetSpeakerLogs returns the newest stored lines of an adopted speaker,
// newest last (FR-APP-015). The router has admitted an administrator only
// (rule admin). It reads the stored files and never contacts the node
// (FR-OPS-013); a speaker that does not exist or is not adopted answers 404.
func (s *appServer) GetSpeakerLogs(ctx context.Context, req appapi.GetSpeakerLogsRequestObject) (appapi.GetSpeakerLogsResponseObject, error) {
	limit := defaultLogLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	if limit < 1 || limit > maxLogLimit {
		return apiError{code: errcode.InvalidRequest, msg: "limit must be from 1 to 1000."}, nil
	}
	id := req.SpeakerId
	notFound := apiError{code: errcode.NotFound, msg: "No such speaker."}
	if s.queries == nil || s.speakerLogs == nil {
		return notFound, nil
	}
	dctx, cancel := context.WithTimeout(ctx, store.QueryTimeout)
	defer cancel()

	state, err := s.queries.GetSpeakerAdoptionState(dctx, pgtype.UUID{Bytes: id, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return notFound, nil
	case err != nil:
		return apiError{code: storeErrorCode(ctx, err), msg: "The speaker could not be read."}, nil
	case state != "adopted":
		return notFound, nil
	}
	lines, err := s.speakerLogs.Tail(id, limit)
	if err != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "speaker logs not read", slog.String("error", err.Error()))
		return apiError{code: errcode.InternalError, msg: "The log lines could not be read."}, nil
	}
	type line struct {
		ReceivedAt time.Time `json:"receivedAt"`
		Level      string    `json:"level"`
		Text       string    `json:"text"`
	}
	out := struct {
		SpeakerID uuid.UUID `json:"speakerId"`
		Lines     []line    `json:"lines"`
	}{SpeakerID: id, Lines: make([]line, 0, len(lines))}
	for _, l := range lines {
		out.Lines = append(out.Lines, line{ReceivedAt: l.ReceivedAt, Level: l.Level, Text: l.Text})
	}
	return jsonOK{body: out}, nil
}
