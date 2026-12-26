// Command bundleoverlay writes a `go build -overlay` file that makes the
// server binary embed a built web bundle instead of the committed placeholder
// in internal/web/dist (ADR 0007, I0.1). The placeholder stays unchanged in
// git: the overlay replaces its files for one build only, so no working-tree
// file is modified and nothing needs restoring.
//
//	bundleoverlay -embed internal/web/dist -bundle ../web/dist -out dist/web-overlay.json
//
// Files of the placeholder that the bundle does not have are deleted in the
// overlay. The bundle must hold index.html (the server's SPA fallback).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func main() {
	embedDir := flag.String("embed", "internal/web/dist", "the embedded folder (the placeholder)")
	bundle := flag.String("bundle", "", "the built web bundle folder (required)")
	out := flag.String("out", "", "overlay file to write (required)")
	flag.Parse()
	if *bundle == "" || *out == "" || flag.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: bundleoverlay -bundle <dir> -out <file> [-embed <dir>]")
		os.Exit(2)
	}
	if err := run(*embedDir, *bundle, *out); err != nil {
		fmt.Fprintf(os.Stderr, "bundleoverlay: %v\n", err)
		os.Exit(1)
	}
}

func run(embedDir, bundleDir, out string) error {
	replace, err := overlay(embedDir, bundleDir)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(map[string]map[string]string{"Replace": replace}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o600)
}

// overlay maps every file path of the embedded folder to the file of the
// bundle that replaces it, or to "" where it is deleted. Paths are absolute,
// as the go command requires.
func overlay(embedDir, bundleDir string) (map[string]string, error) {
	embedAbs, err := filepath.Abs(embedDir)
	if err != nil {
		return nil, err
	}
	bundleAbs, err := filepath.Abs(bundleDir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(bundleAbs, "index.html")); err != nil {
		return nil, fmt.Errorf("%s has no index.html (build the web bundle first): %w", bundleAbs, err)
	}
	replace := map[string]string{}
	err = filepath.WalkDir(bundleAbs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, err := filepath.Rel(bundleAbs, p)
		if err != nil {
			return err
		}
		replace[filepath.Join(embedAbs, rel)] = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(embedAbs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if _, ok := replace[p]; !ok {
			replace[p] = ""
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return replace, nil
}
