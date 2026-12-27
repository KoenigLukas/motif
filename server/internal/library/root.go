package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/moby/sys/mountinfo"

	"github.com/KoenigLukas/motif/server/internal/logging"
)

// Kind is the audio_libraries.kind of a library.
type Kind string

// The library kinds of the data model.
const (
	KindServerFolder Kind = "server_folder"
	KindNASMount     Kind = "nas_mount"
)

// DefaultCheckTimeout bounds every operation when Options.Timeout is zero
// (library.check_timeout, ADR 0054).
const DefaultCheckTimeout = 5 * time.Second

// ErrInvalidRoot is returned by New when the kind, root path or expected
// mount source cannot describe a library root.
var ErrInvalidRoot = errors.New("invalid library root")

// Options configure a Root.
type Options struct {
	// Timeout bounds every operation (library.check_timeout); zero means
	// DefaultCheckTimeout.
	Timeout time.Duration
	// Mounts reads the mount table; nil means SystemMounts.
	Mounts MountLister
	// Logger receives the entries left out of listings; nil discards.
	Logger *slog.Logger
	// Refused is the refusal list of library roots (RefusedRoots): a root
	// equal to or under one of its folders is never opened, so a stored
	// root that the list refuses is unavailable. The zero value refuses the
	// system folders.
	Refused RefusedRoots
	// Probes remembers what ProbeEntries read; nil remembers nothing.
	Probes *ProbeMemory
	// Covers remembers what the cover lookups found; nil remembers nothing.
	Covers *CoverMemory
}

// Root is one library root. It holds no open handle: every operation opens
// the root anew through os.Root, so a remounted share or a changed
// directory is seen at once. A Root is safe for concurrent use.
type Root struct {
	kind    Kind
	path    string
	source  string
	timeout time.Duration
	mounts  MountLister
	log     *slog.Logger
	refused RefusedRoots
	probes  *ProbeMemory
	covers  *CoverMemory
}

// New describes a library root from the values of an audio_libraries row.
// It does no I/O. rootPath must be absolute; a nas_mount root needs a
// non-empty expectedMountSource.
func New(kind Kind, rootPath, expectedMountSource string, opts Options) (*Root, error) {
	switch kind {
	case KindServerFolder:
	case KindNASMount:
		if expectedMountSource == "" {
			return nil, fmt.Errorf("%w: nas_mount needs an expected mount source", ErrInvalidRoot)
		}
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", ErrInvalidRoot, kind)
	}
	if !filepath.IsAbs(rootPath) {
		return nil, fmt.Errorf("%w: root path %q is not absolute", ErrInvalidRoot, rootPath)
	}
	r := &Root{
		kind:    kind,
		path:    filepath.Clean(rootPath),
		source:  expectedMountSource,
		timeout: opts.Timeout,
		mounts:  opts.Mounts,
		log:     opts.Logger,
		refused: opts.Refused,
		probes:  opts.Probes,
		covers:  opts.Covers,
	}
	if r.timeout <= 0 {
		r.timeout = DefaultCheckTimeout
	}
	if r.mounts == nil {
		r.mounts = SystemMounts
	}
	r.log = logging.OrDiscard(r.log)
	return r, nil
}

// Availability is the result of Check. Reason explains an unavailable root
// for the log; it may name host paths and never goes to a client.
type Availability struct {
	Available bool
	Reason    string
}

// Check reports whether the root can be read now (FR-AUDIO-012,
// FR-AUDIO-015): a server_folder root must be a readable directory; a
// nas_mount root must in addition be a mount point with the expected
// source. A check that does not finish within the timeout is unavailable.
// Only the end of ctx returns an error.
func (r *Root) Check(ctx context.Context) (Availability, error) {
	_, err := bounded(ctx, r.log, r.path, r.timeout, func() (struct{}, error) {
		root, err := r.open()
		if err != nil {
			return struct{}{}, err
		}
		defer root.Close()
		dir, err := root.Open(".")
		if err != nil {
			return struct{}{}, fmt.Errorf("%w: cannot open %s: %w", ErrUnavailable, r.path, err)
		}
		defer dir.Close()
		if _, err := dir.ReadDir(1); err != nil && !errors.Is(err, io.EOF) {
			return struct{}{}, fmt.Errorf("%w: cannot read %s: %w", ErrUnavailable, r.path, err)
		}
		return struct{}{}, nil
	}, nil)
	switch {
	case err == nil:
		return Availability{Available: true}, nil
	case errors.Is(err, ErrUnavailable):
		return Availability{Reason: err.Error()}, nil
	case ctx.Err() != nil:
		return Availability{}, err
	default:
		return Availability{Reason: err.Error()}, nil
	}
}

// EntryType is the type of a listed entry, as in the contract's
// LibraryEntry.type.
type EntryType string

// The entry types.
const (
	EntryFolder EntryType = "folder"
	EntryFile   EntryType = "file"
)

// Entry is one direct entry of a folder.
type Entry struct {
	// ItemID is the opaque ID of the entry (EncodeItemID of Rel).
	ItemID string
	// Name is the file or folder name as displayed.
	Name string
	Type EntryType
	// Rel is the path relative to the library root. It is for the server
	// only (queue snapshots, opening) and never sent to clients.
	Rel string
	// ModifiedAt is the modification time of the file or folder (the
	// `newest` sort, FR-AUDIO-020).
	ModifiedAt time.Time
	// Size is the size of a file in bytes, for ProbeMemory and CoverMemory.
	Size int64
}

// List returns the direct entries of the folder at folderRel ("" for the
// root), without recursion, in displayed order: case-insensitive by name,
// the original name breaking ties (FR-AUDIO-014). Only folders and regular
// files are listed. A symlink is followed when its target stays inside the
// root; one that leaves the root, is broken or loops is left out without
// reading its target (FR-AUDIO-013). An entry whose item ID would exceed
// MaxItemIDLen is left out and logged at Info (ADR 0054). The folder image
// (FindFolderImage) is left out too (FR-AUDIO-021); SortEntries orders the
// result.
//
// Errors: ErrNotFound (invalid path, missing, escaping), ErrNotFolder,
// ErrUnavailable, or the end of ctx.
func (r *Root) List(ctx context.Context, folderRel string) ([]Entry, error) {
	if !ValidRel(folderRel) {
		return nil, ErrNotFound
	}
	return bounded(ctx, r.log, r.path, r.timeout, func() ([]Entry, error) {
		root, err := r.open()
		if err != nil {
			return nil, err
		}
		defer root.Close()
		entries, err := r.list(root, folderRel)
		if err != nil {
			return nil, err
		}
		return hideFolderImage(root, entries), nil
	}, nil)
}

// ListFolderFiles returns the direct regular files of the folder at
// folderRel in the order of List, without nested files. Probing for the
// supported profile is the caller's.
func (r *Root) ListFolderFiles(ctx context.Context, folderRel string) ([]Entry, error) {
	entries, err := r.List(ctx, folderRel)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(entries, func(e Entry) bool { return e.Type != EntryFile }), nil
}

// WalkOrder gives, for the listed entries of the folder at folderRel ("" for
// the root), the files to take and the subfolders to walk into, each in the
// order to take them. It must not do I/O: it runs inside the walk's bounded
// call.
type WalkOrder func(folderRel string, entries []Entry) (files, folders []Entry)

// WalkFiles returns the regular files of the folder at folderRel ("" for the
// root) and of all its subfolders (FR-AUDIO-014, D-251): depth first, in each
// folder its files before its subfolders, both in the order of order, until
// limit files are taken. limited reports that at least one more file was
// found and left out. Each folder is listed as List lists it (confined to the
// root, symlinks leaving it left out, the folder image hidden); a folder
// reached a second time (a symlink to a folder already walked, or a loop) is
// not walked again, and neither is a folder above the start folder. A
// subfolder that is gone or no folder by the time it is listed is passed
// over. The whole walk is one bounded call of the root, so it ends within
// the root's timeout or is ErrUnavailable.
//
// Errors: ErrNotFound or ErrNotFolder for the start folder itself,
// ErrUnavailable, or the end of ctx.
func (r *Root) WalkFiles(ctx context.Context, folderRel string, limit int, order WalkOrder) (files []Entry, limited bool, err error) {
	if !ValidRel(folderRel) {
		return nil, false, ErrNotFound
	}
	type result struct {
		files   []Entry
		limited bool
	}
	deadline := time.Now().Add(r.timeout)
	res, err := bounded(ctx, r.log, r.path, r.timeout, func() (result, error) {
		root, err := r.open()
		if err != nil {
			return result{}, err
		}
		defer root.Close()
		w := walk{r: r, root: root, ctx: ctx, deadline: deadline, limit: limit, order: order}
		if err := w.visitAbove(folderRel); err != nil {
			return result{}, err
		}
		err = w.folder(folderRel)
		full := errors.Is(err, errWalkFull)
		if err != nil && !full {
			return result{}, err
		}
		return result{files: w.files, limited: full}, nil
	}, nil)
	return res.files, res.limited, err
}

// errWalkFull ends a walk that found a file beyond its limit.
var errWalkFull = errors.New("walk limit reached")

// walk is the state of one WalkFiles.
type walk struct {
	r        *Root
	root     *os.Root
	ctx      context.Context //nolint:containedctx // the walk's own, checked between folders
	deadline time.Time
	limit    int
	order    WalkOrder
	visited
	files []Entry
}

// visited are the folders a walk reached, by device and inode (fileKey);
// seenInfo holds them where the platform gives no such key.
type visited struct {
	seen     map[fileID]bool
	seenInfo []fs.FileInfo
}

// fileID is a file's device and inode.
type fileID struct{ dev, ino uint64 }

// visit records the folder fi and reports whether it was walked before.
func (v *visited) visit(fi fs.FileInfo) bool {
	if key, ok := fileKey(fi); ok {
		if v.seen[key] {
			return true
		}
		if v.seen == nil {
			v.seen = map[fileID]bool{}
		}
		v.seen[key] = true
		return false
	}
	for _, s := range v.seenInfo {
		if os.SameFile(s, fi) {
			return true
		}
	}
	v.seenInfo = append(v.seenInfo, fi)
	return false
}

// visitAbove records the folders above the start folder at rel as walked, so
// a symlink to one of them is not followed. They are the parents on disk, up
// to the root: for a start folder that is itself a symlink, those of its
// target.
func (w *walk) visitAbove(rel string) error {
	name := rel
	if name == "" {
		name = "."
	}
	for {
		// Not path.Join: it would drop the ".." with a symlink before it.
		name += "/.."
		fi, err := w.root.Stat(name)
		switch {
		case err == nil:
			w.visit(fi)
		case IsShareError(err):
			return itemError(err)
		default:
			return nil // above the root; an unusable rel is folder's to report
		}
	}
}

// folder walks the folder at rel. It stops between folders once ctx ends or
// the deadline passes, so a walk the caller gave up on does not run on.
func (w *walk) folder(rel string) error {
	switch {
	case w.ctx.Err() != nil:
		return w.ctx.Err()
	case !time.Now().Before(w.deadline):
		return fmt.Errorf("%w: walk not finished within %s", ErrUnavailable, w.r.timeout)
	}
	name := rel
	if name == "" {
		name = "."
	}
	fi, err := w.root.Stat(name)
	if err != nil {
		return itemError(err)
	}
	if w.visit(fi) {
		return nil
	}
	entries, err := w.r.list(w.root, rel)
	if err != nil {
		return err
	}
	files, folders := w.order(rel, hideFolderImage(w.root, entries))
	for _, f := range files {
		if len(w.files) >= w.limit {
			return errWalkFull
		}
		w.files = append(w.files, f)
	}
	for _, f := range folders {
		err := w.folder(f.Rel)
		switch {
		case errors.Is(err, ErrNotFound), errors.Is(err, ErrNotFolder):
			w.r.log.Debug("library folder passed over in a walk", "rel", f.Rel, "error", err.Error())
		case err != nil:
			return err
		}
	}
	return nil
}

// OpenFile opens the regular file at rel for reading, confined to the root
// (FR-AUDIO-013). Only the open is bounded by the timeout. The caller
// closes the file and must bound its reads itself, through Do or an
// equivalent goroutine with a timeout: read deadlines do not help, because
// a regular file does not support SetReadDeadline (os.ErrNoDeadline), with
// or without O_NONBLOCK.
//
// Errors: ErrNotFound, ErrNotFile, ErrUnavailable, or the end of ctx.
func (r *Root) OpenFile(ctx context.Context, rel string) (*os.File, error) {
	if rel == "" || !ValidRel(rel) {
		return nil, ErrNotFound
	}
	return bounded(ctx, r.log, r.path, r.timeout, func() (*os.File, error) {
		root, err := r.open()
		if err != nil {
			return nil, err
		}
		defer root.Close()
		return openRegular(root, rel)
	}, func(f *os.File) { _ = f.Close() })
}

// openRegular opens the regular file at rel below an open root.
func openRegular(root *os.Root, rel string) (*os.File, error) {
	// Stat first, so a FIFO or device is never opened.
	fi, err := root.Stat(rel)
	if err != nil {
		return nil, itemError(err)
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrNotFile
	}
	// O_NONBLOCK: a path swapped to a FIFO after the Stat does not block
	// the open; it has no effect on regular files.
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, itemError(err)
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		if err != nil {
			return nil, itemError(err)
		}
		return nil, ErrNotFile
	}
	return f, nil
}

// FileProbe is the outcome of ProbeFiles for one file.
type FileProbe struct {
	// Done is false when the probe budget ran out before this file.
	Done bool
	// Supported is the Probe verdict; false for a file that could not be
	// opened or read.
	Supported bool
	// Err is the reason a file was not probed or read, for logs only.
	Err error
	// Tags are the file's title and artist from the probe window (ADR 0096).
	Tags Tags
}

// ProbeFiles probes the regular files at rels (relative paths of the root)
// in order, all inside one bounded call (one slot of the root's gate). It
// stops starting new files once half the timeout has passed since it
// began and returns the files probed so far (Done false for the rest), so a
// slow share does not make the whole call time out. A file that cannot be
// opened or read is Done and not supported, except that an error meaning
// the share failed (see IsShareError) is ErrUnavailable for the whole
// call, as is a single read that blocks past the timeout.
func (r *Root) ProbeFiles(ctx context.Context, rels []string) ([]FileProbe, error) {
	out := make([]FileProbe, len(rels))
	var mu sync.Mutex
	deadline := time.Now().Add(r.timeout / 2)
	var res []FileProbe
	err := r.Do(ctx, func() error {
		root, err := r.open()
		if err != nil {
			return err
		}
		defer root.Close()
		got, err := probeFiles(ctx, root, rels, deadline)
		mu.Lock()
		res = got
		mu.Unlock()
		return err
	})
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	copy(out, res)
	return out, nil
}

// probeFiles probes rels in order until deadline.
func probeFiles(ctx context.Context, root *os.Root, rels []string, deadline time.Time) ([]FileProbe, error) {
	out := make([]FileProbe, len(rels))
	for i, rel := range rels {
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			break
		}
		out[i].Done = true
		if !ValidRel(rel) || rel == "" {
			out[i].Err = ErrNotFound
			continue
		}
		f, err := openRegular(root, rel)
		if err != nil {
			if errors.Is(err, ErrUnavailable) {
				return nil, err
			}
			out[i].Err = err
			continue
		}
		p := Probe(f)
		_ = f.Close()
		if p.Err != nil {
			if IsShareError(p.Err) {
				return nil, fmt.Errorf("%w: %w", ErrUnavailable, p.Err)
			}
			out[i].Err = p.Err
			continue
		}
		out[i].Supported = p.Verdict == ProbeSupported
		out[i].Tags = p.Tags
	}
	return out, nil
}

// IsShareError reports whether err means the share itself failed (EIO,
// ESTALE, ENOTCONN, EHOSTDOWN, ETIMEDOUT) rather than a problem of one item.
func IsShareError(err error) bool {
	for _, e := range []syscall.Errno{syscall.EIO, syscall.ESTALE, syscall.ENOTCONN, syscall.EHOSTDOWN, syscall.ETIMEDOUT} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Do runs f bounded like every other operation on this root: in its own
// goroutine, within the timeout, and limited by the root's gate
// (MaxCallsPerRoot). Use it for reads from a file of OpenFile. On timeout it
// returns ErrUnavailable while f may still run; f must then not touch state
// the caller reuses.
func (r *Root) Do(ctx context.Context, f func() error) error {
	_, err := bounded(ctx, r.log, r.path, r.timeout, func() (struct{}, error) { return struct{}{}, f() }, nil)
	return err
}

// open refuses a root on the refusal list, checks the mount identity of a
// nas_mount root, then opens the root.
// For a nas_mount root, the opened directory must lie on the device of the
// checked mount, so a share unmounted between the check and the open never
// exposes the local directory underneath.
func (r *Root) open() (*os.Root, error) {
	if r.refused.Refuses(r.path) {
		return nil, fmt.Errorf("%w: %s lies in a folder no library may use", ErrUnavailable, r.path)
	}
	var mount *mountinfo.Info
	if r.kind == KindNASMount {
		var err error
		if mount, err = r.checkMount(); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(r.path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot open %s: %w", ErrUnavailable, r.path, err)
	}
	if mount != nil {
		if err := sameDevice(root, mount); err != nil {
			_ = root.Close()
			return nil, fmt.Errorf("%w: %s: %w", ErrUnavailable, r.path, err)
		}
	}
	return root, nil
}

func (r *Root) list(root *os.Root, folderRel string) ([]Entry, error) {
	name := folderRel
	if name == "" {
		name = "."
	}
	fi, err := root.Stat(name)
	if err != nil {
		return nil, itemError(err)
	}
	if !fi.IsDir() {
		return nil, ErrNotFolder
	}
	dir, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, itemError(err)
	}
	defer dir.Close()
	if fi, err := dir.Stat(); err != nil {
		return nil, itemError(err)
	} else if !fi.IsDir() {
		return nil, ErrNotFolder
	}
	des, err := dir.ReadDir(-1)
	if err != nil {
		return nil, itemError(err)
	}
	entries := make([]Entry, 0, len(des))
	for _, de := range des {
		// Hidden entries are never listed: dot files, among them the upload
		// temporary files (ADR 0063 point 4).
		if hiddenName(de.Name()) {
			continue
		}
		rel := path.Join(folderRel, de.Name())
		mode := de.Type()
		var mtime time.Time
		var size int64
		if info, err := de.Info(); err == nil {
			mtime, size = info.ModTime(), info.Size()
		}
		if mode&fs.ModeSymlink != 0 {
			// Stat through the root: refused when the target leaves it.
			target, err := root.Stat(rel)
			if err != nil {
				r.log.Debug("library entry left out: unresolvable symlink", "rel", rel, "error", err.Error())
				continue
			}
			mode = target.Mode()
			mtime, size = target.ModTime(), target.Size()
		}
		var typ EntryType
		switch {
		case mode.IsDir():
			typ = EntryFolder
		case mode.IsRegular():
			typ = EntryFile
		default:
			continue
		}
		id, ok := EncodeItemID(rel)
		if !ok {
			r.log.Info("library entry left out: its item ID would exceed the limit", "rel", rel, "maxItemIdLength", MaxItemIDLen)
			continue
		}
		entries = append(entries, Entry{ItemID: id, Name: de.Name(), Type: typ, Rel: rel, ModifiedAt: mtime, Size: size})
	}
	slices.SortFunc(entries, func(a, b Entry) int { return compareNames(a.Name, b.Name) })
	return entries, nil
}

// compareNames is the displayed order: case-insensitive, the original name
// breaking ties (FR-AUDIO-014).
func compareNames(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// itemError maps an error of an item below the root. Errors that mean the
// share itself failed are ErrUnavailable; every other one (missing, escaping
// the root, a symlink loop, no permission) is ErrNotFound.
func itemError(err error) error {
	if IsShareError(err) {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return fmt.Errorf("%w: %w", ErrNotFound, err)
}
