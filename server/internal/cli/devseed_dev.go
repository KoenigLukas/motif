//go:build dev

package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/common"
	"github.com/KoenigLukas/motif/server/internal/contract/errcode"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/store/db"
)

// devCommands are the subcommands of development builds (dev tag, ADR 0021).
var devCommands = map[string]command{"dev-seed": runDevSeed}

// The development accounts `task dev:seed` creates.
const (
	devAdminUsername = "dev-admin"
	devUserUsername  = "dev-user"
)

// seedNote is written into the credentials file.
const seedNote = "Development-only accounts of `task dev:seed` (ADR 0021). Never use these credentials outside the development stack."

// seedAccount is one account in the credentials file.
type seedAccount struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// ResetCode is the reset code issued when the seed created the account;
	// empty when the account existed before the file was written.
	ResetCode string `json:"reset_code,omitempty"`
}

// seedCredentials is the credentials file, kept in the git-ignored .dev/.
type seedCredentials struct {
	Note          string      `json:"note"`
	Administrator seedAccount `json:"administrator"`
	User          seedAccount `json:"user"`
}

// runDevSeed implements `motif-server dev-seed -config <file> -credentials
// <file> [-server <url>]`, behind `task dev:seed`: it creates a development
// administrator and one standard user. Their usernames and generated
// passwords are kept in the credentials file, written on the first run. It
// is idempotent: an account that exists is left unchanged and the command
// says so. It refuses unless the configuration is in development mode.
//
// The administrator is created in the database through the same locked path
// as setup-admin (the App API has no operation for the first administrator,
// FR-AUTH-001), so it is refused when another administrator exists. The
// standard user is created through the App API of the running development
// server, as ADR 0021 asks of the seed: dev-admin signs in, issues an
// invitation (createInvitation), the user signs up with it (signup), and
// dev-admin signs out (seedAPI). The server must therefore be running
// (`task dev` or `task dev:stack`); -server names its URL, by default the
// configured public origin. Without dev-admin (another administrator exists)
// the seed cannot invite, so it skips the user with a warning.
func runDevSeed(ctx context.Context, args []string, env Env) int {
	const name = "motif-server dev-seed"
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	path := flags.String("config", config.DefaultPath, "configuration file")
	credPath := flags.String("credentials", "", "file holding the development credentials (required; written on the first run)")
	serverURL := flags.String("server", "", "URL of the running development server (default: the configured public_origin)")
	if err := flags.Parse(args); err != nil {
		return ExitUsage
	}
	if *credPath == "" || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server dev-seed -config <file> -credentials <file> [-server <url>]")
		return ExitUsage
	}
	cfg, material, code := loadForAccounts(name, *path, env)
	if code != ExitOK {
		return code
	}
	if cfg.Mode != config.ModeDevelopment {
		_, _ = fmt.Fprintf(env.Stderr, "%s: refused: the configuration is not in development mode\n", name)
		return ExitUsage
	}
	base := *serverURL
	if base == "" {
		base = cfg.Origin()
	}
	api, err := newSeedAPI(base, cfg.Origin(), material)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return ExitUsage
	}
	creds, fresh, err := loadSeedCredentials(*credPath)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return ExitFailure
	}
	pool, err := openCurrentDatabase(ctx, cfg, material)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return ExitFailure
	}
	defer pool.Close()

	changed, skipped := false, false
	for _, s := range []struct {
		acct *seedAccount
		kind string
		seed func() (bool, error)
	}{
		{&creds.Administrator, "administrator", func() (bool, error) {
			return seedAdministrator(ctx, pool, cfg, material, &creds.Administrator)
		}},
		{&creds.User, "standard user", func() (bool, error) {
			if skipped { // dev-admin was not created, so it cannot invite
				return false, errNoSeedAdministrator
			}
			return seedStandardUser(ctx, pool, api, &creds.Administrator, &creds.User)
		}},
	} {
		created, err := s.seed()
		if errors.Is(err, errAdministratorExists) || errors.Is(err, errNoSeedAdministrator) {
			// Another administrator (from setup-admin) exists, so dev-admin
			// cannot be the first one, and without it the seed cannot invite
			// dev-user. Skip both.
			_, _ = fmt.Fprintf(env.Stderr, "%s: warning: %s %q not created: %v\n", name, s.kind, s.acct.Username, err)
			skipped = true
			continue
		}
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "%s: %s %q: %v\n", name, s.kind, s.acct.Username, err)
			return ExitFailure
		}
		if created {
			changed = true
			_, _ = fmt.Fprintf(env.Stdout, "created %s %q\n", s.kind, s.acct.Username)
			// Saved after every account, so a later failure keeps the reset code.
			if err := saveSeedCredentials(*credPath, creds); err != nil {
				_, _ = fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
				return ExitFailure
			}
		} else {
			_, _ = fmt.Fprintf(env.Stdout, "%s %q exists, unchanged\n", s.kind, s.acct.Username)
			if fresh {
				_, _ = fmt.Fprintf(env.Stderr, "%s: warning: the account existed before %s was written, so its password is unknown; start over with `go tool task dev:reset`\n", name, *credPath)
			}
		}
	}
	if !changed && !skipped {
		_, _ = fmt.Fprintln(env.Stdout, "nothing to do: the development accounts exist")
	}
	_, _ = fmt.Fprintf(env.Stdout, "credentials: %s\n", *credPath)
	return ExitOK
}

// errNoSeedAdministrator: dev-admin was not created, so the seed cannot
// sign in to invite the standard user.
var errNoSeedAdministrator = errors.New("dev-admin was not created, so the seed cannot sign in to invite it; sign in with your administrator and invite it from the web interface instead")

// seedAdministrator creates the administrator acct, unless an account with
// its username exists, through the locked path of setup-admin.
func seedAdministrator(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config, material *keys.Material, acct *seedAccount) (bool, error) {
	if exists, err := accountExists(ctx, pool, acct.Username); err != nil || exists {
		return false, err
	}
	na, code, err := prepareAccount(ctx, cfg, material, acct.Username, acct.Password, true)
	if err != nil {
		return false, err
	}
	err = createFirstAdministrator(ctx, pool, na)
	if errors.Is(err, errUsernameTaken) {
		return false, nil // created by a concurrent run
	}
	if err != nil {
		return false, err
	}
	acct.ResetCode = code
	return true, nil
}

// seedStandardUser creates the standard user acct through the App API unless an
// account with its username exists (ADR 0021): admin signs in, issues an
// invitation and acct signs up with it.
func seedStandardUser(ctx context.Context, pool *pgxpool.Pool, api *seedAPI, admin, acct *seedAccount) (bool, error) {
	if exists, err := accountExists(ctx, pool, acct.Username); err != nil || exists {
		return false, err
	}
	code, err := api.inviteAndSignUp(ctx, admin, acct)
	if errors.Is(err, errUsernameTaken) {
		return false, nil // created by a concurrent run
	}
	if err != nil {
		return false, err
	}
	acct.ResetCode = code
	return true, nil
}

// accountExists reports whether an account with username exists (compared
// case-insensitively, FR-AUTH-002).
func accountExists(ctx context.Context, pool *pgxpool.Pool, username string) (bool, error) {
	_, err := db.New(pool).GetUserByUsername(ctx, username)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	}
	return false, err
}

// loadSeedCredentials reads the credentials file, or returns new credentials
// with generated passwords (fresh) when it does not exist yet.
func loadSeedCredentials(path string) (_ *seedCredentials, fresh bool, _ error) {
	content, err := os.ReadFile(path) // #nosec G304 -- the developer names the file.
	if errors.Is(err, fs.ErrNotExist) {
		admin, err := newSeedPassword()
		if err != nil {
			return nil, false, err
		}
		user, err := newSeedPassword()
		if err != nil {
			return nil, false, err
		}
		return &seedCredentials{
			Note:          seedNote,
			Administrator: seedAccount{Username: devAdminUsername, Password: admin},
			User:          seedAccount{Username: devUserUsername, Password: user},
		}, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	var c seedCredentials
	if err := json.Unmarshal(content, &c); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	for _, a := range []seedAccount{c.Administrator, c.User} {
		if auth.CheckUsername(a.Username) != auth.ProblemNone || auth.CheckPassword(a.Password) != auth.ProblemNone {
			return nil, false, fmt.Errorf("%s: account %q has an invalid username or password; delete the file to generate new credentials", path, a.Username)
		}
	}
	return &c, false, nil
}

// newSeedPassword returns a random password that satisfies FR-AUTH-010.
func newSeedPassword() (string, error) {
	t, err := auth.NewToken(nil)
	if err != nil {
		return "", err
	}
	return "dev-" + t, nil
}

// saveSeedCredentials replaces the credentials file atomically: it writes a
// temporary file with mode 0600 in the same directory and renames it over
// the target. The file is never half-written, and it ends owner-only even
// when an older copy had a wider mode.
func saveSeedCredentials(path string, c *seedCredentials) (err error) {
	content, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".seed-credentials-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	// CreateTemp already uses 0600; Chmod states it regardless of platform.
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(append(content, '\n')); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// seedAPITimeout bounds each App API call of the seed.
const seedAPITimeout = 30 * time.Second

// seedAPI drives the App API of the running development server with the
// generated contract client (internal/contract/appapi). Two development-only
// choices make it reach the server like a browser does:
//
//   - TLS: its only root is the browser certificate of the configured key
//     material (keys.browser_cert_file, the home CA that `task dev:init`
//     makes), so the development server needs no system trust store and
//     no verification is switched off;
//   - Origin: every request carries the configured public origin in its
//     Origin header, as the request rules of state-changing operations ask
//     (IR-AUTH-001), even when -server names another address of the same
//     server.
type seedAPI struct {
	client *appapi.ClientWithResponses
}

// newSeedAPI returns a client of the App API under base (for example
// https://localhost:18443).
func newSeedAPI(base, origin string, material *keys.Material) (*seedAPI, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("-server must be an https URL such as https://localhost:18443, got %q", base)
	}
	leaf := material.Browser.Leaf
	if leaf == nil {
		if len(material.Browser.Certificate) == 0 {
			return nil, errors.New("the key material has no browser certificate")
		}
		if leaf, err = x509.ParseCertificate(material.Browser.Certificate[0]); err != nil {
			return nil, fmt.Errorf("browser certificate: %w", err)
		}
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	httpClient := &http.Client{
		Timeout: seedAPITimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		},
	}
	client, err := appapi.NewClientWithResponses(u.Scheme+"://"+u.Host+"/api/v1",
		appapi.WithHTTPClient(httpClient),
		appapi.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Origin", origin)
			return nil
		}))
	if err != nil {
		return nil, err
	}
	return &seedAPI{client: client}, nil
}

// inviteAndSignUp signs in as admin, issues an invitation, signs acct up
// with it and signs admin out again. It returns acct's reset code, or
// errUsernameTaken when the username exists (a concurrent run).
func (a *seedAPI) inviteAndSignUp(ctx context.Context, admin, acct *seedAccount) (string, error) {
	login, err := a.client.LoginWithResponse(ctx, appapi.LoginJSONRequestBody{Username: admin.Username, Password: &admin.Password})
	if err != nil {
		return "", fmt.Errorf("sign in as %q at the development server (is it running? start it with `go tool task dev`): %w", admin.Username, err)
	}
	if login.StatusCode() != http.StatusOK {
		return "", fmt.Errorf("sign in as %q: %s", admin.Username, apiFailure(login.HTTPResponse, login.Body))
	}
	var session *http.Cookie
	for _, c := range login.HTTPResponse.Cookies() {
		if c.Name == auth.AccessCookieName {
			session = c
		}
	}
	if session == nil {
		return "", fmt.Errorf("sign in as %q: no session cookie in the answer", admin.Username)
	}
	withSession := func(_ context.Context, req *http.Request) error {
		// AddCookie sends only name=value; the attributes state how the
		// server set the cookie (auth.SetSessionCookies).
		req.AddCookie(&http.Cookie{Name: session.Name, Value: session.Value, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		return nil
	}
	defer func() {
		// Best effort: the session would otherwise only idle out.
		_, _ = a.client.LogoutWithResponse(context.WithoutCancel(ctx), withSession)
	}()

	inv, err := a.client.CreateInvitationWithResponse(ctx, appapi.CreateInvitationJSONRequestBody{}, withSession)
	if err != nil {
		return "", fmt.Errorf("create an invitation: %w", err)
	}
	if inv.StatusCode() != http.StatusCreated || inv.JSON201 == nil {
		return "", fmt.Errorf("create an invitation: %s", apiFailure(inv.HTTPResponse, inv.Body))
	}
	token, err := linkToken(inv.JSON201.Link)
	if err != nil {
		return "", err
	}

	signup, err := a.client.SignupWithResponse(ctx, appapi.SignupJSONRequestBody{Token: &token, Username: acct.Username, Password: &acct.Password})
	if err != nil {
		return "", fmt.Errorf("sign up: %w", err)
	}
	switch {
	case signup.StatusCode() == http.StatusCreated && signup.JSON201 != nil:
		return signup.JSON201.ResetCode, nil
	case signup.StatusCode() == http.StatusConflict && errorCode(signup.Body) == errcode.UsernameTaken:
		return "", errUsernameTaken
	}
	return "", fmt.Errorf("sign up: %s", apiFailure(signup.HTTPResponse, signup.Body))
}

// linkToken reads the token from an invitation link. The server puts it in
// the fragment (`#token=…`) or, should the format change, in the query.
func linkToken(link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("invitation link: %w", err)
	}
	for _, part := range []string{u.Fragment, u.RawQuery} {
		if v, err := url.ParseQuery(part); err == nil && v.Get("token") != "" {
			return v.Get("token"), nil
		}
	}
	return "", errors.New("the invitation link carries no token")
}

// errorCode returns the code of an error envelope, or "".
func errorCode(body []byte) errcode.Code {
	var e common.ErrorResponse
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	return errcode.Code(e.Error.Code)
}

// apiFailure describes an unexpected answer for the developer.
func apiFailure(resp *http.Response, body []byte) string {
	var e common.ErrorResponse
	if json.Unmarshal(body, &e) == nil && e.Error.Code != "" {
		return fmt.Sprintf("%d %s: %s", resp.StatusCode, e.Error.Code, e.Error.Message)
	}
	return fmt.Sprintf("unexpected answer %d", resp.StatusCode)
}
