//go:build !linux

package playback

import (
	"errors"
	"io"
	"os"
)

// The server runs on Linux only; elsewhere the engine needs an injected
// OpenFIFO and Backlog.

func openFIFO(string) (io.WriteCloser, error) {
	return nil, errors.New("session FIFOs need Linux")
}

func openLiveFIFO(string) (*os.File, error) {
	return nil, errors.New("live pipes need Linux")
}

func fifoBacklog(io.Writer) (int, error) { return 0, nil }

func fifoDiscard(io.Writer) (int, error) { return 0, nil }
