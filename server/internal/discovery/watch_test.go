package discovery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// step is what one poll of the watcher meets.
type step struct {
	notReady error
	link     string // "<interface> <address>"; empty is no default route
	died     bool   // the responder ended by itself before this poll
	refused  error  // the announcement cannot start
}

// script plays steps to a Watcher; it is its clock, network and server.
type script struct {
	steps  []step
	at     int
	stop   context.CancelFunc
	events []string
	dead   bool
}

func (s *script) Now() time.Time { return time.Time{} }

// Sleep moves on to the next step, and stops the watcher after the last one.
func (s *script) Sleep(ctx context.Context, _ time.Duration) error {
	s.at++
	if s.at == len(s.steps) {
		s.stop()
		return ctx.Err()
	}
	s.dead = s.dead || s.steps[s.at].died
	return nil
}

func (s *script) link() (Link, error) {
	name, addr, ok := strings.Cut(s.steps[s.at].link, " ")
	if !ok {
		return Link{}, ErrNoDefaultRoute
	}
	return Link{Interface: name, Addr: netip.MustParseAddr(addr)}, nil
}

func (s *script) begin(_ context.Context, o Options) (announcement, error) {
	if err := s.steps[s.at].refused; err != nil {
		return nil, err
	}
	s.dead = false
	s.event("announce %s.local %s %s", o.Host, o.Link.Interface, o.Link.Addr)
	return s, nil
}

func (s *script) alive() bool { return !s.dead }
func (s *script) Stop()       { s.event("withdraw") }

func (s *script) event(format string, args ...any) {
	s.events = append(s.events, fmt.Sprintf("%d ", s.at)+fmt.Sprintf(format, args...))
}

// The number before each event is the poll in which it happened; the number
// of steps is that of the stop.
//
// Verifies: FR-DISC-006 (announced while the server is ready)
func TestWatcher(t *testing.T) {
	const lan = "eth0 192.168.1.20"
	const announced = "announce motif.local eth0 192.168.1.20"
	up := step{link: lan}
	down := step{link: lan, notReady: errors.New("connection refused")}
	offline := step{}
	for name, tc := range map[string]struct {
		steps    []step
		want     []string
		warnings int
	}{
		"ready, then stopped":         {[]step{up, up}, []string{"0 " + announced, "2 withdraw"}, 0},
		"never ready":                 {[]step{down, down, down, down}, nil, 1},
		"ready later":                 {[]step{down, down, up}, []string{"2 " + announced, "3 withdraw"}, 1},
		"short outages":               {[]step{up, down, down, up, down, down, up}, []string{"0 " + announced, "7 withdraw"}, 0},
		"long outage and recovery":    {[]step{up, down, down, down, down, up}, []string{"0 " + announced, "3 withdraw", "5 " + announced, "6 withdraw"}, 1},
		"another address":             {[]step{up, {link: "eth0 192.168.1.99"}}, []string{"0 " + announced, "1 withdraw", "1 announce motif.local eth0 192.168.1.99", "2 withdraw"}, 0},
		"another interface":           {[]step{up, {link: "wlan0 192.168.1.20"}}, []string{"0 " + announced, "1 withdraw", "1 announce motif.local wlan0 192.168.1.20", "2 withdraw"}, 0},
		"moved while not ready":       {[]step{up, {link: "eth0 192.168.1.99", notReady: down.notReady}, up}, []string{"0 " + announced, "1 withdraw", "2 " + announced, "3 withdraw"}, 1},
		"no default route at first":   {[]step{offline, offline, up}, []string{"2 " + announced, "3 withdraw"}, 1},
		"the default route goes away": {[]step{up, offline, offline, up}, []string{"0 " + announced, "1 withdraw", "3 " + announced, "4 withdraw"}, 1},
		"no multicast at first":       {[]step{{link: lan, refused: errors.New("no socket")}, {link: lan, refused: errors.New("no socket")}, up}, []string{"2 " + announced, "3 withdraw"}, 1},
		"a changed cause is logged":   {[]step{down, {link: lan, notReady: errors.New("another certificate")}}, nil, 2},
		"the responder ends by itself": {
			slices.Concat([]step{up, {link: lan, died: true}}, slices.Repeat([]step{up}, restartPolls)),
			[]string{"0 " + announced, "1 withdraw", fmt.Sprintf("%d %s", restartPolls+1, announced), fmt.Sprintf("%d withdraw", restartPolls+2)}, 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := &script{steps: tc.steps, stop: cancel}
			var logs bytes.Buffer
			w := Watcher{
				Ready: func(context.Context) error {
					if err := s.steps[s.at].notReady; err != nil {
						// Outer texts change with every poll, as local ports do.
						return fmt.Errorf("dial from port %d: %w", 40000+s.at, err)
					}
					return nil
				},
				Link: s.link, Clock: s, begin: s.begin,
				Options: Options{Port: 9443, Logger: slog.New(slog.NewTextHandler(&logs, nil))},
			}
			w.Run(ctx)
			if !slices.Equal(s.events, tc.want) {
				t.Errorf("events = %q\nwant     %q", s.events, tc.want)
			}
			if got := strings.Count(logs.String(), "level=WARN"); got != tc.warnings {
				t.Errorf("%d warnings, want %d:\n%s", got, tc.warnings, &logs)
			}
		})
	}
}

// Verifies: FR-DISC-006 (a stop during a poll says nothing about the server)
func TestWatcherStopsDuringPoll(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := &script{steps: []step{{link: "eth0 192.168.1.20"}}, stop: cancel}
	w := Watcher{
		Ready: func(ctx context.Context) error { cancel(); return ctx.Err() },
		Link:  s.link, Clock: s, begin: s.begin,
	}
	w.Run(ctx)
	if len(s.events) != 0 {
		t.Errorf("events = %q, want none", s.events)
	}
}

// Every withdrawal leaks in dnssd, so the watcher leaves the process to its restart policy.
//
// Verifies: FR-DISC-006 (after 20 withdrawals the watcher returns by itself, with nothing announced)
func TestWatcherEndsForAFreshProcess(t *testing.T) {
	up := step{link: "eth0 192.168.1.20"}
	died := up
	died.died = true
	for name, cycle := range map[string][]step{
		"the network comes and goes": {up, {}},
		"the responder keeps ending": slices.Concat([]step{up, died}, slices.Repeat([]step{up}, restartPolls-1)),
		"the address keeps changing": {up, {link: "eth0 192.168.1.99"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := &script{steps: slices.Repeat(cycle, 2*maxWithdrawals), stop: cancel}
			var logs bytes.Buffer
			w := Watcher{
				Ready: func(context.Context) error { return nil },
				Link:  s.link, Clock: s, begin: s.begin,
				Options: Options{Port: 9443, Logger: slog.New(slog.NewTextHandler(&logs, nil))},
			}
			w.Run(ctx)
			var withdrawn int
			for _, e := range s.events {
				if strings.HasSuffix(e, " withdraw") {
					withdrawn++
				}
			}
			if ctx.Err() != nil || withdrawn != 20 || len(s.events) != 40 {
				t.Errorf("stopped from outside: %v; %d withdrawals in %q", ctx.Err(), withdrawn, s.events)
			}
			if !strings.Contains(logs.String(), "ending for a fresh start") {
				t.Errorf("no log line about the end:\n%s", &logs)
			}
		})
	}
}
