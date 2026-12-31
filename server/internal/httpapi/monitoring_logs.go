package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/logstore"
)

func init() { implementApp("getLogs", "getLogCounts") }

// The logs of all parts and speakers (ADR 0187), from the store that a
// collector beside the server fills.

const defaultLogsLimit = 100

func (e apiError) VisitGetLogsResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitGetLogsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

func (e apiError) VisitGetLogCountsResponse(w http.ResponseWriter) error { return e.write(w) }
func (a jsonOK) VisitGetLogCountsResponse(w http.ResponseWriter) error {
	return writeJSON(w, http.StatusOK, a.body)
}

// logQuery turns the parameters into a query; false when one is not valid.
func logQuery(p appapi.GetLogsParams, now time.Time) (q logstore.Query, limit int, ok bool) {
	rng := appapi.Hour
	if p.Range != nil {
		rng = *p.Range
	}
	level := appapi.LogLevelInfo
	if p.Level != nil {
		level = *p.Level
	}
	if limit = defaultLogsLimit; p.Limit != nil {
		limit = *p.Limit
	}
	if !rng.Valid() || !level.Valid() || p.Source != nil && !p.Source.Valid() || limit < 1 || limit > maxLogLimit {
		return q, 0, false
	}
	q = logstore.Query{Level: string(level), Source: textOf(p.Source), Search: textOf(p.Search), From: now.Add(-monitoringSteps[rng].Range)}
	if p.SpeakerId != nil {
		q.Speaker = *p.SpeakerId
	}
	var err error
	if p.Before != nil {
		q.Before, err = time.Parse(time.RFC3339Nano, *p.Before)
	}
	return q, limit, err == nil
}

// GetLogs reads the newest lines that fit, newest first (getLogs).
func (s *appServer) GetLogs(ctx context.Context, req appapi.GetLogsRequestObject) (appapi.GetLogsResponseObject, error) {
	q, limit, ok := logQuery(req.Params, s.now())
	if !ok {
		return apiError{code: errcode.InvalidRequest, msg: "A filter has no known value."}, nil
	}
	page := appapi.LogPage{Items: []appapi.LogEntry{}}
	if s.monitor.o.Logs == nil {
		return jsonOK{body: page}, nil
	}
	lines, more, err := s.monitor.o.Logs.Read(ctx, q, limit)
	if !s.monitor.logsAnswer(ctx, err) {
		return jsonOK{body: page}, nil
	}
	page.Available, page.More = true, more
	for _, l := range lines {
		page.Items = append(page.Items, appapi.LogEntry{
			Cursor: l.At.UTC().Format(time.RFC3339Nano), At: l.At.UTC(), Source: appapi.LogSource(l.Source), SpeakerId: speakerOf(l.Speaker),
			Level: appapi.LogLevel(l.Level), Text: l.Text, Component: some(l.Component), Details: some(l.Details),
		})
	}
	return jsonOK{body: page}, nil
}

func speakerOf(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// GetLogCounts counts the warnings and errors over time (getLogCounts).
func (s *appServer) GetLogCounts(ctx context.Context, req appapi.GetLogCountsRequestObject) (appapi.GetLogCountsResponseObject, error) {
	rng := appapi.Hour
	if req.Params.Range != nil {
		rng = *req.Params.Range
	}
	if !rng.Valid() {
		return apiError{code: errcode.InvalidRequest, msg: "range must be hour, day or week."}, nil
	}
	step := monitoringSteps[rng]
	n := int(step.Range / step.Step)
	// The step that runs now is the last one.
	from := s.now().Truncate(step.Step).Add(-time.Duration(n-1) * step.Step).UTC()
	out := appapi.LogCounts{From: from, StepSeconds: int(step.Step.Seconds()), Items: []appapi.LogCount{}}
	if s.monitor.o.Logs == nil {
		return jsonOK{body: out}, nil
	}
	counts, err := s.monitor.o.Logs.Counts(ctx, from, step.Step, n)
	if out.Available = s.monitor.logsAnswer(ctx, err); out.Available {
		for _, c := range counts {
			out.Items = append(out.Items, appapi.LogCount{Source: appapi.LogSource(c.Source), SpeakerId: speakerOf(c.Speaker), Warnings: c.Warnings, Errors: c.Errors})
		}
	}
	return jsonOK{body: out}, nil
}
