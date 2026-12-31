#!/bin/sh
# Back up and restore the installed motif server (FEAT-005, ADR 0147):
#
#   sudo server/backup.sh create|list|restore ...        (--help explains them)
#
# server/install.sh calls it too: before every update, and to go back when the
# new version does not start.
#
# A backup is one tar file: the database (pg_dump), the settings and keys of
# /etc/motif and, only when asked for, the uploaded music. It holds secrets, so
# only root may read it. The key and the sign-ins of the Spotify experiment (volume
# motif_spotify-data) are never in it (ADR 0168).
#
# Exit status: 0 done, 1 failed, 2 wrong usage or a refused file (nothing was
# changed).
set -eu

PROJECT=motif
DB=$PROJECT-db-1
START_TIMEOUT_SECONDS=600
KEEP=3 # backups that the scripts made by themselves, per kind
FORMAT=1
# db-password is not among them: it belongs to the database that is there.
KEY_FILES="browser.crt browser.key control.crt control.key hmac.key"

# Tests only, as in install.sh: a folder that stands for /.
root=
if [ -n "${MOTIF_INSTALL_TEST_ROOT:-}" ] && [ -f "$MOTIF_INSTALL_TEST_ROOT/motif-install-test-root" ]; then
	root=$MOTIF_INSTALL_TEST_ROOT
fi
STATE=$root/etc/motif
BACKUPS=$root/var/backups/motif

# The caller's environment must not win over /etc/motif/env.
unset CDPATH COMPOSE_FILE COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_ENV_FILES DOCKER_CONTEXT TAR_OPTIONS \
	MOTIF_SERVER_IMAGE MOTIF_AUDIO_IMAGE MOTIF_SPOTIFY_IMAGE MOTIF_SECRETS_DIR MOTIF_INSTALL_DIR \
	MOTIF_DUCKDNS_NAME MOTIF_OWN_DOMAIN MOTIF_DUCKDNS_TOKEN_SUM \
	MOTIF_PUBLIC_ORIGIN MOTIF_LAN_ADDRESS MOTIF_MUSIC_DIR MOTIF_MUSIC_BIND MOTIF_CERTIFICATE_SUM \
	MOTIF_HTTPS_PORT MOTIF_HTTP_PORT MOTIF_CLIENT_PORT MOTIF_AUDIO_PORT MOTIF_STREAM_BUFFER_MS
export DOCKER_HOST=unix:///var/run/docker.sock
export LC_ALL=C
PATH=$PATH:/usr/sbin:/sbin
umask 077

usage() {
	cat <<USAGE
Usage: sudo server/backup.sh create [--to <folder>] [--with-music]
       sudo server/backup.sh list
       sudo server/backup.sh restore [--yes] <backup file>

create   saves accounts, speakers, rooms, settings and keys in one file and
         prints its path. The server keeps running.
           --to <folder>   where to put it, for example a USB disk or a NAS
                           (default: $BACKUPS)
           --with-music    also save the music uploaded in the browser
list     shows the backups in $BACKUPS.
restore  replaces the data of the installed server with that of a backup. The
         present data is saved first. Music in the backup is added; no file
         is deleted.
           --yes           do not ask

A backup holds passwords and keys: keep it where nobody else can read it.
USAGE
}

note() { printf '%s\n' "$*" >&2; } # the path is all that create prints on stdout

die() {
	printf '\nbackup.sh: %s\n' "$*" >&2
	exit 1
}

refuse() {
	printf 'backup.sh: %s\nNothing was changed.\n' "$*" >&2
	exit 2
}

# --- the installed server ----------------------------------------------------

setting() { sed -n "s/^$1='\(.*\)'\$/\1/p" "$STATE/env"; }

compose() {
	if [ -n "$(setting MOTIF_MUSIC_BIND)" ]; then set -- -f "$STATE/compose/compose.music.yaml" "$@"; fi
	if [ -n "$(setting MOTIF_DUCKDNS_NAME)" ]; then set -- -f "$STATE/compose/compose.duckdns.yaml" "$@"; fi
	if [ -n "$(setting MOTIF_SPOTIFY_IMAGE)" ]; then set -- -f "$STATE/compose/compose.spotify.yaml" "$@"; fi
	if [ -n "$(setting MOTIF_MONITORING_DIR)" ]; then set -- -f "$STATE/compose/compose.monitoring.yaml" "$@"; fi
	docker compose --project-name "$PROJECT" --env-file "$STATE/env" \
		-f "$STATE/compose/compose.yaml" -f "$STATE/compose/compose.install.yaml" "$@" </dev/null >&2
}

# start_services [option]: all of them, with the files that are in /etc/motif.
start_services() { compose up --detach --remove-orphans "$@" --wait --wait-timeout "$START_TIMEOUT_SECONDS"; }

in_db() { docker exec --interactive "$DB" "$@"; }

# sql <database> <statement>...: as the superuser, over the container's socket.
sql() {
	database=$1
	shift
	for statement; do
		in_db psql --username=motif_bootstrap --dbname="$database" --no-psqlrc --quiet --no-align --tuples-only \
			--set=ON_ERROR_STOP=1 --command="$statement" </dev/null || return 1
	done
}

# database_up waits until the database answers and starts it when it is stopped.
db_started=
database_up() {
	tries=120
	while :; do
		state=$(docker inspect --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} {{.RestartCount}}' "$DB" 2>/dev/null) || state=
		case $state in
		"running healthy "*) return 0 ;;
		"running starting "*) ;;
		"exited "* | "created "*)
			[ -z "$db_started" ] || return 1
			db_started=1
			docker start "$DB" >/dev/null || return 1
			;;
		*) return 1 ;;
		esac
		tries=$((tries - 1))
		[ "$tries" -gt 0 ] || return 1
		sleep 5
	done
}

# schema_version prints the newest applied migration, 0 when the server has
# never set up the database.
schema_version() {
	table=$(sql motif "SELECT to_regclass('goose_db_version') IS NOT NULL") || return 1
	if [ "$table" = t ]; then
		sql motif 'SELECT max(version_id) FROM goose_db_version WHERE is_applied'
	else
		echo 0
	fi
}

music_folder() { docker volume inspect --format '{{.Mountpoint}}' "${PROJECT}_library-data"; }

# --- create ------------------------------------------------------------------

# create <kind> <folder> <1 = with music>: leaves the new file's path in $file.
create() {
	kind=$1 folder=$2 music=$3
	database_up || {
		note "The database does not answer. Its messages: sudo docker compose -p $PROJECT logs --tail 50 db"
		return 1
	}
	work=$folder/.motif-backup.new
	rm -rf "$work" && mkdir "$work" || return 1
	schema=$(schema_version) || return 1
	in_db pg_dump --username=motif_bootstrap --dbname=motif --format=custom </dev/null >"$work/database.dump" || return 1
	# A dump that was cut off has no readable list of contents.
	in_db pg_restore --list <"$work/database.dump" >/dev/null || return 1
	now=$(date -u +%Y%m%d-%H%M%S)
	cat >"$work/info" <<INFO || return 1
format=$FORMAT
created=$now
commit=$(sed -n 's/^commit=//p' "$STATE/release" 2>/dev/null)
schema=$schema
music=$([ -n "$music" ] && echo yes || echo no)
INFO
	set -- env secrets
	[ ! -f "$STATE/release" ] || set -- "$@" release
	tar --create --file "$work/backup.tar" --numeric-owner -C "$work" info database.dump -C "$STATE" "$@" || return 1
	if [ -n "$music" ]; then
		source=$(music_folder) || return 1
		status=0
		tar --append --file "$work/backup.tar" --numeric-owner --exclude='.motif-upload-*.part' \
			--transform='s,^\.,library-data,S' -C "$source" . || status=$?
		# 1: a file was changed or deleted in the browser meanwhile.
		[ "$status" -le 1 ] || return 1
		[ "$status" = 0 ] || note "Some music was changed during the copy, so its newest state may be missing."
	fi
	file=$folder/motif-$now-$kind.tar
	n=1
	while [ -e "$file" ]; do
		n=$((n + 1))
		file=$folder/motif-$now-${kind}_$n.tar # sorts after the first
	done
	mv "$work/backup.tar" "$file" && rm -rf "$work" && sync || return 1
}

# prune <kind>: keeps the newest of those the scripts made by themselves.
prune() {
	find "$BACKUPS" -maxdepth 1 -name "motif-*-$1*.tar" | sort | head -n "-$KEEP" | while IFS= read -r old; do
		rm -f "$old"
	done
}

# --- restore -----------------------------------------------------------------

info() { sed -n "s/^$1=//p" "$work_restore/info"; }

# fill_database restores into a database of its own.
fill_database() {
	sql postgres 'DROP DATABASE IF EXISTS motif_restore WITH (FORCE)' \
		'CREATE DATABASE motif_restore OWNER motif TEMPLATE template0' || return 1
	in_db pg_restore --username=motif_bootstrap --dbname=motif_restore --role=motif --no-owner --exit-on-error \
		<"$work_restore/database.dump"
}

add_music() {
	target=$(music_folder) || return 1
	tar --extract --file "$backup" --numeric-owner --same-permissions -C "$target" --strip-components=1 library-data
}

# exchange_databases gives the restored database the name motif.
exchange_databases() {
	sql postgres 'DROP DATABASE IF EXISTS motif_replaced WITH (FORCE)' \
		"SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname = 'motif'" \
		'BEGIN; ALTER DATABASE motif RENAME TO motif_replaced; ALTER DATABASE motif_restore RENAME TO motif; COMMIT' >/dev/null
}

# restore <file> <1 = do not ask> <1 = into the empty database of a new
# PostgreSQL>: the last is for install.sh, which has stopped the server and
# starts it itself (ADR 0162). Only the database is restored then.
restore() {
	backup=$1 yes=$2 new_database=$3
	[ -f "$backup" ] || refuse "There is no file $backup."
	work_restore=$STATE/.restore
	rm -rf "$work_restore"
	mkdir "$work_restore"
	tar --extract --file "$backup" --numeric-owner --same-permissions -C "$work_restore" info database.dump secrets 2>/dev/null ||
		refuse "$backup is not a complete motif backup."
	[ "$(info format)" = "$FORMAT" ] || refuse "$backup has another format than this version reads. Use the newest version."
	for f in $KEY_FILES; do
		[ -s "$work_restore/secrets/$f" ] || refuse "$backup is not a complete motif backup: $f is missing."
	done
	# After a failed update the database's container may be the new version's.
	compose up --detach db || true
	database_up || refuse "The database does not answer, so nothing can be restored. If it is broken for good, remove the server and install it again (docs/install.md), then restore."
	known=$(schema_version) || known=0
	schema=$(info schema)
	case $schema in '' | *[!0-9]*) refuse "$backup is not a complete motif backup." ;; esac
	if [ -n "$new_database" ]; then
		[ "$known" = 0 ] || refuse "The new database holds data already."
		fill_database || die "the database could not be restored."
		exchange_databases || die "the restored database could not take the place of the empty one."
		sql postgres 'DROP DATABASE motif_replaced WITH (FORCE)' || note "The empty database motif_replaced could not be removed."
		return 0
	fi
	# The server has brought its database to the newest version it knows.
	[ "$known" = 0 ] || [ "$schema" -le "$known" ] ||
		refuse "$backup comes from a newer version of motif (database $schema, installed $known). Update this server first."

	if [ -z "$yes" ]; then
		[ -t 0 ] || refuse "There is no terminal to ask on. Add --yes to restore."
		printf 'This replaces accounts, speakers, rooms and settings in motif with those of %s UTC.\nMusic stops. Restore now? [y/N] ' "$(info created)"
		read -r answer || answer=
		case $answer in y | Y | yes | Yes | YES) ;; *) refuse "Not restored." ;; esac
	fi

	note "Saving the present data first."
	safety=
	if mkdir -p "$BACKUPS" && create before-restore "$BACKUPS" ''; then
		safety=$file
		prune before-restore
		note "  $safety"
	else
		note "That failed. The present database is kept as motif_replaced beside the restored one."
	fi

	stage=stopped
	for service in server announcer; do
		id=$(docker ps --quiet --filter "label=com.docker.compose.project=$PROJECT" --filter "label=com.docker.compose.service=$service")
		[ -z "$id" ] || docker stop "$id" >/dev/null || die "the server could not be stopped."
	done
	note "Restoring the database."
	# Until the exchange the present database is whole.
	fill_database || die "the database could not be restored."
	exchange_databases ||
		die "the restored database could not take the place of the present one."
	stage=replaced
	[ -z "$safety" ] || sql postgres 'DROP DATABASE motif_replaced WITH (FORCE)' || note "The old database motif_replaced could not be removed."

	recreate=
	for f in $KEY_FILES; do
		cmp -s "$work_restore/secrets/$f" "$STATE/secrets/$f" || recreate=--force-recreate # a container keeps the files it was created with
	done
	if [ -n "$recreate" ]; then
		note "Restoring the keys."
		rm -rf "$STATE/.secrets.new" "$STATE/secrets.replaced"
		cp -a "$STATE/secrets" "$STATE/.secrets.new"
		for f in $KEY_FILES; do cp -p --remove-destination "$work_restore/secrets/$f" "$STATE/.secrets.new/$f"; done
		mv "$STATE/secrets" "$STATE/secrets.replaced"
		mv "$STATE/.secrets.new" "$STATE/secrets"
		[ -z "$safety" ] || rm -rf "$STATE/secrets.replaced"
		sum=$(sha256sum <"$STATE/secrets/browser.crt")
		sed "s/^MOTIF_CERTIFICATE_SUM=.*/MOTIF_CERTIFICATE_SUM='${sum%% *}'/" "$STATE/env" >"$STATE/.new-file"
		chmod 0644 "$STATE/.new-file"
		mv "$STATE/.new-file" "$STATE/env"
	fi
	if [ "$(info music)" = yes ]; then
		note "Restoring the uploaded music."
		add_music || die "the uploaded music could not be restored completely. Accounts and settings are restored."
	fi
	sync
	note "Starting the services."
	# shellcheck disable=SC2086 # empty or one option
	start_services $recreate || die "the data is restored, but the services did not start. Look at the messages with: sudo docker compose -p $PROJECT logs --tail 50
${safety:+The data from before is in $safety}"
	stage=
	note "motif is running with the restored data."
	[ -z "$safety" ] || note "The data from before is in $safety"
}

# --- arguments ---------------------------------------------------------------

command=${1:-}
[ $# = 0 ] || shift
to=$BACKUPS kind=manual with_music='' yes='' new_database='' given=''
case $command in
create | list | restore) ;;
--help | -h)
	usage
	exit 0
	;;
*)
	usage >&2
	exit 2
	;;
esac
while [ $# -gt 0 ]; do
	case $command/$1 in
	create/--to)
		[ -n "${2:-}" ] || refuse "--to needs a folder"
		to=$2
		shift
		;;
	create/--with-music) with_music=1 ;;
	create/--before-update) kind=update ;; # install.sh
	restore/--yes) yes=1 ;;
	restore/--into-new-database) new_database=1 ;; # install.sh
	restore/-*) refuse "unknown option $1" ;;
	restore/*)
		[ -z "$given" ] || refuse "only one backup can be restored"
		given=$1
		;;
	*) refuse "unknown argument $1" ;;
	esac
	shift
done
[ "$command" != restore ] || [ -n "$given" ] || refuse "name the backup file; server/backup.sh list shows them"
[ "$(id -u)" = 0 ] || refuse "run it with sudo"

if [ "$command" = list ]; then
	[ ! -d "$BACKUPS" ] || find "$BACKUPS" -maxdepth 1 -name 'motif-*.tar' | sort
	exit 0
fi

if [ ! -f "$STATE/env" ] || [ ! -d "$STATE/secrets" ]; then
	refuse "motif is not installed here. Install it with server/install.sh first."
fi
# One lock with install.sh, which passes it on as descriptor 9 when it calls.
lock=$root/run/motif-install.lock
[ "$(readlink "/proc/$$/fd/9" 2>/dev/null)" = "$lock" ] || exec 9>"$lock"
flock -n 9 || refuse "install.sh or another backup.sh is still working. Wait until it has ended."

stage=
work=
work_restore=
finish() {
	status=$?
	trap - EXIT
	set +e
	if [ "$stage" = stopped ]; then
		note "The present data was not changed. Starting the services again."
		start_services || note "They did not start. Look at the messages with: sudo docker compose -p $PROJECT logs --tail 50"
	fi
	[ -z "$work" ] || rm -rf "$work"
	[ -z "$work_restore" ] || rm -rf "$work_restore"
	exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

if [ "$command" = restore ]; then
	restore "$given" "$yes" "$new_database"
	exit 0
fi
[ "$to" = "$BACKUPS" ] || [ -d "$to" ] || refuse "The folder $to does not exist. Is its disk connected?"
mkdir -p "$to"
create "$kind" "$to" "$with_music" || die "the backup failed (see above). No backup was written."
[ "$kind" = manual ] || prune "$kind"
[ "$kind" != manual ] || [ -z "$db_started" ] || docker stop "$DB" >/dev/null # as it was
printf '%s\n' "$file"
