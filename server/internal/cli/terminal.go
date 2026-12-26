package cli

import (
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// maxLineBytes bounds one line read from the terminal.
const maxLineBytes = 4096

// fileTerminal reads the process's standard input. Lines are read one byte
// at a time, so nothing beyond the line is buffered away from the no-echo
// read that follows.
type fileTerminal struct {
	f *os.File
}

func stdinTerminal() Terminal { return fileTerminal{f: os.Stdin} }

func (t fileTerminal) fd() int {
	return int(t.f.Fd()) // #nosec G115 -- a file descriptor or Windows handle fits int.
}

func (t fileTerminal) IsTerminal() bool { return term.IsTerminal(t.fd()) }

func (t fileTerminal) ReadLine() (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for b.Len() < maxLineBytes {
		n, err := t.f.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				return strings.TrimSuffix(b.String(), "\r"), nil
			}
			b.WriteByte(buf[0])
			continue
		}
		if errors.Is(err, io.EOF) {
			if b.Len() > 0 {
				return b.String(), nil
			}
			return "", io.ErrUnexpectedEOF
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("line too long")
}

func (t fileTerminal) ReadPassword() (string, error) {
	b, err := term.ReadPassword(t.fd())
	if err != nil {
		return "", err
	}
	return string(b), nil
}
