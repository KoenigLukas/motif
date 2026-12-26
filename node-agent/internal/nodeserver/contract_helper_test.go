package nodeserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/routers"

	"github.com/KoenigLukas/motif/node-agent/internal/contracttest"
)

// loadNodeContract loads node-api.yaml (CON-SYS-001) once.
func loadNodeContract(t testing.TB) *contracttest.Contract {
	t.Helper()
	return contracttest.LoadContract(t, "node-api.yaml")
}

// nodeGlobalAnswer is an answer node-api.yaml "Request rules" allows on
// every operation without repeating it per operation, with the requests it
// may answer.
type nodeGlobalAnswer struct {
	code        string
	stateChange bool // only on a non-GET/HEAD request
	withBody    bool // only on a request that has a body
}

var nodeGlobalAnswers = map[int][]nodeGlobalAnswer{
	http.StatusBadRequest:            {{code: codeInvalidContentType, stateChange: true, withBody: true}, {code: codeValidationFailed, stateChange: true, withBody: true}},
	http.StatusRequestEntityTooLarge: {{code: codeBodyTooLarge, withBody: true}},
	http.StatusTooManyRequests:       {{code: "rate_limited"}},
	http.StatusInternalServerError:   {{code: codeInternalError}},
}

// contractTransport validates every answer that passes through it against
// node-api.yaml: status, headers and body (CON-SYS-001). A violation is
// returned as the round trip's error, so it fails the test (or subtest) that
// made the call. Requests are not validated: the tests send requests that
// break the contract on purpose, and security requirements are not checked
// for the same reason. A request on a path or method the contract does not
// have (the unknown-route tests) is passed through unchecked.
type contractTransport struct {
	contract *contracttest.Contract
	base     http.RoundTripper
}

func (v *contractTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var reqBody []byte
	if req.Body != nil {
		var err error
		if reqBody, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(reqBody))
	}
	resp, err := v.base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	route, params, err := v.contract.Route(req)
	if err != nil {
		return resp, nil //nolint:nilerr // no contract operation: an unknown-route test
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err := v.check(req, len(reqBody) > 0, route, params, resp, body); err != nil {
		return nil, fmt.Errorf("%s %s (%s): answer %d violates node-api.yaml: %w\nbody: %s",
			req.Method, req.URL.Path, route.Operation.OperationID, resp.StatusCode, err, body)
	}
	return resp, nil
}

// check validates one answer: an undeclared status the request rules allow
// for this request needs the error envelope with a matching code; every
// other answer is validated against the operation's responses.
func (v *contractTransport) check(req *http.Request, hadBody bool, route *routers.Route, params map[string]string, resp *http.Response, body []byte) error {
	op := route.Operation
	if allowed, ok := nodeGlobalAnswers[resp.StatusCode]; ok && op.Responses.Status(resp.StatusCode) == nil && op.Responses.Default() == nil {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &e); err != nil || e.Error.Message == "" {
			return fmt.Errorf("undeclared %d is not an error envelope", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			return fmt.Errorf("undeclared %d has Content-Type %q", resp.StatusCode, ct)
		}
		stateChange := req.Method != http.MethodGet && req.Method != http.MethodHead
		for _, a := range allowed {
			if a.code == e.Error.Code && (!a.stateChange || stateChange) && (!a.withBody || hadBody) {
				return nil
			}
		}
		return fmt.Errorf("undeclared %d %s is not allowed for this request", resp.StatusCode, e.Error.Code)
	}
	return v.contract.CheckResponse(req, route, params, resp.StatusCode, resp.Header, body)
}

// Verifies: CON-SYS-001: the contract check bites. A stub node whose answer
// drifts from node-api.yaml (a wrong field type, an unknown member, a
// missing required member, an undeclared status, a wrong content type, a
// global answer with a code the request rules do not allow, an error without
// a message) fails the call; a conforming answer passes.
func TestContractTransportRejectsDrift(t *testing.T) {
	const envelope = `{"error":{"code":%q,"message":"Refused."}}`
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		wantErr     bool
	}{
		{"conforming answer", http.StatusOK, "application/json", `{"volume":40}`, false},
		{"wrong field type", http.StatusOK, "application/json", `{"volume":"loud"}`, true},
		{"unknown member", http.StatusOK, "application/json", `{"volume":40,"muted":true}`, true},
		{"missing required member", http.StatusOK, "application/json", `{}`, true},
		{"wrong content type", http.StatusOK, "text/plain", `{"volume":40}`, true},
		{"undeclared status", http.StatusConflict, "application/json", fmt.Sprintf(envelope, "speaker_not_idle"), true},
		{"global answer allowed", http.StatusInternalServerError, "application/json", fmt.Sprintf(envelope, codeInternalError), false},
		{"global answer with a wrong code", http.StatusInternalServerError, "application/json", fmt.Sprintf(envelope, "speaker_busy"), true},
		{"declared error without a message", http.StatusForbidden, "application/json", `{"error":{"code":"forbidden"}}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer stub.Close()
			c := &http.Client{Transport: &contractTransport{contract: loadNodeContract(t), base: stub.Client().Transport}}
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, stub.URL+BaseURL+"/volume", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Errorf("error %v, want an error: %v", err, tc.wantErr)
			}
		})
	}
}
