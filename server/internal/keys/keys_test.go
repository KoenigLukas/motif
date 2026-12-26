package keys

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KoenigLukas/motif/server/internal/config"
)

var fixedNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

func initDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "keys")
	if _, err := Init(InitOptions{Dir: dir, Hostname: "motif", Now: func() time.Time { return fixedNow }}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func cfgFor(t *testing.T, dir string) *config.Config {
	t.Helper()
	pw := filepath.Join(dir, "db-password")
	if err := os.WriteFile(pw, []byte("a-database-password-of-length\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Config{
		Keys: config.Keys{
			BrowserCertFile: filepath.Join(dir, BrowserCertFile),
			BrowserKeyFile:  filepath.Join(dir, BrowserKeyFile),
			ControlCertFile: filepath.Join(dir, ControlCertFile),
			ControlKeyFile:  filepath.Join(dir, ControlKeyFile),
			HMACKeyFile:     filepath.Join(dir, HMACKeyFile),
		},
		Database: config.Database{PasswordFile: pw},
	}
}

func TestInitCreatesMissingMaterialOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	res, err := Init(InitOptions{Dir: dir, Hostname: "motif", Now: func() time.Time { return fixedNow }})
	created := res.Created
	if err != nil {
		t.Fatal(err)
	}
	names := []string{BrowserCertFile, BrowserKeyFile, ControlCertFile, ControlKeyFile, HMACKeyFile}
	if len(created) != len(names) {
		t.Fatalf("created %v, want %d files", created, len(names))
	}
	before := map[string][]byte{}
	for _, n := range names {
		p := filepath.Join(dir, n)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		before[n] = data
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", n, st.Mode().Perm())
		}
	}
	if len(before[HMACKeyFile]) != 32 {
		t.Errorf("HMAC key has %d bytes, want 32", len(before[HMACKeyFile]))
	}

	// A second run creates nothing and changes nothing.
	again, err := Init(InitOptions{Dir: dir, Hostname: "motif"})
	if err != nil || len(again.Created)+len(again.Replaced) != 0 {
		t.Fatalf("second Init() = %v, %v; want nothing created", again, err)
	}
	// A deleted HMAC key is recreated; the rest stays.
	if err := os.Remove(filepath.Join(dir, HMACKeyFile)); err != nil {
		t.Fatal(err)
	}
	again, err = Init(InitOptions{Dir: dir, Hostname: "motif"})
	if err != nil || len(again.Created) != 1 || filepath.Base(again.Created[0]) != HMACKeyFile {
		t.Fatalf("Init() after removing the HMAC key = %v, %v", again, err)
	}
	for _, n := range names[:4] {
		data, _ := os.ReadFile(filepath.Join(dir, n))
		if string(data) != string(before[n]) {
			t.Errorf("%s was rewritten", n)
		}
	}
}

func TestInitRefusesHalfAPair(t *testing.T) {
	dir := initDir(t)
	if err := os.Remove(filepath.Join(dir, ControlKeyFile)); err != nil {
		t.Fatal(err)
	}
	_, err := Init(InitOptions{Dir: dir})
	if err == nil || !strings.Contains(err.Error(), ControlKeyFile) {
		t.Errorf("Init() with only control.crt = %v, want refusal naming the key file", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, ControlKeyFile)); statErr == nil {
		t.Error("Init() created a key that does not match the existing certificate")
	}
}

// Verifies: NFR-SEC-008 (a certificate authority limited to the home), ADR 0149, ADR 0015
func TestInitCertificates(t *testing.T) {
	dir := initDir(t)
	browser, err := ReadCertificate("browser", filepath.Join(dir, BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	if !IsHomeCA(browser) || browser.KeyUsage != x509.KeyUsageCertSign {
		t.Errorf("browser.crt is no home CA: CA %v, key usage %v", browser.IsCA, browser.KeyUsage)
	}
	if cn := browser.Subject.CommonName; !regexp.MustCompile(`^motif motif [0-9a-f]{4}$`).MatchString(cn) {
		t.Errorf("common name %q", cn)
	}
	if err := browser.CheckSignatureFrom(browser); err != nil {
		t.Errorf("not self-signed: %v", err)
	}
	if !slices.Equal(browser.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) {
		t.Errorf("browser EKU = %v", browser.ExtKeyUsage)
	}
	if !slices.Equal(browser.PermittedDNSDomains, homeNames) || len(browser.PermittedIPRanges) != len(homeNetworks) {
		t.Errorf("limits = %v, %v", browser.PermittedDNSDomains, browser.PermittedIPRanges)
	}
	// Long validity, started well before generation (wrong clocks, D-078).
	if !browser.NotBefore.Before(fixedNow.Add(-300*24*time.Hour)) || !browser.NotAfter.After(fixedNow.Add(19*365*24*time.Hour)) {
		t.Errorf("validity %s to %s is too short", browser.NotBefore, browser.NotAfter)
	}
	pub, ok := browser.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Errorf("browser key is %T, want ECDSA P-256", browser.PublicKey)
	}

	control, err := ReadCertificate("control", filepath.Join(dir, ControlCertFile))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(control.ExtKeyUsage, x509.ExtKeyUsageClientAuth) || !slices.Contains(control.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		t.Errorf("control EKU = %v, want server and client auth", control.ExtKeyUsage)
	}
	if SPKIFingerprint(control) == SPKIFingerprint(browser) {
		t.Error("control key equals browser key")
	}
}

func TestFingerprintFormats(t *testing.T) {
	dir := initDir(t)
	cert, err := ReadCertificate("browser", filepath.Join(dir, BrowserCertFile))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	for _, fp := range []string{CertFingerprint(cert), SPKIFingerprint(cert)} {
		if !re.MatchString(fp) {
			t.Errorf("fingerprint %q does not match %s", fp, re)
		}
	}
	if CertFingerprint(cert) == SPKIFingerprint(cert) {
		t.Error("certificate and SPKI fingerprints must differ")
	}
	if got := DisplayFingerprint("sha256:0aff"); got != "0A:FF" {
		t.Errorf("DisplayFingerprint = %q", got)
	}
}

func TestLoad(t *testing.T) {
	dir := initDir(t)
	m, err := Load(cfgFor(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if m.DatabasePassword != "a-database-password-of-length" {
		t.Errorf("password not trimmed of its final newline: %q", m.DatabasePassword)
	}
	if len(m.HMACKey) != 32 || m.Browser.Leaf == nil || m.Control.Leaf == nil {
		t.Error("material incomplete")
	}
	if s := m.String(); strings.Contains(s, m.DatabasePassword) {
		t.Error("String() reveals the password")
	}
}

// Verifies: FR-OPS-007 (short or duplicate secrets refuse the start), ADR 0028 (missing key material)
func TestLoadRefuses(t *testing.T) {
	tests := []struct {
		name   string
		modify func(t *testing.T, dir string, cfg *config.Config)
		want   []string
	}{
		{name: "missing HMAC key", modify: func(t *testing.T, dir string, _ *config.Config) {
			mustRemove(t, filepath.Join(dir, HMACKeyFile))
		}, want: []string{"keys.hmac_key_file", HMACKeyFile, "does not exist"}},
		{name: "missing browser key", modify: func(t *testing.T, dir string, _ *config.Config) {
			mustRemove(t, filepath.Join(dir, BrowserKeyFile))
		}, want: []string{"keys.browser_key_file", "does not exist"}},
		{name: "short HMAC key", modify: func(t *testing.T, dir string, _ *config.Config) {
			mustWrite(t, filepath.Join(dir, HMACKeyFile), strings.Repeat("k", 31))
		}, want: []string{"keys.hmac_key_file", "at least 32 bytes"}},
		{name: "short database password", modify: func(t *testing.T, _ string, cfg *config.Config) {
			mustWrite(t, cfg.Database.PasswordFile, "short\n")
		}, want: []string{"database.password_file", "at least 16 bytes"}},
		{name: "HMAC key equals the password", modify: func(t *testing.T, dir string, cfg *config.Config) {
			same := strings.Repeat("s", 40)
			mustWrite(t, filepath.Join(dir, HMACKeyFile), same)
			mustWrite(t, cfg.Database.PasswordFile, same)
		}, want: []string{"keys.hmac_key_file", "equals", "database.password_file"}},
		{name: "control key equals browser key", modify: func(_ *testing.T, dir string, cfg *config.Config) {
			cfg.Keys.ControlCertFile = filepath.Join(dir, BrowserCertFile)
			cfg.Keys.ControlKeyFile = filepath.Join(dir, BrowserKeyFile)
		}, want: []string{"keys.control_key_file", "equals the browser key"}},
		{name: "key does not match certificate", modify: func(_ *testing.T, dir string, cfg *config.Config) {
			cfg.Keys.BrowserKeyFile = filepath.Join(dir, ControlKeyFile)
		}, want: []string{"keys.browser_key_file", "does not match"}},
		{name: "certificate not PEM", modify: func(t *testing.T, dir string, _ *config.Config) {
			mustWrite(t, filepath.Join(dir, BrowserCertFile), "garbage")
		}, want: []string{"keys.browser_cert_file", "no PEM certificate"}},
		{name: "key not PEM", modify: func(t *testing.T, dir string, _ *config.Config) {
			mustWrite(t, filepath.Join(dir, BrowserKeyFile), "garbage")
		}, want: []string{"keys.browser_key_file", "PEM"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := initDir(t)
			cfg := cfgFor(t, dir)
			tc.modify(t, dir, cfg)
			_, err := Load(cfg)
			if err == nil {
				t.Fatal("Load() succeeded")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
}

func mustRemove(t *testing.T, p string) {
	t.Helper()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Verifies: ADR 0021 (the server refuses development secrets unless it runs in development mode)
func TestLoadDevelopmentSecrets(t *testing.T) {
	tests := []struct {
		name    string
		mode    config.Mode
		marker  func(dir string, cfg *config.Config) string // where to put the marker
		wantErr string
	}{
		{name: "production refuses marker next to the keys", mode: config.ModeProduction,
			marker: func(dir string, _ *config.Config) string { return dir }, wantErr: "development secret"},
		{name: "default mode refuses marker", mode: "",
			marker: func(dir string, _ *config.Config) string { return dir }, wantErr: "development secret"},
		{name: "production refuses marker next to the password only", mode: config.ModeProduction,
			marker: func(_ string, cfg *config.Config) string { return filepath.Dir(cfg.Database.PasswordFile) }, wantErr: "development secret"},
		{name: "development mode accepts marker", mode: config.ModeDevelopment,
			marker: func(dir string, _ *config.Config) string { return dir }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := initDir(t)
			cfg := cfgFor(t, dir)
			cfg.Mode = tc.mode
			if tc.name == "production refuses marker next to the password only" {
				pwDir := t.TempDir()
				pw := filepath.Join(pwDir, "db-password")
				mustWrite(t, pw, "a-database-password-of-length\n")
				cfg.Database.PasswordFile = pw
			}
			mustWrite(t, filepath.Join(tc.marker(dir, cfg), DevelopmentMarkerFile), "development only\n")
			_, err := Load(cfg)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Load() = %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Load() = %v, want %q", err, tc.wantErr)
			}
		})
	}
	t.Run("no marker, production", func(t *testing.T) {
		dir := initDir(t)
		cfg := cfgFor(t, dir)
		cfg.Mode = config.ModeProduction
		if _, err := Load(cfg); err != nil {
			t.Fatal(err)
		}
	})
}

// devDir creates development material (InitOptions.Development) and a marked
// database password, without the DEVELOPMENT-ONLY marker file, so only the
// marks inside the secrets are under test.
func devDir(t *testing.T) (string, *config.Config) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "keys")
	if _, err := Init(InitOptions{Dir: dir, Development: true, Now: func() time.Time { return fixedNow }}); err != nil {
		t.Fatal(err)
	}
	cfg := cfgFor(t, dir)
	mustWrite(t, cfg.Database.PasswordFile, DevelopmentSecretPrefix+"0123456789abcdef0123456789abcdef\n")
	return dir, cfg
}

// Verifies: ADR 0021 (Init marks development material inside each secret; without the option it does not)
func TestInitDevelopmentMarks(t *testing.T) {
	dir, _ := devDir(t)
	for _, f := range []string{BrowserCertFile, ControlCertFile} {
		cert, err := ReadCertificate(f, filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if !IsDevelopmentCertificate(cert) {
			t.Errorf("%s subject %v lacks %q", f, cert.Subject, DevelopmentOrganizationalUnit)
		}
	}
	hmacKey, err := os.ReadFile(filepath.Join(dir, HMACKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !IsDevelopmentSecret(hmacKey) || len(hmacKey) != len(DevelopmentSecretPrefix)+MinHMACKeyBytes {
		t.Errorf("development HMAC key: prefix %v, %d bytes", IsDevelopmentSecret(hmacKey), len(hmacKey))
	}

	plain := initDir(t)
	if marks, err := DevelopmentMarks(plain); err != nil || len(marks) != 0 {
		t.Errorf("DevelopmentMarks(release material) = %v, %v", marks, err)
	}
	marks, err := DevelopmentMarks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{BrowserCertFile, ControlCertFile, HMACKeyFile, DatabasePasswordFile}; len(marks) != len(want) {
		t.Errorf("DevelopmentMarks = %v, want the files %v", marks, want)
	}
	if marks, err := DevelopmentMarks(filepath.Join(t.TempDir(), "missing")); err != nil || len(marks) != 0 {
		t.Errorf("DevelopmentMarks(missing folder) = %v, %v", marks, err)
	}
}

// Verifies: ADR 0021 (each marked development secret refuses the start outside development mode, naming
// its key, and is accepted in development mode), NFR-SEC-005
func TestLoadDevelopmentMarks(t *testing.T) {
	// Each case moves one marked secret of a development folder into an
	// otherwise release set, as a single copied file would arrive.
	tests := []struct {
		key  string
		copy func(devDir string, devCfg, cfg *config.Config)
	}{
		{"keys.browser_cert_file", func(d string, _, cfg *config.Config) {
			cfg.Keys.BrowserCertFile, cfg.Keys.BrowserKeyFile = filepath.Join(d, BrowserCertFile), filepath.Join(d, BrowserKeyFile)
		}},
		{"keys.control_cert_file", func(d string, _, cfg *config.Config) {
			cfg.Keys.ControlCertFile, cfg.Keys.ControlKeyFile = filepath.Join(d, ControlCertFile), filepath.Join(d, ControlKeyFile)
		}},
		{"keys.hmac_key_file", func(d string, _, cfg *config.Config) {
			cfg.Keys.HMACKeyFile = filepath.Join(d, HMACKeyFile)
		}},
		{"database.password_file", func(_ string, devCfg, cfg *config.Config) {
			cfg.Database.PasswordFile = devCfg.Database.PasswordFile
		}},
	}
	for _, tc := range tests {
		for _, mode := range []config.Mode{config.ModeProduction, "", config.ModeDevelopment} {
			t.Run(tc.key+"/"+string(mode), func(t *testing.T) {
				d, devCfg := devDir(t)
				cfg := cfgFor(t, initDir(t))
				cfg.Mode = mode
				tc.copy(d, devCfg, cfg)
				_, err := Load(cfg)
				if mode == config.ModeDevelopment {
					if err != nil {
						t.Fatalf("development mode refused: %v", err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "development secret") || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("Load() = %v, want a refusal naming %s", err, tc.key)
				}
			})
		}
	}
	t.Run("whole development set in development mode", func(t *testing.T) {
		_, cfg := devDir(t)
		cfg.Mode = config.ModeDevelopment
		if _, err := Load(cfg); err != nil {
			t.Fatal(err)
		}
	})
}

// Verifies: ADR 0021 (a development marker that cannot be checked refuses the start instead of passing)
func TestLoadMarkerCheckFailsClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a path through a file as not found")
	}
	cfg := cfgFor(t, initDir(t))
	cfg.Mode = config.ModeProduction
	// The password's folder is a file, so the marker below it cannot be
	// checked (ENOTDIR, not "does not exist").
	notDir := filepath.Join(t.TempDir(), "file")
	mustWrite(t, notDir, "x")
	cfg.Database.PasswordFile = filepath.Join(notDir, "db-password")
	_, err := Load(cfg)
	if err == nil || !strings.Contains(err.Error(), "cannot check for the development marker") || !strings.Contains(err.Error(), DevelopmentMarkerFile) {
		t.Fatalf("Load() = %v, want a refusal naming the marker", err)
	}
}
