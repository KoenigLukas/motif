// Command migrationsum keeps server/migrations/migrations.sum, the SHA-256
// of every migration file (ADR 0029). Migration files never change once
// merged; this check replaces a checksum check at server start.
//
// Usage:
//
//	go run ./tools/migrationsum [-update] [dir]   (default dir: migrations)
//
// Without -update it checks, and fails when a listed file's checksum changed,
// a listed file is missing, a migration file is not listed, or a file name
// breaks the NNNN_<name>.sql rule with gap-free numbers from 0001
// (`go tool task lint`). With -update it appends entries for unlisted files
// and never rewrites existing ones (`go tool task generate`).
//
// Each entry is a line "<sha256 hex>  <file name>", the format of sha256sum;
// lines starting with # are comments.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const sumFile = "migrations.sum"

const header = `# SHA-256 of every migration file (ADR 0029). Never edit an entry: merged
# migrations are immutable. 'go tool task generate' appends new files and
# 'go tool task lint' checks the list. To change a migration that is not
# merged yet, delete its line and run 'go tool task generate' again.
`

var (
	fileName  = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)
	entryLine = regexp.MustCompile(`^([0-9a-f]{64})  (\S+)$`)
)

func main() {
	fs := flag.NewFlagSet("migrationsum", flag.ExitOnError)
	update := fs.Bool("update", false, "append entries for new migration files instead of checking")
	_ = fs.Parse(os.Args[1:])
	dir := "migrations"
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	os.Exit(run(dir, *update, os.Stdout, os.Stderr))
}

type entry struct {
	sum  string
	name string
}

// run returns 0 on success, 1 when the check finds problems and 2 on an
// I/O or format error.
func run(dir string, update bool, stdout, stderr io.Writer) int {
	files, err := migrationFiles(dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "migrationsum: %v\n", err)
		return 2
	}
	sumPath := filepath.Join(dir, sumFile)
	raw, err := os.ReadFile(sumPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		_, _ = fmt.Fprintf(stderr, "migrationsum: %v\n", err)
		return 2
	}
	entries, problems := parse(raw)

	actual := make(map[string]string, len(files))
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "migrationsum: %v\n", err)
			return 2
		}
		sum := sha256.Sum256(data)
		actual[name] = hex.EncodeToString(sum[:])
	}
	problems = append(problems, checkNames(files)...)

	listed := make(map[string]bool, len(entries))
	for _, e := range entries {
		listed[e.name] = true
		got, ok := actual[e.name]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s is listed but missing", e.name))
		case got != e.sum:
			problems = append(problems, fmt.Sprintf("%s changed (listed %s, now %s): merged migrations are immutable, add a new migration instead", e.name, e.sum, got))
		}
	}
	var unlisted []string
	for _, name := range files {
		if !listed[name] {
			unlisted = append(unlisted, name)
		}
	}

	if update {
		if len(unlisted) > 0 {
			if err := appendEntries(sumPath, raw, unlisted, actual); err != nil {
				_, _ = fmt.Fprintf(stderr, "migrationsum: %v\n", err)
				return 2
			}
			for _, name := range unlisted {
				_, _ = fmt.Fprintf(stdout, "migrationsum: added %s\n", name)
			}
		}
		// Changed or missing files are left for the check to report.
		for _, p := range problems {
			_, _ = fmt.Fprintf(stderr, "migrationsum: warning: %s\n", p)
		}
		return 0
	}

	for _, name := range unlisted {
		problems = append(problems, fmt.Sprintf("%s is not listed in %s: run 'go tool task generate'", name, sumFile))
	}
	if len(problems) > 0 {
		for _, p := range problems {
			_, _ = fmt.Fprintf(stderr, "migrationsum: %s\n", p)
		}
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "migrationsum: %d migration files match %s\n", len(files), sumFile)
	return 0
}

// migrationFiles lists the .sql files in dir, sorted by name.
func migrationFiles(dir string) ([]string, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, de := range des {
		if !de.IsDir() && strings.HasSuffix(de.Name(), ".sql") {
			names = append(names, de.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// checkNames enforces NNNN_<name>.sql with numbers 0001, 0002, … (ADR 0029).
func checkNames(files []string) []string {
	var problems []string
	want := 1
	for _, name := range files {
		m := fileName.FindStringSubmatch(name)
		if m == nil {
			problems = append(problems, fmt.Sprintf("%s: migration files are named NNNN_<lowercase_name>.sql", name))
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if n != want {
			problems = append(problems, fmt.Sprintf("%s: expected migration number %04d (numbers start at 0001 and have no gaps or duplicates)", name, want))
		}
		want = n + 1
	}
	return problems
}

// parse reads the entries of migrations.sum and reports malformed lines and
// duplicate names.
func parse(raw []byte) ([]entry, []string) {
	var entries []entry
	var problems []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := entryLine.FindStringSubmatch(line)
		if m == nil {
			problems = append(problems, fmt.Sprintf("%s line %d is malformed: want \"<sha256 hex>  <file name>\"", sumFile, n))
			continue
		}
		if seen[m[2]] {
			problems = append(problems, fmt.Sprintf("%s is listed twice", m[2]))
			continue
		}
		seen[m[2]] = true
		entries = append(entries, entry{sum: m[1], name: m[2]})
	}
	return entries, problems
}

// appendEntries adds lines for names to the sum file, creating it with a
// header when it does not exist. Existing bytes are kept unchanged.
func appendEntries(path string, existing []byte, names []string, sums map[string]string) error {
	var b bytes.Buffer
	b.Write(existing)
	if len(existing) == 0 {
		b.WriteString(header)
	} else if !bytes.HasSuffix(existing, []byte("\n")) {
		b.WriteByte('\n')
	}
	for _, name := range names {
		fmt.Fprintf(&b, "%s  %s\n", sums[name], name)
	}
	return os.WriteFile(path, b.Bytes(), 0o644) //nolint:gosec // a source file checked into the repository
}
