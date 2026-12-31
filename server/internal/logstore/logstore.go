// Package logstore reads the logs of all parts of motif and of every speaker
// from a VictoriaLogs store beside the server (ADR 0187). A collector fills the
// store; the server only asks it, and deletes the lines of a removed speaker.
//
// What a user types never becomes part of the query language: words go in as
// quoted patterns, everything else is one of a few known values.
package logstore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/speakerlogs"
)

const (
	timeout = 5 * time.Second
	// maxAnswer bounds one answer of the store: 1000 lines of a few kilobytes.
	maxAnswer = 16 << 20
	maxLine   = 1 << 20
)

// Levels are the levels of a line, the least serious first.
var Levels = []string{"debug", "info", "warning", "error"}

// speakerSource is the source of the lines that speakers sent.
const speakerSource = "speaker"

// Store asks a VictoriaLogs server.
type Store struct {
	base   string
	client *http.Client
}

// New returns the store at the base address; nil for an empty one.
func New(base string) *Store {
	if base == "" {
		return nil
	}
	return &Store{base: strings.TrimSuffix(base, "/"), client: &http.Client{
		Timeout: timeout,
		// The store is a neighbour with a plain address: no proxy, no redirect.
		Transport:     &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// ErrNoStore means the server runs without a log store.
var ErrNoStore = errors.New("logstore: no store is set")

// Query says which lines. Zero values do not narrow it down.
type Query struct {
	// Source is a LogSource of app-api.yaml.
	Source  string
	Speaker uuid.UUID
	// Level takes this level and the more serious ones.
	Level string
	// Search are words a line has to hold, in any order and case.
	Search string
	// From is the oldest time; Before is the time of a line, not included.
	From, Before time.Time
}

// Line is one line of the store.
type Line struct {
	At                             time.Time
	Source, Level, Text, Component string
	Details                        string
	Speaker                        uuid.UUID // uuid.Nil when no speaker sent it
}

// logsQL is q in the query language of the store.
func (q Query) logsQL() string {
	var b strings.Builder
	at := func(op string, t time.Time) {
		if !t.IsZero() {
			b.WriteString(`_time:` + op + t.UTC().Format(time.RFC3339Nano) + ` `)
		}
	}
	at(">=", q.From)
	at("<", q.Before)
	switch {
	case q.Speaker != uuid.Nil:
		b.WriteString(`{speaker=` + strconv.Quote(q.Speaker.String()) + `} `)
	case q.Source != "":
		b.WriteString(`{source=` + strconv.Quote(q.Source) + `} `)
	}
	if i := slices.Index(Levels, q.Level); i > 0 {
		b.WriteString(`level:in(` + strings.Join(Levels[i:], ",") + `) `)
	}
	for word := range strings.FieldsSeq(q.Search) {
		pattern := strconv.Quote("(?i)" + regexp.QuoteMeta(word))
		b.WriteString(`(_msg:~` + pattern + ` or component:~` + pattern + ` or details:~` + pattern + `) `)
	}
	if b.Len() == 0 {
		return "*"
	}
	return strings.TrimSuffix(b.String(), " ")
}

// Read returns the newest lines of the query, newest first, at most limit, and
// whether there are more. Values shaped like a secret are replaced
// (NFR-OPS-002): the database and the media server write what they want.
func (s *Store) Read(ctx context.Context, q Query, limit int) (lines []Line, more bool, err error) {
	body, err := s.ask(ctx, "/select/logsql/query", url.Values{"query": {q.logsQL()}, "limit": {strconv.Itoa(limit + 1)}})
	if err != nil {
		return nil, false, err
	}
	scan := bufio.NewScanner(bytes.NewReader(body))
	scan.Buffer(nil, maxLine)
	for scan.Scan() {
		var r struct {
			At        time.Time `json:"_time"`
			Text      string    `json:"_msg"`
			Source    string    `json:"source"`
			Speaker   string    `json:"speaker"`
			Level     string    `json:"level"`
			Component string    `json:"component"`
			Details   string    `json:"details"`
		}
		if err := json.Unmarshal(scan.Bytes(), &r); err != nil {
			return nil, false, fmt.Errorf("logstore: a line of the store: %w", err)
		}
		l := Line{At: r.At, Source: r.Source, Level: r.Level, Component: r.Component, Text: speakerlogs.Redact(r.Text), Details: speakerlogs.Redact(r.Details)}
		if r.Source == speakerSource {
			if l.Speaker, err = uuid.Parse(r.Speaker); err != nil {
				continue // no file the server wrote
			}
		}
		lines = append(lines, l)
	}
	if err := scan.Err(); err != nil {
		return nil, false, fmt.Errorf("logstore: answer of the store: %w", err)
	}
	// The store has the newest lines, but in no order.
	slices.SortFunc(lines, func(a, b Line) int { return b.At.Compare(a.At) })
	if more = len(lines) > limit; more {
		lines = lines[:limit]
	}
	return lines, more, nil
}

// Count are the warnings and errors of a part or a speaker in each step.
type Count struct {
	Source           string
	Speaker          uuid.UUID // uuid.Nil for a part
	Warnings, Errors []int
}

// Counts counts the warnings and errors in n steps from from on, for each part
// and speaker that had one, parts first.
func (s *Store) Counts(ctx context.Context, from time.Time, step time.Duration, n int) ([]Count, error) {
	body, err := s.ask(ctx, "/select/logsql/hits", url.Values{
		"query": {Query{Level: "warning"}.logsQL()},
		"start": {from.UTC().Format(time.RFC3339)}, "end": {from.Add(time.Duration(n) * step).UTC().Format(time.RFC3339)},
		"step": {strconv.Itoa(int(step.Seconds())) + "s"}, "field": {"source", "speaker", "level"},
	})
	if err != nil {
		return nil, err
	}
	var answer struct {
		Hits []struct {
			Fields     struct{ Source, Speaker, Level string }
			Timestamps []time.Time
			Values     []int
		}
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("logstore: answer of the store: %w", err)
	}
	var out []Count
	for _, h := range answer.Hits {
		speaker, _ := uuid.Parse(h.Fields.Speaker)
		if h.Fields.Source == speakerSource && speaker == uuid.Nil {
			continue
		}
		i := slices.IndexFunc(out, func(c Count) bool { return c.Source == h.Fields.Source && c.Speaker == speaker })
		if i < 0 {
			i = len(out)
			out = append(out, Count{Source: h.Fields.Source, Speaker: speaker, Warnings: make([]int, n), Errors: make([]int, n)})
		}
		into := out[i].Warnings
		if h.Fields.Level == "error" {
			into = out[i].Errors
		}
		for k, t := range h.Timestamps {
			if at := int(t.Sub(from) / step); k < len(h.Values) && !t.Before(from) && at < n {
				into[at] += h.Values[k]
			}
		}
	}
	slices.SortFunc(out, func(a, b Count) int {
		return strings.Compare(a.Speaker.String()+a.Source, b.Speaker.String()+b.Source)
	})
	return out, nil
}

// DeleteSpeaker deletes the lines of a speaker that is removed. The store does
// it in its own time.
func (s *Store) DeleteSpeaker(ctx context.Context, id uuid.UUID) error {
	if s == nil {
		return nil
	}
	_, err := s.ask(ctx, "/delete/run_task", url.Values{"filter": {Query{Speaker: id}.logsQL()}})
	return err
}

// Ready reports whether the store answers.
func (s *Store) Ready(ctx context.Context) error {
	_, err := s.ask(ctx, "/health", nil)
	return err
}

func (s *Store) ask(ctx context.Context, path string, form url.Values) ([]byte, error) {
	if s == nil {
		return nil, ErrNoStore
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("logstore: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("logstore: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, fmt.Errorf("logstore: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("logstore: the store answered %d: %.200s", resp.StatusCode, body)
	}
	return body, nil
}
