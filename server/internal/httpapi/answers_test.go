package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// detailed is the error envelope with its details.
type detailed struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details *struct {
			Fields            []fieldJSON `json:"fields"`
			RetryAfterSeconds *int        `json:"retryAfterSeconds"`
		} `json:"details"`
	} `json:"error"`
}

type fieldJSON struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

func decodeDetailed(t *testing.T, body []byte) detailed {
	t.Helper()
	var d detailed
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatalf("not the envelope: %v: %s", err, body)
	}
	return d
}

// validation_failed answers name every field at fault in details.fields,
// as the catalogue says (common.yaml ErrorDetails).
//
// Verifies: IR-SEC-001 (error envelope with details), FR-AUTH-003 (login
// input bounds)
func TestValidationFailedNamesTheFields(t *testing.T) {
	srv, _ := tlsServer(t, NewBrowser(BrowserOptions{DB: fakePinger{}, Origin: testOrigin, Logger: discard()}), "", nil)
	loose := newClient(t, srv, "")
	loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, loose.Transport, contracttest.Answers)
	long := strings.Repeat("a", 65)
	tests := []struct {
		name, path, body string
		want             []fieldJSON
	}{
		{"login without password", "/api/v1/auth/login", `{"username":"alice"}`, []fieldJSON{{"/password", "required"}}},
		{"login with empty members", "/api/v1/auth/login", `{"username":"","password":""}`, []fieldJSON{{"/username", "required"}, {"/password", "required"}}},
		{"login with overlong members", "/api/v1/auth/login", `{"username":"` + long + `","password":"` + strings.Repeat("p", 257) + `"}`, []fieldJSON{{"/username", "too_long"}, {"/password", "too_long"}}},
		{"unknown member", "/api/v1/auth/login", `{"username":"a","password":"b","remember":true}`, []fieldJSON{{"/remember", "unknown_member"}}},
		{"null character", "/api/v1/auth/login", `{"username":"a\u0000","password":"b"}`, []fieldJSON{{"/username", "invalid_format"}}},
		{"unknown member with escaped name", "/api/v1/auth/login", `{"username":"a","password":"b","a/b~c":1}`, []fieldJSON{{"/a~1b~0c", "unknown_member"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkFields(t, do(t, loose, "POST", srv.URL+tc.path, tc.body, stateChanging("")), tc.want)
		})
	}
	// A body where the operation takes none, behind a session (the body is
	// read after the rule, so the fake session store admits the caller).
	f := newFixture(t, config.Requests{})
	checkFields(t, do(t, f.loose, "POST", f.srv.URL+"/api/v1/auth/logout", `{}`, stateChanging(access(aliceAccess))), []fieldJSON{{"", "not_allowed"}})
}

func checkFields(t *testing.T, resp *http.Response, want []fieldJSON) {
	t.Helper()
	if resp.StatusCode != 400 {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	d := decodeDetailed(t, raw)
	if d.Error.Code != string(errcode.ValidationFailed) || d.Error.Details == nil || !reflect.DeepEqual(d.Error.Details.Fields, want) {
		t.Errorf("answer = %s, want validation_failed with fields %v", raw, want)
	}
}
