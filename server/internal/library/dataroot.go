package library

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DataRoot is the server-owned storage directory (library.data_root, the
// library-data volume, ADR 0063 point 2): a library without a typed root
// lives in <DataRoot>/<library id>. It is local to the server, so its
// operations are not bounded by the share timeout.
type DataRoot struct {
	path string
}

// NewDataRoot describes the data root at path, which must be absolute. It
// does no I/O.
func NewDataRoot(path string) (*DataRoot, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) == string(filepath.Separator) {
		return nil, fmt.Errorf("%w: data root %q is not an absolute directory", ErrInvalidRoot, path)
	}
	return &DataRoot{path: filepath.Clean(path)}, nil
}

// Path returns the directory.
func (d *DataRoot) Path() string { return d.path }

// Ensure creates the data root when it is missing (the image creates it for
// its volume; a bare host may not have it).
func (d *DataRoot) Ensure() error {
	return os.MkdirAll(d.path, dirMode)
}

// CreateFolder creates <data root>/<id> for the library with the given ID
// and returns its path, to be stored as the library's root. id must be one
// valid path segment (ErrInvalidName). An existing folder is ErrNameTaken and
// is left alone: after a database restore it may hold the only copy of the
// music (ADR 0063 point 7). ErrReadOnly or ErrStorageFull when the volume
// refuses.
func (d *DataRoot) CreateFolder(id string) (string, error) {
	if err := ValidateName(id); err != nil {
		return "", err
	}
	if err := d.Ensure(); err != nil {
		return "", mapWriteErr(err)
	}
	root, err := os.OpenRoot(d.path)
	if err != nil {
		return "", mapWriteErr(err)
	}
	defer root.Close()
	if err := root.Mkdir(id, dirMode); err != nil {
		return "", mapWriteErr(err)
	}
	return filepath.Join(d.path, id), nil
}

// Overlaps reports whether p is the data root, inside it, or a parent of it
// (such as "/var/lib" or "/"), so that a typed root there is refused: a
// library must neither live in the server-owned storage nor expose the
// folders of other libraries (ADR 0063 point 2). Symlinks are resolved where
// the paths exist, so a link into the data root or onto a parent counts.
func (d *DataRoot) Overlaps(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	root, target := resolveSymlinks(d.path), resolveSymlinks(p)
	return within(root, target) || within(target, root)
}

// within reports whether target is base or below it.
func within(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// resolveSymlinks evaluates symlinks of the longest existing prefix of p, so a path
// that does not exist yet is still compared at its real location.
func resolveSymlinks(p string) string {
	p = filepath.Clean(p)
	var rest []string
	for cur := p; ; {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, rest[i])
			}
			return resolved
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = append(rest, filepath.Base(cur))
		cur = parent
	}
}

// RemoveFolder removes the server-created library root at rootPath with all
// it holds (deleteLibrary with deleteFiles, ADR 0063 point 7). rootPath must
// be a direct child of the data root; anything else is ErrInvalidRoot and
// nothing is removed. It goes through os.Root, so a symlink inside cannot
// lead the removal out of the folder. A missing folder is not an error.
func (d *DataRoot) RemoveFolder(rootPath string) error {
	clean := filepath.Clean(rootPath)
	id := filepath.Base(clean)
	if filepath.Dir(clean) != d.path || ValidateName(id) != nil {
		return fmt.Errorf("%w: %q is not a folder directly in the data root", ErrInvalidRoot, rootPath)
	}
	root, err := os.OpenRoot(d.path)
	if err != nil {
		return mapWriteErr(err)
	}
	defer root.Close()
	return mapWriteErr(root.RemoveAll(id))
}
