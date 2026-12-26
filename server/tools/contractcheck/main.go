// Command contractcheck enforces the motif-specific contract rules of ADR 0018
// that a generic OpenAPI linter does not know (CON-SYS-001, NFR-PERM-001,
// IR-SEC-003):
//
//   - every operation declares x-motif-authorization with a kind, and a rule
//     when the kind is "custom";
//   - every operation lists at least one ID in x-motif-requirements;
//   - every ErrorCode entry in common.yaml has a unique const and exactly one
//     integer x-motif-status between 400 and 599.
//
// Usage: go run ./tools/contractcheck [dir]   (default: contracts/openapi)
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

func main() {
	dir := "contracts/openapi"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	os.Exit(run(dir, os.Stdout, os.Stderr))
}

func run(dir string, stdout, stderr io.Writer) int {
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil || len(files) == 0 {
		_, _ = fmt.Fprintf(stderr, "contractcheck: no OpenAPI documents in %s\n", dir)
		return 2
	}
	sort.Strings(files)
	var problems []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "contractcheck: %v\n", err)
			return 2
		}
		problems = append(problems, checkDocument(filepath.ToSlash(f), data)...)
	}
	for _, p := range problems {
		_, _ = fmt.Fprintln(stderr, p)
	}
	if len(problems) > 0 {
		_, _ = fmt.Fprintf(stderr, "contractcheck: %d problem(s)\n", len(problems))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "contractcheck: %d document(s) OK\n", len(files))
	return 0
}

var httpMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"patch": true, "head": true, "options": true, "trace": true,
}

// checkDocument returns one "file:line: message" entry per rule violation.
func checkDocument(name string, data []byte) []string {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return []string{fmt.Sprintf("%s: invalid YAML: %v", name, err)}
	}
	if len(doc.Content) == 0 {
		return []string{fmt.Sprintf("%s: empty document", name)}
	}
	root := doc.Content[0]
	var out []string
	report := func(n *yaml.Node, format string, args ...any) {
		out = append(out, fmt.Sprintf("%s:%d: %s", name, n.Line, fmt.Sprintf(format, args...)))
	}

	if paths := get(root, "paths"); paths != nil {
		for i := 0; i+1 < len(paths.Content); i += 2 {
			path, item := paths.Content[i].Value, paths.Content[i+1]
			for j := 0; j+1 < len(item.Content); j += 2 {
				method, op := item.Content[j].Value, item.Content[j+1]
				if !httpMethods[method] {
					continue
				}
				checkOperation(op, method+" "+path, report)
			}
		}
	}

	if codes := get(get(get(root, "components"), "schemas"), "ErrorCode"); codes != nil {
		checkErrorCodes(codes, report)
	}
	return out
}

func checkOperation(op *yaml.Node, label string, report func(*yaml.Node, string, ...any)) {
	auth := get(op, "x-motif-authorization")
	switch {
	case auth == nil:
		report(op, "%s: missing x-motif-authorization", label)
	case auth.Kind != yaml.MappingNode:
		report(auth, "%s: x-motif-authorization must be a mapping with a kind", label)
	default:
		kind := get(auth, "kind")
		if kind == nil || kind.Kind != yaml.ScalarNode || kind.Value == "" {
			report(auth, "%s: x-motif-authorization has no kind", label)
		} else if kind.Value == "custom" {
			if rule := get(auth, "rule"); rule == nil || rule.Value == "" {
				report(auth, "%s: x-motif-authorization kind custom needs a rule", label)
			}
		}
	}

	reqs := get(op, "x-motif-requirements")
	switch {
	case reqs == nil:
		report(op, "%s: missing x-motif-requirements", label)
	case reqs.Kind != yaml.SequenceNode || len(reqs.Content) == 0:
		report(reqs, "%s: x-motif-requirements must list at least one ID", label)
	}
}

func checkErrorCodes(codes *yaml.Node, report func(*yaml.Node, string, ...any)) {
	oneOf := get(codes, "oneOf")
	if oneOf == nil || oneOf.Kind != yaml.SequenceNode || len(oneOf.Content) == 0 {
		report(codes, "ErrorCode: expected a non-empty oneOf list")
		return
	}
	seen := map[string]int{}
	for _, entry := range oneOf.Content {
		c := get(entry, "const")
		if c == nil || c.Value == "" {
			report(entry, "ErrorCode: entry without const")
			continue
		}
		if line, dup := seen[c.Value]; dup {
			report(c, "ErrorCode %s: duplicate, first defined on line %d", c.Value, line)
		}
		seen[c.Value] = c.Line

		var statuses []*yaml.Node
		for i := 0; i+1 < len(entry.Content); i += 2 {
			if entry.Content[i].Value == "x-motif-status" {
				statuses = append(statuses, entry.Content[i+1])
			}
		}
		if len(statuses) != 1 {
			report(entry, "ErrorCode %s: has %d x-motif-status values, want exactly 1", c.Value, len(statuses))
			continue
		}
		var status int
		if s := statuses[0]; s.Tag != "!!int" || s.Decode(&status) != nil || status < 400 || status > 599 {
			report(s, "ErrorCode %s: x-motif-status %q must be an integer from 400 to 599", c.Value, s.Value)
		}
	}
}

// get returns the value node of key in mapping n, or nil.
func get(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
