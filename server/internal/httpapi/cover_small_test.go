package httpapi

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/google/uuid"
)

// smallCoverProbe is a cache whose shrinking halves the picture, and "keep"
// is served as stored.
type smallCoverProbe struct {
	*smallCovers
	t     *testing.T
	reads atomic.Int32
}

func newSmallCoverProbe(t *testing.T, limit int) *smallCoverProbe {
	return &smallCoverProbe{t: t, smallCovers: newSmallCovers(limit, 1, func(b []byte) ([]byte, bool) {
		return b[:len(b)/2], string(b) != "keep"
	})}
}

func (p *smallCoverProbe) ask(key smallCoverKey, stored string) string {
	p.t.Helper()
	data, err := p.get(p.t.Context(), key, func() ([]byte, error) {
		p.reads.Add(1)
		return []byte(stored), nil
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return string(data)
}

// Verifies: FR-AUDIO-021 (the cache of small covers stays within its bytes,
// drops the least recently used first and remembers "serve the stored
// picture"; the same item in two libraries has two entries)
func TestSmallCoversKeepWithinLimit(t *testing.T) {
	const size = 1000
	pic := func(c byte) string { return string(append(make([]byte, 2*size-1), c)) }
	p := newSmallCoverProbe(t, 2*(size+smallCoverCharge)+smallCoverCharge)
	lib := uuid.New()
	a, b, c, keep := smallCoverKey{lib, "a"}, smallCoverKey{lib, "b"}, smallCoverKey{lib, "c"}, smallCoverKey{lib, "keep"}

	wantReads := func(step string, want int32) {
		t.Helper()
		if got := p.reads.Load(); got != want {
			t.Errorf("%s: %d reads, want %d", step, got, want)
		}
		if p.used > p.limit || len(p.entries) != p.order.Len() {
			t.Errorf("%s: %d of %d bytes, %d entries, %d in order", step, p.used, p.limit, len(p.entries), p.order.Len())
		}
	}
	p.ask(a, pic(1))
	p.ask(b, pic(2))
	for range 2 {
		if got := p.ask(keep, "keep"); got != "" {
			t.Errorf("keep = %q, want the stored picture", got)
		}
	}
	p.ask(a, pic(1))
	wantReads("all three fit", 3)
	p.ask(c, pic(3)) // b is the least recently used
	p.ask(a, pic(1))
	p.ask(keep, "keep")
	wantReads("b made room", 4)
	p.ask(b, pic(2))
	wantReads("b is made anew", 5)

	other := smallCoverKey{uuid.New(), "b"}
	if got := p.ask(other, "otherother"); got != "other" {
		t.Errorf("the same ETag in another library = %q", got)
	}
}

// Verifies: FR-AUDIO-021 (parallel requests scale a picture once; a request
// that ends while it waits, a failed read and a panic remember nothing and
// free the slot)
func TestSmallCoversOneAtATime(t *testing.T) { synctest.Test(t, smallCoversOneAtATime) }

func smallCoversOneAtATime(t *testing.T) {
	p := newSmallCoverProbe(t, smallCoverCacheBytes)
	key := smallCoverKey{uuid.New(), "a"}

	p.slots <- struct{}{} // another picture is being scaled
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() {
		_, err := p.get(ctx, key, func() ([]byte, error) { return nil, errors.New("read without the slot") })
		ended <- err
	}()
	synctest.Wait()
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled waiter = %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got := p.ask(key, "smallstore"); got != "small" {
				t.Errorf("parallel request = %q", got)
			}
		})
	}
	synctest.Wait() // one waits for the slot, the others for it
	if len(p.entries) != 0 {
		t.Error("the cancelled waiter left an entry")
	}
	<-p.slots
	wg.Wait()
	if got := p.reads.Load(); got != 1 {
		t.Errorf("%d reads for one picture", got)
	}

	failing := smallCoverKey{key.library, "b"}
	gone := errors.New("share gone")
	if _, err := p.get(t.Context(), failing, func() ([]byte, error) { return nil, gone }); !errors.Is(err, gone) {
		t.Errorf("failed read = %v", err)
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = p.get(t.Context(), failing, func() ([]byte, error) { panic("decoder") })
	}()
	if got := p.ask(failing, "backagain!"); got != "backa" {
		t.Errorf("after a failure and a panic = %q", got)
	}
}

// Verifies: FR-AUDIO-021, ADR 0169 (as many pictures as there are slots are
// made at once, and no more)
func TestSmallCoversSeveralAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newSmallCovers(smallCoverCacheBytes, 2, func(b []byte) ([]byte, bool) { return b, true })
		var reading atomic.Int32
		release := make(chan struct{})
		var wg sync.WaitGroup
		for _, etag := range []string{"a", "b", "c", "d", "e"} {
			wg.Go(func() {
				got, err := c.get(t.Context(), smallCoverKey{etag: etag}, func() ([]byte, error) {
					reading.Add(1)
					defer reading.Add(-1)
					<-release
					return []byte(etag), nil
				})
				if err != nil || string(got) != etag {
					t.Errorf("%s = %q, %v", etag, got, err)
				}
			})
		}
		for left := 5; left > 0; left-- {
			synctest.Wait()
			if got := reading.Load(); got != min(int32(left), 2) {
				t.Errorf("%d pictures at once with %d left", got, left)
			}
			release <- struct{}{}
		}
		wg.Wait()
		if len(c.making) != 0 || len(c.slots) != 0 {
			t.Errorf("%d pictures and %d slots are still held", len(c.making), len(c.slots))
		}
	})
}
