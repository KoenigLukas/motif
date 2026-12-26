package media_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/node-agent/internal/media"
	"github.com/KoenigLukas/motif/node-agent/internal/media/mediatest"
)

var pathTarget = nodeapi.MediaPathTestRequest{Host: "192.168.1.10", Port: 1704, MediaClientId: "fedcba9876543210fedcba9876543210"}

func dialOK(context.Context, string, string) (net.Conn, error) {
	a, b := net.Pipe()
	_ = b.Close()
	return a, nil
}

func dialFails(err error) func(context.Context, string, string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
}

func dialHangs(ctx context.Context, _, _ string) (net.Conn, error) {
	<-ctx.Done()
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: ctx.Err()}
}

// slowVersion answers out after d.
func slowVersion(d time.Duration, out string) media.VersionFunc {
	return func(context.Context, string) (string, error) {
		time.Sleep(d)
		return out, nil
	}
}

const pinnedVersion = "snapclient v0.31.0 (rev 1)\n"

// Verifies: NFR-AUDIO-002, NFR-PLAY-002 (ADR 0120): what the test reports for
// each fault, that the client runs only behind a reachable port and with the
// pinned version, with a file player and no sound card, that it is killed
// before the answer, how long the answer takes, and that the media client ID
// never reaches the log.
func TestPathResults(t *testing.T) {
	v := func(s string) *string { return &s }
	ok := mediatest.FakeVersion(pinnedVersion, nil)
	header := mediatest.FakeScript{Lines: append([]string{"[Info] id " + pathTarget.MediaClientId}, mediatest.StreamHeaderLines...)}
	silent := mediatest.FakeScript{Lines: mediatest.StreamHeaderLines[:1]}
	for _, tc := range []struct {
		name    string
		dial    func(context.Context, string, string) (net.Conn, error)
		version media.VersionFunc
		script  mediatest.FakeScript
		port    nodeapi.MediaPathTestResultMediaPort
		want    *string // mediaClientVersion
		stream  bool
		starts  int
		took    time.Duration
	}{
		{"stream header", dialOK, ok, header, nodeapi.Reachable, v("0.31.0"), true, 1, time.Second},
		{"connected without a header", dialOK, ok, silent, nodeapi.Reachable, v("0.31.0"), false, 1, 2500 * time.Millisecond},
		{"slow version check shortens the run", dialOK, slowVersion(2*time.Second, pinnedVersion), silent, nodeapi.Reachable, v("0.31.0"), false, 1, 4400 * time.Millisecond},
		{"client exits by itself", dialOK, ok, mediatest.FakeScript{Exits: true, ExitCode: 1}, nodeapi.Reachable, v("0.31.0"), false, 1, 0},
		{"client does not start", dialOK, ok, mediatest.FakeScript{StartErr: errors.New("exec format error")}, nodeapi.Reachable, v("0.31.0"), false, 1, 0},
		{"refused", dialFails(syscall.ECONNREFUSED), ok, header, nodeapi.Unreachable, v("0.31.0"), false, 0, 0},
		{"no route", dialFails(syscall.EHOSTUNREACH), ok, header, nodeapi.Unreachable, v("0.31.0"), false, 0, 0},
		{"unknown name", dialFails(&net.DNSError{Err: "no such host", IsNotFound: true}), ok, header, nodeapi.Unreachable, v("0.31.0"), false, 0, 0},
		{"name server gives no answer", dialFails(&net.DNSError{Err: "i/o timeout", IsTimeout: true}), ok, header, nodeapi.Unreachable, v("0.31.0"), false, 0, 0},
		{"no answer, checks in parallel", dialHangs, slowVersion(time.Second, pinnedVersion), header, nodeapi.Timeout, v("0.31.0"), false, 0, 1500 * time.Millisecond},
		{"other version", dialOK, mediatest.FakeVersion("snapclient v0.30.0\n", nil), header, nodeapi.Reachable, v("0.30.0"), false, 0, 0},
		{"client missing", dialOK, mediatest.FakeVersion("", errors.New("not found")), header, nodeapi.Reachable, nil, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := mediatest.NewFakeStarter(tc.script)
				var log bytes.Buffer
				s := media.New(media.Config{
					Asound: asound(), Starter: f.Start, Version: tc.version, Dial: tc.dial,
					Logger: slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})),
				})
				start := time.Now()
				res, err := s.TestPath(t.Context(), pathTarget)
				if err != nil {
					t.Fatal(err)
				}
				if d := time.Since(start); d != tc.took {
					t.Errorf("took %v, want %v", d, tc.took)
				}
				want := nodeapi.MediaPathTestResult{MediaPort: tc.port, MediaClientVersion: tc.want, StreamReceived: tc.stream}
				if !reflect.DeepEqual(res, want) {
					t.Errorf("result %+v, want %+v", res, want)
				}
				if n := len(f.Starts()); n != tc.starts {
					t.Fatalf("%d client starts, want %d", n, tc.starts)
				}
				if tc.starts == 1 {
					args := []string{
						"--hostID", pathTarget.MediaClientId, "-h", "192.168.1.10", "-p", "1704",
						"--player", "file:filename=/dev/null", "--logsink", "stderr", "--logfilter", "*:info",
					}
					if got := f.Starts()[0]; !reflect.DeepEqual(got, args) {
						t.Errorf("arguments %q, want %q", got, args)
					}
					if tc.script.StartErr == nil && f.Killed() != 1 {
						t.Error("the client was not killed")
					}
				}
				if strings.Contains(log.String(), pathTarget.MediaClientId) {
					t.Errorf("the media client ID is in the log:\n%s", log.String())
				}
			})
		})
	}
}

// Verifies: NFR-PLAY-002, NFR-AUDIO-002: a caller that goes away ends the
// client at once and frees the node for the next test.
func TestPathCallerGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := mediatest.NewFakeStarter()
		s := media.New(media.Config{Asound: asound(), Starter: f.Start, Version: mediatest.FakeVersion(pinnedVersion, nil), Dial: dialOK})
		ctx, cancel := context.WithTimeout(t.Context(), 700*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, err := s.TestPath(ctx, pathTarget); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error %v, want the caller's", err)
		}
		if d := time.Since(start); d != 700*time.Millisecond || f.Killed() != 1 {
			t.Errorf("returned after %v with %d clients killed", d, f.Killed())
		}
		if _, err := s.TestPath(t.Context(), pathTarget); err != nil {
			t.Errorf("next test: %v", err)
		}
	})
}

// Verifies: NFR-PLAY-002, NFR-AUDIO-002: a client that survives SIGKILL is an
// error within the node-call limit, never a result, and no second test starts
// until it is gone.
func TestPathClientStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := mediatest.NewFakeStarter(mediatest.FakeScript{Stuck: true}, mediatest.FakeScript{})
		s := media.New(media.Config{Asound: asound(), Starter: f.Start, Version: mediatest.FakeVersion(pinnedVersion, nil), Dial: dialOK})
		start := time.Now()
		if _, err := s.TestPath(t.Context(), pathTarget); !errors.Is(err, media.ErrStillRunning) {
			t.Errorf("error %v, want ErrStillRunning", err)
		}
		if d := time.Since(start); d != 4600*time.Millisecond {
			t.Errorf("answered after %v, want 4.6 s", d)
		}
		if _, err := s.TestPath(t.Context(), pathTarget); !errors.Is(err, media.ErrPathTestRunning) {
			t.Errorf("error %v, want ErrPathTestRunning", err)
		}
		f.Unstick()
		synctest.Wait()
		if _, err := s.TestPath(t.Context(), pathTarget); err != nil {
			t.Errorf("after the client ended: %v", err)
		}
	})
}
