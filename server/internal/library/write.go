package library

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

// Directory and file modes of what the server creates (the image's user owns
// the volume; others get no write access).
const (
	dirMode  = 0o750
	fileMode = 0o640
)

// The write primitives (ADR 0063 points 4 to 7) are kind-agnostic: they do
// not know whether a library may be written to. A nas_mount library is never
// written to (FR-AUDIO-015, ADR 0063 point 1), so the handlers refuse it with
// 409 library_read_only before they call any of them.

// mapWriteErr maps an error of a write below the root: no space and a
// read-only file system get their own errors (ADR 0063 point 3 and 5), a
// failing share is ErrUnavailable, an existing name is ErrNameTaken. An error
// meaning "missing" or "escaping the root" is ErrNotFound. Any other error is
// returned as it is (an internal fault).
func mapWriteErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return fmt.Errorf("%w: %w", ErrStorageFull, err)
	case errors.Is(err, syscall.EROFS), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return fmt.Errorf("%w: %w", ErrReadOnly, err)
	case IsShareError(err):
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	case errors.Is(err, syscall.ENOTEMPTY): // before ErrExist, which it also matches
		return fmt.Errorf("%w: %w", ErrNotEmpty, err)
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%w: %w", ErrNameTaken, err)
	case errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("%w: %w", ErrNotFolder, err)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ELOOP), strings.Contains(err.Error(), "path escapes"):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

// Writable reports whether the server may create entries in the root, asked
// without creating anything (access(W_OK), ADR 0063 point 3). It only drives
// what the interface offers; the write itself decides (ErrReadOnly). An
// unreadable root is not writable. Only the end of ctx returns an error.
func (r *Root) Writable(ctx context.Context) (bool, error) {
	ok, err := bounded(ctx, r.log, r.path, r.timeout, func() (bool, error) {
		root, err := r.open()
		if err != nil {
			return false, nil //nolint:nilerr // an unreadable root is simply not writable
		}
		_ = root.Close()
		return canWrite(r.path) == nil, nil
	}, nil)
	if err != nil && ctx.Err() == nil {
		return false, nil
	}
	return ok, err
}

// FreeBytes returns the free space of the file system of the root.
// ErrUnavailable when the root cannot be read now.
func (r *Root) FreeBytes(ctx context.Context) (uint64, error) {
	return bounded(ctx, r.log, r.path, r.timeout, func() (uint64, error) {
		root, err := r.open()
		if err != nil {
			return 0, err
		}
		_ = root.Close()
		n, err := freeBytes(r.path)
		if err != nil {
			return 0, fmt.Errorf("cannot read the free space of %s: %w", r.path, err)
		}
		return n, nil
	}, nil)
}

// MakeFolder creates the folder name in the folder at parentRel ("" for the
// root) and never replaces an existing entry (FR-AUDIO-019). Errors:
// ErrInvalidName, ErrNotFound (no such parent), ErrNotFolder (the parent is a
// file), ErrNameTaken, ErrReadOnly, ErrStorageFull, ErrUnavailable.
func (r *Root) MakeFolder(ctx context.Context, parentRel, name string) (Entry, error) {
	rel, err := ChildRel(parentRel, name)
	if err != nil {
		return Entry{}, err
	}
	return bounded(ctx, r.log, r.path, r.timeout, func() (Entry, error) {
		root, err := r.open()
		if err != nil {
			return Entry{}, err
		}
		defer root.Close()
		if err := requireFolder(root, parentRel); err != nil {
			return Entry{}, err
		}
		if err := root.Mkdir(rel, dirMode); err != nil {
			return Entry{}, mapWriteErr(err)
		}
		return newEntry(rel, name, EntryFolder), nil
	}, nil)
}

// RemoveFile removes the regular file (or symlink) at rel (FR-AUDIO-019).
// Errors: ErrNotFound (also for the root itself and for a FIFO, socket or
// device), ErrNotFile (a folder), ErrReadOnly, ErrUnavailable.
func (r *Root) RemoveFile(ctx context.Context, rel string) error {
	return r.remove(ctx, rel, false)
}

// RemoveFolder removes the empty folder at rel. A folder with any entry,
// hidden ones included, is ErrNotEmpty and stays. Errors: ErrNotFound,
// ErrNotFolder, ErrNotEmpty, ErrReadOnly, ErrUnavailable.
func (r *Root) RemoveFolder(ctx context.Context, rel string) error {
	return r.remove(ctx, rel, true)
}

func (r *Root) remove(ctx context.Context, rel string, folder bool) error {
	if rel == "" || !ValidRel(rel) {
		return ErrNotFound
	}
	_, err := bounded(ctx, r.log, r.path, r.timeout, func() (struct{}, error) {
		root, err := r.open()
		if err != nil {
			return struct{}{}, err
		}
		defer root.Close()
		fi, err := root.Lstat(rel)
		if err != nil {
			return struct{}{}, itemError(err)
		}
		switch {
		case folder && !fi.IsDir():
			return struct{}{}, ErrNotFolder
		case !folder && fi.IsDir():
			return struct{}{}, ErrNotFile
		case !folder && !removableFile(fi.Mode()):
			// A FIFO, socket or device is no library item (List leaves it
			// out), so a computed item ID cannot remove it.
			return struct{}{}, ErrNotFound
		}
		return struct{}{}, mapWriteErr(root.Remove(rel))
	}, nil)
	return err
}

// removableFile reports whether RemoveFile may remove an entry of mode m (from
// Lstat): a regular file, or a symlink, whose removal only unlinks the link
// inside the root and never touches its target.
func removableFile(m fs.FileMode) bool {
	return m.IsRegular() || m&fs.ModeSymlink != 0
}

// requireFolder checks that rel ("" for the root) is a folder below root.
func requireFolder(root *os.Root, rel string) error {
	name := rel
	if name == "" {
		name = "."
	}
	fi, err := root.Stat(name)
	if err != nil {
		return itemError(err)
	}
	if !fi.IsDir() {
		return ErrNotFolder
	}
	return nil
}

func newEntry(rel, name string, typ EntryType) Entry {
	id, _ := EncodeItemID(rel) // rel is within MaxRelLen, so the ID fits
	return Entry{ItemID: id, Name: name, Type: typ, Rel: rel}
}

// UploadOptions bound one upload (library.upload_*, ADR 0063 point 5).
type UploadOptions struct {
	// MaxBytes is the largest file; zero means no limit.
	MaxBytes int64
	// MinFreeBytes is the free space that must remain after the file; zero
	// skips the check. Together with Size it is checked once at the start
	// (statfs); ErrStorageFull when the file system has less.
	MinFreeBytes int64
	// Size is the declared Content-Length, or 0 when unknown. A Size over
	// MaxBytes is ErrTooLarge at once.
	Size int64
}

// Upload is one file being stored: a hidden temporary file
// (.motif-upload-*.part) in the target folder, filled through Write and moved
// into place by Commit. The caller must end it with Commit or Abort (a
// deferred Abort after Commit is harmless). It holds the root open meanwhile.
// Streaming is not bounded by the check timeout: the handler renews its own
// read deadline while bytes arrive (ADR 0063 point 5).
type Upload struct {
	mu sync.Mutex
	// committing is set once Commit hands its last step to bounded; Abort
	// then no longer waits for mu.
	committing atomic.Bool
	r          *Root
	root       *os.Root
	f          *os.File
	name       string
	rel        string // final path
	tmp        string // temporary path
	max        int64
	n          int64
	failed     error
	done       bool
}

// BeginUpload starts storing a file called name in the folder at folderRel
// ("" for the root). It refuses early what would fail at the end: an invalid
// name, a missing folder, a final name that exists, a declared size over the
// maximum, too little free space. Errors: ErrInvalidName, ErrNotFound,
// ErrNotFolder, ErrNameTaken, ErrTooLarge, ErrStorageFull, ErrReadOnly,
// ErrUnavailable.
func (r *Root) BeginUpload(ctx context.Context, folderRel, name string, o UploadOptions) (*Upload, error) {
	rel, err := ChildRel(folderRel, name)
	if err != nil {
		return nil, err
	}
	if o.MaxBytes > 0 && o.Size > o.MaxBytes {
		return nil, fmt.Errorf("%w: declared %d bytes, at most %d", ErrTooLarge, o.Size, o.MaxBytes)
	}
	return bounded(ctx, r.log, r.path, r.timeout, func() (*Upload, error) {
		root, err := r.open()
		if err != nil {
			return nil, err
		}
		u, err := r.beginUpload(root, folderRel, name, rel, o)
		if err != nil {
			_ = root.Close()
			return nil, err
		}
		return u, nil
	}, func(u *Upload) { u.Abort() })
}

func (r *Root) beginUpload(root *os.Root, folderRel, name, rel string, o UploadOptions) (*Upload, error) {
	if err := requireFolder(root, folderRel); err != nil {
		return nil, err
	}
	if _, err := root.Lstat(rel); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrNameTaken, name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, mapWriteErr(err)
	}
	if o.MinFreeBytes > 0 {
		// An unknown free space (no statfs) does not refuse the upload.
		if free, err := freeBytes(r.path); err == nil && free < uint64(o.MinFreeBytes)+uint64(max(o.Size, 0)) {
			return nil, fmt.Errorf("%w: %d bytes free, %d must remain", ErrStorageFull, free, o.MinFreeBytes)
		}
	}
	var f *os.File
	var tmp string
	for range 5 {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, err
		}
		tmp = joinRel(folderRel, tempPrefix+hex.EncodeToString(rnd[:])+tempSuffix)
		var err error
		f, err = root.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, fileMode)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, mapWriteErr(err)
		}
		f = nil
	}
	if f == nil {
		return nil, errors.New("no free temporary file name")
	}
	return &Upload{r: r, root: root, f: f, name: name, rel: rel, tmp: tmp, max: o.MaxBytes}, nil
}

func joinRel(folderRel, name string) string {
	if folderRel == "" {
		return name
	}
	return folderRel + "/" + name
}

// Write appends to the temporary file. More than MaxBytes in total is
// ErrTooLarge, a full or read-only file system ErrStorageFull or ErrReadOnly;
// after any error every further Write returns it too and the caller aborts.
func (u *Upload) Write(p []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.failed != nil:
		return 0, u.failed
	case u.done:
		return 0, os.ErrClosed
	case u.max > 0 && int64(len(p)) > u.max-u.n:
		u.failed = fmt.Errorf("%w: more than %d bytes", ErrTooLarge, u.max)
		return 0, u.failed
	}
	n, err := u.f.Write(p)
	u.n += int64(n)
	if err != nil {
		u.failed = mapWriteErr(err)
		return n, u.failed
	}
	return n, nil
}

// Written returns the bytes written so far.
func (u *Upload) Written() int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.n
}

// Abort removes the temporary file and releases the root. It is safe to call
// more than once and after Commit. Once Commit has handed its last step to
// the bounded call, Abort never waits: if that step still holds the upload
// (a hung share), it does nothing, since the step removes the temporary file
// itself when it ends.
func (u *Upload) Abort() {
	if u.committing.Load() {
		if !u.mu.TryLock() {
			return
		}
	} else {
		u.mu.Lock()
	}
	defer u.mu.Unlock()
	u.abortLocked()
}

func (u *Upload) abortLocked() {
	if u.done {
		return
	}
	u.done = true
	_ = u.f.Close()
	_ = u.root.Remove(u.tmp)
	_ = u.root.Close()
}

// Uploaded is the outcome of Commit.
type Uploaded struct {
	// Entry is the stored file.
	Entry Entry
	// Class is what the content is: audio or a folder image.
	Class ContentClass
	// Size is the stored bytes.
	Size int64
}

// Commit checks the content (ClassifyContent), then moves the temporary file
// to its final name without overwriting. Whatever the outcome, the upload is
// over afterwards and no temporary file is left. Errors: ErrUnsupportedContent,
// ErrNameTaken (the name was taken meanwhile), ErrStorageFull, ErrReadOnly,
// ErrUnavailable, or the end of ctx.
func (u *Upload) Commit(ctx context.Context) (Uploaded, error) {
	u.mu.Lock()
	if u.failed != nil {
		err := u.failed
		u.abortLocked()
		u.mu.Unlock()
		return Uploaded{}, err
	}
	// The flush of a large file is not bounded by the check timeout, like the
	// streaming before it.
	if err := u.f.Sync(); err != nil {
		err = mapWriteErr(err)
		u.abortLocked()
		u.mu.Unlock()
		return Uploaded{}, err
	}
	u.committing.Store(true)
	u.mu.Unlock()
	res, err := bounded(ctx, u.r.log, u.r.path, u.r.timeout, func() (Uploaded, error) {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.done {
			return Uploaded{}, os.ErrClosed
		}
		defer u.abortLocked() // removes the temporary file on every path
		if commitStepHook != nil {
			commitStepHook()
		}
		class, err := ClassifyContent(io.NewSectionReader(u.f, 0, u.n), u.n)
		if err != nil {
			return Uploaded{}, err
		}
		if err := noClobber(u.root, u.tmp, u.rel); err != nil {
			return Uploaded{}, err
		}
		return Uploaded{Entry: newEntry(u.rel, u.name, EntryFile), Class: class, Size: u.n}, nil
		// unlinkAbandoned runs in the handler goroutine while bounded holds its
		// mutex. Accepted: only server_folder roots are written, a late success
		// after a given-up Commit is rare, and the time is bounded by the single
		// remove itself.
	}, u.unlinkAbandoned)
	if err != nil {
		// Given up by its timeout or ctx. When the step never started (no
		// free slot), this removes the temporary file; when it is still
		// running on a hung share, Abort returns at once and the step's own
		// deferred abortLocked cleans up once the share answers. A step that
		// was given up but still linked the file afterwards removes the
		// stored file again (unlinkAbandoned), so an upload the caller was
		// told failed never appears in the library.
		u.Abort()
	}
	return res, err
}

// unlinkAbandoned is the cleanup of Commit's bounded step: the step linked
// the file into place after Commit had given up on it, so the stored file is
// removed again through a freshly opened root (the step closed its own).
func (u *Upload) unlinkAbandoned(Uploaded) {
	root, err := u.r.open()
	if err != nil {
		return
	}
	defer root.Close()
	_ = root.Remove(u.rel)
}

// commitStepHook, when set (tests only), runs inside Commit's bounded step
// while it holds the upload, standing in for a hung share.
var commitStepHook func()

// noClobber gives tmp the name final unless final exists (ErrNameTaken). A
// hard link fails on an existing name where rename(2) would replace it; a
// file system without hard links gets a check followed by a rename, with a
// window the server accepts.
func noClobber(root *os.Root, tmp, final string) error {
	err := root.Link(tmp, final)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%w: %s", ErrNameTaken, final)
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.ENOTSUP), errors.Is(err, syscall.EMLINK),
		errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EXDEV):
		if _, serr := root.Lstat(final); serr == nil {
			return fmt.Errorf("%w: %s", ErrNameTaken, final)
		}
		return mapWriteErr(root.Rename(tmp, final))
	}
	return mapWriteErr(err)
}
