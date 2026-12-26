package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
)

// Verifies: FR-AUTH-008, D-105, D-108 (listAvatars answers the set in
// display order with English labels), NFR-PERM-001 (no credential 401)
func TestListAvatars(t *testing.T) {
	f := newRulesFixture(t)
	resp := do(t, f.c, "GET", f.srv.URL+"/api/v1/avatars", "", cookie(access(aliceAccess)))
	checkAnswer(t, resp, 200, "")
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var list appapi.ListAvatars200JSONResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	want := []string{"cat", "dog", "fox", "bear", "panda", "rabbit", "owl", "penguin", "frog", "koala"}
	if len(list.Items) != len(want) {
		t.Fatalf("items = %+v, want %v", list.Items, want)
	}
	for i, it := range list.Items {
		if it.Key != want[i] || it.Label == "" {
			t.Errorf("item %d = %+v, want key %q with a label", i, it, want[i])
		}
	}
	if list.Items[0].Label != "Cat" || list.Items[9].Label != "Koala" {
		t.Errorf("labels = %+v", list.Items)
	}

	checkAnswer(t, do(t, f.c, "GET", f.srv.URL+"/api/v1/avatars", "", nil), 401, errcode.Unauthenticated)
}
