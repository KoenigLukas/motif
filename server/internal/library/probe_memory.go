package library

import (
	"context"
	"time"
)

// probeKey names the content of one file as far as a listing tells: another
// size or modification time is another key.
type probeKey struct {
	root, rel string
	size      int64
	modified  int64
}

// ProbeMemory remembers the verdict and the tags of probed files, so that a
// listing opens only files that are new or changed (ADR 0156). It says nothing
// about whether a file is still there or may be seen: the caller has just
// listed it. It holds a bounded number of files, those used last. It is safe
// for concurrent use.
type ProbeMemory struct {
	now   func() time.Time
	files *generations[probeKey, FileProbe]
}

// NewProbeMemory returns an empty memory.
func NewProbeMemory() *ProbeMemory {
	return &ProbeMemory{now: time.Now, files: newGenerations[probeKey, FileProbe](memoryGeneration)}
}

func (m *ProbeMemory) lookup(k probeKey) (FileProbe, bool) { return m.files.get(k) }

// store remembers a completed probe. A file that could not be read is tried
// again the next time.
func (m *ProbeMemory) store(k probeKey, p FileProbe) {
	if !p.Done || p.Err != nil || !oldEnough(m.now(), k.modified) {
		return
	}
	m.files.put(k, p)
}

// ProbeEntries is ProbeFiles for files just listed: with a ProbeMemory in the
// options, only those it does not know are opened and read.
func (r *Root) ProbeEntries(ctx context.Context, files []Entry) ([]FileProbe, error) {
	out := make([]FileProbe, len(files))
	keys := make([]probeKey, len(files))
	var rels []string
	var open []int // index in files of each rel
	for i, e := range files {
		keys[i] = probeKey{root: r.path, rel: e.Rel, size: e.Size, modified: e.ModifiedAt.UnixNano()}
		if r.probes != nil && !e.ModifiedAt.IsZero() {
			if p, ok := r.probes.lookup(keys[i]); ok {
				out[i] = p
				continue
			}
		}
		rels, open = append(rels, e.Rel), append(open, i)
	}
	if len(rels) == 0 {
		return out, nil
	}
	var seen func(int, []byte)
	if r.covers != nil {
		seen = func(j int, window []byte) { r.rememberPictureIn(files[open[j]], window) }
	}
	probed, err := r.probeAll(ctx, rels, seen)
	if err != nil {
		return nil, err
	}
	for j, i := range open {
		out[i] = probed[j]
		if r.probes != nil && !files[i].ModifiedAt.IsZero() {
			r.probes.store(keys[i], probed[j])
		}
	}
	return out, nil
}
