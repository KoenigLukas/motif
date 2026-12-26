package media

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

// Process is a running media client as the supervisor sees it.
type Process interface {
	// Stderr is the program's standard error; it reaches EOF when the
	// program ends. It must be read to EOF before Wait is called.
	Stderr() io.Reader
	// Wait blocks until the program ends and returns its exit code, or -1
	// when a signal ended it.
	Wait() (int, error)
	// Kill sends SIGKILL; killing a program that has ended is not an error.
	Kill() error
}

// Starter starts the program. The supervisor's default runs the real
// binary; tests and the integration stack inject FakeStarter.
type Starter func(binary string, args []string) (Process, error)

// VersionFunc returns the output of `binary --version`.
type VersionFunc func(ctx context.Context, binary string) (string, error)

// versionTimeout bounds `snapclient --version`. The check runs inside a
// prepareNodeSession call, which the server gives 5 s in all (NFR-PLAY-002),
// so a hanging binary must answer media_client_version_mismatch well before.
const versionTimeout = 2 * time.Second

// versionWaitDelay bounds the wait for the output pipe after the timeout
// killed the program, in case a child of it still holds the pipe open.
const versionWaitDelay = 200 * time.Millisecond

func execVersion(ctx context.Context, binary string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--version") // #nosec G204 -- fixed argument, binary from the agent's configuration
	cmd.WaitDelay = versionWaitDelay
	out, err := cmd.CombinedOutput()
	return string(out), err
}

type execProcess struct {
	cmd    *exec.Cmd
	stderr io.Reader
}

func execStart(binary string, args []string) (Process, error) {
	cmd := exec.Command(binary, args...) // #nosec G204 -- no shell; every argument validated by Args
	cmd.SysProcAttr = sysProcAttr()
	pipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProcess{cmd: cmd, stderr: pipe}, nil
}

func (p *execProcess) Stderr() io.Reader { return p.stderr }

func (p *execProcess) Wait() (int, error) {
	err := p.cmd.Wait()
	if p.cmd.ProcessState != nil {
		return p.cmd.ProcessState.ExitCode(), nil
	}
	return -1, err
}

func (p *execProcess) Kill() error {
	err := p.cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
