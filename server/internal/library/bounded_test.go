package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/KoenigLukas/motif/server/internal/supervise"
)

// Verifies: FR-AUDIO-021, NFR-SEC-001 (a parser that panics on a malformed
// file ends neither the server nor the library: the error is not
// ErrUnavailable, and the slot is free again, also when the caller had given
// up)
func TestBoundedPanic(t *testing.T) {
	log := slog.New(slog.DiscardHandler) // the stacks
	for _, tc := range []struct {
		name    string
		givesUp bool
		err     error
	}{
		{name: "caller waits", err: supervise.ErrPanicked},
		{name: "caller gave up", givesUp: true, err: ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				key := t.Name()
				g, err := enter(key) // keeps the gate to look at
				if err != nil {
					t.Fatal(err)
				}
				defer leave(key, g)
				for range MaxCallsPerRoot + 1 {
					release := make(chan struct{})
					if !tc.givesUp {
						close(release)
					}
					_, err := bounded(context.Background(), log, key, time.Second, func() (int, error) {
						<-release
						panic("malformed")
					}, func(int) { t.Error("cleanup of a call without a result") })
					if !errors.Is(err, tc.err) || errors.Is(err, ErrUnavailable) != tc.givesUp {
						t.Fatalf("err = %v, want %v", err, tc.err)
					}
					if tc.givesUp {
						close(release)
					}
					synctest.Wait()
					if len(g.slots) != 0 || g.stuck != 0 || g.users != 1 {
						t.Fatalf("gate after the panic: %d slots, %d stuck, %d users", len(g.slots), g.stuck, g.users-1)
					}
				}
			})
		})
	}
}

// Verifies: FR-AUDIO-015 (a share that hangs in the middle of large folders
// holds no more goroutines than the calls and their shared extra readers,
// however many calls ask for several each, and gives all of them back)
func TestHungShareHoldsNoMoreThanItsReaders(t *testing.T) {
	names := make([]string, 2*fileReaders*looksPerReader)
	for i := range names {
		names[i] = fmt.Sprintf("%05d.flac", i)
	}
	synctest.Test(t, func(t *testing.T) {
		r := &Root{path: t.Name(), log: slog.New(slog.DiscardHandler)}
		g, err := enter(r.path) // keeps the gate to look at
		if err != nil {
			t.Fatal(err)
		}
		defer leave(r.path, g)
		var waiting atomic.Int32
		release := make(chan struct{})
		lstat := func(string) (fs.FileInfo, error) {
			waiting.Add(1)
			defer waiting.Add(-1)
			<-release
			return nil, fs.ErrNotExist
		}
		for range MaxCallsPerRoot {
			go func() {
				_, err := bounded(t.Context(), r.log, r.path, time.Second, func() ([]fs.FileInfo, error) {
					return r.look(names, lstat)
				}, nil)
				if !errors.Is(err, ErrUnavailable) {
					t.Errorf("err = %v, want ErrUnavailable", err)
				}
			}()
		}
		synctest.Wait()
		if n := waiting.Load(); n != MaxCallsPerRoot+ExtraReaders {
			t.Errorf("%d goroutines at the share, want %d", n, MaxCallsPerRoot+ExtraReaders)
		}
		time.Sleep(2 * time.Second)
		if _, err := bounded(t.Context(), r.log, r.path, time.Second, func() (int, error) { return 0, nil }, nil); !errors.Is(err, ErrHung) {
			t.Errorf("a further call: %v, want ErrHung", err)
		}
		close(release)
		synctest.Wait()
		if g.extra != 0 || g.stuck != 0 || len(g.slots) != 0 {
			t.Errorf("gate afterwards: %d extra, %d stuck, %d slots", g.extra, g.stuck, len(g.slots))
		}
	})
}
