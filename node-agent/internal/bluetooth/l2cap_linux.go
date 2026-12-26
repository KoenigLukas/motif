package bluetooth

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// The L2CAP sockets of the cover client. They are non-blocking and polled by
// the Go runtime, so a deadline or Close ends a waiting call.

// fileChannel is a channel on a connected sequenced-packet socket.
type fileChannel struct {
	f   *os.File
	buf []byte
}

func newFileChannel(f *os.File) *fileChannel { return &fileChannel{f: f, buf: make([]byte, 1<<16)} }

func (c *fileChannel) Send(b []byte) error {
	_, err := c.f.Write(b)
	return err
}

// Recv returns io.EOF when the phone closed the channel.
func (c *fileChannel) Recv() ([]byte, error) {
	n, err := c.f.Read(c.buf)
	if err != nil {
		return nil, err
	}
	return bytes.Clone(c.buf[:n]), nil
}

func (c *fileChannel) SetWriteDeadline(t time.Time) error { return c.f.SetWriteDeadline(t) }

func (c *fileChannel) Close() error { return c.f.Close() }

func dialL2CAP(ctx context.Context, addr net.HardwareAddr, psm uint16, ertm bool) (channel, error) {
	if len(addr) != 6 {
		return nil, errors.New("not a Bluetooth address")
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.BTPROTO_L2CAP)
	if err != nil {
		return nil, fmt.Errorf("socket: %w", err)
	}
	if ertm {
		// struct l2cap_options: omtu, imtu, flush_to (u16); mode, fcs,
		// max_tx (u8); txwin_size (u16 at offset 10).
		o := make([]byte, 12)
		binary.LittleEndian.PutUint16(o[0:], 32767)
		binary.LittleEndian.PutUint16(o[2:], 32767)
		binary.LittleEndian.PutUint16(o[4:], 0xffff)
		o[6], o[7], o[8] = 3, 1, 3
		binary.LittleEndian.PutUint16(o[10:], 63)
		// SOL_L2CAP, L2CAP_OPTIONS.
		if err := unix.SetsockoptString(fd, 6, 1, string(o)); err != nil {
			_ = unix.Close(fd)
			return nil, fmt.Errorf("set ERTM: %w", err)
		}
	}
	// SockaddrL2 takes the address as written and reverses it itself.
	f, err := connectFile(ctx, fd, &unix.SockaddrL2{PSM: psm, Addr: [6]byte(addr)})
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	return newFileChannel(f), nil
}

// pollFds is unix.Poll; a test makes it fail.
var pollFds = unix.Poll

// connectFile connects the non-blocking socket fd and returns it as a polled
// file. It takes fd over, also when it fails. ctx bounds the wait.
func connectFile(ctx context.Context, fd int, sa unix.Sockaddr) (*os.File, error) {
	f := os.NewFile(uintptr(fd), "l2cap") //nolint:gosec // a new socket is not negative
	fail := func(err error) (*os.File, error) {
		_ = f.Close()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, err
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return fail(err)
	}
	deadline, _ := ctx.Deadline()
	if err := f.SetDeadline(deadline); err != nil {
		return fail(err)
	}
	stop := context.AfterFunc(ctx, func() { _ = f.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	started := false
	var cerr error
	err = rc.Write(func(s uintptr) bool {
		if !started {
			started = true
			cerr = unix.Connect(int(s), sa) //nolint:gosec // a descriptor fits an int
			return !errors.Is(cerr, unix.EINPROGRESS) && !errors.Is(cerr, unix.EINTR)
		}
		// Asked again, because a wake-up may be older than the connect.
		p := []unix.PollFd{{Fd: int32(s), Events: unix.POLLOUT}} //nolint:gosec // a descriptor fits an int32
		var n int
		for {
			if n, cerr = pollFds(p, 0); !errors.Is(cerr, unix.EINTR) {
				break
			}
		}
		if cerr != nil {
			return true // SO_ERROR would read 0, as if connected
		}
		if n == 0 {
			return false
		}
		var errno int
		if errno, cerr = unix.GetsockoptInt(int(s), unix.SOL_SOCKET, unix.SO_ERROR); cerr == nil && errno != 0 { //nolint:gosec // as above
			cerr = unix.Errno(errno) //nolint:gosec // an errno is not negative
		}
		return true
	})
	if err = errors.Join(err, cerr); err != nil {
		return fail(err)
	}
	if !stop() || ctx.Err() != nil {
		return fail(context.Canceled)
	}
	if err := f.SetDeadline(time.Time{}); err != nil {
		return fail(err)
	}
	return f, nil
}
