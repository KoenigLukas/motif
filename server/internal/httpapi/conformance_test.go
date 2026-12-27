package httpapi

import (
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/clientapi"
	"github.com/KoenigLukas/motif/server/internal/contract/nodeapi"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// contractRoutes reads the operations of a contract with kin-openapi, not
// through the generated code, so the comparison is independent of the
// generators. It returns "METHOD /base/path" → operationId.
func contractRoutes(t *testing.T, name string) map[string]string {
	t.Helper()
	doc := contracttest.Load(t, name).OpenAPI()
	if len(doc.Servers) != 1 {
		t.Fatalf("%s: want exactly one server, got %d", name, len(doc.Servers))
	}
	base := strings.TrimSuffix(doc.Servers[0].URL, "/")
	out := map[string]string{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			out[strings.ToUpper(method)+" "+base+path] = op.OperationID
		}
	}
	return out
}

// TestContractConformance compares the routes registered on the browser and
// Client API listeners with the operations of app-api.yaml and
// client-api.yaml in both directions, by method and path template
// (IR-SYS-001, ADR 0018 `contract-conformance`). It fails naming every
// undocumented route and every unserved operation.
//
// This is route-level conformance only: it compares method and path templates,
// not schemas (the contract-validated API tests cover those), and an
// operation served by the router counts as served even when its handler is
// not implemented yet (see TestImplementedOperationsMatchContract).
//
// Verifies: IR-SYS-001 (route-level conformance: undocumented route fails the
// build; contract operation without a route fails the build; matching passes)
func TestContractConformance(t *testing.T) {
	tests := []struct {
		name     string
		contract string
		mux      *Mux
	}{
		{name: "browser listener", contract: "app-api.yaml", mux: NewBrowser(BrowserOptions{Logger: discard()})},
		{name: "Client API listener", contract: "client-api.yaml", mux: NewClient(ClientOptions{Logger: discard()})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if problems := conformance(contractRoutes(t, tc.contract), tc.mux.Routes()); len(problems) > 0 {
				t.Errorf("%s does not match %s:\n  %s", tc.name, tc.contract, strings.Join(problems, "\n  "))
			}
			// Besides the operations, each listener has only its fallback
			// route (bundle and not-found answer).
			if extra := tc.mux.ExtraRoutes(); !slices.Equal(extra, []string{"/"}) {
				t.Errorf("%s registers non-contract routes %v, want only the fallback /", tc.name, extra)
			}
		})
	}
}

// conformance lists the differences between the contract's operations and
// the registered routes.
func conformance(contract map[string]string, registered []string) []string {
	var problems []string
	seen := map[string]bool{}
	for _, r := range registered {
		if seen[r] {
			problems = append(problems, "route registered twice: "+r)
		}
		seen[r] = true
		if _, ok := contract[r]; !ok {
			problems = append(problems, "served but not in the contract: "+r)
		}
	}
	for r, id := range contract {
		if !seen[r] {
			problems = append(problems, "contract operation "+id+" ("+r+") is not served")
		}
	}
	sort.Strings(problems)
	return problems
}

// The check itself must catch both kinds of drift.
//
// Verifies: IR-SYS-001 (the check names the method and path, or the operation)
func TestConformanceReportsDrift(t *testing.T) {
	contract := map[string]string{"GET /api/v1/a": "getA", "POST /api/v1/b": "createB"}
	got := conformance(contract, []string{"GET /api/v1/a", "DELETE /api/v1/c"})
	want := []string{
		"contract operation createB (POST /api/v1/b) is not served",
		"served but not in the contract: DELETE /api/v1/c",
	}
	if !slices.Equal(got, want) {
		t.Errorf("conformance() = %q, want %q", got, want)
	}
	if got := conformance(contract, []string{"GET /api/v1/a", "POST /api/v1/b"}); len(got) != 0 {
		t.Errorf("matching routes reported %q", got)
	}
}

// The implemented-operation maps must name operations of the contract, and
// the operations still missing are reported. This is the hook for the
// "unimplemented contract operation fails the build" scenario of IR-SYS-001:
// it is non-failing on purpose (it only logs the missing operations) until
// every operation is implemented; then turn the t.Logf into t.Errorf. A map
// entry that names no contract operation fails already.
//
// Verifies: IR-SYS-001 (implemented operations match the contract; missing ones are reported)
func TestImplementedOperationsMatchContract(t *testing.T) {
	tests := []struct {
		contract    string
		implemented map[string]bool
	}{
		{"app-api.yaml", appImplemented},
		{"client-api.yaml", clientImplemented},
	}
	for _, tc := range tests {
		t.Run(tc.contract, func(t *testing.T) {
			ids := map[string]bool{}
			for _, id := range contractRoutes(t, tc.contract) {
				ids[id] = true
			}
			for id := range tc.implemented {
				if !ids[id] {
					t.Errorf("%s marks %q implemented, but the contract has no such operation", tc.contract, id)
				}
			}
			var missing []string
			for id := range ids {
				if !tc.implemented[id] {
					missing = append(missing, id)
				}
			}
			sort.Strings(missing)
			t.Logf("%s: %d of %d operations not implemented yet: %s", tc.contract, len(missing), len(ids), strings.Join(missing, ", "))
		})
	}
}

// The generated operation tables must agree with the contract and with the
// generated server interfaces, or the router would apply a rule to the wrong
// operation.
func TestOperationTables(t *testing.T) {
	tests := []struct {
		table    operations.API
		contract string
		iface    reflect.Type
	}{
		{operations.App, "app-api.yaml", reflect.TypeFor[appapi.StrictServerInterface]()},
		{operations.Client, "client-api.yaml", reflect.TypeFor[clientapi.StrictServerInterface]()},
		{operations.Node, "node-api.yaml", reflect.TypeFor[nodeapi.StrictServerInterface]()},
	}
	for _, tc := range tests {
		t.Run(tc.contract, func(t *testing.T) {
			doc := contracttest.Load(t, tc.contract).OpenAPI()
			routes := contractRoutes(t, tc.contract)
			if len(tc.table.Operations) != len(routes) || tc.iface.NumMethod() != len(routes) {
				t.Errorf("table has %d operations, interface %d methods, contract %d", len(tc.table.Operations), tc.iface.NumMethod(), len(routes))
			}
			for _, o := range tc.table.Operations {
				if routes[o.Pattern(tc.table.BasePath)] != o.ID {
					t.Errorf("table entry %s (%s) is not in the contract", o.ID, o.Pattern(tc.table.BasePath))
				}
				if _, ok := tc.iface.MethodByName(o.Handler); !ok {
					t.Errorf("table entry %s: no method %s in the generated server interface", o.ID, o.Handler)
				}
				op := doc.Paths.Find(o.Path).GetOperation(o.Method)
				raw, _ := op.Extensions["x-motif-authorization"].(map[string]any)
				if o.Authorization == nil || raw["kind"] != o.Authorization.Kind {
					t.Errorf("table entry %s: rule %+v, contract %v", o.ID, o.Authorization, raw)
				}
				security := doc.Security
				if op.Security != nil {
					security = *op.Security
				}
				names := map[string]bool{}
				for _, alternative := range security {
					for scheme := range alternative {
						names[scheme] = true
					}
				}
				if o.AccessCookie != names["accessCookie"] || o.DeviceToken != names["deviceToken"] {
					t.Errorf("table entry %s: access cookie %v, device token %v; contract security %v", o.ID, o.AccessCookie, o.DeviceToken, names)
				}
			}
		})
	}
}
