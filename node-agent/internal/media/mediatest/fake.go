// Package mediatest holds the offline fake of the media client, for tests and
// the integration stack; production code does not link it.
package mediatest

import (
	"context"
	"io"
	"strings"
	"sync"

	"github.com/KoenigLukas/motif/node-agent/internal/media"
)

// FakeScript is what a fake snapclient does: it prints Lines on stderr, then
// either ends with ExitCode (Exits) or keeps running until killed. The
// scripts of the contact test are the ones in testdata/contact (a missing
// card exits 1 on its own, a server that is down or restarting leaves the
// client running).
type FakeScript struct {
	Lines    []string
	Exits    bool
	ExitCode int
	StartErr error // Start fails with this error
	// Stuck makes the process survive SIGKILL (an uninterruptible sleep)
	// until FakeStarter.Unstick.
	Stuck bool
}

// StreamHeaderLines is what snapclient 0.31.0 logged with `--logsink stderr
// --logfilter *:info` and a file player on the idle lobby stream (lab Pi,
// 2026-12-22; the last line is cut): it connected and received the stream
// header.
var StreamHeaderLines = []string{
	"2026-12-22 14-39-43.036 [Notice] (Connection) Connected to 192.168.0.20",
	"2026-12-22 14-39-43.325 [Info] (Controller) ServerSettings - buffer: 1000, latency: 0, volume: 100, muted: 0",
	"2026-12-22 14-39-43.325 [Info] (Controller) Codec: flac, sampleformat: 48000:16:2",
	"2026-12-22 14-39-43.325 [Info] (Player) Player name: file, device: /dev/null",
}

// FakeStarter is a Starter that replays scripts offline. Each start uses the
// next script; the last one is used again when they run out.
type FakeStarter struct {
	mu      sync.Mutex
	scripts []FakeScript
	started [][]string
	procs   []*fakeProcess
}

// NewFakeStarter returns a FakeStarter for the given scripts (at least one).
func NewFakeStarter(scripts ...FakeScript) *FakeStarter {
	if len(scripts) == 0 {
		scripts = []FakeScript{{}}
	}
	return &FakeStarter{scripts: scripts}
}

// Start implements Starter.
func (f *FakeStarter) Start(_ string, args []string) (media.Process, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := len(f.started)
	if i >= len(f.scripts) {
		i = len(f.scripts) - 1
	}
	sc := f.scripts[i]
	f.started = append(f.started, append([]string(nil), args...))
	if sc.StartErr != nil {
		return nil, sc.StartErr
	}
	p := newFakeProcess(sc)
	f.procs = append(f.procs, p)
	return p, nil
}

// Starts returns the arguments of every start so far.
func (f *FakeStarter) Starts() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.started...)
}

// Killed returns how many started processes were killed.
func (f *FakeStarter) Killed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.procs {
		if p.wasKilled() {
			n++
		}
	}
	return n
}

// Unstick lets every stuck process end, as if killed.
func (f *FakeStarter) Unstick() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.procs {
		p.unstick()
	}
}

// FakeVersion returns a VersionFunc that prints out.
func FakeVersion(out string, err error) media.VersionFunc {
	return func(context.Context, string) (string, error) { return out, err }
}

type fakeProcess struct {
	pr        *io.PipeReader
	pw        *io.PipeWriter
	stuck     bool
	killCh    chan struct{}
	killOnce  sync.Once
	unstickCh chan struct{}
	freeOnce  sync.Once
	exited    chan struct{}
	mu        sync.Mutex
	code      int
	killed    bool
}

func newFakeProcess(sc FakeScript) *fakeProcess {
	pr, pw := io.Pipe()
	p := &fakeProcess{
		pr: pr, pw: pw, stuck: sc.Stuck,
		killCh: make(chan struct{}), unstickCh: make(chan struct{}), exited: make(chan struct{}),
	}
	if p.stuck {
		// SIGKILL does not reach it: only Unstick ends it.
		go func() {
			for _, l := range sc.Lines {
				if _, err := io.WriteString(pw, strings.TrimRight(l, "\n")+"\n"); err != nil {
					break
				}
			}
			<-p.unstickCh
			p.finish(-1)
		}()
		return p
	}
	go func() {
		for _, l := range sc.Lines {
			if _, err := io.WriteString(pw, strings.TrimRight(l, "\n")+"\n"); err != nil {
				break // killed
			}
		}
		select {
		case <-p.killCh:
			p.finish(-1)
			return
		default:
		}
		if sc.Exits {
			p.finish(sc.ExitCode)
			return
		}
		<-p.killCh
		p.finish(-1)
	}()
	return p
}

func (p *fakeProcess) finish(code int) {
	p.mu.Lock()
	p.code = code
	p.mu.Unlock()
	_ = p.pw.Close()
	close(p.exited)
}

func (p *fakeProcess) wasKilled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killed
}

func (p *fakeProcess) Stderr() io.Reader { return p.pr }

func (p *fakeProcess) Wait() (int, error) {
	<-p.exited
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code, nil
}

func (p *fakeProcess) unstick() { p.freeOnce.Do(func() { close(p.unstickCh) }) }

func (p *fakeProcess) Kill() error {
	p.killOnce.Do(func() {
		p.mu.Lock()
		p.killed = true
		p.mu.Unlock()
		close(p.killCh)
		if p.stuck {
			return
		}
		_ = p.pw.CloseWithError(io.ErrClosedPipe) // unblock a pending write
	})
	return nil
}
