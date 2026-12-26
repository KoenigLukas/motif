package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
)

// The limits of NewestFolders (ADR 0141 point 3). Its time limit is the
// deadline of the caller's context.
const (
	// MaxNewestDepth is the deepest level read; the root is level 0.
	MaxNewestDepth = 32
	// MaxNewestFolders is the most folders taken into one walk, the root
	// included.
	MaxNewestFolders = 50_000
)

// dirChunk is how many entries of a folder are read at once.
const dirChunk = 1024

// NewestFolders walks the folders of the whole library and returns the keep
// album folders that changed last (FR-AUDIO-021, D-252, ADR 0141). An album
// is a folder, the root included, that directly holds a regular file with a
// name isMember accepts. The order is the folder's own modification time,
// newest first, then its name in displayed order (the root's is ""), then its
// path. The root has no item ID (it is ""), like everywhere.
//
// It is made for a large NAS library: the times of files are never read, and
// a file's type comes from the folder's listing, so only folders and links
// are looked up. Every folder is one bounded call of the root, one after the
// other, so the walk holds at most one of the root's call slots. Links are
// followed as List follows them; hidden entries, links that leave the
// library, a folder reached a second time and a folder that cannot be read
// for a reason of its own are passed over.
//
// incomplete reports that a limit or the deadline of ctx ended the walk
// early; the folders are then the newest of those seen, breadth first. A
// canceled ctx is an error, and so is ErrUnavailable: the library, or a
// single folder, did not answer within the root's timeout.
//
// isMember runs inside the bounded calls, never twice at once. It must not
// block, and after an early end it may still be called for a moment.
func (r *Root) NewestFolders(ctx context.Context, keep int, isMember func(name string) bool) (folders []Entry, incomplete bool, err error) {
	return r.newestFolders(ctx, keep, isMember, MaxNewestDepth, MaxNewestFolders)
}

func (r *Root) newestFolders(ctx context.Context, keep int, isMember func(name string) bool, maxDepth, maxFolders int) (newest []Entry, incomplete bool, err error) {
	w := albumWalk{r: r, isMember: isMember, maxFolders: maxFolders}
	taken := 1 // folders ever put into a level, so also the bound of its size
	level := []string{""}
	for depth := 0; len(level) > 0; depth++ {
		var next []string
		for _, rel := range level {
			var f albumFolder
			err := ctx.Err()
			if err == nil {
				f, err = bounded(ctx, r.log, r.path, r.timeout, func() (albumFolder, error) { return w.read(ctx, rel) }, nil)
			}
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				return newest, true, nil
			case errors.Is(err, ErrNotFound) && rel == "":
				return nil, false, fmt.Errorf("%w: cannot read %s: %w", ErrUnavailable, r.path, err)
			case errors.Is(err, ErrNotFound):
				r.log.Debug("library folder passed over in the walk for the newest albums", "rel", rel, "error", err.Error())
				continue
			case err != nil:
				return nil, false, err
			}
			if f.album {
				newest = keepNewest(newest, f.entry, keep)
			}
			sub := f.sub
			if depth == maxDepth {
				sub = nil
			}
			sub = sub[:min(len(sub), maxFolders-taken)]
			if f.cut || len(sub) < len(f.sub) {
				incomplete = true
			}
			taken += len(sub)
			next = append(next, sub...)
		}
		level = next
	}
	return newest, incomplete, nil
}

// keepNewest puts e into newest, which is in order, and drops what is then
// beyond keep.
func keepNewest(newest []Entry, e Entry, keep int) []Entry {
	i, _ := slices.BinarySearchFunc(newest, e, func(a, b Entry) int {
		return cmp.Or(b.ModifiedAt.Compare(a.ModifiedAt), compareNames(a.Name, b.Name), strings.Compare(a.Rel, b.Rel))
	})
	newest = slices.Insert(newest, i, e)
	return newest[:min(len(newest), keep)]
}

// albumWalk is what the bounded calls of one NewestFolders share. They run
// one after the other, and the walk ends with the first one it gives up on,
// so they need no lock.
type albumWalk struct {
	r          *Root
	isMember   func(name string) bool
	maxFolders int
	visited
}

// albumFolder is one folder read by an albumWalk.
type albumFolder struct {
	entry Entry
	album bool
	// sub are the paths of its subfolders in displayed order; cut reports
	// that there are more of them than a whole walk may take.
	sub []string
	cut bool
}

// read reads the folder at rel. A folder walked before gives the zero value.
// Errors: ErrNotFound for this folder alone, ErrUnavailable, the end of ctx.
func (w *albumWalk) read(ctx context.Context, rel string) (albumFolder, error) {
	root, err := w.r.open()
	if err != nil {
		return albumFolder{}, err
	}
	defer root.Close()
	name := rel
	if name == "" {
		name = "."
	}
	// O_NONBLOCK: a folder swapped to a FIFO does not block the open.
	dir, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return albumFolder{}, itemError(err)
	}
	defer dir.Close()
	fi, err := dir.Stat()
	switch {
	case err != nil:
		return albumFolder{}, itemError(err)
	case !fi.IsDir():
		return albumFolder{}, fmt.Errorf("%w: no folder any more", ErrNotFound)
	case w.visit(fi):
		return albumFolder{}, nil
	}
	f, err := w.scan(ctx, rel, dir, root.Stat)
	if err != nil {
		return albumFolder{}, err
	}
	id, _ := EncodeItemID(rel) // "" for the root; scan passed on only paths that have one
	f.entry = Entry{ItemID: id, Name: strings.TrimPrefix(path.Base("/"+rel), "/"), Type: EntryFolder, Rel: rel, ModifiedAt: fi.ModTime()}
	return f, nil
}

// scan goes through the entries of the folder at rel. stat follows a link; it
// is called for nothing else.
func (w *albumWalk) scan(ctx context.Context, rel string, dir fs.ReadDirFile, stat func(rel string) (fs.FileInfo, error)) (albumFolder, error) {
	var f albumFolder
	for {
		des, err := dir.ReadDir(dirChunk)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return f, itemError(err)
		}
		if ctx.Err() != nil {
			return f, ctx.Err()
		}
		for _, de := range des {
			if hiddenName(de.Name()) {
				continue
			}
			child := path.Join(rel, de.Name())
			mode := de.Type()
			if mode&fs.ModeSymlink != 0 {
				target, err := stat(child)
				if IsShareError(err) {
					return f, itemError(err)
				}
				if err != nil {
					continue // broken, a loop, or out of the library
				}
				mode = target.Mode()
			}
			switch {
			case mode.IsRegular():
				f.album = f.album || w.isMember(de.Name())
			case !mode.IsDir():
			default:
				if _, ok := EncodeItemID(child); ok {
					f.sub = append(f.sub, child)
				}
				if len(f.sub) >= 2*w.maxFolders {
					f.trim(w.maxFolders)
				}
			}
		}
	}
	f.trim(w.maxFolders)
	return f, nil
}

// trim sorts the subfolders and keeps the first limit of them, so which ones
// stay does not depend on the order the file system lists them in.
func (f *albumFolder) trim(limit int) {
	slices.SortFunc(f.sub, func(a, b string) int { return compareNames(path.Base(a), path.Base(b)) })
	if len(f.sub) > limit {
		f.sub, f.cut = f.sub[:limit], true
	}
}
