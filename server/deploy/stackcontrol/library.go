package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/KoenigLukas/motif/server/tools/tonegen/audiogen"
)

// Library fixtures of the integration stack (I6.1). The sidecar owns a volume
// (default /srv/motif-library-test) that the server mounts read-only at the same
// path. Layout inside it:
//
//	All tracks/        500 entries: 495 WAV files and 5 folders, 600 s each
//	Unsupported only/  three files the probe calls unsupported
//	Timed/             three silent FLAC files of 205 s, 4 s and 4 s
//	Untimed/           01-untimed.flac: 600 s of silent FLAC of unknown length
//	scratch/<name>/    per-test album, created by POST /library/folders
//	hidden/<name>/     a scratch folder moved away by POST /library/folders/hide
//
// Directories are 0755 and files 0644, so the server's non-root user reads them.

const (
	defaultLibraryDir = "/srv/motif-library-test"
	allTracksDir      = "All tracks"
	unsupportedDir    = "Unsupported only"
	timedDir          = "Timed"
	untimedDir        = "Untimed"
	scratchDir        = "scratch"
	hiddenDir         = "hidden"
	allTracksTotal    = 500
)

// allTracksFolders are the positions (in the Track NNN numbering, 1 to 500) of
// the five subfolders of "All tracks".
var allTracksFolders = []int{100, 200, 300, 400, 495}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,63}$`)

var (
	errBadInput = errors.New("invalid input")
	errNotFound = errors.New("not found")
	errExists   = errors.New("already exists")
)

// library manages the fixture volume. The server mounts the volume at the same
// path, so the root path it sees is the sidecar's path.
type library struct {
	dir string
}

func newLibrary(dir string) *library { return &library{dir: dir} }

// itemSeconds is the length of every queue item the stack's fixtures hold
// (All tracks, scratch albums): long enough that a spec playing one never
// races to the end of the queue (FEAT-040.3). The silent WAVs are sparse, so
// they cost a 44-byte header each on disk.
const itemSeconds = 600

// itemSpec is the format of those files: PCM, mono, 44100 Hz, 16 bit, silence.
var itemSpec = audiogen.Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: itemSeconds}

// writeSilentWAV writes a decodable silent WAV of the spec's length as a
// sparse file: the header, then a hole of zeros up to the full size.
func writeSilentWAV(p string, spec audiogen.Spec) error {
	h, err := spec.WAVHeader()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) //nolint:gosec // the server user must read the fixtures.
	if err != nil {
		return err
	}
	_, err = f.Write(h)
	if err == nil {
		err = f.Truncate(int64(len(h)) + spec.WAVDataLen())
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Chmod(p, 0o644) //nolint:gosec // not subject to the umask; the server user must read it.
}

// writeSilentFLAC writes a decodable silent FLAC (CONSTANT subframes: a few
// KB however long) of the spec's length.
func writeSilentFLAC(p string, spec audiogen.Spec) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) //nolint:gosec // the server user must read the fixtures.
	if err != nil {
		return err
	}
	err = audiogen.FLAC(f, spec)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Chmod(p, 0o644) //nolint:gosec // not subject to the umask; the server user must read it.
}

func writeFile(p string, data []byte) error {
	if err := os.WriteFile(p, data, 0o644); err != nil { //nolint:gosec // the server user must read the fixtures.
		return err
	}
	return os.Chmod(p, 0o644) //nolint:gosec // not subject to the umask; the server user must read it.
}

func mkdir(p string) error {
	if err := os.MkdirAll(p, 0o755); err != nil { //nolint:gosec // the server user must read the fixtures.
		return err
	}
	return os.Chmod(p, 0o755) //nolint:gosec // see above.
}

// build creates dir by filling a sibling temp directory and renaming it, so a
// crash never leaves a half-written folder that "exists" would skip.
func build(dir string, fill func(tmp string) error) error {
	tmp := dir + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := mkdir(tmp); err != nil {
		return err
	}
	if err := fill(tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return os.Rename(tmp, dir)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// generate creates the generated content when it is not there yet.
func (l *library) generate() error {
	for _, d := range []string{l.dir, filepath.Join(l.dir, scratchDir), filepath.Join(l.dir, hiddenDir)} {
		if err := mkdir(d); err != nil {
			return err
		}
	}
	if p := filepath.Join(l.dir, allTracksDir); !exists(p) {
		if err := build(p, fillAllTracks); err != nil {
			return err
		}
	}
	if p := filepath.Join(l.dir, unsupportedDir); !exists(p) {
		if err := build(p, fillUnsupported); err != nil {
			return err
		}
	}
	if p := filepath.Join(l.dir, timedDir); !exists(p) {
		if err := build(p, fillTimed); err != nil {
			return err
		}
	}
	if p := filepath.Join(l.dir, untimedDir); !exists(p) {
		if err := build(p, fillUntimed); err != nil {
			return err
		}
	}
	return nil
}

// untimedFile is the one file of "Untimed": 600 s of silent FLAC whose
// STREAMINFO leaves the length unknown (total samples 0), so the server
// decodes and plays it but reports no duration (FR-APP-016: the elapsed time
// only, no bar). A web spec plays it by this path; keep the name.
const untimedFile = "01-untimed.flac"

// untimedSpec is the format of the Untimed file.
var untimedSpec = audiogen.Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: itemSeconds, UnknownLength: true}

func fillUntimed(dir string) error {
	return writeSilentFLAC(filepath.Join(dir, untimedFile), untimedSpec)
}

// timedFiles are the files of "Timed" with their length in seconds.
var timedFiles = map[string]uint64{"01-long.flac": 205, "02-short.flac": 4, "03-short.flac": 4}

// timedSpec is the format of the Timed files: FLAC, mono, 44100 Hz, 16 bit,
// silence of the given length. The server decodes them for real, so the 4 s
// files really are 4 s of audio.
func timedSpec(seconds uint64) audiogen.Spec {
	return audiogen.Spec{Rate: 44100, Channels: 1, Bits: 16, Seconds: int(seconds)} //nolint:gosec // 205 at most
}

func fillTimed(dir string) error {
	for name, seconds := range timedFiles {
		if err := writeSilentFLAC(filepath.Join(dir, name), timedSpec(seconds)); err != nil {
			return err
		}
	}
	return nil
}

func allTracksFolderName(n int) string { return fmt.Sprintf("Track %03d Folder", n) }

func fillAllTracks(dir string) error {
	isFolder := map[int]bool{}
	for _, n := range allTracksFolders {
		isFolder[n] = true
	}
	for n := 1; n <= allTracksTotal; n++ {
		if isFolder[n] {
			sub := filepath.Join(dir, allTracksFolderName(n))
			if err := mkdir(sub); err != nil {
				return err
			}
			if err := writeSilentWAV(filepath.Join(sub, "Inside.wav"), itemSpec); err != nil {
				return err
			}
			continue
		}
		if err := writeSilentWAV(filepath.Join(dir, fmt.Sprintf("Track %03d.wav", n)), itemSpec); err != nil {
			return err
		}
	}
	return nil
}

func fillUnsupported(dir string) error {
	for name, content := range map[string]string{
		"notes.txt": "Not audio.\n",
		"fake.mp3":  "This file has an audio extension but is plain text.\n",
		"fake.flac": "Also plain text.\n",
	} {
		if err := writeFile(filepath.Join(dir, name), []byte(content)); err != nil {
			return err
		}
	}
	return nil
}

// fillAlbum is a scratch album: four top-level WAV files, one unsupported
// file and a subfolder with one WAV and one text file. Its names and layout
// follow deploy/library-fixture/music/Album; its items last itemSeconds.
func fillAlbum(dir string) error {
	for _, n := range []string{"01-first.wav", "02-second.wav", "03-third.wav", "04-fourth.wav"} {
		if err := writeSilentWAV(filepath.Join(dir, n), itemSpec); err != nil {
			return err
		}
	}
	if err := writeFile(filepath.Join(dir, "notes.txt"), []byte("Not audio.\n")); err != nil {
		return err
	}
	if err := mkdir(filepath.Join(dir, "Extras")); err != nil {
		return err
	}
	if err := writeSilentWAV(filepath.Join(dir, "Extras", "05-bonus.wav"), itemSpec); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "Extras", "notes.txt"), []byte("Not audio.\n"))
}

func validName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%w: name must match %s", errBadInput, nameRe)
	}
	// The build folder of a folder is "<name>.tmp": a name with that suffix
	// could collide with another folder's build (review I6.1 D-1).
	if strings.HasSuffix(name, ".tmp") {
		return fmt.Errorf("%w: name must not end in .tmp", errBadInput)
	}
	return nil
}

// validRel checks a relative file path inside a scratch folder.
func validRel(p string) error {
	if p == "" || strings.ContainsAny(p, "\\\x00") || path.IsAbs(p) || path.Clean(p) != p {
		return fmt.Errorf("%w: path must be relative and clean", errBadInput)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." || seg == "" {
			return fmt.Errorf("%w: path must not contain . or .. segments", errBadInput)
		}
	}
	return nil
}

func (l *library) createFolder(name string) (string, error) {
	if err := validName(name); err != nil {
		return "", err
	}
	dir := filepath.Join(l.dir, scratchDir, name)
	if exists(dir) || exists(filepath.Join(l.dir, hiddenDir, name)) {
		return "", fmt.Errorf("%w: scratch folder %q", errExists, name)
	}
	if err := build(dir, fillAlbum); err != nil {
		return "", err
	}
	return path.Join(filepath.ToSlash(l.dir), scratchDir, name), nil
}

func (l *library) removeFile(name, rel string) error {
	if err := validName(name); err != nil {
		return err
	}
	if err := validRel(rel); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Join(l.dir, scratchDir, name)) // refuses paths and symlinks that leave it
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: scratch folder %q", errNotFound, name)
		}
		return err
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: file %q", errNotFound, rel)
		}
		return fmt.Errorf("%w: %w", errBadInput, err)
	}
	if fi.IsDir() {
		return fmt.Errorf("%w: %q is a folder", errBadInput, rel)
	}
	return root.Remove(rel)
}

// move moves scratch/<name> to hidden/<name> (hide) or back.
func (l *library) move(name string, hide bool) error {
	if err := validName(name); err != nil {
		return err
	}
	from, to := scratchDir, hiddenDir
	if !hide {
		from, to = hiddenDir, scratchDir
	}
	src, dst := filepath.Join(l.dir, from, name), filepath.Join(l.dir, to, name)
	if !exists(src) {
		return fmt.Errorf("%w: folder %q in %s", errNotFound, name, from)
	}
	if exists(dst) {
		return fmt.Errorf("%w: folder %q in %s", errExists, name, to)
	}
	return os.Rename(src, dst)
}

// libraryRoutes registers the /library endpoints.
func libraryRoutes(mux *http.ServeMux, l *library) {
	mux.HandleFunc("POST /library/folders", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if !readJSON(w, r, &in) {
			return
		}
		root, err := l.createFolder(in.Name)
		if err != nil {
			replyLib(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "rootPath": root})
	})
	mux.HandleFunc("POST /library/files/remove", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Path string }
		if !readJSON(w, r, &in) {
			return
		}
		replyLib(w, l.removeFile(in.Name, in.Path))
	})
	mux.HandleFunc("POST /library/folders/hide", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if !readJSON(w, r, &in) {
			return
		}
		replyLib(w, l.move(in.Name, true))
	})
	mux.HandleFunc("POST /library/folders/unhide", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if !readJSON(w, r, &in) {
			return
		}
		replyLib(w, l.move(in.Name, false))
	})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		reply(w, http.StatusBadRequest, fmt.Errorf("%w: %w", errBadInput, err))
		return false
	}
	return true
}

// replyLib answers a library result: nil is 200, others map to 400, 404, 409 or 500.
func replyLib(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		reply(w, http.StatusOK, nil)
	case errors.Is(err, errBadInput):
		reply(w, http.StatusBadRequest, err)
	case errors.Is(err, errNotFound):
		reply(w, http.StatusNotFound, err)
	case errors.Is(err, errExists):
		reply(w, http.StatusConflict, err)
	default:
		reply(w, http.StatusInternalServerError, err)
	}
}
