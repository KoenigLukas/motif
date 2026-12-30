package spotify

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
)

// recorder keeps what a watcher hands on.
type recorder struct {
	mu    sync.Mutex
	views []View
}

func (r *recorder) add(v View) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.views = append(r.views, v)
}

func (r *recorder) available() []bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]bool, len(r.views))
	for i, v := range r.views {
		out[i] = v.Available
	}
	return out
}

// Verifies: FR-OPS-002
func TestWatcherTakesAStalledStreamAsLost(t *testing.T) {
	const good = `{"soloist":{"state":"ready"},"receivers":[]}` + "\n"
	for name, tc := range map[string]struct {
		lines     []string // sent at once; then silence
		lostAfter time.Duration
	}{
		"silence after a snapshot":  {[]string{good}, stallTimeout},
		"a bad snapshot":            {[]string{good, `{"soloist":{"state":"?"}}` + "\n"}, time.Nanosecond},
		"a snapshot without an end": {[]string{good, strings.Repeat("x", maxSnapshotBytes+1)}, time.Nanosecond},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, stop := serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					for _, l := range tc.lines {
						_, _ = w.Write([]byte(l))
						_ = http.NewResponseController(w).Flush()
					}
					<-r.Context().Done()
				}))
				defer stop()
				lost := make(chan time.Duration, 1)
				start := time.Now()
				watcher := NewWatcher(client, slog.New(slog.DiscardHandler), func(v View) {
					if !v.Available {
						select {
						case lost <- time.Since(start):
						default:
						}
					}
				})
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() { defer close(done); watcher.Run(ctx) }()
				if got := <-lost; got.Round(time.Second) != tc.lostAfter.Round(time.Second) {
					t.Errorf("lost after %v, want %v", got, tc.lostAfter)
				}
				if v := watcher.Latest(); v.Snapshot.Soloist.State != SoloistReady {
					t.Errorf("the last snapshot is gone: %+v", v)
				}
				cancel()
				<-done
			})
		})
	}
}

// Verifies: FR-OPS-002
func TestWatcherStaysConnectedToAQuietService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := &flaky{Publisher: NewPublisher(Snapshot{Soloist: Soloist{State: SoloistReady}}), failures: 2}
		client, stop := serve(NewHandler(service, slog.New(slog.DiscardHandler)))
		defer stop()
		var got recorder
		watcher := NewWatcher(client, slog.New(slog.DiscardHandler), got.add)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); watcher.Run(ctx) }()

		time.Sleep(10 * time.Minute)
		if views := got.available(); !slices.Equal(views, []bool{true}) {
			t.Errorf("ten quiet minutes gave %v, want one snapshot", views)
		}
		if n := len(service.sets()); n != 0 {
			t.Errorf("%d sets sent before the first SetReceivers", n)
		}

		// A set that fails is tried again; the same set again sends nothing.
		set := []WantedReceiver{{ID: uuid.MustParse(testID), Name: "Kitchen"}}
		for range 2 {
			if err := watcher.SetReceivers(set, nil); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute)
		}
		if sets := service.sets(); len(sets) != 3 || !slices.Equal(sets[2], set) {
			t.Errorf("sent %v, want the set three times", sets)
		}
		if err := watcher.SetReceivers(set, []uuid.UUID{uuid.New()}); err != nil { // another one to keep
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if n := len(service.sets()); n != 4 {
			t.Errorf("%d sets sent, want one more", n)
		}
		if err := watcher.SetReceivers([]WantedReceiver{{Name: "Kitchen"}}, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("a receiver without an ID: %v", err)
		}
		cancel()
		<-done
		if watcher.Latest().Available {
			t.Error("available after the end of Run")
		}
	})
}

// Verifies: FR-AUDIO-004 (a set the service keeps refusing does not hold back a newer one, which may hide a busy target)
func TestNewerReceiversDoNotWaitForTheRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := &flaky{Publisher: NewPublisher(Snapshot{Soloist: Soloist{State: SoloistReady}}), failures: 1000}
		client, stop := serve(NewHandler(service, slog.New(slog.DiscardHandler)))
		defer stop()
		watcher := NewWatcher(client, slog.New(slog.DiscardHandler), nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); watcher.Run(ctx) }()

		if err := watcher.SetReceivers([]WantedReceiver{{ID: uuid.MustParse(testID), Name: "Kitchen"}}, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Minute)
		before := len(service.sets())
		if err := watcher.SetReceivers([]WantedReceiver{}, []uuid.UUID{uuid.MustParse(testID)}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // no time passes
		if sets := service.sets(); len(sets) != before+1 || len(sets[before]) != 0 {
			t.Errorf("%d sets sent at once after %d, want the newer one", len(sets)-before, before)
		}
		cancel()
		<-done
	})
}

// flaky refuses the first sets of receivers.
type flaky struct {
	failing
	*Publisher
	mu       sync.Mutex
	failures int
	got      [][]WantedReceiver
}

func (f *flaky) Snapshot() (Snapshot, <-chan struct{}) { return f.Publisher.Snapshot() }

func (f *flaky) PutReceivers(_ context.Context, set []WantedReceiver, _ []uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, set)
	if len(f.got) <= f.failures {
		return errors.New("not now")
	}
	return nil
}

func (f *flaky) sets() [][]WantedReceiver {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

// Verifies: FR-AUDIO-004
func TestSlowReaderGetsTheNewestSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := func(volume int) Snapshot {
			return Snapshot{Soloist: Soloist{State: SoloistReady},
				Receivers: []Receiver{{ID: uuid.MustParse(testID), Status: StatusPlaying, Volume: &volume}}}
		}
		feed := NewPublisher(at(0))
		client, stop := serve(NewHandler(&flaky{Publisher: feed}, slog.New(slog.DiscardHandler)))
		defer stop()

		// The pipe has no buffer, so an unread line holds its writer.
		slow, err := client.open(t.Context(), http.MethodGet, "/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer slow.Body.Close()
		watcher := NewWatcher(client, slog.New(slog.DiscardHandler), nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); watcher.Run(ctx) }()

		for v := 1; v <= 100; v++ {
			feed.Publish(at(v))
			synctest.Wait()
			if r := watcher.Latest().Snapshot.Receivers; len(r) != 1 || *r[0].Volume != v {
				t.Fatalf("the other reader has %+v, want volume %d", r, v)
			}
		}
		lines, last := 0, -1
		for in := bufio.NewScanner(slow.Body); last != 100 && in.Scan(); lines++ {
			s, err := parseSnapshot(in.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			last = *s.Receivers[0].Volume
		}
		// The transport reads ahead up to 4 KiB, about 25 of the 100 lines.
		if last != 100 || lines > 50 {
			t.Errorf("the slow reader ended at volume %d after %d lines", last, lines)
		}
		cancel()
		<-done
	})
}
