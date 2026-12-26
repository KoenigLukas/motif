package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/server/internal/keys"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Verifies: ADR 0021 (dev:init writes marked development secrets and the marker, idempotently), ADR 0025
// (staging:init has its own unmarked secrets)
func TestStackInit(t *testing.T) {
	t.Run("dev", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), ".dev")
		var out bytes.Buffer
		if err := run([]string{"-dir", dir, "-kind", "dev"}, &out); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{keys.BrowserCertFile, keys.BrowserKeyFile, keys.ControlCertFile, keys.ControlKeyFile, keys.HMACKeyFile, keys.DevelopmentMarkerFile, keys.DatabasePasswordFile} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Errorf("missing %s", f)
			}
		}
		password := read(t, filepath.Join(dir, keys.DatabasePasswordFile))
		if !strings.HasPrefix(password, keys.DevelopmentSecretPrefix) || len(password) < len(keys.DevelopmentSecretPrefix)+keys.MinDatabasePasswordBytes {
			t.Errorf("development password %d bytes, prefix %v", len(password), strings.HasPrefix(password, keys.DevelopmentSecretPrefix))
		}
		marks, err := keys.DevelopmentMarks(dir)
		if err != nil || len(marks) != 5 { // marker, two certificates, HMAC key, password
			t.Errorf("DevelopmentMarks = %v, %v; want all five marks", marks, err)
		}
		// The first run's secrets survive a second run.
		out.Reset()
		if err := run([]string{"-dir", dir, "-kind", "dev"}, &out); err != nil {
			t.Fatal(err)
		}
		if out.Len() != 0 || read(t, filepath.Join(dir, keys.DatabasePasswordFile)) != password {
			t.Errorf("second run changed something: %q", out.String())
		}
	})

	t.Run("staging", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), ".staging")
		if err := run([]string{"-dir", dir, "-kind", "staging", "-ip", "192.168.1.20"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		marks, err := keys.DevelopmentMarks(dir)
		if err != nil || len(marks) != 0 {
			t.Errorf("staging secrets carry development marks: %v, %v", marks, err)
		}
		if password := read(t, filepath.Join(dir, keys.DatabasePasswordFile)); len(password) < keys.MinDatabasePasswordBytes {
			t.Errorf("password too short: %d", len(password))
		}
		if !strings.Contains(read(t, filepath.Join(dir, "env")), "MOTIF_STAGING_BIND") {
			t.Error("env file does not document MOTIF_STAGING_BIND")
		}
		if e := read(t, filepath.Join(dir, "env")); !strings.Contains(e, "MOTIF_AUDIO_MEDIA_HOST") || !strings.Contains(e, "21704") {
			t.Error("env file does not document the media address")
		}
	})

	t.Run("staging refuses a development folder", func(t *testing.T) {
		// Every single mark refuses, also without the marker file, and
		// nothing is added to the folder.
		for _, f := range []string{keys.DevelopmentMarkerFile, keys.BrowserCertFile, keys.ControlCertFile, keys.HMACKeyFile, keys.DatabasePasswordFile} {
			t.Run(f, func(t *testing.T) {
				src := filepath.Join(t.TempDir(), ".dev")
				if err := run([]string{"-dir", src, "-kind", "dev"}, &bytes.Buffer{}); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(t.TempDir(), ".staging")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, f), []byte(read(t, filepath.Join(src, f))), 0o600); err != nil {
					t.Fatal(err)
				}
				err := run([]string{"-dir", dir, "-kind", "staging"}, &bytes.Buffer{})
				if err == nil || !strings.Contains(err.Error(), "development secrets") {
					t.Fatalf("staging init with a development %s: %v", f, err)
				}
				if entries, _ := os.ReadDir(dir); len(entries) != 1 {
					t.Errorf("staging init wrote into the development folder: %d entries", len(entries))
				}
			})
		}
	})

	t.Run("modes", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows has no Unix modes")
		}
		dir := filepath.Join(t.TempDir(), ".dev")
		if err := run([]string{"-dir", dir, "-kind", "dev"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o700 {
			t.Errorf("folder mode %v, want 0700", st.Mode().Perm())
		}
		for name, want := range map[string]os.FileMode{keys.HMACKeyFile: 0o644, keys.BrowserKeyFile: 0o644, keys.DatabasePasswordFile: 0o644, keys.DevelopmentMarkerFile: 0o600} {
			st, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm() != want {
				t.Errorf("%s mode %v, want %v", name, st.Mode().Perm(), want)
			}
		}
	})

	t.Run("remove", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), ".staging")
		if err := run([]string{"-dir", dir, "-kind", "staging"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"-dir", dir, "-remove"}, &bytes.Buffer{}); err != nil {
			t.Fatalf("-remove: %v", err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("-remove left %s: %v", dir, err)
		}
		// Removing a folder that is gone already succeeds (staging:reset twice).
		if err := run([]string{"-remove", "-dir", dir}, &bytes.Buffer{}); err != nil {
			t.Errorf("second -remove: %v", err)
		}
	})

	// Regression: staging:reset after staging:up failed because stackadmin's
	// credential files sit in the same folder (2026-11-23).
	t.Run("remove after staging:up", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), ".staging")
		if err := run([]string{"-dir", dir, "-kind", "staging"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		// The names stackadmin and stackseed write (deploy/stackadmin,
		// deploy/stackseed), spelled out so a rename on either side fails here.
		for _, name := range []string{"admin-username", "admin-password", "seeded"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := run([]string{"-dir", dir, "-remove"}, &bytes.Buffer{}); err != nil {
			t.Fatalf("-remove: %v", err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("-remove left %s: %v", dir, err)
		}
	})

	// Verifies: NFR-SEC-005 (-remove cannot delete anything but stackinit's own files)
	t.Run("remove refusals", func(t *testing.T) {
		base := t.TempDir()
		work := filepath.Join(base, "a", "work")
		if err := os.MkdirAll(work, 0o750); err != nil {
			t.Fatal(err)
		}
		t.Chdir(work)

		// An ancestor of the working folder.
		if err := run([]string{"-remove", "-dir", filepath.Join(base, "a")}, &bytes.Buffer{}); err == nil {
			t.Error("an ancestor of the working folder was removed")
		}

		// The home folder.
		home := filepath.Join(base, "home")
		if err := os.MkdirAll(home, 0o750); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		if err := run([]string{"-remove", "-dir", home}, &bytes.Buffer{}); err == nil {
			t.Error("the home folder was removed")
		}
		if _, err := os.Stat(home); err != nil {
			t.Errorf("home folder lost: %v", err)
		}

		// A folder with an unknown file, and one with a subfolder.
		dir := filepath.Join(base, "mixed")
		if err := run([]string{"-dir", dir, "-kind", "staging"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join(dir, "notes.txt")
		if err := os.WriteFile(extra, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := run([]string{"-remove", "-dir", dir}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "notes.txt") {
			t.Errorf("unknown file: err %v, want a refusal naming notes.txt", err)
		}
		if _, err := os.Stat(extra); err != nil {
			t.Errorf("unknown file lost: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "db-password")); err != nil {
			t.Errorf("nothing may be deleted on refusal: %v", err)
		}
		if err := os.Remove(extra); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"-remove", "-dir", dir}, &bytes.Buffer{}); err == nil {
			t.Error("a folder with a subfolder was removed")
		}
	})

	t.Run("usage", func(t *testing.T) {
		// A scratch working folder: should the guard of -remove fail, only
		// it is lost.
		t.Chdir(t.TempDir())
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			nil,
			{"-dir", t.TempDir()},
			{"-dir", t.TempDir(), "-kind", "prod"},
			{"-dir", t.TempDir(), "-kind", "dev", "-ip", "x"},
			{"-dir", t.TempDir(), "-kind", "dev", "extra"},
			{"-remove"},
			{"-remove", "-dir", t.TempDir(), "-kind", "staging"},
			{"-remove", "-dir", wd},
			{"-remove", "-dir", "."},
		} {
			if err := run(args, &bytes.Buffer{}); err == nil {
				t.Errorf("run(%v) succeeded", args)
			}
		}
		if _, err := os.Stat(wd); err != nil {
			t.Fatalf("working folder removed: %v", err)
		}
	})
}
