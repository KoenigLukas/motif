package nodeserver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
)

// sharedCasesDir holds the Node API request cases node-sim reads too
// (contracts/testdata/node-api/README.md, FEAT-140), so a validation step
// one program lacks fails a test.
var sharedCasesDir = filepath.Join("..", "..", "..", "contracts", "testdata", "node-api")

// offeredOutputToken stands for an output the node offers now (README).
const offeredOutputToken = "{{offeredOutputId}}"

type sharedProblem struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

// sharedRequest is the request part of a case or a setup step.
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
		Status   int              `json:"status"`
		Code     string           `json:"code"`
		Problems *[]sharedProblem `json:"problems"`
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

// loadSharedCases reads every operation file and the setups.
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
		if filepath.Base(f) != op.OperationID+".json" {
			t.Errorf("%s holds the cases of %q", f, op.OperationID)
		}
		ops = append(ops, op)
	}
	if setups == nil {
		t.Fatal("setups.json is missing")
	}
	return ops, setups
}

// sendShared makes one request of a case or step with the pinned controller key.
func (h *harness) sendShared(t *testing.T, method, path string, req sharedRequest, output string) (int, []byte) {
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
	var body []byte
	ct := ""
	switch {
	case req.RawBody != nil:
		body, ct = []byte(*req.RawBody), "application/json"
	case len(req.Body) > 0:
		body, ct = req.Body, "application/json"
	}
	body = bytes.ReplaceAll(body, []byte(offeredOutputToken), []byte(output))
	if req.ContentType != nil {
		ct = *req.ContentType
	}
	return h.do(t, h.client(h.controller.TLSCertificate()), method, path, ct, body)
}

// offeredOutput is the first output the node lists now.
func (h *harness) offeredOutput(t *testing.T) string {
	t.Helper()
	code, raw := h.ctl(t, http.MethodGet, "/outputs", "")
	var res nodeapi.NodeOutputs
	if err := json.Unmarshal(raw, &res); code != http.StatusOK || err != nil || len(res.Outputs) == 0 {
		t.Fatalf("listNodeOutputs: %d %s %v; the idle setup needs an offered output", code, raw, err)
	}
	return res.Outputs[0].Id
}

// Verifies: CON-SYS-001, IR-AUDIO-002, FR-SEC-001: every Node API request
// case of contracts/testdata/node-api gets its documented answer from the
// agent, through the real listener with a real session manager, and each
// answer conforms to node-api.yaml.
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
	// idle: paired, outputs of usbDAC, a session manager without a
	// Bluetooth adapter and a media client of the right release.
	h := startWith(t, pairedStatus(), func(o *Options) { withManager(t, o) })
	output := h.offeredOutput(t)
	name := cmp.Or(tc.Setup, "idle")
	setup, ok := setups[name]
	if !ok {
		t.Fatalf("unknown setup %q", name)
	}
	for _, s := range setup.Steps {
		if code, raw := h.sendShared(t, s.Method, s.Path, s.sharedRequest, output); code != s.WantStatus {
			t.Fatalf("setup %s step %s: %d %s, want %d", name, s.OperationID, code, raw, s.WantStatus)
		}
	}
	code, raw := h.sendShared(t, op.Method, op.Path, tc.sharedRequest, output)
	if code != tc.Want.Status {
		t.Fatalf("status %d %s, want %d", code, raw, tc.Want.Status)
	}
	if code < 300 {
		return
	}
	e := decodeError(t, raw)
	if e.Error.Code != tc.Want.Code {
		t.Errorf("code %q, want %q (%s)", e.Error.Code, tc.Want.Code, raw)
	}
	var got []sharedProblem
	if d := e.Error.Details; d != nil && d.Fields != nil {
		for _, f := range *d.Fields {
			got = append(got, sharedProblem{Field: f.Field, Problem: f.Problem})
		}
	}
	var want []sharedProblem
	if tc.Want.Problems != nil {
		want = *tc.Want.Problems
	}
	if !sameProblemSet(got, want) {
		t.Errorf("problems %v, want %v", got, want)
	}
}

// sameProblemSet compares field problems as sets (order is not part of the
// contract).
func sameProblemSet(a, b []sharedProblem) bool {
	key := func(ps []sharedProblem) []string {
		ks := make([]string, 0, len(ps))
		for _, p := range ps {
			ks = append(ks, p.Field+" "+p.Problem)
		}
		slices.Sort(ks)
		return slices.Compact(ks)
	}
	return len(a) == len(b) && slices.Equal(key(a), key(b))
}

// Verifies: CON-SYS-001: the request case table covers node-api.yaml. Every
// operation with a parameter or a body has a case file; every file names an
// operation with its method and path, and every case is well formed
// (README.md "Operation file").
func TestSharedNodeAPICasesCoverContract(t *testing.T) {
	doc := loadNodeContract(t).Doc
	ops, setups := loadSharedCases(t)
	byID := map[string]sharedOperation{}
	for _, op := range ops {
		byID[op.OperationID] = op
	}
	known := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, o := range item.Operations() {
			known[o.OperationID] = true
			needs := len(o.Parameters) > 0 || len(item.Parameters) > 0 || o.RequestBody != nil
			op, ok := byID[o.OperationID]
			switch {
			case !ok && needs:
				t.Errorf("%s takes parameters or a body but has no file in %s", o.OperationID, sharedCasesDir)
			case ok && (op.Method != method || op.Path != path):
				t.Errorf("%s: file says %s %s, node-api.yaml %s %s", o.OperationID, op.Method, op.Path, method, path)
			}
		}
	}
	for _, op := range ops {
		if !known[op.OperationID] {
			t.Errorf("file for unknown operation %q", op.OperationID)
		}
		seen := map[string]bool{}
		for _, tc := range op.Cases {
			if err := checkSharedCase(tc, setups); err != nil || seen[tc.Name] {
				t.Errorf("%s case %q: %v (or a repeated name)", op.OperationID, tc.Name, err)
			}
			seen[tc.Name] = true
		}
	}
}

func hasSetup(setups map[string]sharedSetup, name string) bool {
	_, ok := setups[name]
	return ok
}

func checkSharedCase(tc sharedCase, setups map[string]sharedSetup) error {
	switch {
	case tc.Name == "":
		return fmt.Errorf("no name")
	case !hasSetup(setups, cmp.Or(tc.Setup, "idle")):
		return fmt.Errorf("unknown setup %q", tc.Setup)
	case tc.RawBody != nil && len(tc.Body) > 0:
		return fmt.Errorf("both body and rawBody")
	case string(tc.Body) == "null":
		return fmt.Errorf("a null body is written as rawBody")
	case (tc.Want.Status >= 300) != (tc.Want.Code != ""):
		return fmt.Errorf("code %q with status %d", tc.Want.Code, tc.Want.Status)
	case (tc.Want.Code == codeValidationFailed) != (tc.Want.Problems != nil):
		return fmt.Errorf("problems must be given exactly for validation_failed")
	}
	return nil
}
