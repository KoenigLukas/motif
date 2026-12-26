package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/puddle/v2"

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// near reports whether d is within a millisecond of want: the bucket of
// golang.org/x/time/rate computes in floating point.
func near(d, want time.Duration) bool { return d > want-time.Millisecond && d < want+time.Millisecond }

// Verifies: NFR-SEC-001 (per-key token bucket: burst, refill, Retry-After,
// keys independent)
func TestRateLimiter(t *testing.T) {
	c := newTestClock()
	l := newRateLimiter(60, c.Now)
	for i := range 60 {
		if ok, _ := l.allow("a"); !ok {
			t.Fatalf("request %d refused within the burst", i+1)
		}
	}
	ok, retry := l.allow("a")
	if ok || !near(retry, time.Second) {
		t.Fatalf("61st request: ok=%v retry=%s, want refused with 1s", ok, retry)
	}
	if ok, _ := l.allow("b"); !ok {
		t.Error("another key was refused")
	}
	c.Advance(500 * time.Millisecond)
	if ok, retry := l.allow("a"); ok || !near(retry, 500*time.Millisecond) {
		t.Errorf("after 0.5s: ok=%v retry=%s", ok, retry)
	}
	c.Advance(500 * time.Millisecond)
	if ok, _ := l.allow("a"); !ok {
		t.Error("after 1s one request is allowed again")
	}
	if ok, _ := l.allow("a"); ok {
		t.Error("only one request regained")
	}
	// A full minute refills the whole burst, and no more.
	c.Advance(10 * time.Minute)
	for i := range 60 {
		if ok, _ := l.allow("a"); !ok {
			t.Fatalf("refilled request %d refused", i+1)
		}
	}
	if ok, _ := l.allow("a"); ok {
		t.Error("the bucket holds more than one minute's worth")
	}
}

// Verifies: NFR-SEC-001 (rate-limit state in memory stays bounded)
func TestRateLimiterMemoryIsBounded(t *testing.T) {
	c := newTestClock()
	l := newRateLimiter(10, c.Now)
	l.maxKeys = 100
	for i := range 1000 {
		l.allow(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	if n := l.size(); n > 100 {
		t.Errorf("%d buckets, want at most 100", n)
	}
	// Idle buckets are swept once they are full again.
	c.Advance(time.Minute)
	l.allow("fresh")
	if n := l.size(); n != 1 {
		t.Errorf("%d buckets after a minute idle, want 1", n)
	}
	// A bucket that is not full again survives the sweep with its state.
	c.Advance(40 * time.Second)
	for range 10 {
		l.allow("busy")
	}
	c.Advance(20 * time.Second) // a minute after the last sweep: sweeps now
	l.allow("y")
	if n := l.size(); n != 2 { // busy and y; fresh was idle for a minute
		t.Errorf("%d buckets after the sweep, want 2", n)
	}
	for i := range 3 { // 20 s at 10 per minute regained 3.33 requests
		if ok, _ := l.allow("busy"); !ok {
			t.Fatalf("busy request %d refused", i+1)
		}
	}
	if ok, _ := l.allow("busy"); ok {
		t.Error("the swept busy bucket lost its state")
	}
}

// Verifies: NFR-SEC-002 (the configured origin is compared in the form
// browsers send)
func TestNormalizeOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://motif.local":        "https://motif.local",
		"HTTPS://motif.Local:443/":   "https://motif.local",
		"https://motif.local:8443":   "https://motif.local:8443",
		"https://[2001:DB8::1]:443":  "https://[2001:db8::1]",
		"https://192.168.1.10:8443/": "https://192.168.1.10:8443",
		"":                           "",
	} {
		if got := normalizeOrigin(in); got != want {
			t.Errorf("normalizeOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

// Verifies: NFR-AUTH-006 (only an unreachable database is temporary
// unavailability; other failures are 500)
func TestStoreErrorCode(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want errcode.Code
	}{
		{"server error", context.Background(), &pgconn.PgError{Code: "XX000"}, errcode.InternalError},
		{"other error", context.Background(), errors.New("cannot scan"), errcode.InternalError},
		{"network error", context.Background(), &net.OpError{Op: "dial", Err: errors.New("connection refused")}, errcode.DatabaseUnavailable},
		{"closed connection", context.Background(), fmt.Errorf("read: %w", net.ErrClosed), errcode.DatabaseUnavailable},
		{"eof", context.Background(), fmt.Errorf("receive message: %w", io.ErrUnexpectedEOF), errcode.DatabaseUnavailable},
		{"lookup timeout", context.Background(), fmt.Errorf("query: %w", context.DeadlineExceeded), errcode.DatabaseUnavailable},
		{"client gone", gone, fmt.Errorf("query: %w", context.Canceled), errcode.InternalError},
		{"timeout after client gone", gone, fmt.Errorf("query: %w", context.DeadlineExceeded), errcode.InternalError},
		{"closed pool", context.Background(), fmt.Errorf("acquire: %w", puddle.ErrClosedPool), errcode.DatabaseUnavailable},
		{"admin shutdown 57P01", context.Background(), fmt.Errorf("query: %w", &pgconn.PgError{Severity: "FATAL", Code: "57P01"}), errcode.DatabaseUnavailable},
		{"admin shutdown after client gone", gone, &pgconn.PgError{Severity: "FATAL", Code: "57P01"}, errcode.InternalError},
		{"crash shutdown 57P02", context.Background(), &pgconn.PgError{Severity: "FATAL", Code: "57P02"}, errcode.DatabaseUnavailable},
		{"cannot connect now 57P03", context.Background(), &pgconn.PgError{Severity: "FATAL", Code: "57P03"}, errcode.DatabaseUnavailable},
		{"query canceled 57014", context.Background(), &pgconn.PgError{Code: "57014"}, errcode.InternalError},
		{"connection reset", context.Background(), fmt.Errorf("read: %w", os.NewSyscallError("read", syscall.ECONNRESET)), errcode.DatabaseUnavailable},
		{"connection refused", context.Background(), fmt.Errorf("dial: %w", syscall.ECONNREFUSED), errcode.DatabaseUnavailable},
		{"connection aborted", context.Background(), fmt.Errorf("write: %w", syscall.ECONNABORTED), errcode.DatabaseUnavailable},
		{"broken pipe", context.Background(), fmt.Errorf("write: %w", os.NewSyscallError("write", syscall.EPIPE)), errcode.DatabaseUnavailable},
		{"reset on a library root", context.Background(), &fs.PathError{Op: "read", Path: "/mnt/nas/a.flac", Err: syscall.ECONNRESET}, errcode.InternalError},
		{"broken decoder pipe", context.Background(), fmt.Errorf("copy: %w", &fs.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE}), errcode.InternalError},
		{"bare eof", context.Background(), io.EOF, errcode.DatabaseUnavailable},
		{"connect error", context.Background(), &pgconn.ConnectError{Config: &pgconn.Config{}}, errcode.DatabaseUnavailable},
		{"same text, other error", context.Background(), errors.New("closed pool"), errcode.InternalError},
	}
	for _, tc := range tests {
		if got := storeErrorCode(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// Verifies: app-api.yaml request rules (unknown JSON members)
func TestUnknownMember(t *testing.T) {
	type inner struct {
		Name string `json:"name"`
	}
	type embedded struct {
		Shared string `json:"shared"`
	}
	type body struct {
		embedded
		Plain  string           `json:"plain,omitempty"`
		Nested *inner           `json:"nested"`
		List   []inner          `json:"list"`
		Map    map[string]inner `json:"map"`
		Free   map[string]any   `json:"free"`
		Time   time.Time        `json:"time"`
		Skip   string           `json:"-"`
		NoTag  string
		Extra  map[string]string `json:"extra"`
	}
	bt := reflect.TypeFor[body]()
	tests := []struct {
		raw  string
		want string
	}{
		{`{"plain":"x","shared":"y","nested":{"name":"n"},"list":[{"name":"a"}],"map":{"k":{"name":"v"}},"free":{"any":1},"time":"2026-01-01T00:00:00Z","NoTag":"z","extra":{"a":"b"}}`, ""},
		{`{"plain":"x","other":1}`, "other"},
		{`{"Plain":"x"}`, "Plain"},
		{`{"-":"x"}`, "-"},
		{`{"Skip":"x"}`, "Skip"},
		{`{"embedded":{}}`, "embedded"},
		{`{"nested":{"name":"n","x":1}}`, "x"},
		{`{"list":[{"name":"a"},{"y":2}]}`, "y"},
		{`{"map":{"k":{"z":3}}}`, "z"},
		{`{"nested":null,"list":null}`, ""},
		{`[1,2]`, ""},
		{`not json`, ""},
		{`{"plain":1}`, ""}, // a type error is the generated decoder's
	}
	for _, tc := range tests {
		got, found := unknownMember([]byte(tc.raw), bt)
		if got != tc.want || found != (tc.want != "") {
			t.Errorf("unknownMember(%s) = %q, %v, want %q", tc.raw, got, found, tc.want)
		}
	}
}

// A flood of new keys while the map is full sweeps at most once per
// forcedSweepInterval, and the map stays bounded.
//
// Verifies: NFR-SEC-001 (rate-limit state in memory stays bounded)
func TestRateLimiterForcedSweepIsThrottled(t *testing.T) {
	c := newTestClock()
	l := newRateLimiter(10, c.Now)
	l.maxKeys = 10
	for i := range 10 {
		l.allow(fmt.Sprintf("k%d", i))
	}
	before := l.sweepCount()
	for i := range 1000 {
		l.allow(fmt.Sprintf("new%d", i))
	}
	if got := l.sweepCount() - before; got > 1 {
		t.Errorf("%d sweeps for 1000 new keys within one instant, want at most 1", got)
	}
	if n := l.size(); n > 10 {
		t.Errorf("%d buckets, want at most 10", n)
	}
	c.Advance(forcedSweepInterval)
	l.allow("later")
	if got := l.sweepCount() - before; got != 2 {
		t.Errorf("%d sweeps after the interval, want 2", got)
	}
}
