package spotifyd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/KoenigLukas/motif/server/internal/atomicfile"
	"github.com/KoenigLukas/motif/server/internal/clock"
	"github.com/KoenigLukas/motif/server/internal/logging"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

const (
	// renewBefore is how long before its end a build is renewed, and
	// latestSwitch when the new one is taken although a receiver is used.
	renewBefore  = 30 * 24 * time.Hour
	latestSwitch = 24 * time.Hour
	// A failed download is tried again after minRetry, then twice as long
	// each time, up to maxRetry.
	minRetry = time.Minute
	maxRetry = 6 * time.Hour
	// tick is how often the downloader looks at the clock.
	tick = 5 * time.Minute
	// clockStep is the smallest correction of the clock that is noticed.
	clockStep = 10 * time.Minute
	// maxFailures is how often a new build may fail to start a receiver.
	maxFailures = 3

	stateFile = "state.json"
)

// keptBuild is a build on the disk.
type keptBuild struct {
	// Dir is its folder's name, empty for no build.
	Dir       string    `json:"dir"`
	Version   string    `json:"version"`
	ExpiresAt time.Time `json:"expiresAt"`
	fetched
	// Works: it has run a receiver. Failed: it was new and could not.
	Works  bool `json:"works,omitempty"`
	Failed bool `json:"failed,omitempty"`
	// ended: Soloist itself says that it has expired. That may come from a
	// wrong clock, so it is not kept.
	ended bool
}

// usable reports a build that may start.
func (r keptBuild) usable(now time.Time) bool {
	return r.Dir != "" && !r.ended && now.Before(r.ExpiresAt)
}

// shelf is what the state file holds.
type shelf struct {
	Current keptBuild `json:"current"`
	// Previous is the way back from a new build that fails. After that it is
	// the failed one, the last resort once the current one has expired.
	Previous keptBuild `json:"previous"`
	// Pending waits until nobody uses a receiver.
	Pending keptBuild `json:"pending"`
	// Seen is the ETag of the last archive that needs no second look.
	Seen string `json:"seen,omitempty"`
}

// Downloader is the Binary that fetches Soloist from Spotify and renews it
// (ADR 0168 point 7). It works while the service serves and has a key.
//
//	<dir>/state.json          the builds, replaced as a whole: a switch
//	<dir>/<version>-<hash>/   a build
//
// The service tells it what happens with setKey, observe, reportEnded and
// reportFailure. These work on a nil Downloader, which does nothing.
type Downloader struct {
	dir                     string
	url                     string
	client                  *http.Client
	maxArchive, maxUnpacked int64
	log                     *slog.Logger
	clk                     clock.Clock
	// wake ends the wait of run.
	wake chan struct{}
	// stored is what the state file holds. Only run's goroutine uses it.
	stored shelf

	mu sync.Mutex
	// builds is replaced only by the goroutine of run, after the disk.
	builds shelf
	keySet bool
	// usage is that of all receivers together.
	usage usage
	// failures counts the failed starts of the current build.
	failures int
	// next is when to look for a build, retry the wait after a failure.
	next  time.Time
	retry time.Duration
	// failed: the last download failed. cancel ends the running one, nil
	// without one.
	failed bool
	cancel context.CancelFunc
	// What Current returns.
	state   spotify.SoloistState
	build   Build
	changed chan struct{}
}

// NewDownloader opens the folder of the builds, an absolute path, and removes
// what an interrupted download left. log may be nil.
func NewDownloader(dir string, log *slog.Logger) (*Downloader, error) {
	return openDownloader(dir, log, clock.Real{}, archiveTransport())
}

func openDownloader(dir string, log *slog.Logger, clk clock.Clock, transport http.RoundTripper) (*Downloader, error) {
	address, err := archiveURL()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("the folder must be an absolute path")
	}
	d := &Downloader{
		dir: dir, url: address, client: archiveClient(transport), maxArchive: maxArchive, maxUnpacked: maxUnpacked,
		log: logging.OrDiscard(log), clk: clk,
		wake: make(chan struct{}, 1), changed: make(chan struct{}),
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if d.builds, err = d.load(); err != nil {
		return nil, err
	}
	if err := d.removeOthers(d.builds); err != nil {
		return nil, err
	}
	now := clk.Now()
	if d.next = now; d.builds.Current.usable(now) {
		d.next = now.Add(rand.N(time.Hour)) // #nosec G404 -- spreads the load, no secret.
	}
	d.settle()
	return d, nil
}

// load reads the state file and leaves out builds that are damaged.
func (d *Downloader) load() (shelf, error) {
	var s shelf
	b, err := os.ReadFile(filepath.Join(d.dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		d.log.Error("soloist builds unreadable, a new one is downloaded", "error", err)
		return shelf{}, nil
	}
	for _, r := range []*keptBuild{&s.Current, &s.Previous, &s.Pending} {
		if r.Dir == "" {
			continue
		}
		if fi, err := os.Lstat(d.program(*r)); err != nil || !fi.Mode().IsRegular() || fi.Size() != r.Size {
			d.log.Error("soloist build damaged", "version", r.Version)
			*r, s.Seen = keptBuild{}, ""
		}
	}
	if s.Current.Dir == "" {
		s.Current, s.Previous = s.Previous, keptBuild{}
	}
	return s, nil
}

func (d *Downloader) program(r keptBuild) string { return filepath.Join(d.dir, r.Dir, soloistProgram) }

// removeOthers removes everything but the builds of s.
func (d *Downloader) removeOthers(s shelf) error {
	entries, err := os.ReadDir(d.dir)
	errs := []error{err}
	for _, e := range entries {
		switch e.Name() {
		case stateFile, s.Current.Dir, s.Previous.Dir, s.Pending.Dir:
		default:
			errs = append(errs, os.RemoveAll(filepath.Join(d.dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// Current implements Binary.
func (d *Downloader) Current() (spotify.SoloistState, Build, <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state, d.build, d.changed
}

// settle works out what Current returns. The caller holds mu.
func (d *Downloader) settle() {
	cur, now := d.builds.Current, d.clk.Now()
	state, build := spotify.SoloistNone, Build{}
	if cur.Dir != "" {
		build = Build{Path: d.program(cur), Version: cur.Version, ExpiresAt: cur.ExpiresAt}
	}
	switch {
	case cur.usable(now):
		state = spotify.SoloistReady
	case d.keySet && d.cancel != nil:
		state = spotify.SoloistDownloading
	case cur.Dir != "":
		state = spotify.SoloistExpired
	case d.keySet && d.failed:
		state = spotify.SoloistError
	case d.keySet:
		state = spotify.SoloistDownloading // about to begin
	}
	if state == d.state && build.equal(d.build) {
		return
	}
	if d.state == spotify.SoloistReady && state != spotify.SoloistReady {
		d.lookNow()
	}
	d.state, d.build = state, build
	close(d.changed)
	d.changed = make(chan struct{})
}

// lookNow makes the next look for a build due. The caller holds mu.
func (d *Downloader) lookNow() {
	d.next, d.retry = d.clk.Now(), 0
	d.poke()
}

func (d *Downloader) poke() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// setKey says whether there is a key. Without one nothing is downloaded.
func (d *Downloader) setKey(set bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.keySet = set
	if !set {
		d.failed = false
		if d.cancel != nil {
			d.cancel()
		}
	} else if !d.builds.Current.usable(d.clk.Now()) {
		d.lookNow()
	}
	d.settle()
}

// observe says whether a receiver is used, and with which programs receivers
// run.
func (d *Downloader) observe(busy bool, running []string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.usage.busy && !busy {
		d.poke()
	}
	d.usage.note(busy, d.clk.Now())
	cur := &d.builds.Current
	for _, path := range running {
		if cur.Dir != "" && !cur.Works && path == d.program(*cur) {
			cur.Works, cur.Failed, d.failures = true, false, 0
			d.poke()
		}
	}
}

// reportEnded says that Soloist called its build expired.
func (d *Downloader) reportEnded(b Build) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b.Path == d.build.Path {
		d.builds.Current.ended = true
		d.settle()
		d.poke()
	}
}

// reportFailure says that a Soloist did not start or did not stay.
func (d *Downloader) reportFailure(b Build) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if b.Path == d.build.Path && !d.builds.Current.Works {
		if d.failures++; d.failures == maxFailures {
			d.poke()
		}
	}
}

// run keeps Soloist current until ctx ends.
func (d *Downloader) run(ctx context.Context) {
	for ctx.Err() == nil {
		d.step(ctx)
		d.pause(ctx)
	}
}

// step does what is due now.
func (d *Downloader) step(ctx context.Context) {
	d.arrange()
	if d.due() {
		d.renew(ctx)
		d.arrange()
	}
}

// pause waits until the next look is due, for a tick at most. A clock that was
// set meanwhile makes everything the old time led to worthless.
func (d *Downloader) pause(ctx context.Context) {
	before := d.clk.Now()
	d.mu.Lock()
	wait := d.next.Sub(before)
	if wait <= 0 || wait > tick { // nothing to do now, or due() waits for something else
		wait = tick
	}
	// observe ends the wait when the last receiver becomes free.
	if quiet := d.usage.quietIn(before); d.builds.Pending.Dir != "" && !d.usage.busy && quiet > 0 {
		wait = min(wait, quiet)
	}
	d.mu.Unlock()

	sleepCtx, cancel := context.WithCancel(ctx)
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		select {
		case <-d.wake:
			cancel()
		case <-sleepCtx.Done():
		}
	}()
	_ = d.clk.Sleep(sleepCtx, wait)
	cancel()
	<-watching // so that it takes no later call

	// Round removes the monotonic reading, which does not follow the clock.
	passed := d.clk.Now().Round(0).Sub(before.Round(0))
	d.mu.Lock()
	defer d.mu.Unlock()
	if passed < -clockStep || passed > wait+clockStep {
		d.log.Info("the clock was set", "by", (passed - wait).Round(time.Second))
		d.builds.Current.ended, d.builds.Previous.ended = false, false
		d.lookNow()
	}
	d.settle()
}

// due reports that it is time for a download, and puts the daily look off when
// none is needed.
func (d *Downloader) due() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now, cur := d.clk.Now(), d.builds.Current
	if !d.keySet || d.builds.Pending.Dir != "" || now.Before(d.next) {
		return false
	}
	if cur.usable(now) && !cur.Failed && cur.ExpiresAt.Sub(now) >= renewBefore {
		d.next = now.Add(aDay())
		return false
	}
	return true
}

// aDay is about a day, so that not all installations ask at once.
func aDay() time.Duration {
	return 22*time.Hour + rand.N(4*time.Hour) // #nosec G404 -- spreads the load, no secret.
}

// arrange chooses the build to use.
func (d *Downloader) arrange() {
	d.mu.Lock()
	now, s := d.clk.Now(), d.builds
	quiet := d.usage.quietIn(now) <= 0
	failing := !s.Current.Works && (d.failures >= maxFailures || s.Current.ended)
	d.mu.Unlock()
	cur, prev := s.Current, s.Previous
	var why string
	switch {
	case s.Pending.Dir != "" && (quiet || failing || !cur.usable(now.Add(latestSwitch))):
		s.Current, s.Pending, why = s.Pending, keptBuild{}, "new build"
		if cur.Dir != "" {
			s.Previous = cur
		}
	case failing && !prev.Failed && prev.usable(now):
		cur.Failed = true
		s.Current, s.Previous, why = prev, cur, "the new build starts no receiver"
	case cur.Dir != "" && !cur.usable(now) && prev.Failed && prev.usable(now):
		s.Current, s.Previous, why = prev, cur, "the other build has expired"
	case failing && !cur.Failed:
		s.Current.Failed = true // nothing to go back to; the next look takes any newer build
	}
	if s == d.stored {
		return
	}
	if err := d.store(s); err != nil {
		d.log.Error("soloist builds not stored", "error", err)
		return
	}
	if why != "" {
		d.log.Info("soloist build in use", "version", s.Current.Version, "expires_at", s.Current.ExpiresAt,
			"sha256", s.Current.SHA256, "reason", why)
	}
	if err := d.removeOthers(s); err != nil {
		d.log.Warn("old soloist build not removed", "error", err)
	}
}

// store writes the builds to the disk and then takes them over. Only run's
// goroutine calls it.
func (d *Downloader) store(s shelf) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(filepath.Join(d.dir, stateFile), ".state-*", b); err != nil {
		return err
	}
	d.stored = s
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.builds.Current
	d.builds = s
	if cur := &d.builds.Current; cur.Dir != old.Dir {
		d.failures = 0
	} else {
		// What was reported since the caller looked.
		cur.ended, cur.Works, cur.Failed = old.ended, old.Works, cur.Failed && !old.Works
		if cur.Failed && !old.Failed {
			d.lookNow()
		}
	}
	d.settle()
	return nil
}

// renew downloads a build and leaves it pending.
func (d *Downloader) renew(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	d.mu.Lock()
	if !d.keySet { // deleted meanwhile
		d.mu.Unlock()
		return
	}
	d.cancel = cancel
	s := d.builds
	d.settle()
	d.mu.Unlock()

	r, err := d.fetch(ctx, s)
	nothingNew := errors.Is(err, errNothingNew)
	if err == nil {
		s.Pending = r
	}
	if err == nil || nothingNew {
		s.Seen = r.ETag
		if storeErr := d.store(s); storeErr != nil {
			err, nothingNew = storeErr, false
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancel = nil
	defer d.settle()
	if errors.Is(ctx.Err(), context.Canceled) { // the key was deleted, and may be back
		if d.keySet {
			d.lookNow()
		}
		return
	}
	now := d.clk.Now()
	if d.failed = err != nil && (!nothingNew || !d.builds.Current.usable(now)); !d.failed {
		d.next, d.retry = now.Add(aDay()), 0
		return
	}
	d.retry = min(max(2*d.retry, minRetry), maxRetry)
	d.next = now.Add(d.retry)
	d.log.Warn("soloist not downloaded", "error", err, "retry_in", d.retry)
}

// fetch downloads the archive, checks the build in it and puts it beside the
// others. With errNothingNew the result has the archive's ETag.
func (d *Downloader) fetch(ctx context.Context, s shelf) (keptBuild, error) {
	dir, err := os.MkdirTemp(d.dir, ".new-*")
	if err != nil {
		return keptBuild{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	f, err := d.fetchArchive(ctx, s.Seen, dir)
	r := keptBuild{fetched: f}
	if err != nil {
		return r, err
	}
	if f.SHA256 == s.Current.SHA256 || f.SHA256 == s.Previous.SHA256 {
		return r, errNothingNew
	}
	b, ok := readBuild(ctx, filepath.Join(dir, soloistProgram))
	switch {
	case ctx.Err() != nil:
		return r, ctx.Err()
	case !ok:
		return r, errors.New("the downloaded soloist does not say its version")
	}
	d.log.Info("soloist downloaded", "version", b.Version, "expires_at", b.ExpiresAt,
		"sha256", f.SHA256, "etag", f.ETag, "last_modified", f.LastModified)
	switch {
	case s.Current.Dir != "" && !b.ExpiresAt.After(s.Current.ExpiresAt):
		return r, errNothingNew
	case !d.clk.Now().Before(b.ExpiresAt):
		return r, fmt.Errorf("the downloaded soloist %s has expired", b.Version)
	}
	r.Dir, r.Version, r.ExpiresAt = b.Version+"-"+f.SHA256[:12], b.Version, b.ExpiresAt
	if err := os.Rename(dir, filepath.Join(d.dir, r.Dir)); err != nil {
		return r, err
	}
	return r, atomicfile.SyncDir(d.dir)
}
