package main

import (
	"strings"
	"testing"
)

func TestCheckDocument(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want []string // substrings, one per expected problem; nil means no problems
	}{
		{
			name: "valid operation",
			doc: `
paths:
  /a:
    get:
      x-motif-authorization: {kind: public}
      x-motif-requirements: [FR-AUTH-001]
    parameters: []`,
		},
		{
			name: "missing extensions",
			doc: `
paths:
  /a:
    post:
      operationId: x`,
			want: []string{"post /a: missing x-motif-authorization", "post /a: missing x-motif-requirements"},
		},
		{
			name: "custom without rule and empty requirements",
			doc: `
paths:
  /a:
    delete:
      x-motif-authorization: {kind: custom}
      x-motif-requirements: []`,
			want: []string{"kind custom needs a rule", "must list at least one ID"},
		},
		{
			name: "authorization without kind",
			doc: `
paths:
  /a:
    get:
      x-motif-authorization: {rule: x}
      x-motif-requirements: [A]`,
			want: []string{"has no kind"},
		},
		{
			name: "valid error catalogue",
			doc: `
components:
  schemas:
    ErrorCode:
      oneOf:
        - const: a
          x-motif-status: 400
        - const: b
          x-motif-status: 503`,
		},
		{
			name: "error catalogue defects",
			doc: `
components:
  schemas:
    ErrorCode:
      oneOf:
        - const: a
          x-motif-status: 400
        - const: a
          x-motif-status: 404
        - const: b
        - const: c
          x-motif-status: "404"
        - const: d
          x-motif-status: 200
        - description: no const`,
			want: []string{
				"ErrorCode a: duplicate, first defined on line 6",
				"ErrorCode b: has 0 x-motif-status values",
				`ErrorCode c: x-motif-status "404" must be an integer`,
				`ErrorCode d: x-motif-status "200" must be an integer`,
				"ErrorCode: entry without const",
			},
		},
		{
			name: "invalid YAML",
			doc:  "paths: [",
			want: []string{"invalid YAML"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkDocument("doc.yaml", []byte(tt.doc))
			if len(got) != len(tt.want) {
				t.Fatalf("got %d problems, want %d:\n%s", len(got), len(tt.want), strings.Join(got, "\n"))
			}
			for i, w := range tt.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}
