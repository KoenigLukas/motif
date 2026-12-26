// Package systemd is the agent's side of its service unit (ADR 0121): the
// descriptors systemd passes (OpenFile=, sd_listen_fds) and the messages to
// it (Type=notify and WatchdogSec=, sd_notify). Outside systemd, or without
// these settings, everything in it does nothing.
package systemd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// firstFD is the number of the first passed descriptor
// (SD_LISTEN_FDS_START).
const firstFD = 3

// sendTimeout bounds one message, in case systemd does not read its socket.
const sendTimeout = time.Second

// MinWatchdog is the shortest period Watch sets: a healthy agent that ends its
// audio at the last moment must still get its next ping out.
const MinWatchdog = 2 * time.Second

// The variables of the protocol. They are meant for the agent alone.
const (
	envListenPID     = "LISTEN_PID"
	envListenFDs     = "LISTEN_FDS"
	envListenFDNames = "LISTEN_FDNAMES"
	envNotifySocket  = "NOTIFY_SOCKET"
	envWatchdogUSec  = "WATCHDOG_USEC"
	envWatchdogPID   = "WATCHDOG_PID"
)

// Service is what systemd gave this process. A nil or zero Service has no
// descriptors and sends nothing.
type Service struct {
	files    map[string]*os.File
	socket   string
	watchdog time.Duration
}

// Take reads the systemd variables from environ (os.Environ format), takes
// over the passed descriptors, and unsets the variables in the process, so
// no child process mistakes them for its own. Each descriptor becomes
// close-on-exec and non-blocking. Call it once, before any child is started.
func Take(environ []string) *Service {
	env := map[string]string{}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	for _, k := range []string{
		envListenPID, envListenFDs, envListenFDNames, "LISTEN_PIDFDID",
		envNotifySocket, envWatchdogUSec, envWatchdogPID,
	} {
		_ = os.Unsetenv(k)
	}
	self := strconv.Itoa(os.Getpid())
	s := &Service{files: map[string]*os.File{}, socket: env[envNotifySocket]}
	if env[envListenPID] == self {
		n, _ := strconv.Atoi(env[envListenFDs]) // 0 when malformed
		names := strings.Split(env[envListenFDNames], ":")
		for i := range n {
			if err := prepareFD(firstFD + i); err != nil {
				continue // not an open descriptor
			}
			if i < len(names) && names[i] != "" && s.files[names[i]] == nil {
				s.files[names[i]] = os.NewFile(uintptr(firstFD+i), names[i]) //nolint:gosec // not negative
			}
		}
	}
	if pid := env[envWatchdogPID]; pid == "" || pid == self {
		if us, err := strconv.ParseInt(env[envWatchdogUSec], 10, 64); err == nil && us > 0 {
			s.watchdog = time.Duration(us) * time.Microsecond
		}
	}
	return s
}

// File is the passed descriptor called name (the second field of OpenFile=),
// nil when systemd passed none. The Service keeps it open.
func (s *Service) File(name string) *os.File {
	if s == nil {
		return nil
	}
	return s.files[name]
}

// Ready tells systemd that the service has started.
func (s *Service) Ready() error { return s.notify("READY=1") }

// Stopping tells systemd that the service is shutting down.
func (s *Service) Stopping() error { return s.notify("STOPPING=1") }

// Watch pings the watchdog until ctx ends. Each ping also sets the period to
// what left returns, so a process that freezes afterwards is killed when its
// playback authority ends: at least MinWatchdog and at most the unit's
// WatchdogSec=. The next ping follows after a third of it, or when wake
// delivers. No ping goes out while left blocks or is not positive, and systemd
// kills the service at the end of the last period. Watch returns at once when
// the unit has no watchdog.
func (s *Service) Watch(ctx context.Context, log *slog.Logger, wake <-chan struct{}, left func() time.Duration) {
	if s == nil || s.socket == "" || s.watchdog <= 0 {
		return
	}
	for {
		l := left()
		period := min(max(l, MinWatchdog), s.watchdog)
		if l <= 0 {
			log.Error("watchdog ping withheld: playback authority is not being enforced")
		} else if err := s.notify(fmt.Sprintf("WATCHDOG=1\n%s=%d", envWatchdogUSec, period.Microseconds())); err != nil {
			log.Warn("watchdog ping failed", "err", err)
		}
		t := time.NewTimer(max(period/3, 1))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-wake:
			t.Stop()
		}
	}
}

// notify sends one message (sd_notify). A socket name that starts with "@"
// is abstract, which package net understands.
func (s *Service) notify(msg string) error {
	if s == nil || s.socket == "" {
		return nil
	}
	c, err := net.Dial("unixgram", s.socket)
	if err != nil {
		return fmt.Errorf("systemd: notify %s: %w", msg, err)
	}
	err = c.SetWriteDeadline(time.Now().Add(sendTimeout))
	if err == nil {
		_, err = c.Write([]byte(msg))
	}
	if err = errors.Join(err, c.Close()); err != nil {
		return fmt.Errorf("systemd: notify %s: %w", msg, err)
	}
	return nil
}
