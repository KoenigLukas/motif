package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/KoenigLukas/motif/server/internal/auth"
	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/keys"
	"github.com/KoenigLukas/motif/server/internal/server"
	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/db"
	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/migrations"
)

// setupLockKey is the key of the transaction-level PostgreSQL advisory lock
// under which accounts are set up locally, so concurrent runs of setup-admin
// create at most one first administrator (FR-AUTH-001, data-model.md
// section 2). The value is "motifSETU" in ASCII; it differs from the
// migration locks (store/migrate).
const setupLockKey int64 = 0x4d52415353455455

// maxAttempts bounds how often setup-admin asks again after invalid input.
const maxAttempts = 3

// Refusals of the account setup. Each leaves the database unchanged.
var (
	errAdministratorExists = errors.New("an administrator account exists already")
	errUsernameTaken       = errors.New("the username is taken")
	errTooManyAttempts     = errors.New("too many invalid entries")
)

// Terminal is the interactive input of setup-admin. The process terminal
// (os.Stdin) is used when Env.Terminal is nil; tests pass a fake.
type Terminal interface {
	// IsTerminal reports whether input comes from a terminal.
	IsTerminal() bool
	// ReadLine reads one line, without its line ending, with echo.
	ReadLine() (string, error)
	// ReadPassword reads one line without echo.
	ReadPassword() (string, error)
}

// runSetupAdmin implements `motif-server setup-admin [-config <file>]`, the
// only way to create the first administrator (FR-AUTH-001). It has no network
// route: it runs on the server host, in the server container through
// `docker compose exec server /motif-server setup-admin`. Its authority is
// access to the server's configuration and secrets: it refuses, creating
// nothing, unless it can load the configuration and the key material (the
// HMAC key and the database password among them). The username and the
// password are asked for interactively, the password without echo; no
// argument, flag or environment variable carries a password.
//
// It needs a database whose schema is exactly at this server's newest
// migration and refuses otherwise. It does not migrate: the server migrates
// at start, after the pre-migration backup (ADR 0029, FR-OPS-011), and a
// second migration path would skip that backup.
//
// Exit status: 0 created, 1 refused by the database state (an administrator
// exists, the schema is not current) or a runtime failure, 2 invalid usage,
// configuration, key material, input not from a terminal, or invalid entries.
func runSetupAdmin(ctx context.Context, args []string, env Env) int {
	const name = "motif-server setup-admin"
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	path := flags.String("config", config.DefaultPath, "configuration file")
	if err := flags.Parse(args); err != nil {
		return ExitUsage
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: motif-server setup-admin [-config <file>]")
		_, _ = fmt.Fprintln(env.Stderr, "The command takes no arguments: it asks for the username and the password (without echo).")
		return ExitUsage
	}
	cfg, material, code := loadForAccounts(name, *path, env)
	if code != ExitOK {
		return code
	}
	term := env.terminal()
	if !term.IsTerminal() {
		_, _ = fmt.Fprintf(env.Stderr, "%s: input is not a terminal; run it interactively, for example `docker compose exec server /motif-server setup-admin`. The password is never read from a pipe, an argument or the environment.\n", name)
		return ExitUsage
	}
	pool, err := openCurrentDatabase(ctx, cfg, material)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return ExitFailure
	}
	defer pool.Close()

	// Checked again under the lock; this early check only saves the
	// installer from typing a password that would be refused.
	if n, err := db.New(pool).CountAdministrators(ctx); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return ExitFailure
	} else if n > 0 {
		_, _ = fmt.Fprintf(env.Stderr, "%s: refused: %v; no account was created. Further accounts are created by invitation (FR-AUTH-011).\n", name, errAdministratorExists)
		return ExitFailure
	}

	username, password, err := askCredentials(term, env.Stderr)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v; no account was created\n", name, err)
		if errors.Is(err, errTooManyAttempts) {
			return ExitUsage
		}
		return ExitFailure
	}
	acct, resetCode, err := prepareAccount(ctx, cfg, material, username, password, true)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: %v; no account was created\n", name, err)
		return ExitFailure
	}
	if err := createFirstAdministrator(ctx, pool, acct); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: refused: %v; no account was created\n", name, err)
		return ExitFailure
	}
	_, _ = fmt.Fprintf(env.Stdout, "Administrator %q created.\n", username)
	_, _ = fmt.Fprintf(env.Stdout, "Reset code: %s\n", resetCode)
	_, _ = fmt.Fprintln(env.Stdout, "Write the reset code down now: it is shown only this once and recovers the account if the password is lost.")
	return ExitOK
}

func (e Env) terminal() Terminal {
	if e.Terminal != nil {
		return e.Terminal
	}
	return stdinTerminal()
}

// loadForAccounts loads what an account command needs and reports a failure
// as the serve command does: exit 2 for configuration and key material.
func loadForAccounts(name, path string, env Env) (*config.Config, *keys.Material, int) {
	cfg, err := config.Load(path, env.Environ)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: refused, configuration not readable: %v\n", name, err)
		return nil, nil, ExitUsage
	}
	material, err := keys.Load(cfg)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s: refused, key material not readable: %v\n", name, err)
		return nil, nil, ExitUsage
	}
	return cfg, material, ExitOK
}

// askCredentials asks for a username and a password with confirmation and
// checks them against the account rules (DR-AUTH-001, FR-AUTH-010). After
// maxAttempts invalid entries of one of them it gives up.
func askCredentials(term Terminal, prompts io.Writer) (username, password string, err error) {
	for attempt := 1; ; attempt++ {
		_, _ = fmt.Fprint(prompts, "Administrator username: ")
		line, err := term.ReadLine()
		if err != nil {
			return "", "", fmt.Errorf("read username: %w", err)
		}
		username = strings.TrimSpace(line)
		p := auth.CheckUsername(username)
		if p == auth.ProblemNone {
			break
		}
		_, _ = fmt.Fprintf(prompts, "Invalid username: %s.\n", usernameProblem(p))
		if attempt == maxAttempts {
			return "", "", errTooManyAttempts
		}
	}
	for attempt := 1; ; attempt++ {
		_, _ = fmt.Fprint(prompts, "Password (not shown): ")
		first, err := term.ReadPassword()
		_, _ = fmt.Fprintln(prompts)
		if err != nil {
			return "", "", fmt.Errorf("read password: %w", err)
		}
		if p := auth.CheckPassword(first); p != auth.ProblemNone {
			_, _ = fmt.Fprintf(prompts, "Invalid password: %s.\n", passwordProblem(p))
		} else {
			_, _ = fmt.Fprint(prompts, "Repeat the password: ")
			second, err := term.ReadPassword()
			_, _ = fmt.Fprintln(prompts)
			if err != nil {
				return "", "", fmt.Errorf("read password: %w", err)
			}
			if first == second {
				return username, first, nil
			}
			_, _ = fmt.Fprintln(prompts, "The passwords do not match.")
		}
		if attempt == maxAttempts {
			return "", "", errTooManyAttempts
		}
	}
}

func usernameProblem(p auth.Problem) string {
	switch p {
	case auth.ProblemTooShort:
		return fmt.Sprintf("at least %d characters", auth.MinUsernameLength)
	case auth.ProblemTooLong:
		return fmt.Sprintf("at most %d characters", auth.MaxUsernameLength)
	default:
		return "only letters A-Z and a-z, digits, '.', '_' and '-'"
	}
}

func passwordProblem(p auth.Problem) string {
	switch p {
	case auth.ProblemTooShort:
		return fmt.Sprintf("at least %d characters", auth.MinPasswordLength)
	case auth.ProblemTooLong:
		return fmt.Sprintf("at most %d characters", auth.MaxPasswordLength)
	default:
		return "no spaces"
	}
}

// preparedAccount is an account ready to insert: its secrets are hashed.
type preparedAccount struct {
	Username      string
	PasswordHash  string
	ResetCodeHMAC []byte
	Admin         bool
}

// prepareAccount hashes the password with Argon2id (NFR-AUTH-001) and
// creates a reset code (FR-AUTH-012), stored only as its keyed hash. The
// reset code itself is returned to be shown once.
func prepareAccount(ctx context.Context, cfg *config.Config, material *keys.Material, username, password string, admin bool) (preparedAccount, string, error) {
	hasher, err := auth.NewHasher(auth.OptionsFromConfig(cfg.Auth.PasswordHash))
	if err != nil {
		return preparedAccount{}, "", err
	}
	keyed, err := auth.NewKeyedHash(material.HMACKey)
	if err != nil {
		return preparedAccount{}, "", err
	}
	hash, err := hasher.Hash(ctx, password)
	if err != nil {
		return preparedAccount{}, "", err
	}
	code, err := auth.NewResetCode(nil)
	if err != nil {
		return preparedAccount{}, "", err
	}
	return preparedAccount{Username: username, PasswordHash: hash, ResetCodeHMAC: keyed.Sum(code), Admin: admin}, code, nil
}

// openCurrentDatabase connects once (no retry loop: the command runs next to
// a running server) and checks the schema version.
func openCurrentDatabase(ctx context.Context, cfg *config.Config, material *keys.Material) (*pgxpool.Pool, error) {
	pool, err := store.Open(ctx, server.DSN(cfg.Database, material.DatabasePassword))
	if err != nil {
		return nil, err
	}
	if err := migrate.Check(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// createFirstAdministrator creates acct (an administrator) in one transaction
// under the setup lock, only while no administrator exists (FR-AUTH-001).
// Any failure rolls the whole account back.
func createFirstAdministrator(ctx context.Context, pool *pgxpool.Pool, acct preparedAccount) error {
	return inSetupTx(ctx, pool, func(q *db.Queries) error {
		n, err := q.CountAdministrators(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return errAdministratorExists
		}
		return insertAccount(ctx, q, acct)
	})
}

// inSetupTx runs f in a transaction that first takes the setup lock.
func inSetupTx(ctx context.Context, pool *pgxpool.Pool, f func(q *db.Queries) error) (err error) {
	// READ COMMITTED explicitly, whatever the database default: each
	// statement then takes a fresh snapshot, so the administrator count read
	// after pg_advisory_xact_lock sees an account committed by the run that
	// held the lock before. Under REPEATABLE READ or SERIALIZABLE the snapshot
	// would come from the lock statement itself, taken before the wait ended,
	// and two runs could both see no administrator (FR-AUTH-001).
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	q := db.New(tx)
	if err := q.LockAccountSetup(ctx, setupLockKey); err != nil {
		return err
	}
	if err := f(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// insertAccount inserts the user, its permission set (DR-PERM-001) and its
// default-group membership (data-model.md user_group_members).
func insertAccount(ctx context.Context, q *db.Queries, acct preparedAccount) error {
	userID, err := store.NewID()
	if err != nil {
		return err
	}
	setID, err := store.NewID()
	if err != nil {
		return err
	}
	err = q.InsertUser(ctx, db.InsertUserParams{
		ID:            userID,
		Username:      acct.Username,
		PasswordHash:  acct.PasswordHash,
		ResetCodeHmac: acct.ResetCodeHMAC,
		IsAdmin:       acct.Admin,
	})
	if store.IsUniqueViolation(err, "users_username_lower_key") {
		return errUsernameTaken
	}
	if err != nil {
		return fmt.Errorf("insert user: %w", err)
	}
	if err := q.InsertUserPermissionSet(ctx, db.InsertUserPermissionSetParams{ID: setID, UserID: userID}); err != nil {
		return fmt.Errorf("insert permission set: %w", err)
	}
	n, err := q.AddUserToDefaultGroup(ctx, userID)
	if err != nil {
		return fmt.Errorf("add to the default group: %w", err)
	}
	if n != 1 {
		return errors.New("add to the default group: the default user group is missing")
	}
	return nil
}
