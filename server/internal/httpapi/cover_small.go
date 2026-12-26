package httpapi

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/library"
)

// Small covers (getLibraryCover with size=small; FR-AUDIO-021, ADR 0130):
// scaled on request, one at a time, and kept in memory.

const (
	// smallCoverCacheBytes bounds the charged bytes of the cache.
	smallCoverCacheBytes = 32 << 20
	// smallCoverCharge is charged for every entry beside its picture: the
	// key, the list and the map. It is all that "serve the stored picture"
	// costs, so it also bounds the number of entries.
	smallCoverCharge = 512
)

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
	// slot is held while a picture is read and scaled, so that one runs at a
	// time. What the picture before it left uncollected comes on top of its
	// memory; library.ShrinkCover returns it for a large one.
	slot chan struct{}

	mu      sync.Mutex
	used    int
	order   *list.List // of *smallCoverEntry, most recently used first
	entries map[smallCoverKey]*list.Element
}

func newSmallCovers(limit int, shrink func([]byte) ([]byte, bool)) *smallCovers {
	return &smallCovers{shrink: shrink, limit: limit, slot: make(chan struct{}, 1),
		order: list.New(), entries: map[smallCoverKey]*list.Element{}}
}

// get is the small cover for key, or nil when the stored picture is to be
// served. read reads the stored picture; it runs only when the cache has no
// answer. An error is that of read or the end of ctx, and is not remembered.
func (c *smallCovers) get(ctx context.Context, key smallCoverKey, read func() ([]byte, error)) ([]byte, error) {
	if data, ok := c.lookup(key); ok {
		return data, nil
	}
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err() //nolint:wrapcheck // the caller maps it
	}
	defer func() { <-c.slot }()
	if data, ok := c.lookup(key); ok { // made while waiting
		return data, nil
	}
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

func (c *smallCovers) lookup(key smallCoverKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*smallCoverEntry).data, true
}

// store adds an entry whose key the cache does not hold (the caller has the
// slot) and drops the least recently used ones over the limit.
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
