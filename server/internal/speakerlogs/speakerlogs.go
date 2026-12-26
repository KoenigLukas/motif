// Package speakerlogs stores the log lines speaker nodes upload and reads
// the newest back (FR-OPS-012, FR-OPS-013, FR-APP-015, ADR 0044). Each
// speaker has its own file, named by its speaker ID (a UUID, never a
// user-supplied path part), rotated by size with lumberjack and bounded in
// the number of kept files. Lines are redacted before they are written
// (NFR-OPS-002, NFR-SEC-004) and stored as one JSON object per line, so
// whatever a node sends stays one inert line.
package speakerlogs

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// Line is one stored log line.
type Line struct {
	ReceivedAt time.Time `json:"receivedAt"`
	Level      string    `json:"level"`
	Text       string    `json:"text"`
}

// Options configure a Store.
type Options struct {
	// Directory holds the speaker files; Open creates it.
	Directory string
	// MaxFileMiB is the size in MiB at which a speaker's file is rotated
	// (lumberjack counts whole megabytes).
	MaxFileMiB int
	// KeptFiles is the number of rotated files kept besides the current one.
	KeptFiles int
	// MaxAge is how long a line is kept: Tail does not return older lines,
	// and lumberjack removes rotated files older than it (in whole days) at
	// each rotation. Zero means no limit.
	MaxAge time.Duration
	// Compress gzips rotated files; Tail reads them.
	Compress bool
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// maxTextRunes is the contract's maxLength of a stored text (characters):
// the text of a line in app-api.yaml SpeakerLogLines.
const maxTextRunes = appapi.RuleSpeakerLogLinesLinesItemTextMaxLength

// Store is safe for concurrent use. Every speaker's lumberjack logger keeps
// a background goroutine for compression and pruning (its "mill") that lumberjack
// never stops, not even in Close; it is idle and holds no file, so a Delete
// followed by a new Append for the same speaker adds one more idle goroutine.
type Store struct {
	dir      string
	mib      int
	kept     int
	maxAge   time.Duration
	compress bool
	now      func() time.Time

	mu    sync.Mutex
	files map[uuid.UUID]*file
}

// file serializes the writes, reads and deletion of one speaker's files.
type file struct {
	mu     sync.Mutex
	lj     *lumberjack.Logger
	closed bool
}

// Open creates the directory and returns the store.
func Open(o Options) (*Store, error) {
	if o.Directory == "" || o.MaxFileMiB < 1 || o.KeptFiles < 0 {
		return nil, errors.New("speakerlogs: a directory, a file size of at least 1 MiB and a non-negative kept count are required")
	}
	if err := os.MkdirAll(o.Directory, 0o750); err != nil {
		return nil, fmt.Errorf("speakerlogs: %w", err)
	}
	// MkdirAll succeeds on a read-only existing directory: probe it.
	probe, err := os.CreateTemp(o.Directory, ".probe-*")
	if err != nil {
		return nil, fmt.Errorf("speakerlogs: directory is not writable: %w", err)
	}
	_ = probe.Close()
	if err := os.Remove(probe.Name()); err != nil {
		return nil, fmt.Errorf("speakerlogs: %w", err)
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &Store{dir: o.Directory, mib: o.MaxFileMiB, kept: o.KeptFiles, maxAge: o.MaxAge, compress: o.Compress, now: now, files: map[uuid.UUID]*file{}}, nil
}

func (s *Store) path(id uuid.UUID) string { return filepath.Join(s.dir, id.String()+".log") }

func (s *Store) file(id uuid.UUID) *file {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.files[id]
	if f == nil {
		days := int((s.maxAge + 24*time.Hour - 1) / (24 * time.Hour))
		f = &file{lj: &lumberjack.Logger{Filename: s.path(id), MaxSize: s.mib, MaxBackups: s.kept, MaxAge: days, Compress: s.compress}}
		s.files[id] = f
	}
	return f
}

// lock returns the speaker's file, locked and not closed.
func (s *Store) lock(id uuid.UUID) *file {
	for {
		f := s.file(id)
		f.mu.Lock()
		if !f.closed {
			return f
		}
		f.mu.Unlock()
	}
}

// Append redacts the lines and writes them for the speaker, stamped with
// receivedAt. The batch goes in one write, so a concurrent batch does not
// split it.
func (s *Store) Append(id uuid.UUID, receivedAt time.Time, lines []Line) error {
	var all bytes.Buffer
	parts := make([][]byte, 0, len(lines))
	for _, l := range lines {
		l.ReceivedAt = receivedAt.UTC()
		l.Text = capRunes(Redact(l.Text), maxTextRunes)
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		parts = append(parts, b)
		all.Write(b)
	}
	f := s.lock(id)
	defer f.mu.Unlock()
	if _, err := f.lj.Write(all.Bytes()); err != nil {
		if int64(all.Len()) <= int64(s.mib)<<20 {
			return fmt.Errorf("speakerlogs: %w", err)
		}
		// A batch larger than a whole file goes line by line.
		for _, p := range parts {
			if _, err := f.lj.Write(p); err != nil {
				return fmt.Errorf("speakerlogs: %w", err)
			}
		}
	}
	return nil
}

// Tail returns the newest limit lines, oldest first, reading the current
// file and, while more are needed, the rotated ones, newest first. A speaker
// without stored lines has none.
func (s *Store) Tail(id uuid.UUID, limit int) ([]Line, error) {
	out := []Line{}
	if limit < 1 {
		return out, nil
	}
	f := s.lock(id)
	defer f.mu.Unlock()
	names, err := s.names(id)
	if err != nil {
		return nil, err
	}
	var oldest time.Time
	if s.maxAge > 0 {
		oldest = s.now().Add(-s.maxAge)
	}
	for i := len(names) - 1; i >= 0 && len(out) < limit; i-- {
		ls, err := readFile(names[i])
		if err != nil {
			return nil, err
		}
		for j := len(ls) - 1; j >= 0 && len(out) < limit; j-- {
			if ls[j].ReceivedAt.Before(oldest) { // past the retention
				continue
			}
			out = append(out, ls[j])
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// names lists the speaker's files oldest first: the rotated ones by the
// timestamp in their names, then the current one.
func (s *Store) names(id uuid.UUID) ([]string, error) {
	all, err := filepath.Glob(filepath.Join(s.dir, id.String()+"-*.log*"))
	if err != nil {
		return nil, err
	}
	sort.Strings(all)
	// While lumberjack compresses a file, both forms exist: read the plain one.
	var rotated []string
	for _, n := range all {
		if strings.HasSuffix(n, ".log.gz") && slices.Contains(all, strings.TrimSuffix(n, ".gz")) {
			continue
		}
		if strings.HasSuffix(n, ".log") || strings.HasSuffix(n, ".log.gz") {
			rotated = append(rotated, n)
		}
	}
	return append(rotated, s.path(id)), nil
}

// capRunes shortens s to at most n characters.
func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func readFile(name string) ([]Line, error) {
	f, err := os.Open(name) //nolint:gosec // name is built from the directory and a UUID (Store.names), never from input
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Line
	var src io.Reader = f
	if strings.HasSuffix(name, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, nil // a file still being compressed, or damaged
		}
		defer gz.Close()
		src = gz
	}
	r := bufio.NewReader(src)
	for {
		b, err := r.ReadBytes('\n')
		if len(strings.TrimSpace(string(b))) > 0 {
			var l Line
			if json.Unmarshal(b, &l) == nil { // a torn line is skipped
				out = append(out, l)
			}
		}
		if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// Delete removes the speaker's files (a removed speaker's logs go with it).
func (s *Store) Delete(id uuid.UUID) error {
	f := s.lock(id)
	defer f.mu.Unlock()
	f.closed = true
	_ = f.lj.Close()
	s.mu.Lock()
	if s.files[id] == f {
		delete(s.files, id)
	}
	s.mu.Unlock()
	names, err := s.names(id)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Close closes every open file.
func (s *Store) Close() error {
	s.mu.Lock()
	open := s.files
	s.files = map[uuid.UUID]*file{}
	s.mu.Unlock()
	var first error
	for _, f := range open {
		f.mu.Lock()
		if err := f.lj.Close(); err != nil && first == nil {
			first = err
		}
		f.closed = true
		f.mu.Unlock()
	}
	return first
}
