package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

const (
	// errcodeSuffix and commonSuffix identify the generated packages by import path.
	errcodeSuffix = "/internal/contract/errcode"
	commonSuffix  = "/internal/contract/common"
)

var generatedHeader = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

// skipPackage reports whether a package is outside the scan: generated
// contract code, build tools, the node simulator (never shipped, ADR 0027) and
// test-helper packages. rel is the slash path of the package directory
// relative to the module root.
func skipPackage(rel, name, contractDir string) bool {
	switch {
	case rel == "tools" || strings.HasPrefix(rel, "tools/"):
		return true
	case rel == "node-sim" || strings.HasPrefix(rel, "node-sim/"):
		return true
	case rel == contractDir || strings.HasPrefix(rel, contractDir+"/"):
		return true
	case strings.HasSuffix(name, "test") || strings.HasSuffix(name, "testutil"):
		return true
	}
	for _, elem := range strings.Split(rel, "/") {
		if elem == "testdata" || elem == "testutil" || (elem != "." && strings.HasPrefix(elem, ".")) || elem == "node_modules" || elem == "dist" {
			return true
		}
	}
	return false
}

// scan type-checks the module's own packages and returns, for every
// errcode.<Name> they reference, the position of its first reference, plus one
// message per violation of the rule "error codes come only from the generated
// constants" (IR-SEC-002), and the packages it checked with the absolute root.
func scan(root, pkg string) (used map[string]string, problems []string, checked loaded, err error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, loaded{}, fmt.Errorf("scan %s: %w", root, err)
	}
	contractDir := filepath.ToSlash(filepath.Dir(pkg))
	pkgs, err := loadPackages(absRoot, func(rel, name string) bool { return skipPackage(rel, name, contractDir) })
	if err != nil {
		return nil, nil, loaded{}, err
	}

	used = map[string]string{}
	for _, p := range pkgs {
		for _, e := range p.Errors {
			problems = append(problems, fmt.Sprintf("%s does not type-check, so its error codes cannot be checked: %s", p.PkgPath, e.Msg))
		}
		if len(p.Errors) > 0 {
			continue
		}
		for _, file := range p.Syntax {
			if isGenerated(file) {
				continue
			}
			problems = append(problems, scanFile(p, file, absRoot, used)...)
		}
	}
	return used, problems, loaded{absRoot, pkgs}, nil
}

// loaded is a module's type-checked packages and its absolute root.
type loaded struct {
	absRoot string
	pkgs    []*packages.Package
}

// loadPackages type-checks the packages of the Go module at absRoot that skip
// leaves in (rel is the slash path of the package directory relative to
// absRoot), sorted by import path. It returns nil for a module with none.
func loadPackages(absRoot string, skip func(rel, name string) bool) ([]*packages.Package, error) {
	env := append(os.Environ(), "GOWORK=off")
	// First pass: names and directories only, to choose the packages to check.
	names, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedFiles, Dir: absRoot, Env: env}, "./...")
	if err != nil {
		return nil, fmt.Errorf("list packages in %s: %w", absRoot, err)
	}
	var patterns []string
	for _, p := range names {
		if len(p.GoFiles) == 0 {
			continue
		}
		rel, err := filepath.Rel(absRoot, filepath.Dir(p.GoFiles[0]))
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", absRoot, err)
		}
		if !skip(filepath.ToSlash(rel), p.Name) {
			patterns = append(patterns, p.PkgPath)
		}
	}
	if len(patterns) == 0 {
		return nil, nil
	}

	// Second pass: syntax and types of the chosen packages.
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes |
			packages.NeedTypesInfo | packages.NeedImports,
		Dir: absRoot, Env: env,
	}, patterns...)
	if err != nil {
		return nil, fmt.Errorf("load packages in %s: %w", absRoot, err)
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].PkgPath < pkgs[j].PkgPath })
	return pkgs, nil
}

// relPosition returns file:line of pos, the file relative to absRoot.
func relPosition(fset *token.FileSet, pos token.Pos, absRoot string) string {
	pp := fset.Position(pos)
	rel, err := filepath.Rel(absRoot, pp.Filename)
	if err != nil {
		rel = pp.Filename
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(rel), pp.Line)
}

func isGenerated(file *ast.File) bool {
	for _, cg := range file.Comments {
		if cg.Pos() >= file.Package {
			break
		}
		for _, c := range cg.List {
			if generatedHeader.MatchString(c.Text) {
				return true
			}
		}
	}
	return false
}

// isCodeType reports whether t is errcode.Code or the alias common.ErrorCode.
func isCodeType(t types.Type) bool {
	switch t := t.(type) {
	case *types.Alias:
		o := t.Obj()
		return o.Pkg() != nil && o.Name() == "ErrorCode" && strings.HasSuffix(o.Pkg().Path(), commonSuffix)
	case *types.Named:
		o := t.Obj()
		return o.Pkg() != nil && o.Name() == "Code" && strings.HasSuffix(o.Pkg().Path(), errcodeSuffix)
	}
	return false
}

func scanFile(p *packages.Package, file *ast.File, absRoot string, used map[string]string) []string {
	var problems []string
	position := func(pos token.Pos) string { return relPosition(p.Fset, pos, absRoot) }

	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || imp.Name == nil || imp.Name.Name != "." {
			continue
		}
		if strings.HasSuffix(path, errcodeSuffix) || strings.HasSuffix(path, commonSuffix) {
			problems = append(problems, fmt.Sprintf("%s: dot import of %s hides which error codes are used; import it by name", position(imp.Pos()), path))
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if !n.Sel.IsExported() {
				return true
			}
			// A reference to a constant of the errcode package, through any import name.
			if pn, ok := p.TypesInfo.Uses[identOf(n.X)].(*types.PkgName); ok && strings.HasSuffix(pn.Imported().Path(), errcodeSuffix) {
				if _, seen := used[n.Sel.Name]; !seen {
					used[n.Sel.Name] = position(n.Pos())
				}
			}
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			if tv, ok := p.TypesInfo.Types[n]; ok && isCodeType(tv.Type) {
				problems = append(problems, fmt.Sprintf("%s: string literal %s is used as an error code; use a constant of package errcode (IR-SEC-002)", position(n.Pos()), n.Value))
			}
		}
		return true
	})
	return problems
}

func identOf(e ast.Expr) *ast.Ident {
	id, _ := e.(*ast.Ident)
	return id
}
