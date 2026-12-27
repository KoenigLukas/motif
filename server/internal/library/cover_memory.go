package library

import "time"

// noCoverAge is how long "this folder has no cover" is remembered: a picture
// written into a song that is already there does not change the folder's
// modification time (ADR 0158).
const noCoverAge = 10 * time.Minute

// CoverMemory remembers what the cover lookups of a listing found (ADR 0158,
// FR-AUDIO-021): whether a song file has an embedded picture, and the cover of
// a folder. Like ProbeMemory it says nothing about whether an item is still
// there or may be seen, holds a bounded number of entries and is safe for
// concurrent use. A file is known by its root, path, size and modification
// time, a folder by its root, path and its own modification time.
type CoverMemory struct {
	// Now is the memory's clock; tests replace it.
	Now     func() time.Time
	songs   *generations[probeKey, bool]
	folders *generations[probeKey, folderCover]
}

type folderCover struct {
	itemID string // "" for no cover
	until  time.Time
}

// NewCoverMemory returns an empty memory.
func NewCoverMemory() *CoverMemory {
	return &CoverMemory{
		Now:     time.Now,
		songs:   newGenerations[probeKey, bool](memoryGeneration),
		folders: newGenerations[probeKey, folderCover](memoryGeneration),
	}
}

// coverKey is the key of e, and whether e can be remembered at all: an entry
// without a modification time (not just listed) cannot.
func (r *Root) coverKey(e Entry) (probeKey, bool) {
	if r.covers == nil || e.ModifiedAt.IsZero() {
		return probeKey{}, false
	}
	return probeKey{root: r.path, rel: e.Rel, size: e.Size, modified: e.ModifiedAt.UnixNano()}, true
}

// RememberedPicture tells whether the file e, just listed, has an embedded
// picture, when Options.Covers knows it (known).
func (r *Root) RememberedPicture(e Entry) (has, known bool) {
	k, ok := r.coverKey(e)
	if !ok {
		return false, false
	}
	return r.covers.songs.get(k)
}

// RememberPicture remembers whether the file e, just listed, has an embedded
// picture, and reports whether it did: a file changed a moment ago is not
// remembered.
func (r *Root) RememberPicture(e Entry, has bool) bool {
	k, ok := r.coverKey(e)
	if !ok || !oldEnough(r.covers.Now(), k.modified) {
		return false
	}
	r.covers.songs.put(k, has)
	return true
}

// RememberedFolderCover is the item ID of the cover of the folder e, just
// listed, when Options.Covers knows it (known): "" for no cover.
func (r *Root) RememberedFolderCover(e Entry) (itemID string, known bool) {
	c, ok := r.folderCover(e)
	if !ok || r.expired(c) {
		return "", false
	}
	return c.itemID, true
}

// ExpiredNoCover reports whether the folder e, just listed and unchanged, is
// remembered to have had no cover longer ago than noCoverAge.
func (r *Root) ExpiredNoCover(e Entry) bool {
	c, ok := r.folderCover(e)
	return ok && r.expired(c)
}

// folderCover is what is remembered of the folder e, expired or not.
func (r *Root) folderCover(e Entry) (folderCover, bool) {
	k, ok := r.coverKey(e)
	if !ok {
		return folderCover{}, false
	}
	k.size = 0 // the size of a folder says nothing
	return r.covers.folders.get(k)
}

// expired reports whether c is a "no cover" that is too old.
func (r *Root) expired(c folderCover) bool {
	return c.itemID == "" && !r.covers.Now().Before(c.until)
}

// RememberFolderCover remembers the cover of the folder e, just listed ("" for
// none, which expires after noCoverAge). A folder changed a moment ago is not
// remembered.
func (r *Root) RememberFolderCover(e Entry, itemID string) {
	k, ok := r.coverKey(e)
	if !ok || !oldEnough(r.covers.Now(), k.modified) {
		return
	}
	k.size = 0
	r.covers.folders.put(k, folderCover{itemID: itemID, until: r.covers.Now().Add(noCoverAge)})
}
