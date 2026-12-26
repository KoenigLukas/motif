// Command cgofree checks that Go binaries were built without cgo and are
// statically linked (CON-SYS-002, ADR 0018 `build` job). It reads the build
// settings embedded by the Go toolchain and, for ELF files, rejects a program
// interpreter or any dynamic library dependency.
//
// Usage: go run ./tools/cgofree <binary>...
package main

import (
	"debug/buildinfo"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(paths []string, stdout, stderr io.Writer) int {
	if len(paths) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: cgofree <binary>...")
		return 2
	}
	code := 0
	for _, p := range paths {
		if err := check(p); err != nil {
			_, _ = fmt.Fprintf(stderr, "cgofree: %s: %v\n", p, err)
			code = 1
			continue
		}
		_, _ = fmt.Fprintf(stdout, "cgofree: %s: static, cgo-free\n", p)
	}
	return code
}

func check(path string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("no Go build info: %w", err)
	}
	cgo := ""
	for _, s := range info.Settings {
		if s.Key == "CGO_ENABLED" {
			cgo = s.Value
		}
	}
	if cgo != "0" {
		return fmt.Errorf("built with CGO_ENABLED=%q, want 0", cgo)
	}

	f, err := elf.Open(path)
	if err != nil {
		var fe *elf.FormatError
		if errors.As(err, &fe) {
			return nil // not an ELF file (for example a Windows test build); build info is enough
		}
		return err
	}
	defer func() { _ = f.Close() }()
	for _, prog := range f.Progs {
		if prog.Type == elf.PT_INTERP {
			return errors.New("has a program interpreter, so it is dynamically linked")
		}
	}
	libs, err := f.ImportedLibraries()
	if err != nil {
		return err
	}
	if len(libs) > 0 {
		return fmt.Errorf("needs shared libraries %v", libs)
	}
	return nil
}
