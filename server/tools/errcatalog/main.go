// Command errcatalog checks that the error codes the Go code returns and the
// error catalogue of contracts/openapi/common.yaml agree (ADR 0018
// `error-catalogue`, IR-SEC-002, IR-SEC-003).
//
// A code counts as returned when the server's own Go code references its
// generated constant, errcode.<Name>. Generated code, tests, tools, node-sim
// and test-helper packages (named *test or *testutil) are not scanned: only
// code that ships in the server decides what the server returns. The scan is
// type-based (scan.go) and also fails on a string literal used as an
// errcode.Code or common.ErrorCode, on a dot import of errcode or common, and
// on code that does not type-check. The check fails, naming each code, when
//
//   - a code is returned but not catalogued (the generated constants are stale);
//   - a code is catalogued but never returned and not listed in allow.yaml;
//   - a code is listed in allow.yaml but is now returned, or is not in the
//     catalogue, or has no reason.
//
// The allow list therefore shrinks as handlers are implemented.
//
// It also checks the values of ErrorDetails.fields[].problem (problems.go,
// FEAT-103): the description in common.yaml lists the values the central
// server sends and the values a speaker node sends, and each list must be
// exactly what the server's and the node agent's shipped code send. It fails,
// naming each value, on a value sent but not listed, a value listed but never
// sent, and a problem value that is not a constant.
//
// Usage: go run ./tools/errcatalog [-root .] [-catalogue ../contracts/openapi/common.yaml]
// [-allow tools/errcatalog/allow.yaml] [-errcode internal/contract/errcode] [-node-agent ../node-agent]
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/KoenigLukas/motif/server/tools/internal/catalogue"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fset := flag.NewFlagSet("errcatalog", flag.ContinueOnError)
	fset.SetOutput(stderr)
	root := fset.String("root", ".", "root of the Go module to scan")
	cat := fset.String("catalogue", "../contracts/openapi/common.yaml", "OpenAPI document holding the ErrorCode list")
	allowPath := fset.String("allow", "tools/errcatalog/allow.yaml", "allow list of codes that are not returned on purpose")
	pkg := fset.String("errcode", "internal/contract/errcode", "generated errcode package, relative to -root")
	nodeAgent := fset.String("node-agent", "../node-agent", "root of the node agent's Go module")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	entries, err := catalogue.Load(*cat)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %v\n", err)
		return 2
	}
	allow, err := loadAllow(*allowPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %v\n", err)
		return 2
	}
	declared, err := declaredConstants(filepath.Join(*root, *pkg))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %v\n", err)
		return 2
	}
	serverList, nodeList, err := problemLists(*cat)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %v\n", err)
		return 2
	}
	used, scanProblems, server, err := scan(*root, *pkg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %v\n", err)
		return 2
	}
	node, err := loadNodeAgent(*nodeAgent)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %v\n", err)
		return 2
	}

	problems := append(scanProblems, check(entries, allow, declared, used)...)
	serverSent, unseen := sentProblems(server)
	problems = append(problems, unseen...)
	problems = append(problems, compareProblems("the central server", serverList, serverSent)...)
	nodeSent, unseen := sentProblems(node)
	problems = append(problems, unseen...)
	problems = append(problems, compareProblems("the node agent", nodeList, nodeSent)...)
	for _, p := range problems {
		_, _ = fmt.Fprintln(stderr, "errcatalog: "+p)
	}
	if len(problems) > 0 {
		_, _ = fmt.Fprintf(stderr, "errcatalog: %d problem(s)\n", len(problems))
		return 1
	}
	returned := 0
	for _, e := range entries {
		if _, ok := used[e.GoName()]; ok {
			returned++
		}
	}
	_, _ = fmt.Fprintf(stdout, "errcatalog: %d codes catalogued, %d returned, %d allow-listed; %d server and %d node problem values match common.yaml\n",
		len(entries), returned, len(allow), len(serverSent), len(nodeSent))
	return 0
}

// allowEntry is one code that may stay unreturned.
type allowEntry struct {
	Code   string `yaml:"code"`
	Reason string `yaml:"reason"`
}

func loadAllow(path string) ([]allowEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read allow list: %w", err)
	}
	var doc struct {
		Allow []allowEntry `yaml:"allow"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse allow list %s: %w", path, err)
	}
	return doc.Allow, nil
}

// declaredConstants returns the constant names declared in the generated
// errcode package, so that a reference to a constant that the catalogue no
// longer has can be told apart from a function or type of the package.
func declaredConstants(dir string) (map[string]bool, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no Go files in %s; run the generate task first", dir)
	}
	out := map[string]bool{}
	for _, f := range files {
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					out[name.Name] = true
				}
			}
		}
	}
	return out, nil
}

// check compares the catalogue, the allow list and the references. used maps
// a constant name to the position of its first reference. It returns one
// message per problem, in a stable order.
func check(entries []catalogue.Entry, allow []allowEntry, declared map[string]bool, used map[string]string) []string {
	var out []string
	byName := map[string]catalogue.Entry{}
	byCode := map[string]catalogue.Entry{}
	for _, e := range entries {
		byName[e.GoName()] = e
		byCode[e.Code] = e
	}

	// Returned but not catalogued.
	var unknown []string
	for name := range used {
		if _, ok := byName[name]; !ok && declared[name] {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	for _, name := range unknown {
		out = append(out, fmt.Sprintf("errcode.%s is returned at %s but its code is not in the catalogue (regenerate errcode)", name, used[name]))
	}

	allowed := map[string]bool{}
	for _, a := range allow {
		switch {
		case a.Code == "":
			out = append(out, "allow.yaml: an entry has no code")
			continue
		case allowed[a.Code]:
			out = append(out, fmt.Sprintf("allow.yaml: code %q is listed twice", a.Code))
			continue
		}
		allowed[a.Code] = true
		e, inCatalogue := byCode[a.Code]
		pos, returned := used[e.GoName()]
		switch {
		case strings.TrimSpace(a.Reason) == "":
			out = append(out, fmt.Sprintf("allow.yaml: code %q has no reason", a.Code))
		case !inCatalogue:
			out = append(out, fmt.Sprintf("allow.yaml: code %q is not in the catalogue; remove it", a.Code))
		case returned:
			out = append(out, fmt.Sprintf("allow.yaml: code %q is now returned at %s; remove it from the allow list", a.Code, pos))
		}
	}

	// Catalogued but never returned.
	for _, e := range entries {
		if _, returned := used[e.GoName()]; !returned && !allowed[e.Code] {
			out = append(out, fmt.Sprintf("code %q (errcode.%s) is catalogued but never returned; return it or list it in allow.yaml with a reason", e.Code, e.GoName()))
		}
	}
	return out
}
