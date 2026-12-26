// Package systemdtest is a stand-in for systemd's notify socket (tests
// only).
package systemdtest

import (
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

var sockets atomic.Int64

// Socket collects the messages sent to a notify socket.
type Socket struct {
	// Env is the NOTIFY_SOCKET variable for this socket, as in os.Environ.
	Env string

	mu   sync.Mutex
	msgs []string
}

// Listen opens an abstract notify socket (Linux) for the test's duration.
func Listen(t *testing.T) *Socket {
	t.Helper()
	addr := fmt.Sprintf("@motif-node-test-%d-%d", os.Getpid(), sockets.Add(1))
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	s := &Socket{Env: "NOTIFY_SOCKET=" + addr}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := c.Read(buf)
			if err != nil {
				return
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, string(buf[:n]))
			s.mu.Unlock()
		}
	}()
	return s
}

// Messages are the messages received so far.
func (s *Socket) Messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.msgs)
}

// Count is how many messages with the assignment msg were received so far.
func (s *Socket) Count(msg string) int {
	n := 0
	for _, m := range s.Messages() {
		if slices.Contains(strings.Split(m, "\n"), msg) {
			n++
		}
	}
	return n
}
