package decoder

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestWriteFrameRefusesOversizedPayload(t *testing.T) {
	err := writeFrame(io.Discard, framePCM, make([]byte, MaxPayload+1))
	if !errors.Is(err, errProtocol) {
		t.Fatalf("err = %v, want a protocol error", err)
	}
}

func TestReadFrameErrors(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		wantErr error
		text    string
	}{
		{"version mismatch", []byte{2, 'P', 0, 0, 0, 0}, errProtocol, "version 2"},
		{"unknown type", []byte{1, 'X', 0, 0, 0, 0}, errProtocol, "unknown frame type"},
		{"oversized length", []byte{1, 'P', 0, 1, 0, 1}, errProtocol, "65537"},
		{"truncated header", []byte{1, 'P', 0}, io.ErrUnexpectedEOF, ""},
		{"truncated payload", []byte{1, 'P', 0, 0, 0, 4, 1, 2}, io.ErrUnexpectedEOF, ""},
		{"nothing", nil, io.EOF, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := readFrame(bytes.NewReader(tt.input))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.text != "" && !strings.Contains(err.Error(), tt.text) {
				t.Errorf("err = %q, want it to mention %q", err, tt.text)
			}
		})
	}
}
