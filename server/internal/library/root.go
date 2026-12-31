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
	"sync"
	"syscall"
	"time"

	"github.com/moby/sys/mountinfo"

	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/supervise"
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
	l, err := r.ListFolder(ctx, folderRel)
	return l.Entries, err
}

// Listing is a folder as List gives it, with its folder image as
// FindFolderImage gives it, both from one look at the folder.
type Listing struct {
	Entries  []Entry
	Image    FolderImage
	HasImage bool
}

// ListFolder is List and FindFolderImage in one call.
func (r *Root) ListFolder(ctx context.Context, folderRel string) (Listing, error) {
	return r.listFolder(ctx, folderRel, nil)
}

// EachFolder gives each the listing of the root and of every folder below it,
// level by level, until limit folders were listed; incomplete reports that there
// are more. A folder reached a second time, through a link, and one that is gone
// or cannot be read are passed over. Every folder is one bounded call, so the
// walk has no time limit but ctx.
//
// Errors: those of ListFolder for the root, ErrUnavailable, or the end of ctx.
func (r *Root) EachFolder(ctx context.Context, limit int, each func(l Listing)) (incomplete bool, err error) {
	var seen visited
	folders := []string{""}
	for i := 0; i < len(folders); i++ {
		if i == limit {
			return true, nil
		}
		l, err := r.listFolder(ctx, folders[i], &seen)
		switch {
		case ctx.Err() != nil:
			return false, ctx.Err() //nolint:wrapcheck // the caller's own
		case errors.Is(err, ErrUnavailable), err != nil && i == 0:
			return false, err
		case err != nil:
			continue
		}
		for _, e := range l.Entries {
			if e.Type == EntryFolder {
				folders = append(folders, e.Rel)
			}
		}
		each(l)
	}
	return false, nil
}

// listFolder is ListFolder; a folder that seen has gives an empty listing.
func (r *Root) listFolder(ctx context.Context, folderRel string, seen *visited) (Listing, error) {
	if !ValidRel(folderRel) {
		return Listing{}, ErrNotFound
	}
	return bounded(ctx, r.log, r.path, r.timeout, func() (Listing, error) {
		root, err := r.open()
		if err != nil {
			return Listing{}, err
		}
		defer root.Close()
		if seen != nil {
			fi, err := root.Stat(path.Join(".", folderRel))
			if err != nil {
				return Listing{}, itemError(err)
			}
			if seen.visit(fi) {
				return Listing{}, nil
			}
		}
		entries, err := r.list(root, folderRel)
		if err != nil {
			return Listing{}, err
		}
		l := Listing{}
		l.Entries, l.Image, l.HasImage = splitFolderImage(root, entries)
		return l, nil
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
		w := walk{r: r, root: root, ctx: ctx, deadline: deadline, limit: limit, order: order, readers: make(chan struct{}, folderReaders)}
		defer w.reading.Wait() // before the root closes
		if err := w.visitAbove(folderRel); err != nil {
			return result{}, err
		}
		err = w.folder(folderRel, nil)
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
	readers  chan struct{} // one slot per folder being read ahead
	reading  sync.WaitGroup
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

// folderReaders is how many folders one WalkFiles reads at once: the next
// ones of the order while the walk is still at an earlier one, each on one of
// the ExtraReaders (ADR 0171).
const folderReaders = 8

// walkedFolder is what a walk needs to know of one folder: its identity, nil
// when it could not be looked at, and its entries without the folder image.
type walkedFolder struct {
	info    fs.FileInfo
	entries []Entry
	err     error
}

// read lists the folder at rel. It touches no state of the walk.
func (w *walk) read(rel string) walkedFolder {
	name := rel
	if name == "" {
		name = "."
	}
	fi, err := w.root.Stat(name)
	if err != nil {
		return walkedFolder{err: itemError(err)}
	}
	entries, err := w.r.list(w.root, rel)
	if err != nil {
		return walkedFolder{info: fi, err: err}
	}
	return walkedFolder{info: fi, entries: hideFolderImage(w.root, entries)}
}

// readAhead reads the folder at rel in its own goroutine, or answers nil while
// folderReaders are at work or no ExtraReaders are free: the walk then reads it itself when it gets there,
// if no later call finds room. A folder read ahead and not reached any more
// (the limit, an error) was read for nothing, at most folderReaders of them.
func (w *walk) readAhead(rel string) <-chan walkedFolder {
	select {
	case w.readers <- struct{}{}:
	default:
		return nil
	}
	got, free := w.r.takeReaders(1)
	if got == 0 {
		<-w.readers
		return nil
	}
	read := make(chan walkedFolder, 1)
	w.reading.Go(func() {
		defer func() { free(1); <-w.readers }()
		l := walkedFolder{}
		if err := supervise.Recover(w.r.log, "library folder walk", func() error {
			l = w.read(rel)
			return nil
		}); err != nil {
			l = walkedFolder{err: err}
		}
		read <- l
	})
	return read
}

// folder walks the folder at rel, from read when it was read ahead. It stops
// between folders once ctx ends or the deadline passes, so a walk the caller
// gave up on does not run on.
func (w *walk) folder(rel string, read <-chan walkedFolder) error {
	switch {
	case w.ctx.Err() != nil:
		return w.ctx.Err()
	case !time.Now().Before(w.deadline):
		return fmt.Errorf("%w: walk not finished within %s", ErrUnavailable, w.r.timeout)
	}
	var l walkedFolder
	if read != nil {
		l = <-read
	} else {
		l = w.read(rel)
	}
	if l.info != nil && w.visit(l.info) {
		return nil
	}
	if l.err != nil {
		return l.err
	}
	files, folders := w.order(rel, l.entries)
	for _, f := range files {
		if len(w.files) >= w.limit {
			return errWalkFull
		}
		w.files = append(w.files, f)
	}
	ahead := make([]<-chan walkedFolder, len(folders))
	for i, f := range folders {
		for j := i; j < min(i+folderReaders, len(folders)); j++ {
			if ahead[j] == nil {
				ahead[j] = w.readAhead(folders[j].Rel)
			}
		}
		err := w.folder(f.Rel, ahead[i])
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
	// Tags are the file's title and artist (ADR 0096).
	Tags Tags
}

// fileReaders is how many files one ProbeFiles reads at once, and how many
// goroutines look at one large folder, while enough ExtraReaders are free
// (ADR 0169): a file waits mostly for the storage, above all on a NAS.
const fileReaders = 8

// ProbeFiles probes the regular files at rels (relative paths of the root),
// started in order, several at once, all inside one bounded call (one slot of
// the root's gate). It
// stops starting new files once half the timeout has passed since it
// began and returns the files probed so far (Done false for the rest), so a
// slow share does not make the whole call time out. A file that cannot be
// opened or read is Done and not supported, except that an error meaning
// the share failed (see IsShareError) is ErrUnavailable for the whole
// call, as is a single read that blocks past the timeout.
func (r *Root) ProbeFiles(ctx context.Context, rels []string) ([]FileProbe, error) {
	return r.probeAll(ctx, rels, nil)
}

// probeAll is ProbeFiles, also showing seen the first bytes of each file read
// (probeOpened). seen runs for several files at once.
func (r *Root) probeAll(ctx context.Context, rels []string, seen func(i int, window []byte)) ([]FileProbe, error) {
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
		got, err := r.probeFiles(ctx, root, rels, deadline, seen)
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

// probeFiles probes rels until deadline.
func (r *Root) probeFiles(ctx context.Context, root *os.Root, rels []string, deadline time.Time, seen func(i int, window []byte)) ([]FileProbe, error) {
	out := make([]FileProbe, len(rels))
	err := r.each("library file probe", len(rels), fileReaders, func(i int) (err error) {
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return nil // no time left; what was read counts
		}
		var show func([]byte)
		if seen != nil {
			show = func(window []byte) { seen(i, window) }
		}
		out[i], err = probeFile(root, rels[i], show)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// probeFile probes the file at rel. The error is that of the share.
func probeFile(root *os.Root, rel string, seen func(window []byte)) (FileProbe, error) {
	if !ValidRel(rel) || rel == "" {
		return FileProbe{Done: true, Err: ErrNotFound}, nil
	}
	f, err := openRegular(root, rel)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return FileProbe{}, err
		}
		return FileProbe{Done: true, Err: err}, nil
	}
	defer f.Close()
	p := probeOpened(f, seen)
	if p.Err != nil {
		if IsShareError(p.Err) {
			return FileProbe{}, fmt.Errorf("%w: %w", ErrUnavailable, p.Err)
		}
		return FileProbe{Done: true, Err: p.Err}, nil
	}
	return FileProbe{Done: true, Supported: p.Verdict == ProbeSupported, Tags: p.Tags}, nil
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
	folder, err := root.OpenRoot(name)
	if err != nil {
		return nil, itemError(err)
	}
	defer folder.Close()
	infos, err := r.lookAt(folder)
	if err != nil {
		return nil, itemError(err)
	}
	entries := make([]Entry, 0, len(infos))
	for _, info := range infos {
		if info == nil {
			continue // hidden, or gone since the names were read
		}
		rel := path.Join(folderRel, info.Name())
		mode, mtime, size := info.Mode(), info.ModTime(), info.Size()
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
		entries = append(entries, Entry{ItemID: id, Name: ShownName(info.Name()), Type: typ, Rel: rel, ModifiedAt: mtime, Size: size})
	}
	sortByName(entries, func(e Entry) string { return e.Name })
	return entries, nil
}

// looksPerReader is how many entries of a folder one goroutine looks at
// before it takes the next ones; a folder of up to that many needs only one.
const looksPerReader = 128

// lookAt gives what is in folder, links not followed (look).
func (r *Root) lookAt(folder *os.Root) ([]fs.FileInfo, error) {
	dir, err := folder.Open(".")
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller maps it
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller maps it
	}
	return r.look(names, folder.Lstat)
}

// look gives the info of each name, nil for one that is hidden, gone or cannot
// be looked at; the error is that of a folder where nothing can. A large folder
// is looked at by several goroutines, since every entry is a call to the
// storage.
func (r *Root) look(names []string, lstat func(name string) (fs.FileInfo, error)) ([]fs.FileInfo, error) {
	infos := make([]fs.FileInfo, len(names))
	var (
		mu     sync.Mutex
		failed error
		seen   bool
	)
	lookPart := func(part int) error {
		for i := part * looksPerReader; i < min((part+1)*looksPerReader, len(names)); i++ {
			// Hidden entries are never listed: dot files, among them the upload
			// temporary files (ADR 0063 point 4).
			if hiddenName(names[i]) {
				continue
			}
			info, err := lstat(names[i])
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			mu.Lock()
			if err == nil {
				infos[i], seen = info, true
			} else {
				failed = err
			}
			mu.Unlock()
		}
		return nil
	}
	parts := (len(names) + looksPerReader - 1) / looksPerReader
	if err := r.each("library folder look", parts, fileReaders, lookPart); err != nil {
		return nil, err
	}
	switch {
	case failed != nil && !seen:
		return nil, failed
	case failed != nil:
		r.log.Warn("library entries left out: they cannot be looked at", "error", failed.Error())
	}
	return infos, nil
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
