package spotifyd

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/server/internal/atomicfile"
)

const (
	// soloistHost is the only host Soloist comes from. Spotify publishes no
	// checksum, so trust rests on this address and HTTPS (ADR 0168 point 7).
	soloistHost = "soloist-builds.spotifycdn.com"
	// fetchTimeout bounds a whole download. An archive has about 14 MB, which
	// takes half an hour at 64 kbit/s.
	fetchTimeout = time.Hour
	// maxArchive and maxUnpacked bound an archive.
	maxArchive  = 100 << 20
	maxUnpacked = 300 << 20
)

// soloistFiles are the files taken from an archive, with their modes.
var soloistFiles = map[string]os.FileMode{
	soloistProgram:             0o500,
	"THIRD_PARTY_LICENSES.txt": 0o400,
	"CHANGELOG.md":             0o400,
}

const soloistProgram = "soloist"

var (
	errSoloistHost = errors.New("address refused: only https://" + soloistHost)
	errTooLarge    = errors.New("the archive is too large")
	// errNothingNew ends a download that has nothing better than the builds
	// at hand.
	errNothingNew = errors.New("spotify offers no newer build")
)

// archiveURL is the address of the archive for this machine.
func archiveURL() (string, error) {
	arch, ok := map[string]string{"arm64": "arm64", "amd64": "x86_64"}[runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("spotify soloist is not used on %s", runtime.GOARCH)
	}
	return "https://" + soloistHost + "/soloist_release_" + arch + ".tar.gz", nil
}

// allowedArchive reports an address the service may fetch an archive from.
func allowedArchive(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == soloistHost && u.User == nil
}

// archiveTransport reaches Spotify directly, whatever proxy the environment
// names, and checks its certificate against the system's.
func archiveTransport() *http.Transport {
	return &http.Transport{
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: time.Minute,
		DisableKeepAlives:     true, // one request a day
		DisableCompression:    true, // the archive as it is
	}
}

func archiveClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if !allowedArchive(r.URL) || len(via) > 3 {
				return errSoloistHost
			}
			return nil
		},
	}
}

// boundedReader fails after left bytes, instead of ending like an
// io.LimitedReader.
type boundedReader struct {
	r    io.Reader
	left int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if b.left -= int64(n); b.left < 0 {
		return 0, errTooLarge
	}
	return n, err
}

// fetched is what is known of a downloaded archive.
type fetched struct {
	SHA256       string `json:"sha256"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	// Size is the size of the program.
	Size int64 `json:"size"`
}

// fetchArchive downloads the archive and unpacks it into dir. An archive with
// the ETag seen is not downloaded.
func (d *Downloader) fetchArchive(ctx context.Context, seen, dir string) (fetched, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil || !allowedArchive(req.URL) {
		return fetched{}, errSoloistHost
	}
	if seen != "" {
		req.Header.Set("If-None-Match", seen)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fetched{}, err
	}
	defer resp.Body.Close()
	f := fetched{ETag: shortHeader(resp, "ETag"), LastModified: shortHeader(resp, "Last-Modified")}
	switch {
	// Spotify's server answers If-None-Match with 200 and the whole archive
	// (2026-12-27), so the ETag is compared before the body is read.
	case seen != "" && (resp.StatusCode == http.StatusNotModified || resp.StatusCode == http.StatusOK && f.ETag == seen):
		f.ETag = seen
		return f, errNothingNew
	case resp.StatusCode != http.StatusOK:
		return fetched{}, fmt.Errorf("soloist archive: status %d", resp.StatusCode)
	case resp.ContentLength > d.maxArchive:
		return fetched{}, errTooLarge
	}
	sum := sha256.New()
	body := io.TeeReader(&boundedReader{resp.Body, d.maxArchive}, sum)
	if f.Size, err = unpack(body, dir, d.maxUnpacked); err != nil {
		return fetched{}, fmt.Errorf("soloist archive: %w", err)
	}
	f.SHA256 = hex.EncodeToString(sum.Sum(nil))
	return f, nil
}

// shortHeader is a header of the answer, empty when it is unusually long.
func shortHeader(resp *http.Response, name string) string {
	if v := resp.Header.Get(name); len(v) <= 200 {
		return v
	}
	return ""
}

// unpack writes the files of soloistFiles from an archive into dir, reads the
// archive to its end and returns the size of the program. Another plain file
// is left out, so that Spotify can add one; a link, a folder, a device or a
// name with a path refuses the archive.
func unpack(r io.Reader, dir string, limit int64) (int64, error) {
	packed := bufio.NewReader(r)
	unzipped, err := gzip.NewReader(packed)
	if err != nil {
		return 0, err
	}
	bounded := &boundedReader{unzipped, limit}
	files := tar.NewReader(bounded)
	var program, total int64
	for {
		h, err := files.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
		if h.Typeflag != tar.TypeReg || strings.ContainsAny(h.Name, `/\`) || h.Name == "." || h.Name == ".." {
			return 0, fmt.Errorf("unexpected entry %q", h.Name)
		}
		// A sparse file has more bytes than the archive holds for it.
		if h.Size > limit-total {
			return 0, errTooLarge
		}
		total += h.Size
		mode, ok := soloistFiles[h.Name]
		if !ok {
			continue
		}
		// #nosec G305 -- the name is one of soloistFiles.
		if err := writeSynced(filepath.Join(dir, h.Name), mode, files); err != nil {
			return 0, err
		}
		if h.Name == soloistProgram {
			program = h.Size
		}
	}
	if program == 0 {
		return 0, errors.New("no program in it")
	}
	// The checksum of gzip comes at the end, and the hash is of every byte.
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return 0, err
	}
	if _, err := io.Copy(io.Discard, packed); err != nil {
		return 0, err
	}
	return program, atomicfile.SyncDir(dir)
}

// writeSynced writes a new file.
func writeSynced(path string, mode os.FileMode, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode) // #nosec G304 -- a name of soloistFiles.
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Sync(), f.Close())
}
