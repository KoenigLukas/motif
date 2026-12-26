package contracttest

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// failures records what a wrapper reports instead of failing the test.
type failures struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (f *failures) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs = append(f.errs, fmt.Sprintf(format, args...))
}

func (f *failures) Helper() {}

func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func textAnswer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// Verifies: CON-SYS-001: both wrappers report every request and answer that
// breaks node-api.yaml or client-api.yaml, naming the operation, accept the
// answers their request rules allow on every operation, pass a stream on
// unread with its Content-Type checked, and check nothing when Off.
func TestWrappersReportViolations(t *testing.T) {
	const capture = "/client/v1/capture-audio?sessionId=0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b&runtimeId=0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8c&format=s16le&channels=2&rate="
	cases := []struct {
		name         string
		doc          string // "" is node-api.yaml
		method, body string
		path         string
		ctype        string // "" is application/json with a body
		check        Check
		answer       http.HandlerFunc
		want         string // "" when no violation is reported
	}{
		{"valid answer", "", "GET", "", "/node/v1/volume", "", Both, answer(200, `{"volume":40}`), ""},
		{"answer out of range", "", "GET", "", "/node/v1/volume", "", Both, answer(200, `{"volume":101}`), "getNodeVolume): answer 200 violates"},
		{"undeclared status", "", "GET", "", "/node/v1/volume", "", Answers, answer(409, `{"error":{"code":"speaker_busy","message":"m"}}`), "answer 409 violates"},
		{"request rule answer", "", "POST", `{"volume":5}`, "/node/v1/volume", "", Both, answer(413, `{"error":{"code":"body_too_large","message":"m"}}`), ""},
		{"request rule needs a body", "", "GET", "", "/node/v1/volume", "", Both, answer(413, `{"error":{"code":"body_too_large","message":"m"}}`), "not allowed for this request"},
		{"invalid request", "", "POST", `{"volume":"5"}`, "/node/v1/volume", "", Requests, answer(200, `{"volume":"x"}`), "setNodeVolume): request violates"},
		{"invalid request, answers only", "", "POST", `{"volume":"5"}`, "/node/v1/volume", "", Answers, answer(400, `{"error":{"code":"validation_failed","message":"m"}}`), ""},
		{"unknown path", "", "GET", "", "/node/v1/nothing", "", Answers, answer(404, `{}`), "no operation in node-api.yaml"},
		{"off", "", "GET", "", "/node/v1/nothing", "", Off, answer(404, `{}`), ""},
		{"outside the base path", "", "GET", "", "/volume", "", Both, answer(200, `{"volume":40}`), "outside the base path /node/v1"},
		{"stream", "client-api.yaml", "POST", "pcm", capture + "44100", "application/octet-stream", Both, answer(204, ""), ""},
		{"stream with a rate outside its enum", "client-api.yaml", "POST", "pcm", capture + "22050", "application/octet-stream", Requests, answer(204, ""), "uploadCaptureAudio): request violates"},
		{"stream with another content type", "client-api.yaml", "POST", "pcm", capture + "44100", "audio/L16", Requests, answer(204, ""), "is not application/octet-stream"},
		{"stream without its required body", "client-api.yaml", "POST", "", capture + "44100", "application/octet-stream", Requests, answer(204, ""), "required request body is missing"},
		{"request rule answer to a stream", "client-api.yaml", "POST", "pcm", capture + "44100", "application/octet-stream", Answers, answer(413, `{"error":{"code":"body_too_large","message":"m"}}`), ""},
		{"request rule answer that is not JSON", "", "GET", "", "/node/v1/volume", "", Answers, textAnswer(500, `{"error":{"code":"internal_error","message":"m"}}`), "is not a JSON error envelope"},
		{"429 without Retry-After", "client-api.yaml", "POST", `{}`, "/client/v1/heartbeats", "", Answers, answer(429, `{"error":{"code":"rate_limited","message":"m"}}`), "without Retry-After"},
	}
	for _, tc := range cases {
		doc := Load(t, cmp.Or(tc.doc, "node-api.yaml"))
		for _, side := range []string{"transport", "handler"} {
			t.Run(tc.name+" "+side, func(t *testing.T) {
				rec := &failures{TB: t}
				h, rt := http.Handler(tc.answer), http.RoundTripper(nil)
				if side == "handler" {
					h = doc.Handler(rec, h, tc.check)
				}
				srv := httptest.NewServer(h)
				defer srv.Close()
				rt = srv.Client().Transport
				if side == "transport" {
					rt = doc.Transport(rec, rt, tc.check)
				}
				var rd io.Reader
				switch {
				case tc.body != "" && strings.HasPrefix(tc.path, "/client/v1/capture-audio"):
					// An unsized reader, as io.Pipe: ContentLength 0, sent chunked.
					rd = struct{ io.Reader }{strings.NewReader(tc.body)}
				case tc.body != "":
					rd = strings.NewReader(tc.body)
				}
				req, err := http.NewRequestWithContext(t.Context(), tc.method, srv.URL+tc.path, rd)
				if err != nil {
					t.Fatal(err)
				}
				if tc.body != "" || tc.ctype != "" {
					req.Header.Set("Content-Type", cmp.Or(tc.ctype, "application/json"))
				}
				resp, err := (&http.Client{Transport: rt}).Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				srv.Close() // the handler's check has run
				got := strings.Join(rec.errs, "\n")
				if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
					t.Errorf("reported %q, want %q", got, tc.want)
				}
			})
		}
	}
}
