package contracttest

import (
	"bytes"
	"io"
	"net/http"
	"testing"
)

// Transport returns a client transport that validates what check selects of
// every exchange through base (nil: http.DefaultTransport) against the
// document, reporting each violation through t.Errorf.
func (d *Doc) Transport(t testing.TB, base http.RoundTripper, check Check) *CheckedTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &CheckedTransport{t: t, doc: d, Base: base, Check: check}
}

// CheckedTransport is the transport of Doc.Transport. A test may change
// Check between requests, for example to send a request that breaks the
// contract on purpose.
type CheckedTransport struct {
	t     testing.TB
	doc   *Doc
	Base  http.RoundTripper
	Check Check
}

// RoundTrip validates and sends one request.
func (v *CheckedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if v.Check == Off {
		return v.Base.RoundTrip(req)
	}
	x, err := v.doc.Route(req)
	if err != nil {
		v.t.Errorf("%v", err)
		return v.Base.RoundTrip(req)
	}
	if err := bufferBody(x, &req.Body); err != nil {
		return nil, err
	}
	if v.Check&Requests != 0 {
		if err := x.CheckRequest(); err != nil {
			v.t.Errorf("%v", err)
		}
	}
	resp, err := v.Base.RoundTrip(req)
	if err != nil || v.Check&Answers == 0 {
		return resp, err
	}
	answer, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(answer))
	if err := x.CheckAnswer(resp.StatusCode, resp.Header, answer); err != nil {
		v.t.Errorf("%v", err)
	}
	return resp, nil
}

// Handler returns h wrapped so that what check selects of every exchange it
// serves is validated against the document, reporting each violation through
// t.Errorf. An answer is not checked when the client left before it.
func (d *Doc) Handler(t testing.TB, h http.Handler, check Check) http.Handler {
	if check == Off {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x, err := d.Route(r)
		if err != nil {
			t.Errorf("%v", err)
			h.ServeHTTP(w, r)
			return
		}
		if err := bufferBody(x, &r.Body); err != nil {
			t.Errorf("%s %s: read the request body: %v", r.Method, r.URL.Path, err)
			return
		}
		if check&Requests != 0 {
			if err := x.CheckRequest(); err != nil {
				t.Errorf("%v", err)
			}
		}
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		h.ServeHTTP(rec, r)
		if check&Answers != 0 && r.Context().Err() == nil {
			if err := x.CheckAnswer(rec.status, w.Header(), rec.body.Bytes()); err != nil {
				t.Errorf("%v", err)
			}
		}
	})
}

// bufferBody reads the request body for the check and puts a fresh reader
// in its place; a streamed body stays unread.
func bufferBody(x *Exchange, rc *io.ReadCloser) error {
	if x.Streamed() || *rc == nil || *rc == http.NoBody {
		return nil
	}
	b, err := io.ReadAll(*rc)
	_ = (*rc).Close()
	if err != nil {
		return err
	}
	*rc = io.NopCloser(bytes.NewReader(b))
	x.SetBody(b)
	return nil
}

// recorder passes an answer through and keeps a copy of it.
type recorder struct {
	http.ResponseWriter
	status  int
	written bool
	body    bytes.Buffer
}

func (r *recorder) WriteHeader(status int) {
	if !r.written {
		r.status, r.written = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.written = true
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

// Flush keeps streaming answers streaming.
func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
