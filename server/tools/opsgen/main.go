// Command opsgen generates the operation tables of the motif HTTP APIs
// (package operations) from the OpenAPI documents in contracts/openapi
// (ADR 0019, NFR-PERM-001). oapi-codegen does not carry the
// x-motif-authorization extension into Go, so the server could not otherwise
// register an operation together with its declared rule.
//
// For each of the App, Client and Node API it writes the base path and, per
// operation, the operationId, the method name in the generated server
// interfaces, the HTTP method, the path template, the x-motif-authorization
// rule (nil when the contract declares none, which the router answers with
// 403 forbidden) and whether its security accepts the access cookie and a
// device token (ADR 0161). It also writes Unimplemented strict servers for the App and
// Client API whose every method returns ErrNotImplemented, so the server only
// implements the operations it serves.
//
// Usage: go run ./tools/opsgen [-contracts ../contracts/openapi] [-out internal/contract/operations]
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// api names one generated table.
type api struct {
	Var     string // Go variable name in package operations
	File    string // document name in contracts/openapi
	Package string // oapi-codegen package of the API, for the Unimplemented server
	Stub    bool   // generate an Unimplemented strict server
}

var apis = []api{
	{Var: "App", File: "app-api.yaml", Package: "appapi", Stub: true},
	{Var: "Client", File: "client-api.yaml", Package: "clientapi", Stub: true},
	{Var: "Node", File: "node-api.yaml", Package: "nodeapi"},
}

const modulePath = "github.com/KoenigLukas/motif/server"

func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("opsgen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("contracts", "../contracts/openapi", "directory holding the OpenAPI documents")
	out := fs.String("out", "internal/contract/operations", "directory of the generated package")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	docs := make([]document, 0, len(apis))
	for _, a := range apis {
		data, err := os.ReadFile(filepath.Join(*dir, a.File))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "opsgen: %v\n", err)
			return 1
		}
		doc, err := parse(a, data)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "opsgen: %s: %v\n", a.File, err)
			return 1
		}
		docs = append(docs, doc)
	}
	tables, err := generateTables(docs)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "opsgen: %v\n", err)
		return 1
	}
	stubs, err := generateStubs(docs)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "opsgen: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(*out, 0o750); err != nil {
		_, _ = fmt.Fprintf(stderr, "opsgen: %v\n", err)
		return 1
	}
	for name, src := range map[string][]byte{"operations.gen.go": tables, "unimplemented.gen.go": stubs} {
		if err := os.WriteFile(filepath.Join(*out, name), src, 0o600); err != nil {
			_, _ = fmt.Fprintf(stderr, "opsgen: %v\n", err)
			return 1
		}
	}
	return 0
}

// document is one parsed API.
type document struct {
	API      api
	BasePath string
	Ops      []operation
}

type operation struct {
	ID      string
	Handler string
	Method  string // upper case, as net/http names it
	Path    string
	Auth    *authorization
	// AccessCookie and DeviceToken report whether the operation's security,
	// or the document's where it has none of its own, names the scheme.
	AccessCookie bool
	DeviceToken  bool
}

type authorization struct {
	Kind string
	Rule string
}

var httpMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"patch": true, "head": true, "options": true, "trace": true,
}

func parse(a api, data []byte) (document, error) {
	var raw struct {
		Servers []struct {
			URL string `yaml:"url"`
		} `yaml:"servers"`
		Security security                        `yaml:"security"`
		Paths    map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return document{}, fmt.Errorf("invalid YAML: %w", err)
	}
	if len(raw.Servers) != 1 || !strings.HasPrefix(raw.Servers[0].URL, "/") {
		return document{}, errors.New("need exactly one server with a relative URL (the base path)")
	}
	doc := document{API: a, BasePath: strings.TrimSuffix(raw.Servers[0].URL, "/")}
	seen := map[string]bool{}
	for path, item := range raw.Paths {
		for method, node := range item {
			if !httpMethods[method] {
				continue // path-level parameters, summary, ...
			}
			var op struct {
				OperationID string         `yaml:"operationId"`
				Auth        *authorization `yaml:"x-motif-authorization"`
				Security    *security      `yaml:"security"`
			}
			if err := node.Decode(&op); err != nil {
				return document{}, fmt.Errorf("%s %s: %w", method, path, err)
			}
			handler, err := goName(op.OperationID)
			if err != nil {
				return document{}, fmt.Errorf("%s %s: %w", method, path, err)
			}
			if seen[op.OperationID] {
				return document{}, fmt.Errorf("operationId %s is used twice", op.OperationID)
			}
			seen[op.OperationID] = true
			if op.Auth != nil && op.Auth.Kind == "" {
				op.Auth = nil // a rule without a kind is no rule: deny by default
			}
			sec := raw.Security
			if op.Security != nil {
				sec = *op.Security
			}
			doc.Ops = append(doc.Ops, operation{
				ID: op.OperationID, Handler: handler, Method: strings.ToUpper(method), Path: path, Auth: op.Auth,
				AccessCookie: sec.accepts("accessCookie"), DeviceToken: sec.accepts("deviceToken"),
			})
		}
	}
	sort.Slice(doc.Ops, func(i, j int) bool {
		if doc.Ops[i].Path != doc.Ops[j].Path {
			return doc.Ops[i].Path < doc.Ops[j].Path
		}
		return doc.Ops[i].Method < doc.Ops[j].Method
	})
	return doc, nil
}

// security is a security requirement list: its entries are alternatives.
type security []map[string]yaml.Node

// accepts reports whether the scheme alone satisfies the list. An entry that
// asks for a second scheme as well does not count: the router checks one.
func (s security) accepts(scheme string) bool {
	for _, alternative := range s {
		if _, ok := alternative[scheme]; ok && len(alternative) == 1 {
			return true
		}
	}
	return false
}

// UnmarshalYAML reads the kind and the rule and ignores other members.
func (a *authorization) UnmarshalYAML(n *yaml.Node) error {
	var v struct {
		Kind string `yaml:"kind"`
		Rule string `yaml:"rule"`
	}
	if err := n.Decode(&v); err != nil {
		return fmt.Errorf("x-motif-authorization: %w", err)
	}
	a.Kind, a.Rule = v.Kind, strings.Join(strings.Fields(v.Rule), " ")
	return nil
}

// goName is the method name oapi-codegen gives an operationId made of ASCII
// letters and digits: the first letter in upper case.
func goName(id string) (string, error) {
	if id == "" {
		return "", errors.New("missing operationId")
	}
	for i, r := range id {
		letter, digit := unicode.IsLetter(r), i > 0 && unicode.IsDigit(r)
		if r > unicode.MaxASCII || (!letter && !digit) {
			return "", fmt.Errorf("operationId %q must be ASCII letters and digits", id)
		}
	}
	return strings.ToUpper(id[:1]) + id[1:], nil
}

func generateTables(docs []document) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`// Code generated by tools/opsgen from contracts/openapi/{app,client,node}-api.yaml. DO NOT EDIT.

// Package operations lists the operations of the motif HTTP APIs with their
// declared x-motif-authorization rule (NFR-PERM-001, ADR 0019). The server's
// router registers an operation only together with its rule; an operation
// without one is answered 403 forbidden for every caller.
package operations

// Authorization is an operation's x-motif-authorization rule.
type Authorization struct {
	// Kind is the rule kind as the contract names it, for example "public",
	// "admin", "use:speaker", "node_key" or "custom".
	Kind string
	// Rule is the prose rule of kind "custom", empty otherwise.
	Rule string
}

// Operation is one operation of an API document.
type Operation struct {
	// ID is the operationId of the contract.
	ID string
	// Handler is the method name in the generated server interfaces.
	Handler string
	// Method is the HTTP method, for example "GET".
	Method string
	// Path is the path template relative to the base path.
	Path string
	// Authorization is nil when the contract declares no rule.
	Authorization *Authorization
	// AccessCookie: the operation accepts the session's access cookie.
	AccessCookie bool
	// DeviceToken: the operation accepts a device token (ADR 0161).
	DeviceToken bool
}

// Pattern is the net/http ServeMux pattern the generated std-http handler
// registers for the operation under basePath.
func (o Operation) Pattern(basePath string) string { return o.Method + " " + basePath + o.Path }

// API is the operation table of one API document.
type API struct {
	// Name is the contract file name, for example "app-api.yaml".
	Name string
	// BasePath is the URL of the document's single server, for example "/api/v1".
	BasePath string
	// Operations are sorted by path and method.
	Operations []Operation
}

// ByPattern returns the operation registered under the ServeMux pattern.
func (a API) ByPattern(pattern string) (Operation, bool) {
	for _, o := range a.Operations {
		if o.Pattern(a.BasePath) == pattern {
			return o, true
		}
	}
	return Operation{}, false
}

// ByID returns the operation with the operationId.
func (a API) ByID(id string) (Operation, bool) {
	for _, o := range a.Operations {
		if o.ID == id {
			return o, true
		}
	}
	return Operation{}, false
}
`)
	for _, d := range docs {
		fmt.Fprintf(&b, "\n// %s is the operation table of %s.\nvar %s = API{\n\tName: %q,\n\tBasePath: %q,\n\tOperations: []Operation{\n",
			d.API.Var, d.API.File, d.API.Var, d.API.File, d.BasePath)
		for _, o := range d.Ops {
			auth := "nil"
			if o.Auth != nil {
				auth = fmt.Sprintf("&Authorization{Kind: %q, Rule: %q}", o.Auth.Kind, o.Auth.Rule)
			}
			if o.AccessCookie {
				auth += ", AccessCookie: true"
			}
			if o.DeviceToken {
				auth += ", DeviceToken: true"
			}
			fmt.Fprintf(&b, "\t\t{ID: %q, Handler: %q, Method: %q, Path: %q, Authorization: %s},\n",
				o.ID, o.Handler, o.Method, o.Path, auth)
		}
		b.WriteString("\t},\n}\n")
	}
	return formatSource(b.Bytes())
}

func generateStubs(docs []document) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by tools/opsgen from contracts/openapi/{app,client}-api.yaml. DO NOT EDIT.\n\npackage operations\n\nimport (\n\t\"context\"\n\t\"errors\"\n\n")
	for _, d := range docs {
		if d.API.Stub {
			fmt.Fprintf(&b, "\t%q\n", modulePath+"/internal/contract/"+d.API.Package)
		}
	}
	b.WriteString(")\n\n// ErrNotImplemented is returned by every method of the Unimplemented servers.\nvar ErrNotImplemented = errors.New(\"operation not implemented\")\n")
	for _, d := range docs {
		if !d.API.Stub {
			continue
		}
		name := "Unimplemented" + d.API.Var
		fmt.Fprintf(&b, "\n// %s implements %s.StrictServerInterface; every method returns\n// ErrNotImplemented. The server embeds it and overrides the operations it serves.\ntype %s struct{}\n\nvar _ %s.StrictServerInterface = %s{}\n",
			name, d.API.Package, name, d.API.Package, name)
		ops := append([]operation(nil), d.Ops...)
		sort.Slice(ops, func(i, j int) bool { return ops[i].Handler < ops[j].Handler })
		for _, o := range ops {
			fmt.Fprintf(&b, "\n// %s answers ErrNotImplemented (%s %s).\nfunc (%s) %s(context.Context, %s.%sRequestObject) (%s.%sResponseObject, error) {\n\treturn nil, ErrNotImplemented\n}\n",
				o.Handler, o.Method, o.Path, name, o.Handler, d.API.Package, o.Handler, d.API.Package, o.Handler)
		}
	}
	return formatSource(b.Bytes())
}

func formatSource(src []byte) ([]byte, error) {
	out, err := format.Source(src)
	if err != nil {
		return nil, fmt.Errorf("format generated code: %w", err)
	}
	return out, nil
}
