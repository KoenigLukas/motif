package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
)

// The limits of TestPath. The server gives the whole node call 5 s
// (NFR-PLAY-002), so everything after the checks is measured from the start
// of the test: a slow version check shortens the client's run.
const (
	pathDialLimit = 1500 * time.Millisecond
	// pathRun is how long the client runs when it logs no stream header.
	pathRun = 2500 * time.Millisecond
	// pathLinger is how long the client stays connected after the header, so
	// the server's 250 ms poll of the media server sees it.
	pathLinger = time.Second
	// pathKillAt and pathAnswerAt are the latest times, from the start, of
	// the SIGKILL and of the answer.
	pathKillAt   = 4400 * time.Millisecond
	pathAnswerAt = 4600 * time.Millisecond
)

// ErrPathTestRunning is returned by TestPath while another test runs.
var ErrPathTestRunning = errors.New("another media path test is running")

// codecLine is what snapclient 0.31.0 logs once it has received the stream
// header (lab Pi, 2026-12-22): "... [Info] (Controller) Codec: flac, ...".
var codecLine = regexp.MustCompile(`\(Controller\) Codec: `)

// pathArgs returns the arguments of the path test's client: a file player on
// /dev/null, so no audio device is opened (ADR 0120 point 2).
func pathArgs(t nodeapi.MediaPathTestRequest) ([]string, error) {
	args, err := serverArgs(Spec{Host: t.Host, Port: t.Port, HostID: t.MediaClientId})
	if err != nil {
		return nil, err
	}
	return append(args,
		"--player", "file:filename=/dev/null",
		"--logsink", "stderr",
		"--logfilter", "*:info",
	), nil
}

// TestPath tests the node's path to the media server (testNodeMediaPath,
// ADR 0120): it dials the port and reads the client's version in parallel
// and, when both are good, runs the client silently for a moment. It needs
// no playback authority and touches no Client of this Supervisor.
//
// It answers within pathAnswerAt, and the client is gone before it returns,
// also when ctx ends first (then with ctx's error). A client that survives
// SIGKILL past that limit is ErrStillRunning; until it is reaped, further
// tests are refused with ErrPathTestRunning.
func (s *Supervisor) TestPath(ctx context.Context, t nodeapi.MediaPathTestRequest) (nodeapi.MediaPathTestResult, error) {
	var res nodeapi.MediaPathTestResult
	args, err := pathArgs(t)
	if err != nil {
		return res, err
	}
	if !s.pathTest.CompareAndSwap(false, true) {
		return res, ErrPathTestRunning
	}
	start := time.Now()
	version := make(chan *string, 1)
	go func() { version <- s.installedVersion(ctx) }()
	res.MediaPort = s.dialPort(ctx, net.JoinHostPort(t.Host, strconv.Itoa(t.Port)))
	res.MediaClientVersion = <-version

	if err := ctx.Err(); err != nil {
		s.pathTest.Store(false)
		return res, err
	}
	if res.MediaPort != nodeapi.Reachable || res.MediaClientVersion == nil || *res.MediaClientVersion != Version {
		s.pathTest.Store(false)
		return res, nil
	}
	proc, err := s.cfg.Starter(s.cfg.Binary, args)
	if err != nil {
		s.pathTest.Store(false)
		s.cfg.Logger.Warn("media path test: snapclient did not start", "error", err)
		return res, nil
	}
	res.StreamReceived, err = s.watchPathClient(ctx, proc, start, t.MediaClientId)
	return res, err
}

// watchPathClient ends proc when its time is over and reports whether it
// received the stream header. It frees the test slot once proc is reaped.
func (s *Supervisor) watchPathClient(ctx context.Context, proc Process, start time.Time, hostID string) (received bool, err error) {
	header := make(chan struct{})
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		defer s.pathTest.Store(false)
		seen := false
		sc := bufio.NewScanner(proc.Stderr())
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			// The media client ID is never logged (node-api.yaml).
			s.cfg.Logger.Debug("media path test", "line", strings.ReplaceAll(sc.Text(), hostID, "<media client id>"))
			if !seen && codecLine.MatchString(sc.Text()) {
				seen = true
				close(header)
			}
		}
		_, _ = proc.Wait()
	}()

	end := time.NewTimer(min(pathRun, time.Until(start.Add(pathKillAt))))
	defer end.Stop()
	select {
	case <-header:
		end.Reset(min(pathLinger, time.Until(start.Add(pathKillAt))))
		select {
		case <-end.C:
		case <-gone:
		case <-ctx.Done():
		}
	case <-end.C:
	case <-gone:
	case <-ctx.Done():
	}

	if err := proc.Kill(); err != nil {
		s.cfg.Logger.Warn("media path test: kill snapclient", "error", err)
	}
	late := time.NewTimer(time.Until(start.Add(pathAnswerAt)))
	defer late.Stop()
	select {
	case <-gone:
	case <-late.C:
		return false, fmt.Errorf("media path test: %w", ErrStillRunning)
	}
	select {
	case <-header:
		received = true
	default:
	}
	return received, ctx.Err()
}

// installedVersion is the installed client's version, nil when the client is
// missing or does not answer.
func (s *Supervisor) installedVersion(ctx context.Context) *string {
	out, err := s.versionOutput(ctx)
	if err == nil {
		var v string
		if v, err = ParseVersion(out); err == nil {
			return &v
		}
	}
	s.cfg.Logger.Warn("media path test: no media client version", "error", err)
	return nil
}

// dialPort opens and closes a TCP connection to addr. A name that does not
// resolve is unreachable, also when the lookup ran into the limit.
func (s *Supervisor) dialPort(ctx context.Context, addr string) nodeapi.MediaPathTestResultMediaPort {
	ctx, cancel := context.WithTimeout(ctx, pathDialLimit)
	defer cancel()
	conn, err := s.cfg.Dial(ctx, "tcp", addr)
	if err == nil {
		_ = conn.Close()
		return nodeapi.Reachable
	}
	s.cfg.Logger.Info("media path test: media port not reached", "error", err)
	var dns *net.DNSError
	var ne net.Error
	if !errors.As(err, &dns) && errors.As(err, &ne) && ne.Timeout() {
		return nodeapi.Timeout
	}
	return nodeapi.Unreachable
}
