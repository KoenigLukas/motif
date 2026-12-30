package spotifyd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/KoenigLukas/motif/server/internal/library"
	"github.com/KoenigLukas/motif/server/internal/spotify"
)

// stopGrace is how long a process may take to end after SIGTERM before it is
// killed.
const stopGrace = 3 * time.Second

// baseEnv is the environment of every process, and all of it for `--version`:
// nothing of the service's own environment is passed on.
func baseEnv() []string {
	return []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
}

// program is what startProcess runs.
type program struct {
	name string // for logs and errors
	path string
	args []string
	// home is HOME, XDG_RUNTIME_DIR and the working directory.
	home  string
	stdin io.Reader // nil: nothing to read
	// silent drops the output, which could quote a part of the key.
	silent bool
	// onLine gets every line that is logged. It may be nil.
	onLine func(string)
}

// process is a started program.
type process struct {
	name   string
	cancel context.CancelFunc
	done   chan struct{} // closed when it has ended
	out    *outputLog
	err    error // how it ended; read it after done
}

// startProcess starts a program that ends with stop, or with the service: the
// kernel kills it when the service dies. When it has ended, it is sent to
// ended, which must have room. Its output goes to the log at debug level,
// without the key.
func startProcess(p program, key spotify.Key, log *slog.Logger, ended chan<- *process) (*process, error) {
	ctx, cancel := context.WithCancel(context.Background())
	proc := &process{
		name: p.name, cancel: cancel, done: make(chan struct{}),
		out: &outputLog{log: log.With("process", p.name), key: string(key), onLine: p.onLine},
	}
	cmd := exec.CommandContext(ctx, p.path, p.args...) // #nosec G204 -- the programs this service was given.
	cmd.Dir = p.home
	cmd.Env = append(baseEnv(), "HOME="+p.home, "XDG_RUNTIME_DIR="+p.home)
	cmd.Stdin = p.stdin
	if !p.silent {
		cmd.Stdout, cmd.Stderr = proc.out, proc.out
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopGrace

	started := make(chan error)
	go func() {
		// The kernel sends the parent-death signal when the thread that started
		// the process ends, so the thread has to stay until the process is gone.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err != nil {
			return
		}
		proc.err = cmd.Wait()
		cancel()
		close(proc.done)
		ended <- proc
	}()
	if err := <-started; err != nil {
		cancel()
		return nil, fmt.Errorf("start %s: %w", p.name, err)
	}
	return proc, nil
}

// stop ends processes together and waits for them: SIGTERM, and SIGKILL after
// stopGrace.
func stop(procs ...*process) {
	for _, p := range procs {
		p.cancel()
	}
	for _, p := range procs {
		<-p.done
	}
}

// exitCode is the code a process ended with, -1 after a signal.
func (p *process) exitCode() int {
	var exit *exec.ExitError
	switch {
	case p.err == nil:
		return 0
	case errors.As(p.err, &exit):
		return exit.ExitCode()
	}
	return -1
}

// failure says how a process ended by itself, with its last line of output:
// Soloist's exit code 1 has several meanings that only the text tells apart.
func (p *process) failure() error {
	how := "exit status 0"
	if p.err != nil {
		how = p.err.Error()
	}
	return fmt.Errorf("%s ended: %s; last output: %q", p.name, how, p.out.lastLine())
}

// maxOutputLine bounds a line of output. A longer one is dropped whole: a cut
// could leave a part of the key that is no longer recognized.
const maxOutputLine = 8 << 10

// outputLog logs the output of a process line by line, without the key.
type outputLog struct {
	log    *slog.Logger
	key    string
	onLine func(string)

	mu      sync.Mutex
	partial []byte
	tooLong bool
	last    string
}

func (o *outputLog) Write(d []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for rest := d; len(rest) > 0; {
		line, after, whole := bytes.Cut(rest, []byte("\n"))
		rest = after
		if len(o.partial)+len(line) > maxOutputLine {
			o.partial, o.tooLong = nil, true
		} else if !o.tooLong {
			o.partial = append(o.partial, line...)
		}
		if whole {
			o.flush()
		}
	}
	return len(d), nil
}

func (o *outputLog) flush() {
	line := string(o.partial)
	if o.tooLong {
		line = "[a too long line]"
	}
	o.partial, o.tooLong = nil, false
	if o.key != "" {
		line = strings.ReplaceAll(line, o.key, "[key]")
	}
	if line = library.TagText(line); line != "" {
		o.last = line
		o.log.Debug("output", "line", line)
		if o.onLine != nil {
			o.onLine(line)
		}
	}
}

func (o *outputLog) lastLine() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.partial) > 0 {
		o.flush()
	}
	return o.last
}
