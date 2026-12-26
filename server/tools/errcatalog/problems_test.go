package main

import (
	"reflect"
	"strings"
	"testing"
)

// Verifies: IR-SEC-003
func TestSplitProblemLists(t *testing.T) {
	desc := "Short machine-readable problem (1.6.1). The central server (App and Client API) sends:\n" +
		"`required` (missing), `too_short` and\n`too_long`.\nA speaker node (Node API) sends: `required`, `invalid_type`.\n" +
		"A client treats an unknown value as a generic problem of the field, for example `other`."
	server, node, err := splitProblemLists(desc)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"required", "too_short", "too_long"}; !reflect.DeepEqual(server, want) {
		t.Errorf("server = %v, want %v", server, want)
	}
	if want := []string{"required", "invalid_type"}; !reflect.DeepEqual(node, want) {
		t.Errorf("node = %v, want %v", node, want)
	}
	if _, _, err := splitProblemLists("A speaker node (Node API) sends: `required`."); err == nil {
		t.Error("a description without the server's sentence: no error")
	}
}

// Verifies: IR-SEC-003
func TestCompareProblems(t *testing.T) {
	sent := map[string]string{"required": "a.go:1", "extra": "b.go:2"}
	got := compareProblems("the node agent", []string{"required", "missing", "required"}, sent)
	want := []string{
		`problem value "required" is listed twice for the node agent`,
		`problem value "extra" is sent by the node agent at b.go:2 but not listed`,
		`problem value "missing" is listed for the node agent in ErrorDetails.fields[].problem of common.yaml but the node agent never sends it`,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d messages, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("message %d = %q, want it to contain %q", i, got[i], want[i])
		}
	}
}

// Verifies: IR-SEC-003
func TestSentProblems(t *testing.T) {
	m, err := loadNodeAgent("testdata/problems")
	if err != nil {
		t.Fatal(err)
	}
	sent, unseen := sentProblems(m)
	var values []string
	for v := range sent {
		values = append(values, v)
	}
	want := map[string]bool{"literal": true, "required": true, "too_short": true, "too_long": true}
	if len(sent) != len(want) {
		t.Errorf("sent = %v, want the keys of %v", values, want)
	}
	for v := range want {
		if _, ok := sent[v]; !ok {
			t.Errorf("value %q not found in %v", v, values)
		}
	}
	if len(unseen) != 1 || !strings.Contains(unseen[0], "problems.go:35: a problem value that is not a constant") {
		t.Errorf("unseen = %q, want one message for the dynamic value at problems.go:35", unseen)
	}
}
