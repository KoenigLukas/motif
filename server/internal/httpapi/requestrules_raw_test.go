package httpapi

import (
	"maps"
	"slices"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// Verifies: NFR-SEC-001, FR-AUDIO-018 (uploadLibraryFile is the one stated
// exception to the JSON-only and 1 MiB request rules: the router's list of
// raw-body operations is exactly the operations whose request body is not
// application/json)
func TestRawBodyOperationsMatchTheContract(t *testing.T) {
	doc := contracttest.Load(t, "app-api.yaml").OpenAPI()
	var want []string
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}
			content := op.RequestBody.Value.Content
			if _, json := content["application/json"]; !json || len(content) != 1 {
				want = append(want, op.OperationID)
			}
		}
	}
	slices.Sort(want)
	got := slices.Sorted(maps.Keys(rawBodyOperations))
	if !slices.Equal(got, want) {
		t.Errorf("rawBodyOperations = %v, want the non-JSON request bodies of the contract %v", got, want)
	}
	if !slices.Equal(want, []string{"uploadLibraryFile"}) {
		t.Errorf("non-JSON request bodies = %v, want only uploadLibraryFile (\"Request rules\")", want)
	}
}
