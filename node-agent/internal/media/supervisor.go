package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/outputs"
)

// Event is something the supervisor saw a running client do. The types are
// Exited and DeviceMissing.
type Event interface{ isEvent() }

// Exited reports that the client ended on its own: an output fault (ADR 0076
// point 5). It is not sent after Kill. Code is the exit code, -1 when a
// signal ended the program. LastFatal is the last [Fatal] line it printed,
// empty when there was none.
type Exited struct {
	Code      int
	LastFatal string
}

// DeviceMissing reports that the selected card is gone: snapclient said the
// PCM device was not found, or the card left /proc/asound. It is sent at
// most once per client, and the client is not killed by it (a missing card
// at start makes snapclient exit by itself, which follows as Exited).
type DeviceMissing struct {
	Device string // the ALSA device string
	Source string // "stderr" or "asound"
	Detail string // the stderr line, or the card ID
}

func (Exited) isEvent()        {}
func (DeviceMissing) isEvent() {}

// Config configures a Supervisor. Only Asound is required.
type Config struct {
	// Binary is the snapclient program; DefaultBinary when empty.
	Binary string
	// Asound is /proc/asound (os.DirFS("/proc/asound")); the output's card
	// is resolved from it and watched through its cards file.
	Asound fs.FS
	// Logger receives snapclient's stderr lines; the default discards.
	Logger *slog.Logger
	// PollInterval is how often the cards file is read; 2 s when zero.
	PollInterval time.Duration
	// KillWait bounds how long Kill waits for the process to be reaped
	// after SIGKILL; DefaultKillWait when zero.
	KillWait time.Duration
	// Starter and Version are injectable; the defaults run the real binary.
	Starter Starter
	Version VersionFunc
	// Dial opens TestPath's TCP connection; the default is a net.Dialer's.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// DefaultKillWait is the default Config.KillWait. The session manager kills at
// the end of authority with its lock held, and no watchdog ping goes out
// meanwhile, so it is shorter than what the last ping before that leaves
// (systemd.MinWatchdog less a third).
const DefaultKillWait = time.Second

// Supervisor starts and watches media clients.
type Supervisor struct {
	cfg Config
	// verified is the program file whose version was the right one.
	verified atomic.Pointer[fs.FileInfo]
	// pathTest is true while TestPath runs or its client is not reaped.
	pathTest atomic.Bool
}

// New returns a Supervisor.
func New(cfg Config) *Supervisor {
	if cfg.Binary == "" {
		cfg.Binary = DefaultBinary
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.KillWait <= 0 {
		cfg.KillWait = DefaultKillWait
	}
	if cfg.Starter == nil {
		cfg.Starter = execStart
	}
	if cfg.Version == nil {
		cfg.Version = execVersion
	}
	if cfg.Dial == nil {
		cfg.Dial = (&net.Dialer{}).DialContext
	}
	return &Supervisor{cfg: cfg}
}

// CheckVersion runs `snapclient --version` and refuses anything but 0.31.0
// (ADR 0076 point 3). The run is bounded by a short timeout. A program file
// that passed is not run again until it changes, because every start of a
// playback waits for this check (ADR 0175 point 3).
func (s *Supervisor) CheckVersion(ctx context.Context) error {
	file := programFile(s.cfg.Binary)
	if was := s.verified.Load(); file != nil && was != nil && sameFile(*was, file) {
		return nil
	}
	out, err := s.versionOutput(ctx)
	if err != nil {
		return err
	}
	if err := CheckVersion(out); err != nil {
		return err
	}
	if file != nil {
		s.verified.Store(&file)
	}
	return nil
}

// programFile is the file that running binary starts; nil when unknown.
func programFile(binary string) fs.FileInfo {
	path, err := exec.LookPath(binary)
	if err != nil {
		return nil
	}
	file, err := os.Stat(path)
	if err != nil {
		return nil
	}
	return file
}

// sameFile reports whether a and b are one file with the same content, as far
// as its size and its time tell.
func sameFile(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// versionOutput runs `snapclient --version`; it fails only when the program
// printed nothing.
func (s *Supervisor) versionOutput(ctx context.Context) (string, error) {
	out, err := s.cfg.Version(ctx, s.cfg.Binary)
	if err != nil && strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("snapclient --version: %w", err)
	}
	return out, nil
}

// Start resolves the output to its card, validates the arguments and starts
// snapclient, which runs until spec.Deadline at the latest (SetDeadline). It
// returns ErrNoOutput (wrapped) when the node does not offer the output now.
func (s *Supervisor) Start(spec Spec) (*Client, error) {
	card, err := outputs.Resolve(s.cfg.Asound, spec.Output)
	if err != nil {
		return nil, fmt.Errorf("output %q: %w", spec.Output, err)
	}
	device, err := Device(card)
	if err != nil {
		return nil, err
	}
	args, err := Args(spec, device)
	if err != nil {
		return nil, err
	}
	proc, err := s.cfg.Starter(s.cfg.Binary, args)
	if err != nil {
		return nil, fmt.Errorf("start snapclient: %w", err)
	}
	c := &Client{
		proc:     proc,
		killWait: s.cfg.KillWait,
		device:   device,
		card:     card.ID,
		log:      s.cfg.Logger,
		events:   make(chan Event, 4), // at most DeviceMissing and Exited
		done:     make(chan struct{}),
		stop:     make(chan struct{}),
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.poll(s.cfg.Asound, s.cfg.PollInterval)
	}()
	go c.run(&wg)
	c.SetDeadline(spec.Deadline)
	return c, nil
}

// Client is one running snapclient.
type Client struct {
	proc   Process
	device string
	card   string
	log    *slog.Logger
	events chan Event
	done   chan struct{} // closed once the process is reaped
	stop   chan struct{} // closed to stop the poller

	killWait time.Duration

	mu      sync.Mutex
	killed  bool
	missing bool
	fatal   string

	deadline time.Time   // the client is killed then; zero: never
	expiry   *time.Timer // runs expire at deadline
}

// Device returns the ALSA device string the client was started with.
func (c *Client) Device() string { return c.device }

// Events delivers the client's events. It is closed once the process is
// reaped and the last event was sent.
func (c *Client) Events() <-chan Event { return c.events }

// SetDeadline makes the client end at t: it is then killed with SIGKILL by a
// timer of its own, whatever the caller and its locks are doing (ADR 0121). A
// later call replaces the deadline; the zero time removes it.
func (c *Client) SetDeadline(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	if c.expiry != nil {
		c.expiry.Stop()
	}
	if !t.IsZero() {
		c.expiry = time.AfterFunc(time.Until(t), c.expire)
	}
}

// expire kills the client unless its deadline has moved or it has ended.
func (c *Client) expire() {
	c.mu.Lock()
	due := !c.deadline.IsZero() && !time.Now().Before(c.deadline)
	c.mu.Unlock()
	if !due || c.ended() {
		return
	}
	if err := c.Kill(); err != nil {
		c.log.Error("snapclient not ended at its deadline", "error", err)
	}
}

func (c *Client) ended() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Done is closed once the process is reaped.
func (c *Client) Done() <-chan struct{} { return c.done }

// ErrStillRunning is returned by Kill when the process was not reaped
// within the kill wait after SIGKILL (for example a client stuck in an
// uninterruptible write to a USB card that was pulled).
var ErrStillRunning = errors.New("snapclient still running after SIGKILL")

// Kill sends SIGKILL and returns once the process is reaped, or
// ErrStillRunning after the kill wait (Config.KillWait), so a caller that
// holds a lock is never blocked for longer. It may be called any number of
// times, from any goroutine; each call sends SIGKILL again until the
// process is reaped. No Exited event follows a Kill.
func (c *Client) Kill() error {
	if c.ended() {
		return nil
	}
	c.mu.Lock()
	c.killed = true
	c.mu.Unlock()
	if err := c.proc.Kill(); err != nil {
		return fmt.Errorf("kill snapclient: %w", err)
	}
	t := time.NewTimer(c.killWait)
	defer t.Stop()
	select {
	case <-c.done:
		return nil
	case <-t.C:
		return ErrStillRunning
	}
}

func (c *Client) run(poller *sync.WaitGroup) {
	sc := bufio.NewScanner(c.proc.Stderr())
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		c.line(sc.Text())
	}
	code, werr := c.proc.Wait()
	close(c.done)
	close(c.stop)
	poller.Wait()
	c.mu.Lock()
	killed, fatal := c.killed, c.fatal
	if c.expiry != nil {
		c.expiry.Stop()
	}
	c.mu.Unlock()
	if killed {
		c.log.Info("snapclient stopped", "device", c.device)
	} else {
		if werr != nil {
			c.log.Warn("snapclient wait", "error", werr)
		}
		c.log.Warn("snapclient exited", "code", code, "device", c.device)
		c.events <- Exited{Code: code, LastFatal: fatal}
	}
	close(c.events)
}

var (
	levelRe   = regexp.MustCompile(`\[(Trace|Debug|Info|Notice|Warning|Error|Fatal)\]`)
	notFound  = regexp.MustCompile(`PCM device ".*" not found`)
	noSuchDev = regexp.MustCompile(`Can't open .*No such device`)
)

// line logs one stderr line and looks for the facts the agent relies on.
// A refused connection is only logged: snapclient retries by itself, and
// that is not an output fault (testdata/contact/server_unreachable.json).
func (c *Client) line(text string) {
	var level slog.Level
	m := levelRe.FindStringSubmatch(text)
	switch {
	case m == nil:
		level = slog.LevelDebug // e.g. "ALSA lib ..." lines
	case m[1] == "Trace" || m[1] == "Debug" || m[1] == "Info":
		level = slog.LevelDebug
	case m[1] == "Notice":
		level = slog.LevelInfo
	default: // Warning, Error, Fatal; Error includes "Connection refused"
		level = slog.LevelWarn
	}
	c.log.Log(context.Background(), level, "snapclient", "line", text)
	if m != nil && m[1] == "Fatal" {
		c.mu.Lock()
		c.fatal = text
		c.mu.Unlock()
	}
	if notFound.MatchString(text) || noSuchDev.MatchString(text) {
		c.reportMissing("stderr", text)
	}
}

func (c *Client) reportMissing(source, detail string) {
	c.mu.Lock()
	if c.missing {
		c.mu.Unlock()
		return
	}
	c.missing = true
	c.mu.Unlock()
	c.events <- DeviceMissing{Device: c.device, Source: source, Detail: detail}
}

// poll reads the cards file until the client ends and reports the card
// leaving it.
func (c *Client) poll(asound fs.FS, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
			if !cardListed(asound, c.card) {
				c.reportMissing("asound", c.card)
				return
			}
		}
	}
}

var cardsLine = regexp.MustCompile(`^\s*\d+\s+\[([^\]]*)\]`)

// cardListed reports whether the cards file lists the card ID. A read error
// other than a missing file counts as "listed": it says nothing about the
// card.
func cardListed(asound fs.FS, id string) bool {
	raw, err := fs.ReadFile(asound, "cards")
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if m := cardsLine.FindStringSubmatch(l); m != nil && strings.TrimSpace(m[1]) == id {
			return true
		}
	}
	return false
}
