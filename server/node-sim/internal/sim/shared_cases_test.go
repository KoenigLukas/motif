package sim

import (
	"bytes"
	"cmp"
	"crypto/tls"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// sharedCasesDir holds the Node API request cases the node agent reads too
// (contracts/testdata/node-api/README.md, FEAT-140).
var sharedCasesDir = filepath.Join("..", "..", "..", "..", "contracts", "testdata", "node-api")

// offeredOutputToken stands for an output the node offers now (README).
const offeredOutputToken = "{{offeredOutputId}}"

type sharedRequest struct {
	PathParams  map[string]string `json:"pathParams"`
	Query       map[string]string `json:"query"`
	ContentType *string           `json:"contentType"`
	Body        json.RawMessage   `json:"body"`
	RawBody     *string           `json:"rawBody"`
}

type sharedCase struct {
	Name  string `json:"name"`
	Setup string `json:"setup"`
	sharedRequest
	Want struct {
		Status   int             `json:"status"`
		Code     string          `json:"code"`
		Problems *[]fieldProblem `json:"problems"`
	} `json:"want"`
}

type sharedOperation struct {
	OperationID string       `json:"operationId"`
	Method      string       `json:"method"`
	Path        string       `json:"path"`
	Cases       []sharedCase `json:"cases"`
}

type sharedStep struct {
	OperationID string `json:"operationId"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	sharedRequest
	WantStatus int `json:"wantStatus"`
}

type sharedSetup struct {
	Description string       `json:"description"`
	Steps       []sharedStep `json:"steps"`
}

func strictDecodeFile(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func loadSharedCases(t *testing.T) ([]sharedOperation, map[string]sharedSetup) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(sharedCasesDir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no request case files in %s: %v", sharedCasesDir, err)
	}
	var ops []sharedOperation
	var setups map[string]sharedSetup
	for _, f := range files {
		if filepath.Base(f) == "setups.json" {
			strictDecodeFile(t, f, &setups)
			continue
		}
		var op sharedOperation
		strictDecodeFile(t, f, &op)
		ops = append(ops, op)
	}
	if setups == nil {
		t.Fatal("setups.json is missing")
	}
	return ops, setups
}

// sendShared makes one request of a case or step with the pinned controller
// key and checks what check selects against node-api.yaml.
func sendShared(t *testing.T, n *Node, key *tls.Certificate, method, path string, req sharedRequest, output string, check contracttest.Check) apiResp {
	t.Helper()
	for k, v := range req.PathParams {
		path = strings.ReplaceAll(path, "{"+k+"}", v)
	}
	if len(req.Query) > 0 {
		q := url.Values{}
		for k, v := range req.Query {
			q.Set(k, v)
		}
		path += "?" + q.Encode()
	}
	body, ct := "", ""
	switch {
	case req.RawBody != nil:
		body, ct = *req.RawBody, "application/json"
	case len(req.Body) > 0:
		body, ct = string(req.Body), "application/json"
	}
	body = strings.ReplaceAll(body, offeredOutputToken, output)
	if req.ContentType != nil {
		ct = *req.ContentType
	}
	r, err := apiCallErr(t, n, key, method, path, ct, body, 5*time.Second, check)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

// Verifies: CON-SYS-001, IR-AUDIO-002, FR-SEC-001: every Node API request
// case of contracts/testdata/node-api gets its documented answer from
// node-sim through its real Node API listener, and every answer conforms to
// node-api.yaml.
func TestSharedNodeAPICases(t *testing.T) {
	ops, setups := loadSharedCases(t)
	for _, op := range ops {
		t.Run(op.OperationID, func(t *testing.T) {
			for _, tc := range op.Cases {
				t.Run(tc.Name, func(t *testing.T) {
					t.Parallel()
					runSharedCase(t, op, tc, setups)
				})
			}
		})
	}
}

func runSharedCase(t *testing.T, op sharedOperation, tc sharedCase, setups map[string]sharedSetup) {
	t.Helper()
	// idle: adopted and paired, no Bluetooth adapter, outputs offered.
	n, key := adoptedBT(t, false)
	output := n.State().Outputs[0].ID
	name := cmp.Or(tc.Setup, "idle")
	setup, ok := setups[name]
	if !ok {
		t.Fatalf("unknown setup %q", name)
	}
	for _, s := range setup.Steps {
		if r := sendShared(t, n, key, s.Method, s.Path, s.sharedRequest, output, contracttest.Both); r.status != s.WantStatus {
			t.Fatalf("setup %s step %s: %d %s, want %d", name, s.OperationID, r.status, r.raw, s.WantStatus)
		}
	}
	// Cases break the request on purpose: only the answer is checked.
	r := sendShared(t, n, key, op.Method, op.Path, tc.sharedRequest, output, contracttest.Answers)
	if r.status != tc.Want.Status {
		t.Fatalf("status %d %s, want %d", r.status, r.raw, tc.Want.Status)
	}
	if r.status < 300 {
		return
	}
	if r.errCode() != tc.Want.Code {
		t.Errorf("code %q, want %q (%s)", r.errCode(), tc.Want.Code, r.raw)
	}
	var want []string
	if tc.Want.Problems != nil {
		for _, p := range *tc.Want.Problems {
			want = append(want, p.Field+":"+p.Problem)
		}
	}
	got := r.fields()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("problems %v, want %v", got, want)
	}
}

// Verifies: CON-SYS-001: every operation of the case table has a node-sim
// route with the same method and path.
func TestSharedNodeAPICasesHaveRoutes(t *testing.T) {
	ops, _ := loadSharedCases(t)
	for _, op := range ops {
		route, ok := opRoutes[op.OperationID]
		if !ok || route[0] != op.Method || pathPattern(route[1]) != op.Path {
			t.Errorf("%s %s %s has no node-sim route (opRoutes: %v)", op.OperationID, op.Method, op.Path, route)
		}
	}
}
