-- Runs once, as the bootstrap superuser, when the database volume is empty
-- (docker-entrypoint-initdb.d, compose.install.yaml). It creates the server's
-- role `motif` as the plain owner of the database `motif` (FR-OPS-002).
--
-- The database server reads the password from the secret file itself, so it is
-- in no command line and in no statement a client sends. The role is created
-- first: a failing statement that carries the password would log it.
\set ON_ERROR_STOP on

BEGIN;

CREATE ROLE motif LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;

DO $$
DECLARE
	password text := rtrim(pg_read_file('/run/secrets/db-password'), E'\r\n');
BEGIN
	IF password = '' THEN
		RAISE EXCEPTION 'the database password file is empty';
	END IF;
	EXECUTE format('ALTER ROLE motif PASSWORD %L', password);
END
$$;

-- The owner of the database also owns its schema `public` (pg_database_owner).
ALTER DATABASE motif OWNER TO motif;

-- The image gave the superuser the same password. Without one it cannot sign
-- in over the network; it stays usable on the container's own socket.
ALTER ROLE motif_bootstrap PASSWORD NULL;

COMMIT;
