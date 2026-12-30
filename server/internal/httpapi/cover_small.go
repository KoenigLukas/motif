package httpapi

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"
	"sync"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// Small covers (getLibraryCover with size=small; FR-AUDIO-021, ADR 0130):
// scaled on request, a few at once (ADR 0169), and kept in memory.

const (
	// smallCoverCacheBytes bounds the charged bytes of the cache.
	smallCoverCacheBytes = 32 << 20
	// smallCoverCharge is charged for every entry beside its picture: the
	// key, the list and the map. It is all that "serve the stored picture"
	// costs, so it also bounds the number of entries.
	smallCoverCharge = 512
	// maxSmallCoverSlots is the most pictures read and scaled at once.
	maxSmallCoverSlots = 8
)

// smallCoverSlots is how many pictures are scaled at once: half the
// processors, so that music and the other requests keep the rest.
func smallCoverSlots() int { return min(max(runtime.GOMAXPROCS(0)/2, 1), maxSmallCoverSlots) }

// smallCoverKey names one small cover. The ETag is made from the item, its
// size and its modification time only, so the library belongs to the key.
type smallCoverKey struct {
	library uuid.UUID
	etag    string
}

type smallCoverEntry struct {
	key  smallCoverKey
	data []byte // nil: serve the stored picture
}

func (e *smallCoverEntry) charge() int { return smallCoverCharge + len(e.data) }

// smallCovers makes and keeps small covers, the least recently used out
// first. It is asked only after the caller's right, the library and the file
// were checked. It is safe for concurrent use.
type smallCovers struct {
	shrink func([]byte) ([]byte, bool)
	limit  int
	// slots are held while a picture is read and scaled.
	// library.ShrinkCover bounds what the pictures need together.
	slots chan struct{}

	mu sync.Mutex
	// making has the pictures being read and scaled; the channel closes when
	// that is over, whatever came of it.
	making  map[smallCoverKey]chan struct{}
	used    int
	order   *list.List // of *smallCoverEntry, most recently used first
	entries map[smallCoverKey]*list.Element
}

func newSmallCovers(limit, slots int, shrink func([]byte) ([]byte, bool)) *smallCovers {
	return &smallCovers{shrink: shrink, limit: limit, slots: make(chan struct{}, slots),
		making: map[smallCoverKey]chan struct{}{},
		order:  list.New(), entries: map[smallCoverKey]*list.Element{}}
}

// get is the small cover for key, or nil when the stored picture is to be
// served. read reads the stored picture; it runs only when the cache has no
// answer. An error is that of read or the end of ctx, and is not remembered.
func (c *smallCovers) get(ctx context.Context, key smallCoverKey, read func() ([]byte, error)) ([]byte, error) {
	for {
		data, made, others := c.lookup(key)
		if made {
			return data, nil
		}
		if others == nil {
			break // this request makes it
		}
		select {
		case <-others:
		case <-ctx.Done():
			return nil, ctx.Err() //nolint:wrapcheck // the caller maps it
		}
	}
	defer c.made(key)
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err() //nolint:wrapcheck // the caller maps it
	}
	defer func() { <-c.slots }()
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the caller maps it
	}
	stored, err := read()
	if err != nil {
		return nil, err
	}
	data, ok := c.shrink(stored)
	if !ok {
		data = nil
	}
	c.store(&smallCoverEntry{key: key, data: data})
	return data, nil
}

// lookup is the picture for key (ok), or the channel that closes when another
// request is done making it. Without either the caller makes it, and calls
// made in the end.
func (c *smallCovers) lookup(key smallCoverKey) (data []byte, ok bool, others chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*smallCoverEntry).data, true, nil
	}
	if others := c.making[key]; others != nil {
		return nil, false, others
	}
	c.making[key] = make(chan struct{})
	return nil, false, nil
}

func (c *smallCovers) made(key smallCoverKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	close(c.making[key])
	delete(c.making, key)
}

// store adds an entry whose key the cache does not hold (only the caller makes
// it) and drops the least recently used ones over the limit.
func (c *smallCovers) store(e *smallCoverEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[e.key] = c.order.PushFront(e)
	c.used += e.charge()
	for c.used > c.limit {
		last := c.order.Remove(c.order.Back()).(*smallCoverEntry)
		delete(c.entries, last.key)
		c.used -= last.charge()
	}
}

// parseCoverSize reads the optional size parameter: absent is the stored
// picture; a value outside the enum is 400 invalid_request.
func parseCoverSize(p *appapi.CoverSize) (small bool, aerr apiError, ok bool) {
	if p == nil {
		return false, apiError{}, true
	}
	if p.Valid() {
		return true, apiError{}, true
	}
	return false, apiError{code: errcode.InvalidRequest, msg: "A path, query or header parameter is malformed."}, false
}

// smallCover is the small form of the picture at off in the opened f; nil
// data when the stored picture is to be served. The answer is not nil when
// the picture could not be read.
func (s *appServer) smallCover(ctx context.Context, op string, key smallCoverKey, root *library.Root, f *os.File, off, length int64) ([]byte, *apiError) {
	if length <= library.ShrinkMinBytes {
		return nil, nil
	}
	data, err := s.smallCovers.get(ctx, key, func() ([]byte, error) {
		stored := bytes.NewBuffer(make([]byte, 0, length+bytes.MinRead))
		_, err := io.Copy(stored, newCoverBody(ctx, root, f, off, length))
		return stored.Bytes(), err //nolint:wrapcheck // mapped below
	})
	switch {
	case err == nil:
		return data, nil
	case errors.Is(err, library.ErrUnavailable):
		s.log.LogAttrs(ctx, slog.LevelInfo, "library unavailable",
			slog.String("operation", op), slog.String("reason", err.Error()))
		return nil, &errLibraryUnavailable
	case ctx.Err() != nil:
		e := s.storeFailure(ctx, op, err)
		return nil, &e
	}
	return nil, &errNoCover
}
