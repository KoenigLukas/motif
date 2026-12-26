package logging

import (
	"context"
	"crypto"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/common"
)

// redacted stands in for a private key in a line.
const redacted = "[redacted]"

// emptyText stands in for a record with no message and no attributes, as
// NodeLogLine.text has minLength 1.
const emptyText = "(no message)"

// NewWithSink is New whose records also feed sink (ADR 0075 point 5): the
// JSON lines on w stay as they are, and each record at or above the level
// becomes a Line in the sink's ring and upload queue.
func NewWithSink(w io.Writer, level, component string, sink *Sink) (*slog.Logger, error) {
	l, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	out := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l})
	return slog.New(NewHandler(out, l, sink)).With("component", component), nil
}

// WithoutUpload returns a logger whose records go to standard output and
// the ring but never to the upload queue; the uploader logs its own
// failures through it, so they are never queued again. A logger not built
// on a Handler is returned unchanged.
func WithoutUpload(l *slog.Logger) *slog.Logger {
	h, ok := l.Handler().(*Handler)
	if !ok {
		return l
	}
	c := *h
	c.noUpload = true
	return slog.New(&c)
}

// Handler is a slog.Handler that passes each record to an output handler
// and also renders it as a Line for a Sink. Both see the same level.
type Handler struct {
	out      slog.Handler
	level    slog.Leveler
	sink     *Sink
	goas     []groupOrAttrs
	noUpload bool
}

// groupOrAttrs is one WithGroup or WithAttrs call.
type groupOrAttrs struct {
	group string
	attrs []slog.Attr
}

var _ slog.Handler = (*Handler)(nil)

// NewHandler returns a Handler over out at level; a nil sink only passes
// records to out.
func NewHandler(out slog.Handler, level slog.Leveler, sink *Sink) *Handler {
	if level == nil {
		level = slog.LevelInfo
	}
	return &Handler{out: out, level: level, sink: sink}
}

// Enabled reports whether level is at or above the handler's level.
func (h *Handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

// Handle writes r to the output handler and records it in the sink.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	if !h.Enabled(ctx, r.Level) {
		return nil
	}
	err := h.out.Handle(ctx, r)
	if h.sink != nil {
		h.sink.add(h.line(r), !h.noUpload)
	}
	return err
}

// WithAttrs returns a Handler with attrs added to each record.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return h.with(groupOrAttrs{attrs: attrs}, h.out.WithAttrs(attrs))
}

// WithGroup returns a Handler that puts the following attributes in group
// name.
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return h.with(groupOrAttrs{group: name}, h.out.WithGroup(name))
}

func (h *Handler) with(g groupOrAttrs, out slog.Handler) *Handler {
	c := *h
	c.out = out
	c.goas = append(h.goas[:len(h.goas):len(h.goas)], g)
	return &c
}

// line renders r: the level mapped onto the contract's LogLevel and the
// text "message key=value ...", truncated to MaxTextBytes bytes.
func (h *Handler) line(r slog.Record) Line {
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	var f fields
	prefix := ""
	for _, g := range h.goas {
		if g.group != "" {
			prefix += g.group + "."
			continue
		}
		for _, a := range g.attrs {
			f.attr(prefix, a)
		}
	}
	r.Attrs(func(a slog.Attr) bool {
		f.attr(prefix, a)
		return true
	})
	return Line{LoggedAt: t.UTC(), Level: levelOf(r.Level), Text: f.text(r.Message)}
}

// levelOf maps a slog level onto the contract's LogLevel enum.
func levelOf(l slog.Level) common.LogLevel {
	switch {
	case l < slog.LevelInfo:
		return common.Debug
	case l < slog.LevelWarn:
		return common.Info
	case l < slog.LevelError:
		return common.Warning
	}
	return common.Error
}

// fields collects rendered attributes by full key. A key given again (the
// "component" of a wrapped logger) keeps its first position and takes the
// later, innermost value.
type fields struct {
	keys  []string
	vals  []string
	index map[string]int
}

func (f *fields) attr(prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, ga := range a.Value.Group() {
			f.attr(p, ga)
		}
		return
	}
	f.set(prefix+a.Key, formatValue(a.Value))
}

func (f *fields) set(key, val string) {
	if f.index == nil {
		f.index = map[string]int{}
	}
	if i, ok := f.index[key]; ok {
		f.vals[i] = val
		return
	}
	f.index[key] = len(f.keys)
	f.keys = append(f.keys, key)
	f.vals = append(f.vals, val)
}

func (f *fields) text(msg string) string {
	var b strings.Builder
	b.WriteString(msg)
	for i, k := range f.keys {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(quote(k))
		b.WriteByte('=')
		b.WriteString(quote(f.vals[i]))
	}
	s := strings.ToValidUTF8(b.String(), string(utf8.RuneError))
	if s == "" {
		return emptyText
	}
	return truncate(s, MaxTextBytes)
}

// truncate cuts s to at most n bytes, backing up to the start of a UTF-8
// character so a code point is never split. s must be valid UTF-8.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// formatValue renders a resolved value.
func formatValue(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		return formatAny(v.Any())
	}
	return v.String()
}

// formatAny renders an arbitrary value: an error by its message, a private
// key (anything with Public, as crypto.Signer) as [redacted], a Stringer by
// String (the secret-holding types redact there too), anything else with
// %+v. A panicking method renders as its panic.
func formatAny(x any) (s string) {
	defer func() {
		if p := recover(); p != nil {
			s = fmt.Sprintf("!PANIC: %v", p)
		}
	}()
	switch t := x.(type) {
	case nil:
		return "<nil>"
	case interface{ Public() crypto.PublicKey }:
		return redacted
	case error:
		return t.Error()
	case fmt.Stringer:
		return t.String()
	}
	// Structs are rendered as the stdout JSON handler renders them, so an
	// unexported field never reaches the ring or the server.
	if k := reflect.Indirect(reflect.ValueOf(x)).Kind(); k == reflect.Struct || k == reflect.Map || k == reflect.Slice {
		if b, err := json.Marshal(x); err == nil {
			return string(b)
		}
	}
	return fmt.Sprintf("%+v", x)
}

// quote quotes s when it is empty or holds a space, '=', '"' or a
// character that is not printable, as slog's text handler does.
func quote(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		if unicode.IsSpace(r) || r == '=' || r == '"' || !unicode.IsPrint(r) || r == utf8.RuneError {
			return strconv.Quote(s)
		}
	}
	return s
}
