// Command stackadmin creates the first administrator of a local stack
// (`task staging:up`, `task integration:up`; I0.1). FR-AUTH-001 keeps
// `motif-server setup-admin` on a terminal the only way to create one, so the
// program runs the command given after `--` on a pseudo-terminal, answers its
// prompts with a generated username and password, and stores both in -dir
// (admin-username, admin-password; mode 0600). It prints neither the password
// nor the command's output, which holds the one-time reset code.
//
// -password sets a fixed password instead of a generated one. staging:up uses
// it for the well-known local login admin / adminadmin (ADR 0059); the
// integration stack keeps a generated one.
//
//	stackadmin -dir .staging -username admin -password adminadmin -- docker compose ... exec server /motif-server setup-admin
//
// Idempotent: when -dir already holds the credential files it does nothing,
// and when the server refuses because an administrator exists (created
// another way) it says so and stores nothing, so staging:up never fails on a
// second run and never creates a second administrator.
//
// With -env-file it also writes the Playwright environment file of the
// integration stack (MOTIF_INTEGRATION_ORIGIN, _ADMIN_USERNAME, _ADMIN_PASSWORD,
// _CONTROL_URL) from -origin and -control-url.
package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"

	"github.com/KoenigLukas/motif/server/deploy/internal/stackfiles"
)

// Shared with stackinit, whose -remove deletes them (task staging:reset).
const (
	usernameFile = stackfiles.AdminUsernameFile
	passwordFile = stackfiles.AdminPasswordFile
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "stackadmin: %v\n", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: stackadmin -dir <folder> -username <name> [-password <password>] [-env-file <file> -origin <url> -control-url <url> [-sim-url <url>]] -- <command ...>")

func run(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("stackadmin", flag.ContinueOnError)
	dir := flags.String("dir", "", "folder for the credential files (required)")
	username := flags.String("username", "", "administrator username (required)")
	fixed := flags.String("password", "", "fixed administrator password (default: 24 generated characters)")
	envFile := flags.String("env-file", "", "write the Playwright environment file here")
	origin := flags.String("origin", "", "public origin, for -env-file")
	controlURL := flags.String("control-url", "", "stack-control URL, for -env-file")
	simURL := flags.String("sim-url", "", "node-sim control URL, appended to -env-file when set")
	if err := flags.Parse(args); err != nil {
		return err
	}
	command := flags.Args()
	if *dir == "" || *username == "" || len(command) == 0 || (*envFile != "" && (*origin == "" || *controlURL == "")) {
		return errUsage
	}

	userPath, passPath := filepath.Join(*dir, usernameFile), filepath.Join(*dir, passwordFile)
	if fileExists(userPath) && fileExists(passPath) {
		fmt.Fprintf(stdout, "administrator already set up (credentials in %s)\n", *dir)
		return nil
	}

	password := *fixed
	if password == "" {
		var err error
		if password, err = newPassword(24); err != nil {
			return err
		}
	} else if len(password) < 8 || strings.ContainsAny(password, " \n") {
		// FR-AUTH-010: setup-admin would refuse it after the prompts.
		return errors.New("-password needs at least 8 characters and no spaces")
	}
	// Written before the command runs and removed if it fails, so a crash
	// after the account exists cannot lose the password.
	if err := writeCredentials(*dir, *username, password); err != nil {
		return err
	}
	out, code, err := runOnTerminal(command,
		[]string{"Administrator username: ", "Password (not shown): ", "Repeat the password: "},
		[]string{*username, password, password})
	if err == nil && code == 0 {
		if *envFile != "" {
			if err := writeEnvFile(*envFile, *origin, *username, password, *controlURL, *simURL); err != nil {
				return err
			}
		}
		fmt.Fprintf(stdout, "administrator %q created; credentials in %s\n", *username, *dir)
		return nil
	}
	_ = os.Remove(userPath)
	_ = os.Remove(passPath)
	if err == nil && strings.Contains(out, "an administrator account exists already") {
		fmt.Fprintln(stdout, "an administrator already exists that this task did not create; no credentials stored (task staging:reset starts clean)")
		return nil
	}
	if err != nil {
		return fmt.Errorf("setup-admin: %w", err)
	}
	// The output is not printed: on success it holds the reset code. A failed
	// run prints only prompts and errors, never the password.
	return fmt.Errorf("setup-admin exit %d: %s", code, lastLine(strings.ReplaceAll(out, password, "[redacted]")))
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// newPassword returns n random characters without spaces or lookalikes.
func newPassword(n int) (string, error) {
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[v.Int64()]
	}
	return string(b), nil
}

func writeCredentials(dir, username, password string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, usernameFile), []byte(username+"\n"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, passwordFile), []byte(password+"\n"), 0o600)
}

// writeEnvFile writes the environment of the Playwright container: exactly
// the four keys of the integration interface, plus MOTIF_INTEGRATION_SIM_URL
// when simURL is set (I3.1).
func writeEnvFile(path, origin, username, password, controlURL, simURL string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	content := "MOTIF_INTEGRATION_ORIGIN=" + origin + "\n" +
		"MOTIF_INTEGRATION_ADMIN_USERNAME=" + username + "\n" +
		"MOTIF_INTEGRATION_ADMIN_PASSWORD=" + password + "\n" +
		"MOTIF_INTEGRATION_CONTROL_URL=" + controlURL + "\n"
	if simURL != "" {
		content += "MOTIF_INTEGRATION_SIM_URL=" + simURL + "\n"
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

type ptyOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *ptyOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *ptyOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// runOnTerminal runs command with a pseudo-terminal as its standard input and
// output (what `docker compose exec` needs), answers each prompt in turn and
// returns the output and exit status, as the end-to-end tests do.
func runOnTerminal(command, prompts, answers []string) (string, int, error) {
	cmd := exec.Command(command[0], command[1:]...) //nolint:gosec // the command is the task's own docker call.
	master, err := pty.Start(cmd)
	if err != nil {
		return "", 0, fmt.Errorf("start on a pseudo-terminal: %w", err)
	}
	defer func() { _ = master.Close() }()
	out := &ptyOutput{}
	copied := make(chan struct{})
	go func() { // ends with EIO when the child closes the terminal
		_, _ = io.Copy(out, master)
		close(copied)
	}()
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	seen := 0
	for i, prompt := range prompts {
		deadline := time.Now().Add(90 * time.Second)
		for !strings.Contains(out.String()[seen:], prompt) {
			select {
			case err := <-waitErr: // the command ended before this prompt
				<-copied
				return out.String(), exitCode(err), nil
			case <-time.After(50 * time.Millisecond):
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				return "", 0, fmt.Errorf("prompt %q never appeared", prompt)
			}
		}
		seen = len(out.String())
		if _, err := master.WriteString(answers[i] + "\n"); err != nil {
			return "", 0, fmt.Errorf("answer %q: %w", prompt, err)
		}
	}
	var werr error
	select {
	case werr = <-waitErr:
	case <-time.After(120 * time.Second):
		_ = cmd.Process.Kill()
		return "", 0, errors.New("the command did not end")
	}
	select {
	case <-copied:
	case <-time.After(5 * time.Second):
	}
	return out.String(), exitCode(werr), nil
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}
