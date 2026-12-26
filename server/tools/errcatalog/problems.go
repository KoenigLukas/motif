package main

// The problem-values check (FEAT-103): the values of ErrorDetails.fields[].problem
// that the description in common.yaml lists for the central server and for a
// speaker node must be exactly the values that the server's and the node
// agent's shipped code send.
//
// A problem carrier is a struct with a field Field and a string field Problem:
// the generated ErrorDetails item, the node agent's fieldProblem and the
// server's FieldProblem. A value counts as sent when a constant string is
// stored in the Problem field of a carrier (a composite literal or an
// assignment). A conversion string(x) of a value of a named string type counts
// as sending every non-empty constant of that type, and copying one carrier's
// Problem into another forwards a value already counted. Any other value fails
// the check, because the scan cannot see it: send a constant.

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
	"gopkg.in/yaml.v3"
)

// The sentences of the description that open and close the two lists.
const (
	serverListStart = "The central server (App and Client API) sends:"
	nodeListStart   = "A speaker node (Node API) sends:"
	listsEnd        = "A client treats an unknown value"
)

var problemValue = regexp.MustCompile("`([a-z][a-z_]*)`")

// problemLists reads the server's and the node's problem values from the
// description of ErrorDetails.fields[].problem in the OpenAPI document at path.
func problemLists(path string) (server, node []string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read catalogue: %w", err)
	}
	var doc struct {
		Components struct {
			Schemas struct {
				ErrorDetails struct {
					Properties struct {
						Fields struct {
							Items struct {
								Properties struct {
									Problem struct {
										Description string `yaml:"description"`
									} `yaml:"problem"`
								} `yaml:"properties"`
							} `yaml:"items"`
						} `yaml:"fields"`
					} `yaml:"properties"`
				} `yaml:"ErrorDetails"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return splitProblemLists(doc.Components.Schemas.ErrorDetails.Properties.Fields.Items.Properties.Problem.Description)
}

// splitProblemLists returns the back-quoted values between the opening
// sentence of each list and the next one.
func splitProblemLists(desc string) (server, node []string, err error) {
	desc = strings.Join(strings.Fields(desc), " ")
	s := strings.Index(desc, serverListStart)
	n := strings.Index(desc, nodeListStart)
	e := strings.Index(desc, listsEnd)
	if s < 0 || n < s || e < n {
		return nil, nil, errors.New("the description of ErrorDetails.fields[].problem no longer has the sentences \"" +
			serverListStart + "\", \"" + nodeListStart + "\" and \"" + listsEnd + "\" in this order; update tools/errcatalog/problems.go")
	}
	return backQuoted(desc[s:n]), backQuoted(desc[n:e]), nil
}

func backQuoted(s string) []string {
	var out []string
	for _, m := range problemValue.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// sentProblems returns each problem value the packages of m send, with the
// position of its first use, plus one message per value the scan cannot see.
// Packages that do not type-check are left to the error-code scan, which
// reports them.
func sentProblems(m loaded) (sent map[string]string, problems []string) {
	sent = map[string]string{}
	for _, p := range m.pkgs {
		if len(p.Errors) > 0 {
			continue
		}
		for _, file := range p.Syntax {
			if !isGenerated(file) {
				problems = append(problems, scanProblemFile(p, file, m.absRoot, sent)...)
			}
		}
	}
	return sent, problems
}

func scanProblemFile(p *packages.Package, file *ast.File, absRoot string, sent map[string]string) []string {
	var problems []string
	position := func(pos token.Pos) string { return relPosition(p.Fset, pos, absRoot) }
	record := func(value ast.Expr) {
		if sel, ok := value.(*ast.SelectorExpr); ok && sel.Sel.Name == "Problem" {
			if st, ok := underlyingStruct(p.TypesInfo.TypeOf(sel.X)); ok && isProblemCarrier(st) {
				return // a copy from another carrier
			}
		}
		values, ok := constantStrings(p.TypesInfo, value)
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: a problem value that is not a constant; send a constant so the problem-values check can see it", position(value.Pos())))
			return
		}
		for _, v := range values {
			if _, seen := sent[v]; !seen {
				sent[v] = position(value.Pos())
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			st, ok := underlyingStruct(p.TypesInfo.TypeOf(n))
			if !ok || !isProblemCarrier(st) {
				return true
			}
			for _, elt := range n.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if ok && identOf(kv.Key) != nil && identOf(kv.Key).Name == "Problem" {
					record(kv.Value)
				}
			}
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				sel, ok := lhs.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Problem" || len(n.Rhs) != len(n.Lhs) {
					continue
				}
				if st, ok := underlyingStruct(p.TypesInfo.TypeOf(sel.X)); ok && isProblemCarrier(st) {
					record(n.Rhs[i])
				}
			}
		}
		return true
	})
	return problems
}

// constantStrings returns the string values expr can have: its own constant
// value, or for string(x) with x of a named string type, every non-empty
// constant of that type in the type's package.
func constantStrings(info *types.Info, expr ast.Expr) ([]string, bool) {
	if tv, ok := info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
		return []string{constant.StringVal(tv.Value)}, true
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return nil, false
	}
	if tv, ok := info.Types[call.Fun]; !ok || !tv.IsType() {
		return nil, false
	}
	named, ok := info.TypeOf(call.Args[0]).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return nil, false
	}
	if b, ok := named.Underlying().(*types.Basic); !ok || b.Kind() != types.String {
		return nil, false
	}
	var out []string
	scope := named.Obj().Pkg().Scope()
	for _, name := range scope.Names() {
		c, ok := scope.Lookup(name).(*types.Const)
		if ok && types.Identical(c.Type(), named) && constant.StringVal(c.Val()) != "" {
			out = append(out, constant.StringVal(c.Val()))
		}
	}
	return out, len(out) > 0
}

func underlyingStruct(t types.Type) (*types.Struct, bool) {
	if t == nil {
		return nil, false
	}
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
	}
	st, ok := t.Underlying().(*types.Struct)
	return st, ok
}

// isProblemCarrier reports whether st has a field Field and a field Problem
// whose type is a string.
func isProblemCarrier(st *types.Struct) bool {
	var field, problem bool
	for i := range st.NumFields() {
		switch f := st.Field(i); f.Name() {
		case "Field":
			field = true
		case "Problem":
			b, ok := f.Type().Underlying().(*types.Basic)
			problem = ok && b.Kind() == types.String
		}
	}
	return field && problem
}

// compareProblems returns one message per value that is listed for who but
// not sent, or sent but not listed.
func compareProblems(who string, listed []string, sent map[string]string) []string {
	var out []string
	inList := map[string]bool{}
	for _, v := range listed {
		if inList[v] {
			out = append(out, fmt.Sprintf("problem value %q is listed twice for %s in common.yaml", v, who))
		}
		inList[v] = true
	}
	var extra []string
	for v := range sent {
		if !inList[v] {
			extra = append(extra, v)
		}
	}
	sort.Strings(extra)
	for _, v := range extra {
		out = append(out, fmt.Sprintf("problem value %q is sent by %s at %s but not listed for it in ErrorDetails.fields[].problem of common.yaml", v, who, sent[v]))
	}
	for _, v := range listed {
		if _, ok := sent[v]; !ok {
			out = append(out, fmt.Sprintf("problem value %q is listed for %s in ErrorDetails.fields[].problem of common.yaml but %s never sends it", v, who, who))
		}
	}
	return out
}

// loadNodeAgent type-checks the node agent's shipped packages: everything but
// its generated contract code, its hardware checks and test helpers.
func loadNodeAgent(root string) (loaded, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return loaded{}, fmt.Errorf("scan %s: %w", root, err)
	}
	pkgs, err := loadPackages(absRoot, func(rel, name string) bool {
		return rel == "hardware" || strings.HasPrefix(rel, "hardware/") || skipPackage(rel, name, "internal/contract")
	})
	if err != nil {
		return loaded{}, err
	}
	var problems []string
	for _, p := range pkgs {
		for _, e := range p.Errors {
			problems = append(problems, fmt.Sprintf("%s: %s", p.PkgPath, e.Msg))
		}
	}
	if len(problems) > 0 {
		return loaded{}, fmt.Errorf("the node agent does not type-check, so its problem values cannot be checked: %s", strings.Join(problems, "; "))
	}
	return loaded{absRoot, pkgs}, nil
}
