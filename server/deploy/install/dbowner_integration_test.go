//go:build integration

package install

import (
	"context"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"gopkg.in/yaml.v3"

	"github.com/KoenigLukas/motif/server/internal/store"
	"github.com/KoenigLukas/motif/server/internal/store/migrate"
	"github.com/KoenigLukas/motif/server/internal/store/storetest"
)

// installedDatabase starts an image, for most tests the pinned one, as an
// installation does, with db-owner.sql, and returns the container and its
// published address.
func installedDatabase(ctx context.Context, t *testing.T, image, password string) (*postgres.PostgresContainer, string) {
	t.Helper()
	ctr, err := postgres.Run(ctx, image,
		postgres.WithDatabase("motif"),
		postgres.WithUsername("motif_bootstrap"),
		postgres.WithPassword(password),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{Reader: strings.NewReader(password), ContainerFilePath: "/run/secrets/db-password", FileMode: 0o444},
			testcontainers.ContainerFile{HostFilePath: "db-owner.sql", ContainerFilePath: "/docker-entrypoint-initdb.d/10-db-owner.sql", FileMode: 0o644},
		),
		postgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := ctr.PortEndpoint(ctx, "5432/tcp", "")
	if err != nil {
		t.Fatal(err)
	}
	return ctr, endpoint
}

// Verifies: FR-OPS-002, FR-SEC-005 (db-owner.sql on the pinned image: `motif` owns its database, is no
// superuser and can run every migration; the superuser cannot sign in over the network; the health check
// passes only while `motif` can sign in with the password file)
func TestDatabaseOwnerIsRestricted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// Characters that would end a quoted string or start a substitution.
	const password = `pa'ss"$$ \ |%L` // #nosec G101 -- a test value.
	ctr, endpoint := installedDatabase(ctx, t, storetest.PostgresImage, password)
	u := url.URL{Scheme: "postgres", Host: endpoint, Path: "/motif", RawQuery: "sslmode=disable"}

	u.User = url.UserPassword("motif_bootstrap", password)
	superuser, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer superuser.Close()
	if err := superuser.Ping(ctx); err == nil {
		t.Error("the superuser signs in over the network")
	}

	u.User = url.UserPassword("motif", password)
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var owner string
	var privileged bool
	if err := pool.QueryRow(ctx, `SELECT pg_get_userbyid(d.datdba), r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls
		FROM pg_database d, pg_roles r WHERE d.datname = current_database() AND r.rolname = current_user`).Scan(&owner, &privileged); err != nil {
		t.Fatal(err)
	}
	if owner != "motif" || privileged {
		t.Errorf("owner %q, privileged %v; want motif without privileges", owner, privileged)
	}
	db := store.SQLDB(pool)
	defer db.Close()
	if _, err := migrate.Up(ctx, db, migrate.Options{}); err != nil {
		t.Errorf("migrations as the plain owner: %v", err)
	}

	// The health check of the installation: `motif` signs in with the file.
	check := healthCheck(t)
	healthy := func() (bool, string) {
		code, out, err := ctr.Exec(ctx, []string{"/bin/sh", "-c", check})
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(out)
		if err != nil {
			t.Fatal(err)
		}
		return code == 0, string(text)
	}
	if ok, text := healthy(); !ok {
		t.Errorf("a working database is not healthy: %s", text)
	}
	for _, change := range []string{
		"ALTER ROLE motif PASSWORD 'another'",
		"ALTER ROLE motif RENAME TO nobody", // as after a first start that ended before db-owner.sql
	} {
		if code, _, err := ctr.Exec(ctx, []string{"psql", "--username=motif_bootstrap", "--dbname=motif", "--command=" + change}); err != nil || code != 0 {
			t.Fatalf("%s: exit %d, %v", change, code, err)
		}
		ok, text := healthy()
		if ok {
			t.Errorf("healthy after %s", change)
		}
		if strings.Contains(text, password) {
			t.Errorf("the check prints the password: %s", text)
		}
	}
	logs, err := ctr.Logs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	if text, err := io.ReadAll(logs); err != nil || strings.Contains(string(text), password) {
		t.Errorf("the log holds the password, or cannot be read: %v", err)
	}
}

// healthCheck returns the shell command of the db health check in
// compose.install.yaml, as Compose passes it on.
func healthCheck(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../compose/compose.install.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Services map[string]struct {
			Healthcheck struct {
				Test []string `yaml:"test"`
			} `yaml:"healthcheck"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	test := c.Services["db"].Healthcheck.Test
	if len(test) != 2 || test[0] != "CMD-SHELL" {
		t.Fatalf("db health check %q, want one shell command", test)
	}
	return strings.ReplaceAll(test[1], "$$", "$")
}
