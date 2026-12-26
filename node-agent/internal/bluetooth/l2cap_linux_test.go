package bluetooth

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// socketPair is a channel on one end of a sequenced-packet socket pair, and
// the other end.
func socketPair(t *testing.T) (*fileChannel, *os.File) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := newFileChannel(os.NewFile(uintptr(fds[0]), "a")) //nolint:gosec // a new socket
	peer := os.NewFile(uintptr(fds[1]), "b")              //nolint:gosec // a new socket
	t.Cleanup(func() { _ = c.Close(); _ = peer.Close() })
	return c, peer
}

// Verifies: FR-AUDIO-023 (a read that waits for a silent phone ends by Close
// and by the phone's close, one packet at a time).
func TestCoverSocketEndsWaitingRead(t *testing.T) {
	for _, s := range []struct {
		name string
		end  func(c *fileChannel, peer *os.File)
		want error
	}{
		{"close", func(c *fileChannel, _ *os.File) { _ = c.Close() }, os.ErrClosed},
		{"the phone closes", func(_ *fileChannel, peer *os.File) { _ = peer.Close() }, io.EOF},
		{"a packet", func(_ *fileChannel, peer *os.File) { _, _ = peer.Write([]byte("abc")) }, nil},
	} {
		t.Run(s.name, func(t *testing.T) {
			c, peer := socketPair(t)
			res := make(chan error, 1)
			go func() {
				b, err := c.Recv()
				if err == nil && string(b) != "abc" {
					err = errors.New("another packet")
				}
				res <- err
			}()
			time.Sleep(20 * time.Millisecond)
			s.end(c, peer)
			answered(t, res, s.want)
		})
	}
}

// Verifies: FR-AUDIO-023 (the connect of a cover socket is waited for and
// reports its failure; tried with TCP, which connects the same way).
func TestCoverSocketConnect(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	port := l.Addr().(*net.TCPAddr).Port
	connect := func(ctx context.Context, port int) error {
		fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		f, err := connectFile(ctx, fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}})
		if err == nil {
			_ = f.Close()
		}
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := connect(ctx, port); err != nil {
		t.Fatalf("connect: %v", err)
	}
	_ = l.Close()
	if err := connect(ctx, port); !errors.Is(err, unix.ECONNREFUSED) {
		t.Fatalf("connect to a closed port: %v", err)
	}
	t.Cleanup(func() { pollFds = unix.Poll })
	refused := func(answers ...error) {
		pollFds = func(fds []unix.PollFd, timeout int) (int, error) {
			if len(answers) > 0 {
				err := answers[0]
				answers = answers[1:]
				return -1, err
			}
			return unix.Poll(fds, timeout)
		}
	}
	// An interrupted poll is repeated, any other error of it is the
	// connect's: the closed port is never taken as connected.
	refused(unix.EINTR, unix.EINTR)
	if err := connect(ctx, port); !errors.Is(err, unix.ECONNREFUSED) {
		t.Fatalf("connect with an interrupted poll: %v", err)
	}
	refused(unix.ENOMEM)
	if err := connect(ctx, port); !errors.Is(err, unix.ENOMEM) {
		t.Fatalf("connect with a failed poll: %v", err)
	}
	ended, end := context.WithCancel(context.Background())
	end()
	if err := connect(ended, port); !errors.Is(err, context.Canceled) {
		t.Fatalf("connect with an ended ctx: %v", err)
	}
}
