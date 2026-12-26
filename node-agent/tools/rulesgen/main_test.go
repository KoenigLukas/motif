package main

import (
	"strings"
	"testing"
)

const sampleDoc = `
components:
  schemas:
    Id: {type: string, format: uuid}
    Timestamp: {type: string, format: date-time}
    OutputId:
      type: string
      pattern: '^[A-Za-z0-9._:-]{1,64}$'
    Transport:
      type: object
      properties:
        host: {type: string, minLength: 1, maxLength: 253, pattern: '^[A-Za-z0-9.-]+$'}
        engine: {type: string, enum: [snapcast]}
        port: {type: integer, minimum: 1, maximum: 65535}
        output: {$ref: '#/components/schemas/OutputId'}
        trackId: {type: string, format: uuid, pattern: '^[0-9a-f-]{36}$'}
        tags: {type: array, maxItems: 4, items: {type: string, maxLength: 8}}
    Labels:
      type: array
      minItems: 1
      maxItems: 10
      items: {type: string, minLength: 1, maxLength: 100}
    Session:
      allOf:
        - $ref: '#/components/schemas/Transport'
        - type: object
          properties:
            volume: {type: integer, minimum: 0, maximum: 100}
            role: {type: string, enum: [output, capture]}
`

// Verifies: CON-SYS-002: the generated rules are the contract's patterns,
// UUID formats, bounds and enums, of members, array items and allOf parts; members and
// allOf parts behind $ref are left out, and a pattern Go cannot compile or an
// identifier generated twice fails the run.
func TestRenderRules(t *testing.T) {
	src, err := renderRules([]byte(sampleDoc), "sample.yaml", "sample")
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)
	for _, want := range []string{
		"var RuleId = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)",
		"var RuleTransportTrackId = regexp.MustCompile(`^[0-9a-f-]{36}$`)",
		"var RuleOutputId = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)",
		"var RuleTransportHost = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)",
		"const RuleTransportHostMaxLength = 253",
		`var RuleTransportEngineEnum = []string{"snapcast"}`,
		"const RuleTransportPortMaximum = 65535",
		"const RuleTransportTagsMaxItems = 4",
		"const RuleTransportTagsItemMaxLength = 8",
		"const RuleLabelsMinItems = 1",
		"const RuleLabelsMaxItems = 10",
		"const RuleLabelsItemMinLength = 1",
		"const RuleLabelsItemMaxLength = 100",
		"const RuleSessionVolumeMinimum = 0",
		"const RuleSessionVolumeMaximum = 100",
		`var RuleSessionRoleEnum = []string{"output", "capture"}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, ref := range []string{"RuleTransportOutput", "RuleSessionHost", "RuleTimestamp"} {
		if strings.Contains(got, ref) {
			t.Errorf("%s: a $ref member, an allOf part or another format got a rule:\n%s", ref, got)
		}
	}
	for name, doc := range map[string]string{
		"lookahead":  "components:\n  schemas:\n    X: {type: string, pattern: '^(?=a)a$'}\n",
		"name clash": "components:\n  schemas:\n    AB: {type: string, pattern: 'a'}\n    A:\n      properties:\n        b: {type: string, pattern: 'b'}\n",
	} {
		if _, err := renderRules([]byte(doc), "bad.yaml", "bad"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
