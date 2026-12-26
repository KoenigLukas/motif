//go:build unix

package state

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KoenigLukas/motif/node-agent/internal/identity"
	"github.com/KoenigLukas/motif/node-agent/internal/phones"
)

const secret = "s3cr3t-bearer-credential"

func sample() State {
	return State{
		ServerURL:                "https://motif.example:8443",
		ServerFingerprint:        "sha256:" + strings.Repeat("ab", 32),
		SpeakerID:                "0190f5a0-0000-7000-8000-000000000001",
		AdoptionState:            AdoptionAdopted,
		Credential:               secret,
		HeartbeatIntervalSeconds: 15,
		Paired:                   true,
	}
}

func openNew(t *testing.T) *Dir {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Verifies: NFR-OPS-002 (state survives a restart), ADR 0072 point 4
func TestOpenCreatesPrivateDirAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "var", "lib", "motif-node")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o700 {
		t.Fatalf("created mode %04o, want 0700", got)
	}
	if _, found, err := d.Load(); err != nil || found {
		t.Fatalf("Load() on an empty dir = found %v, err %v", found, err)
	}
	want := sample()
	if err := d.Save(want); err != nil {
		t.Fatal(err)
	}
	fst, err := os.Stat(filepath.Join(path, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if got := fst.Mode().Perm(); got != 0o600 {
		t.Fatalf("%s mode %04o, want 0600", StateFile, got)
	}
	// Reopen, as a restarted agent does.
	d2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := d2.Load()
	if err != nil || !found {
		t.Fatalf("Load() = found %v, err %v", found, err)
	}
	if got != want {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
	raw, _ := os.ReadFile(filepath.Join(path, StateFile))
	for _, field := range []string{"serverURL", "serverFingerprint", "speakerId", "adoptionState", "credential",
		"heartbeatIntervalSeconds", "paired", "needsSetup", "needsSetupReason"} {
		if !bytes.Contains(raw, []byte(`"`+field+`"`)) {
			t.Errorf("%s lacks the field %q", StateFile, field)
		}
	}
}

// Verifies: NFR-OPS-002, ADR 0072 point 4 (refuse a state directory others can read)
func TestOpenRefusesAccessibleDirAndFiles(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, dir string)
		badPath string // relative to dir; "" is the dir itself
	}{
		{"dir 0755", func(t *testing.T, dir string) { chmod(t, dir, 0o755) }, ""},
		{"dir 0710", func(t *testing.T, dir string) { chmod(t, dir, 0o710) }, ""},
		{"key 0644", func(t *testing.T, dir string) { write(t, dir, identity.KeyFile, 0o644) }, identity.KeyFile},
		{"key 0640", func(t *testing.T, dir string) { write(t, dir, identity.KeyFile, 0o640) }, identity.KeyFile},
		{"state 0644", func(t *testing.T, dir string) { write(t, dir, StateFile, 0o644) }, StateFile},
		{"state 0604", func(t *testing.T, dir string) { write(t, dir, StateFile, 0o604) }, StateFile},
		{"state is a dir", func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, StateFile), 0o700); err != nil {
				t.Fatal(err)
			}
		}, StateFile},
		{"path is a file", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			if tt.setup == nil {
				write(t, filepath.Dir(dir), "state", 0o600)
			} else {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				tt.setup(t, dir)
			}
			_, err := Open(dir)
			var ie *InsecureError
			if !errors.As(err, &ie) || !errors.Is(err, ErrInsecure) {
				t.Fatalf("Open() error = %v, want an *InsecureError", err)
			}
			if want := filepath.Join(dir, tt.badPath); ie.Path != want {
				t.Fatalf("InsecureError.Path = %s, want %s", ie.Path, want)
			}
		})
	}
}

// Verifies: ADR 0072 point 4 (refuse a state directory owned by another user)
func TestOpenRefusesForeignOwner(t *testing.T) {
	const agent, other = 1000, 1001
	tests := []struct {
		name    string
		owner   func(path string) int
		badPath string
	}{
		{"all own", func(string) int { return agent }, ""},
		{"dir foreign", func(p string) int { return pick(p, "state", other, agent) }, "."},
		{"key foreign", func(p string) int { return pick(p, identity.KeyFile, other, agent) }, identity.KeyFile},
		{"state foreign", func(p string) int { return pick(p, StateFile, other, agent) }, StateFile},
		// The certificate is public; its owner is not checked.
		{"cert foreign", func(p string) int { return pick(p, identity.CertFile, other, agent) }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			write(t, dir, identity.KeyFile, 0o600)
			write(t, dir, identity.CertFile, 0o644)
			write(t, dir, StateFile, 0o600)
			o := owners{
				current: func() int { return agent },
				of:      func(st fs.FileInfo) (int, bool) { return tt.owner(st.Name()), true },
			}
			_, err := open(dir, o)
			if tt.badPath == "" {
				if err != nil {
					t.Fatalf("open() = %v, want nil", err)
				}
				return
			}
			var ie *InsecureError
			if !errors.As(err, &ie) || !strings.Contains(ie.Problem, "owned by uid 1001") {
				t.Fatalf("open() error = %v, want a foreign-owner *InsecureError", err)
			}
			if want := filepath.Join(dir, tt.badPath); ie.Path != filepath.Clean(want) {
				t.Fatalf("InsecureError.Path = %s, want %s", ie.Path, want)
			}
		})
	}
}

// Verifies: ADR 0072 point 4 (setup and run exclude each other)
func TestLockIsExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	unlockA, err := a.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Lock(); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Lock() = %v, want ErrBusy", err)
	}
	if _, err := a.Lock(); !errors.Is(err, ErrBusy) {
		t.Fatalf("Lock() twice on one Dir = %v, want ErrBusy", err)
	}
	unlockA()
	unlockA() // harmless
	unlockB, err := b.Lock()
	if err != nil {
		t.Fatalf("Lock() after release = %v", err)
	}
	unlockB()
	if ErrBusy.Error() != "another motif-node setup or run holds the state directory" {
		t.Fatalf("ErrBusy = %q", ErrBusy)
	}
}

// Verifies: FR-OPS-002, CON-DISC-001 (a fresh setup is a new identity, D-028)
func TestWipeRemovesIdentityAndStateKeepsDirAndLock(t *testing.T) {
	d := openNew(t)
	unlock, err := d.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := id.Save(d.Path()); err != nil {
		t.Fatal(err)
	}
	if err := d.Save(sample()); err != nil {
		t.Fatal(err)
	}
	write(t, d.Path(), SettingsFile, 0o600)             // Verifies: DR-AUDIO-001
	write(t, d.Path(), phones.File, 0o600)              // Verifies: FR-AUDIO-024
	write(t, d.Path(), "."+StateFile+".tmp-123", 0o600) // left by a crash
	if err := d.Wipe(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(d.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != LockFile {
		t.Fatalf("after Wipe the dir holds %d entries, want only %s", len(entries), LockFile)
	}
	if _, found, err := d.Load(); err != nil || found {
		t.Fatalf("Load() after Wipe = found %v, err %v", found, err)
	}
	if _, err := identity.Load(d.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("identity.Load() after Wipe = %v, want not exist", err)
	}
	// The lock is still held: Wipe does not release it.
	other, err := Open(d.Path())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Lock(); !errors.Is(err, ErrBusy) {
		t.Fatalf("Lock() after Wipe = %v, want ErrBusy", err)
	}
	// Wiping an empty directory is fine.
	if err := d.Wipe(); err != nil {
		t.Fatal(err)
	}
}

// Verifies: NFR-OPS-002 (no secret in logs)
func TestCredentialRedacted(t *testing.T) {
	s := sample()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("state", "state", s)
	outputs := map[string]string{
		"String":      s.String(),
		"%v":          fmt.Sprintf("%v", s),
		"%+v":         fmt.Sprintf("%+v", s),
		"%#v":         fmt.Sprintf("%#v", s),
		"%v pointer":  fmt.Sprintf("%v", &s),
		"slog (JSON)": buf.String(),
	}
	for name, out := range outputs {
		if strings.Contains(out, secret) {
			t.Errorf("%s shows the credential: %s", name, out)
		}
		if !strings.Contains(out, s.SpeakerID) {
			t.Errorf("%s lacks the other fields: %s", name, out)
		}
	}
	if !strings.Contains(buf.String(), `"credentialSet":true`) {
		t.Errorf("slog output lacks credentialSet: %s", buf.String())
	}
	if !strings.Contains(s.String(), redacted) {
		t.Errorf("String() does not mark the redaction: %s", s.String())
	}
	if strings.Contains(State{}.String(), redacted) {
		t.Error("String() marks an empty credential as redacted")
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// write creates dir/name with mode, whatever the umask.
func write(t *testing.T, dir, name string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	chmod(t, p, mode)
}

func pick(name, match string, yes, no int) int {
	if name == match {
		return yes
	}
	return no
}
