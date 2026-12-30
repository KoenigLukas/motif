//go:build linux

package playback

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// openFIFO opens a session FIFO for writing without blocking. It opens it
// read-write (Linux defines O_RDWR on a FIFO: the open never waits for a
// reader and never fails with ENXIO), so the pipe always has a writer while
// the session feeds it. snapserver 0.31.0 keeps a pipe source closed while it
// has no writer: it opens the FIFO every few tens of milliseconds, reads EOF
// and closes it at once, so a write-only O_NONBLOCK open almost never meets
// it (ENXIO) and a writer that did meet it lost it again (EPIPE); the stream
// stayed idle and the receiver silent (FEAT-040.17, recorded against the real
// snapserver 0.31.0). With this end open, snapserver's next open finds a
// writer and the PCM waiting in the pipe, and stays. The engine reads only to
// drop a replaced or paused item's backlog (fifoDiscard). A FIFO that does
// not exist yet (the stream is not added) fails with ENOENT and the writer
// retries. The open file is in the Go poller, so a Write on a full pipe parks
// the goroutine, its write deadline wakes it, and Close ends it. The pipe is
// set to FIFOPipeSize; a failure leaves the kernel's size, which the backlog
// measures anyway. As this end is a reader too, a write never fails with
// EPIPE: the writer instead notices a reader that stopped reading by the
// stall timeout, and a FIFO file replaced or deleted under the session (not
// done by snapserver, whose mode=create keeps an existing file across its
// restart) by comparing the path's inode with the open one.
func openFIFO(path string) (io.WriteCloser, error) {
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0) //nolint:gosec // G304: the path is the FIFO derived from the session ID (ADR 0073 point 4)
	if err != nil {
		return nil, err
	}
	if rc, err := f.SyscallConn(); err == nil {
		_ = rc.Control(func(fd uintptr) {
			_, _ = unix.FcntlInt(fd, unix.F_SETPIPE_SZ, FIFOPipeSize)
		})
	}
	return f, nil
}

// openLiveFIFO opens a FIFO of another program for reading. It never waits for
// a writer, and refuses anything that is no FIFO, a link included.
func openLiveFIFO(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0) //nolint:gosec // G304: the path is made from the receiver's ID in the configured folder
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && st.Mode().Type() != os.ModeNamedPipe {
		err = errors.New("not a FIFO")
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// fifoBacklog returns the bytes in the pipe that its reader has not read yet
// (FIONREAD, named TIOCINQ in x/sys, which Linux answers on either end of a
// pipe); 0 for a writer that is no file.
func fifoBacklog(w io.Writer) (int, error) {
	f, ok := w.(*os.File)
	if !ok {
		return 0, nil
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var ierr error
	if err := rc.Control(func(fd uintptr) {
		n, ierr = unix.IoctlGetInt(int(fd), unix.TIOCINQ)
	}); err != nil {
		return 0, err
	}
	return n, ierr
}

// discardLimit bounds fifoDiscard: more than any pipe the engine sets up.
const discardLimit = 16 * FIFOPipeSize

// fifoDiscard reads and drops what is in the pipe, with non-blocking reads
// on the descriptor (the poller is not asked to wait), until it is empty
// (EAGAIN) or discardLimit bytes were dropped; 0 for a writer that is no
// file. The pipe holds whole frames, and its reads take whole frames too, so
// the reader's next read starts on a frame.
func fifoDiscard(w io.Writer) (int, error) {
	f, ok := w.(*os.File)
	if !ok {
		return 0, nil
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	total := 0
	var rerr error
	buf := make([]byte, 16<<10)
	if err := rc.Control(func(fd uintptr) {
		for total < discardLimit {
			n, err := unix.Read(int(fd), buf)
			if n > 0 {
				total += n
			}
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				if !errors.Is(err, unix.EAGAIN) {
					rerr = err
				}
				return
			}
			if n == 0 {
				return
			}
		}
	}); err != nil {
		return total, err
	}
	return total, rerr
}
