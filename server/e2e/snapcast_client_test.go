//go:build e2e

package e2e

// A raw client of the Snapcast 0.31.0 binary protocol (TCP, port 1704) for the
// contact and attack tests of FEAT-042: it says Hello with any ID, counts what
// the server sends and can report a volume of its own. A message is a 26-byte
// little-endian header (type, id, refersTo, sent, received, size) and a payload.

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"
)

const (
	snapCodecHeader    = 1
	snapWireChunk      = 2
	snapServerSettings = 3
	snapHello          = 5
	snapClientInfo     = 7

	snapHeaderSize = 26
	snapMaxPayload = 1 << 20
)

// snapSettings is a ServerSettings message: what the server tells a client to apply.
type snapSettings struct {
	BufferMs int  `json:"bufferMs"`
	Latency  int  `json:"latency"`
	Muted    bool `json:"muted"`
	Volume   int  `json:"volume"`
}

// snapStats is what one connection has received.
type snapStats struct {
	Codec    string         // of the last CodecHeader, "" before one
	Chunks   int            // WireChunk messages
	Bytes    int            // their audio payload
	MaxChunk int            // the largest payload
	Settings []snapSettings // every ServerSettings, in order
	Closed   error          // why reading ended, nil while the connection is open
}

// snapConn is one connection to snapserver's stream port.
type snapConn struct {
	conn net.Conn
	mu   sync.Mutex
	got  snapStats
}

// dialSnap connects to addr as the client id and reads until the test ends.
func dialSnap(t *testing.T, addr, id string) *snapConn {
	t.Helper()
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatalf("snapcast dial %s: %v", addr, err)
	}
	c := &snapConn{conn: conn}
	t.Cleanup(c.close)
	c.send(t, snapHello, map[string]any{
		"Arch": "x86_64", "ClientName": "Snapclient", "HostName": "motif-raw", "ID": id, "Instance": 1,
		"MAC": "00:00:00:00:00:00", "OS": "linux", "SnapStreamProtocolVersion": 2, "Version": "0.31.0",
	})
	go c.read()
	return c
}

func (c *snapConn) close() { _ = c.conn.Close() }

// sendClientInfo reports a volume and mute of the client's own.
func (c *snapConn) sendClientInfo(t *testing.T, volume int, muted bool) {
	t.Helper()
	c.send(t, snapClientInfo, map[string]any{"volume": volume, "muted": muted})
}

// send writes a message whose payload is a length-prefixed JSON document.
func (c *snapConn) send(t *testing.T, typ uint16, payload any) {
	t.Helper()
	doc, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	msg := make([]byte, snapHeaderSize+4, snapHeaderSize+4+len(doc))
	binary.LittleEndian.PutUint16(msg, typ)
	binary.LittleEndian.PutUint32(msg[22:], uint32(4+len(doc)))           // #nosec G115 -- a short document.
	binary.LittleEndian.PutUint32(msg[snapHeaderSize:], uint32(len(doc))) // #nosec G115 -- a short document.
	if _, err := c.conn.Write(append(msg, doc...)); err != nil {
		t.Fatalf("snapcast send type %d: %v", typ, err)
	}
}

func (c *snapConn) read() {
	head := make([]byte, snapHeaderSize)
	for {
		var body []byte
		_, err := io.ReadFull(c.conn, head)
		if err == nil {
			body = make([]byte, min(binary.LittleEndian.Uint32(head[22:]), snapMaxPayload))
			_, err = io.ReadFull(c.conn, body)
		}
		c.mu.Lock()
		if err != nil {
			c.got.Closed = err
			c.mu.Unlock()
			return
		}
		c.record(binary.LittleEndian.Uint16(head), body)
		c.mu.Unlock()
	}
}

// record counts one message; c.mu is held.
func (c *snapConn) record(typ uint16, body []byte) {
	// field is the length-prefixed bytes at the start of b.
	field := func(b []byte) []byte {
		if len(b) < 4 {
			return nil
		}
		return b[4 : 4+min(int(binary.LittleEndian.Uint32(b)), len(b)-4)]
	}
	switch typ {
	case snapCodecHeader:
		c.got.Codec = string(field(body))
	case snapWireChunk: // a timestamp (8 bytes), then the length-prefixed audio
		n := len(field(body[min(8, len(body)):]))
		c.got.Chunks++
		c.got.Bytes += n
		c.got.MaxChunk = max(c.got.MaxChunk, n)
	case snapServerSettings:
		var s snapSettings
		if json.Unmarshal(field(body), &s) == nil {
			c.got.Settings = append(c.got.Settings, s)
		}
	}
}

// stats returns what has arrived so far.
func (c *snapConn) stats() snapStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.got
	s.Settings = slices.Clone(s.Settings)
	return s
}

// during waits for d and returns what arrived in that time (Codec, MaxChunk and
// Closed are those of the whole connection).
func (c *snapConn) during(d time.Duration) snapStats {
	before := c.stats()
	time.Sleep(d)
	s := c.stats()
	s.Chunks -= before.Chunks
	s.Bytes -= before.Bytes
	s.Settings = s.Settings[len(before.Settings):]
	return s
}
