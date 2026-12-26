// Package contracttest checks HTTP traffic in tests against the accepted
// OpenAPI documents of contracts/openapi (CON-SYS-001, ADR 0019). Only tests
// import it (depguard).
package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Check selects what a wrapper validates.
type Check int

const (
	// Requests validates what the client sends.
	Requests Check = 1 << iota
	// Answers validates what the server answers.
	Answers
	// Both validates requests and answers.
	Both = Requests | Answers
	// Off validates nothing: an exchange outside the contract on purpose,
	// such as a request to an unknown path. Callers name it explicitly.
	Off Check = 0
)

// Doc is one loaded contract document with its router.
type Doc struct {
	name     string
	doc      *openapi3.T
	basePath string
	router   routers.Router
	globals  map[int][]globalRule
}

// OpenAPI is the loaded document, for tests that read its operations or
// schemas.
func (d *Doc) OpenAPI() *openapi3.T { return d.doc }

// globalRule is an answer the document's "Request rules" allow on every
// operation without declaring it, with the requests it may answer.
type globalRule struct {
	code        errcode.Code
	stateChange bool // only on a request other than GET or HEAD
	withBody    bool // only on a request with a body
	retryAfter  bool // the answer carries Retry-After
}

// requestRules are the global answers of each document's "Request rules".
var requestRules = map[string]map[int][]globalRule{
	"app-api.yaml": {
		http.StatusBadRequest:            {{code: errcode.InvalidContentType, stateChange: true, withBody: true}, {code: errcode.ValidationFailed, stateChange: true, withBody: true}},
		http.StatusForbidden:             {{code: errcode.OriginRejected, stateChange: true}},
		http.StatusRequestEntityTooLarge: {{code: errcode.BodyTooLarge, withBody: true}},
		http.StatusTooManyRequests:       {{code: errcode.RateLimited}},
		http.StatusInternalServerError:   {{code: errcode.InternalError}},
		http.StatusServiceUnavailable:    {{code: errcode.DatabaseUnavailable}},
	},
	"client-api.yaml": {
		http.StatusBadRequest:            {{code: errcode.InvalidContentType, stateChange: true, withBody: true}, {code: errcode.ValidationFailed, stateChange: true, withBody: true}},
		http.StatusRequestEntityTooLarge: {{code: errcode.BodyTooLarge, withBody: true}},
		http.StatusTooManyRequests:       {{code: errcode.RateLimited, retryAfter: true}},
		http.StatusInternalServerError:   {{code: errcode.InternalError}},
		http.StatusServiceUnavailable:    {{code: errcode.DatabaseUnavailable}},
	},
	"node-api.yaml": {
		http.StatusBadRequest:            {{code: errcode.InvalidContentType, stateChange: true, withBody: true}, {code: errcode.ValidationFailed, stateChange: true, withBody: true}},
		http.StatusRequestEntityTooLarge: {{code: errcode.BodyTooLarge, withBody: true}},
		http.StatusTooManyRequests:       {{code: errcode.RateLimited}},
		http.StatusInternalServerError:   {{code: errcode.InternalError}},
	},
}

var (
	docsMu sync.Mutex
	docs   = map[string]*Doc{}
)

// Load returns the named document of contracts/openapi (for example
// "node-api.yaml") with its common.yaml references, loaded once per test
// binary. The directory is found by walking up from the working directory,
// which go test sets to the package's folder.
func Load(t testing.TB, name string) *Doc {
	t.Helper()
	docsMu.Lock()
	defer docsMu.Unlock()
	if d, ok := docs[name]; ok {
		return d
	}
	d, err := load(name)
	if err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	docs[name] = d
	return d
}

func load(name string) (*Doc, error) {
	dir, err := openapiDir()
	if err != nil {
		return nil, err
	}
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	if err := doc.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("not a valid OpenAPI document for kin-openapi: %w", err)
	}
	if len(doc.Servers) != 1 {
		return nil, fmt.Errorf("want exactly one server, got %d", len(doc.Servers))
	}
	// The server URL is the relative base path, which the router cannot
	// match; it routes the path below it.
	routed := *doc
	routed.Servers = nil
	router, err := legacy.NewRouter(&routed)
	if err != nil {
		return nil, err
	}
	return &Doc{name: name, doc: doc, basePath: strings.TrimSuffix(doc.Servers[0].URL, "/"), router: router, globals: requestRules[name]}, nil
}

func openapiDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, "contracts", "openapi")
		if _, err := os.Stat(filepath.Join(p, "common.yaml")); err == nil {
			return p, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no contracts/openapi above the working directory")
		}
		dir = parent
	}
}

// Exchange is one request with the operation it routes to.
type Exchange struct {
	doc   *Doc
	req   *http.Request
	in    *openapi3filter.RequestValidationInput
	body  []byte
	label string
	// hasBody is whether the request carries a body at all; a client
	// stream from io.Pipe has ContentLength 0 and is never buffered.
	hasBody bool
}

// Route finds the operation of req, whose path carries the document's base
// path. A path outside the base path is an error, so a request that forgot
// the base path is never checked against the wrong operation. The request
// check reads no body until SetBody gives it one.
func (d *Doc) Route(req *http.Request) (*Exchange, error) {
	label := req.Method + " " + req.URL.Path
	if !strings.HasPrefix(req.URL.Path, d.basePath+"/") {
		return nil, fmt.Errorf("%s: path %s is outside the base path %s of %s", label, req.URL.Path, d.basePath, d.name)
	}
	check := req.Clone(req.Context())
	check.URL.Path = strings.TrimPrefix(req.URL.Path, d.basePath)
	check.URL.RawPath = ""
	check.Body = http.NoBody
	route, params, err := d.router.FindRoute(check)
	if err != nil {
		return nil, fmt.Errorf("%s: no operation in %s: %w", label, d.name, err)
	}
	return &Exchange{
		doc: d, req: check, label: label + " (" + route.Operation.OperationID + ")",
		hasBody: req.Body != nil && req.Body != http.NoBody,
		in: &openapi3filter.RequestValidationInput{
			Request: check, PathParams: params, Route: route,
			Options: &openapi3filter.Options{
				// Credentials are the tests' business: they send wrong ones on purpose.
				AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
				MultiError:         true,
			},
		},
	}, nil
}

// Operation is the operationId of the exchange.
func (x *Exchange) Operation() string { return x.in.Route.Operation.OperationID }

// Streamed reports an operation whose request body is a byte stream
// (application/octet-stream): it is passed on unread, as the handler reads
// it while it arrives, and only its Content-Type is checked.
func (x *Exchange) Streamed() bool {
	rb := x.in.Route.Operation.RequestBody
	return rb != nil && rb.Value != nil && rb.Value.Content.Get("application/octet-stream") != nil
}

// SetBody gives the request check the request's buffered body.
func (x *Exchange) SetBody(b []byte) { x.body = b }

// CheckRequest validates the request against its operation.
func (x *Exchange) CheckRequest() error {
	var err error
	if x.Streamed() {
		// ExcludeRequestBody drops the required check too, so it is made here.
		x.in.Options.ExcludeRequestBody = true
		if rb := x.in.Route.Operation.RequestBody.Value; rb.Required && !x.hadBody() {
			err = errors.New("the required request body is missing")
		} else if mt, _, _ := mime.ParseMediaType(x.req.Header.Get("Content-Type")); mt != "application/octet-stream" {
			err = fmt.Errorf("stream Content-Type %q is not application/octet-stream", x.req.Header.Get("Content-Type"))
		}
	} else {
		x.req.Body = io.NopCloser(bytes.NewReader(x.body))
	}
	if err == nil {
		err = openapi3filter.ValidateRequest(x.req.Context(), x.in)
	}
	if err != nil {
		return fmt.Errorf("%s: request violates %s: %w", x.label, x.doc.name, err)
	}
	return nil
}

// CheckAnswer validates one answer against the operation, accepting the
// undeclared answers the document's request rules allow for this request.
func (x *Exchange) CheckAnswer(status int, header http.Header, body []byte) error {
	if allowed, ok := x.doc.globals[status]; ok && x.in.Route.Operation.Responses.Status(status) == nil && x.in.Route.Operation.Responses.Default() == nil {
		return x.checkGlobal(allowed, status, header, body)
	}
	err := openapi3filter.ValidateResponse(x.req.Context(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: x.in,
		Status:                 status,
		Header:                 header,
		Body:                   io.NopCloser(bytes.NewReader(body)),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true},
	})
	if err != nil {
		return fmt.Errorf("%s: answer %d violates %s: %w\nbody: %s", x.label, status, x.doc.name, err, body)
	}
	return nil
}

func (x *Exchange) checkGlobal(allowed []globalRule, status int, header http.Header, body []byte) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	mt, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if mt != "application/json" || json.Unmarshal(body, &e) != nil || e.Error.Message == "" {
		return fmt.Errorf("%s: undeclared %d is not a JSON error envelope: %s", x.label, status, body)
	}
	stateChange := x.req.Method != http.MethodGet && x.req.Method != http.MethodHead
	hadBody := x.hadBody()
	for _, a := range allowed {
		if string(a.code) != e.Error.Code || a.stateChange && !stateChange || a.withBody && !hadBody {
			continue
		}
		if a.retryAfter && header.Get("Retry-After") == "" {
			return fmt.Errorf("%s: %d %s without Retry-After", x.label, status, e.Error.Code)
		}
		return nil
	}
	return fmt.Errorf("%s: undeclared %d %s is not allowed for this request: %s", x.label, status, e.Error.Code, body)
}

// hadBody reports whether the request carried a non-empty body: the
// buffered body when there is one, else whether a stream was sent.
func (x *Exchange) hadBody() bool {
	if x.body != nil {
		return len(x.body) > 0
	}
	return x.hasBody
}
