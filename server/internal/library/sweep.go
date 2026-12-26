package library

import (
	"context"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// Bounds of the stale temporary file sweep.
const (
	sweepMaxDepth   = 32
	sweepMaxEntries = 200_000
)

// SweepTemp removes the stale upload temporary files (.motif-upload-*.part)
// below the root, left by an interrupted server (ADR 0063 point 4). Call it
// at start, before uploads are accepted. The walk is bounded: it does not
// follow symlinks or enter hidden folders, goes at most sweepMaxDepth folders
// deep, looks at no more than sweepMaxEntries entries and stops after most
// of the check timeout. It returns the number of files removed; an
// unreadable folder is skipped. Only an unavailable root or the end of ctx
// is an error.
func (r *Root) SweepTemp(ctx context.Context) (int, error) {
	return bounded(ctx, r.log, r.path, r.timeout, func() (int, error) {
		root, err := r.open()
		if err != nil {
			return 0, err
		}
		defer root.Close()
		s := sweeper{ctx: ctx, root: root, deadline: time.Now().Add(r.timeout * 4 / 5), left: sweepMaxEntries}
		s.walk("", 0)
		return s.removed, nil
	}, nil)
}

type sweeper struct {
	ctx      context.Context
	root     *os.Root
	deadline time.Time
	left     int
	removed  int
}

func (s *sweeper) walk(rel string, depth int) {
	name := rel
	if name == "" {
		name = "."
	}
	dir, err := s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	des, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return
	}
	for _, de := range des {
		if s.ctx.Err() != nil || s.left <= 0 || !time.Now().Before(s.deadline) {
			return
		}
		s.left--
		child := joinRel(rel, de.Name())
		switch {
		case de.Type() == fs.ModeDir:
			if depth < sweepMaxDepth && !hiddenName(de.Name()) {
				s.walk(child, depth+1)
			}
		case de.Type().IsRegular() && isTempName(de.Name()):
			if s.root.Remove(child) == nil {
				s.removed++
			}
		}
	}
}
