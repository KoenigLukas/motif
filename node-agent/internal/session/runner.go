package session

import (
	"context"
	"time"
)

// MediaParams is what the media client needs to receive one session's audio
// (node-api.yaml SessionTransport, ADR 0069). The values come only from the
// authenticated prepare request, already validated against the contract.
// MediaClientID is a capability on the LAN (D-183): never log it.
type MediaParams struct {
	Host          string // media server address: DNS name, IPv4 or IPv6 without brackets
	Port          int    // media server stream port
	MediaClientID string // 32 lower-case hex digits; the media client's host ID
	OutputID      string // the node's OutputId; the runner maps it to the ALSA device
}

// Runner starts the media client (snapclient, ADR 0076 point 2). The manager
// calls Start only while the node holds playback authority, and Kill as soon
// as it does not.
type Runner interface {
	// Start runs the media client for p and returns once it is started; it
	// does not wait for audio. ctx bounds the start only, not the client's
	// life: the client runs until Kill, and for authority at the longest,
	// which Extend renews. An error is an output fault.
	Start(ctx context.Context, p MediaParams, authority time.Duration) (Handle, error)
}

// Handle is one running media client.
type Handle interface {
	// Kill ends the client (SIGKILL, ADR 0076 point 2) and returns once it
	// has exited. It is idempotent: a client that already exited returns
	// nil. An error means the client may still run (cleanup failed).
	Kill() error
	// Extend lets the client run for authority from now. When that is over
	// the client is killed without the Manager, whose lock or loop may be
	// stuck (ADR 0121).
	Extend(authority time.Duration)
	// Faults delivers a fault the runner detects while the client still
	// runs, for example the selected card leaving /proc/asound. It may be
	// nil when the runner detects none.
	Faults() <-chan error
	// Exited is closed once the client has exited, by itself or by Kill.
	Exited() <-chan struct{}
}

// Clock is the node's monotonic clock. The real one is time.Now, whose
// readings carry the monotonic clock, so a wall-clock change moves no
// deadline (NFR-AUDIO-006). Timers are set to an instant, not a duration,
// so a timer set late still fires at the intended reading.
type Clock interface {
	Now() time.Time
	TimerAt(t time.Time) Timer
}

// Timer is a one-shot timer of a Clock; it fires once the clock reads its
// instant or later.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) TimerAt(t time.Time) Timer { return realTimer{time.NewTimer(time.Until(t))} }

type realTimer struct{ t *time.Timer }

func (t realTimer) C() <-chan time.Time { return t.t.C }
func (t realTimer) Stop() bool          { return t.t.Stop() }

// withClockDeadline is context.WithDeadline on clk.
func withClockDeadline(parent context.Context, clk Clock, at time.Time) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	t := clk.TimerAt(at)
	go func() {
		select {
		case <-t.C():
			cancel()
		case <-ctx.Done():
			t.Stop()
		}
	}()
	return ctx, cancel
}
