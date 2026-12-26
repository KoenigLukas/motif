package systemd

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/KoenigLukas/motif/node-agent/internal/systemd/systemdtest"
)

const childEnv = "MOTIF_TEST_SYSTEMD_CHILD"

// takeChild is the process that systemd would start: it takes the
// descriptors and prints what it got and what a child of its own inherits.
func takeChild() {
	f := Take(os.Environ()).File("rfkill")
	if f != nil {
		if err := f.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			fmt.Println("blocking:", err)
		}
		b, err := io.ReadAll(f)
		fmt.Printf("read %q %v\n", b, err)
	}
	out, err := exec.Command("sh", "-c", `for n in 3 4; do [ -e /proc/self/fd/$n ] && echo "inherited $n"; done; env | grep -E '^(LISTEN|NOTIFY|WATCHDOG)_'; true`).CombinedOutput()
	fmt.Printf("%s%v\n", out, err)
}

// Verifies: FR-AUDIO-002, NFR-OPS-001 (ADR 0121: the descriptor systemd
// passes is found by its name and is non-blocking; neither it nor the
// systemd variables reach a child process; descriptors meant for another
// process are not taken)
func TestTakeDescriptor(t *testing.T) {
	if os.Getenv(childEnv) != "" {
		takeChild()
		return
	}
	for _, tc := range []struct{ name, pid, want string }{
		{"own process", "$$", "read \"R\" <nil>\n<nil>\n"},
		{"another process", "1", "inherited 3\ninherited 4\n<nil>\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			null, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = null.Close() }()
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			_, _ = w.WriteString("R")
			_ = w.Close()
			cmd := exec.Command("sh", "-c", `export LISTEN_PID=`+tc.pid+`; exec "$0" -test.run='^TestTakeDescriptor$'`, os.Args[0]) // #nosec G702 -- the test binary itself
			cmd.ExtraFiles = []*os.File{null, r}
			cmd.Env = append(os.Environ(), childEnv+"=1", "LISTEN_FDS=2", "LISTEN_FDNAMES=other:rfkill",
				"NOTIFY_SOCKET=/nowhere", "WATCHDOG_USEC=15000000", "WATCHDOG_PID=1")
			out, err := cmd.CombinedOutput()
			got, _, _ := strings.Cut(string(out), "PASS")
			if err != nil || got != tc.want {
				t.Fatalf("%v, got\n%swant\n%s", err, out, tc.want)
			}
		})
	}
}

// Verifies: NFR-AUDIO-006, NFR-OPS-001 (ADR 0069 point 8: the watchdog is
// pinged only when the unit has one for this process and the agent is alive)
func TestWatchPings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   []string
		alive bool
		want  bool
	}{
		{"alive", []string{"WATCHDOG_USEC=15000", fmt.Sprintf("WATCHDOG_PID=%d", os.Getpid())}, true, true},
		{"not alive", []string{"WATCHDOG_USEC=15000"}, false, false},
		{"watchdog of another process", []string{"WATCHDOG_USEC=15000", "WATCHDOG_PID=1"}, true, false},
		{"no watchdog", nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock := systemdtest.Listen(t)
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			Take(append(tc.env, sock.Env)).Watch(ctx, slog.New(slog.DiscardHandler), nil, func() time.Duration {
				if tc.alive {
					return time.Hour
				}
				return 0
			})
			if n := sock.Count("WATCHDOG=1"); (n >= 2) != tc.want || (!tc.want && n > 0) {
				t.Fatalf("%d pings, want pings %v", n, tc.want)
			}
		})
	}
}

// Verifies: NFR-AUDIO-006 (ADR 0121: whenever the agent freezes, the period of
// its last ping ends at most MinWatchdog after the authority it last renewed;
// a healthy agent pings three times per period)
func TestFrozenAgentDiesWithItsAuthority(t *testing.T) {
	const begin, lastRenewal, watchdog = 7 * time.Second, 25 * time.Second, 15 * time.Second
	for _, tc := range []struct{ validFor, every time.Duration }{
		{30 * time.Second, 5 * time.Second},
		{31 * time.Second, 5 * time.Second}, // the most the session uses (maxEnforced)
		{4 * time.Second, time.Second},
	} {
		t.Run(tc.validFor.String(), func(t *testing.T) {
			type ping struct{ at, renewed time.Duration } // renewed: 0 without a session
			var pings []ping
			sock := systemdtest.Listen(t) // its goroutine stays outside the bubble
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				wake := make(chan struct{}, 1)
				time.AfterFunc(begin, func() { wake <- struct{}{} }) // the first grant
				Take([]string{sock.Env, "WATCHDOG_USEC=15000000"}).Watch(ctx, slog.New(slog.DiscardHandler), wake, func() time.Duration {
					now := time.Since(start)
					if now < begin {
						pings = append(pings, ping{at: now})
						return time.Hour
					}
					// Renewals stop at lastRenewal, and nothing ends the audio.
					renewed := min(begin+(now-begin).Truncate(tc.every), lastRenewal)
					left := renewed + tc.validFor - now
					if left > 0 {
						pings = append(pings, ping{now, renewed})
					}
					return left
				})
			})
			msgs := sock.Messages()
			for end := time.Now().Add(5 * time.Second); len(msgs) < len(pings) && time.Now().Before(end); msgs = sock.Messages() {
				time.Sleep(time.Millisecond)
			}
			if len(msgs) != len(pings) {
				t.Fatalf("%d messages for %d pings", len(msgs), len(pings))
			}
			var worst time.Duration
			granted := false
			for i, p := range pings {
				var us int64
				if _, err := fmt.Sscanf(msgs[i], "WATCHDOG=1\nWATCHDOG_USEC=%d", &us); err != nil {
					t.Fatalf("message %q: %v", msgs[i], err)
				}
				period := time.Duration(us) * time.Microsecond
				if i+1 < len(pings) && pings[i+1].at-p.at > period/3+time.Microsecond { // the message is rounded
					t.Errorf("%v after the ping at %v with a period of %v", pings[i+1].at-p.at, p.at, period)
				}
				if p.renewed == 0 {
					if period != watchdog {
						t.Errorf("a period of %v without a session", period)
					}
					continue
				}
				granted = granted || p.at == begin
				worst = max(worst, p.at+period-p.renewed)
			}
			t.Logf("killed at most %v after the last renewal, valid for %v", worst, tc.validFor)
			if !granted {
				t.Error("no ping at the first grant")
			}
			if worst < tc.validFor-watchdog || worst > tc.validFor+MinWatchdog || worst+sendTimeout >= 35*time.Second {
				t.Errorf("killed %v after the last renewal, valid for %v", worst, tc.validFor)
			}
		})
	}
}
