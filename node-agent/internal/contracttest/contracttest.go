// Package contracttest checks the HTTP traffic of the node agent's tests
// against the accepted OpenAPI documents in contracts/openapi (CON-SYS-001,
// ADR 0019): the requests a client sends and the answers a server gives.
// Only tests import it.
package contracttest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// Contract is one loaded OpenAPI document with its router.
type Contract struct {
	// Name is the document's file name, for messages.
	Name string
	// BasePath is the document's single server URL, a path such as
	// /client/v1.
	BasePath string
	// Doc is the loaded document, for tests that walk its operations.
	Doc    *openapi3.T
	router routers.Router
}

type loaded struct {
	c   *Contract
	err error
}

var (
	cacheMu sync.Mutex
	cache   = map[string]loaded{}
)

// LoadContract loads contracts/openapi/<file> once per test binary, with
// its common.yaml references, and fails t when it cannot.
func LoadContract(t testing.TB, file string) *Contract {
	t.Helper()
	cacheMu.Lock()
	defer cacheMu.Unlock()
	l, ok := cache[file]
	if !ok {
		l.c, l.err = loadFile(file)
		cache[file] = l
	}
	if l.err != nil {
		t.Fatal(l.err)
	}
	return l.c
}

func loadFile(file string) (*Contract, error) {
	dir, err := contractsDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, file)
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("%s is not a valid OpenAPI document for kin-openapi: %w", file, err)
	}
	if len(doc.Servers) != 1 {
		return nil, fmt.Errorf("%s: want exactly one server, got %d", file, len(doc.Servers))
	}
	// The single server URL is relative (the base path), which the router
	// cannot match against a request URL; it routes the path below it.
	routed := *doc
	routed.Servers = nil
	router, err := legacy.NewRouter(&routed)
	if err != nil {
		return nil, fmt.Errorf("router for %s: %w", file, err)
	}
	return &Contract{Name: file, BasePath: strings.TrimSuffix(doc.Servers[0].URL, "/"), Doc: doc, router: router}, nil
}

// contractsDir finds contracts/openapi above the working directory, which
// go test sets to the package's folder.
func contractsDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		d := filepath.Join(dir, "contracts", "openapi")
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("contracts/openapi not found above the working directory")
		}
		dir = parent
	}
}

// Route finds the operation of r, whose path includes BasePath.
func (c *Contract) Route(r *http.Request) (*routers.Route, map[string]string, error) {
	if !strings.HasPrefix(r.URL.Path, c.BasePath+"/") {
		return nil, nil, fmt.Errorf("path %s is outside the base path %s", r.URL.Path, c.BasePath)
	}
	check := r.Clone(r.Context())
	check.Body = http.NoBody
	check.URL.Path = strings.TrimPrefix(r.URL.Path, c.BasePath)
	check.URL.RawPath = ""
	return c.router.FindRoute(check)
}

// CheckRequest validates r against its operation: path, query, headers,
// security and body. It reads the body and puts it back, so a handler can
// still read it. A streamed body (application/octet-stream) is left unread,
// so the handler gets it as it arrives; only its Content-Type is checked.
// The error names the operation.
//
// Security is checked as a server sees it: an http bearer scheme needs
// "Authorization: Bearer <token>", mutualTLS needs a client certificate in
// r.TLS.
func (c *Contract) CheckRequest(r *http.Request) error {
	route, params, err := c.Route(r)
	if err != nil {
		return fmt.Errorf("%s %s: no operation in %s: %w", r.Method, r.URL.Path, c.Name, err)
	}
	skipBody := streamed(route.Operation)
	in := r.Clone(r.Context())
	if skipBody {
		in.Body = http.NoBody
		in.ContentLength = 0
		if err := checkMediaType(route.Operation, r.Header.Get("Content-Type")); err != nil {
			return c.violation(r, route, err)
		}
	} else if r.Body != nil && r.Body != http.NoBody {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return fmt.Errorf("%s %s: read body: %w", r.Method, r.URL.Path, err)
		}
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(body))
		in.Body = io.NopCloser(bytes.NewReader(body))
		in.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	}
	err = openapi3filter.ValidateRequest(r.Context(), &openapi3filter.RequestValidationInput{
		Request: in, PathParams: params, Route: route,
		Options: &openapi3filter.Options{
			ExcludeRequestBody: skipBody,
			MultiError:         true,
			AuthenticationFunc: authenticate,
		},
	})
	if err != nil {
		return c.violation(r, route, err)
	}
	return nil
}

// CheckRequests wraps a fake server's handler: every request it receives
// is checked with CheckRequest, and a violation fails t. The handler still
// runs and can read the body.
func (c *Contract) CheckRequests(t testing.TB, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := c.CheckRequest(r); err != nil {
			t.Errorf("%v", err)
		}
		next.ServeHTTP(w, r)
	})
}

// CheckResponse validates an answer to r (status, headers and body)
// against the operation of route.
func (c *Contract) CheckResponse(r *http.Request, route *routers.Route, params map[string]string, status int, header http.Header, body []byte) error {
	in := &openapi3filter.RequestValidationInput{
		Request: r, PathParams: params, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
	}
	return openapi3filter.ValidateResponse(r.Context(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: in,
		Status:                 status,
		Header:                 header,
		Body:                   io.NopCloser(bytes.NewReader(body)),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true},
	})
}

func (c *Contract) violation(r *http.Request, route *routers.Route, err error) error {
	return fmt.Errorf("%s %s (%s): request violates %s: %w", r.Method, r.URL.Path, route.Operation.OperationID, c.Name, err)
}

// streamed reports an operation whose request body is a byte stream.
func streamed(op *openapi3.Operation) bool {
	return op.RequestBody != nil && op.RequestBody.Value != nil &&
		op.RequestBody.Value.Content.Get("application/octet-stream") != nil
}

// checkMediaType checks a Content-Type against the operation's request body.
func checkMediaType(op *openapi3.Operation, contentType string) error {
	if op.RequestBody == nil || op.RequestBody.Value == nil {
		return nil
	}
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return fmt.Errorf("content type %q: %w", contentType, err)
	}
	if op.RequestBody.Value.Content.Get(mt) == nil {
		return fmt.Errorf("content type %q is not declared", contentType)
	}
	return nil
}

func authenticate(_ context.Context, in *openapi3filter.AuthenticationInput) error {
	r := in.RequestValidationInput.Request
	s := in.SecurityScheme
	switch {
	case s.Type == "http" && strings.EqualFold(s.Scheme, "bearer"):
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			return fmt.Errorf("%s: no bearer token", in.SecuritySchemeName)
		}
	case s.Type == "mutualTLS":
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			return fmt.Errorf("%s: no client certificate", in.SecuritySchemeName)
		}
	default:
		return fmt.Errorf("%s: scheme %s %s is not checked here", in.SecuritySchemeName, s.Type, s.Scheme)
	}
	return nil
}
