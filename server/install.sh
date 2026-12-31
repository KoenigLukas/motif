#!/bin/sh
# Install or update the motif server on this machine (FEAT-004, ADR 0122):
#
#   sudo server/install.sh [options]        (--help lists them)
#
# It checks everything first, downloads the images of this release or builds
# them from this clone (ADR 0150), keeps the installation's state in /etc/motif
# (Compose files, settings, secrets) and starts the Compose project `motif`. It
# can be run again at any time: keys, the database and uploaded music are never
# replaced, except once the browser certificate of an old version (ADR 0149). An
# update saves the data first
# (server/backup.sh); when the new version does not start, the previous one
# comes back with that data (FEAT-005, ADR 0147). A new major version of
# PostgreSQL gets the data from that backup (FEAT-190, ADR 0162).
#
# --spotify adds the Spotify experiment (compose.spotify.yaml, ADR 0168). From an
# unpacked test bundle (deploy/install/spotify-test-bundle.sh) the script loads the
# bundle's images and keeps the version before it for --go-back.
#
# Exit status: 0 installed, 1 failed on the way, 2 wrong usage or a failed check
# (nothing was changed).
#
# Needs only a base Debian system, Docker Engine and git. Speaker nodes keep
# their own file /etc/motif/motif-node.yaml; this script never touches it.
set -eu

# Free space and memory that building the images needs. Measured on x86_64 with
# two cores (task test:install FULL=1): 6.3 GB and 1.1 GB. The rest is margin for
# the database and for the parallel compilers of a machine with more cores.
MIN_FREE_DISK_MB=8192
MIN_FREE_MEMORY_MB=2048
# Free space that downloading them needs: 1.3 GB unpacked, and the packed layers.
MIN_FREE_DISK_DOWNLOAD_MB=3072
# How long the services may take to become healthy.
START_TIMEOUT_SECONDS=600

PROJECT=motif
DB_VOLUME=${PROJECT}_db-data
SERVICE_UID=65532  # the server's user in its image
DATABASE_GID=999   # group `postgres` in the PostgreSQL image
SECRET_FILES="browser.crt browser.key control.crt control.key hmac.key db-password"
TCP_PORTS="80 443 9443 1704"

# Tests only: a folder that stands for /. It counts only when it holds the
# marker file, so a stray variable changes nothing.
root=
if [ -n "${MOTIF_INSTALL_TEST_ROOT:-}" ] && [ -f "$MOTIF_INSTALL_TEST_ROOT/motif-install-test-root" ]; then
	root=$MOTIF_INSTALL_TEST_ROOT
fi
STATE=$root/etc/motif

# The caller's environment must not redirect git, Compose or the build, and it
# would win over /etc/motif/env. The toolchain container uses this socket too.
unset CDPATH GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE \
	COMPOSE_FILE COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_ENV_FILES \
	DOCKER_CONTEXT DOCKER_DEFAULT_PLATFORM BUILDX_BUILDER \
	MOTIF_SERVER_IMAGE MOTIF_AUDIO_IMAGE MOTIF_SPOTIFY_IMAGE MOTIF_SECRETS_DIR MOTIF_INSTALL_DIR \
	MOTIF_DUCKDNS_NAME MOTIF_OWN_DOMAIN MOTIF_DUCKDNS_TOKEN_SUM \
	MOTIF_PUBLIC_ORIGIN MOTIF_LAN_ADDRESS MOTIF_MUSIC_DIR MOTIF_MUSIC_BIND MOTIF_CERTIFICATE_SUM \
	MOTIF_HTTPS_PORT MOTIF_HTTP_PORT MOTIF_CLIENT_PORT MOTIF_AUDIO_PORT MOTIF_STREAM_BUFFER_MS \
	MOTIF_MONITORING_DIR MOTIF_MONITORING_SUM
export DOCKER_HOST=unix:///var/run/docker.sock
export LC_ALL=C
PATH=$PATH:/usr/sbin:/sbin
umask 077

usage() {
	cat <<'USAGE'
Usage: sudo server/install.sh [options]

Installs the motif server from this clone, or updates it to the clone's commit.

  --role server            what to install (default: server, the only choice;
                           a speaker is the package motif-node)
  --address <name or IP>   the address people open in the browser; signing in
                           works only there (default: this machine's LAN IPv4
                           address)
  --music <folder>         an existing music folder; the server reads it below
                           /srv/motif-music (the exact path is printed)
  --no-music               forget the music folder of an earlier run
  --sound-buffer <ms>      how long the speakers hold the sound before it plays,
                           100 to 10000 (default: 1000). Less is heard sooner
                           after Play and Next; too little for the Wi-Fi gives
                           gaps
  --duckdns <name>         a free name from duckdns.org, such as my-motif: at
                           https://my-motif.duckdns.org no device needs a setup.
                           Asks for the token of your DuckDNS account. Read
                           "A certificate without setup" in docs/install.md
  --own-domain <name>      with --duckdns: open motif at a domain of yours, such
                           as music.example.org, whose records you set yourself
  --duckdns-token-file <file>  read the token from this file instead of asking
  --no-duckdns             forget the name, the token and the certificate
  --allow-public-address   install although the machine's address is public
  --yes                    do not ask before updating an existing server
  --build                  build the images of a new version on this machine
                           instead of downloading them (slow on a Raspberry Pi)
  --no-backup              update without saving the data first; there is no way
                           back then (for a server whose database is broken)
  --spotify                add the Spotify Connect experiment, which is off otherwise
  --no-spotify             remove it again
  --no-monitoring          leave out the charts and logs of the administration,
                           which need about 100 MB of memory, and delete what
                           they stored
  --monitoring             add them again
  --go-back                after a test version: bring back the version before it,
                           with the data saved then
  --help                   show this help

A later run keeps --address, --music, --sound-buffer, --duckdns, --spotify and
--no-monitoring unless they are given again.
USAGE
}

say() { printf '%s\n' "$*"; }

usage_error() {
	printf 'install.sh: %s\n' "$*" >&2
	printf 'Run server/install.sh --help for the options. Nothing was changed.\n' >&2
	exit 2
}

# die ends a run that has already started to work.
die() {
	printf '\ninstall.sh: %s\n' "$*" >&2
	exit 1
}

problems=
problem() {
	problems="$problems  - $*
"
}

stop_on_problems() {
	[ -n "$problems" ] || return 0
	printf 'The server cannot be installed yet:\n%s\nNothing was changed.\n' "$problems" >&2
	exit 2
}

# finish gives every exit one of the documented statuses, also an unexpected
# one, and removes what an interrupted run left half written.
stage=check
paused=
finish() {
	status=$?
	trap - EXIT
	# Stopped for a move of the database that did not begin.
	# shellcheck disable=SC2086 # one ID per service
	if [ "$stage" = work ] && [ -n "$paused" ] && [ "$status" != 0 ]; then
		docker start $paused >/dev/null
		rm -f "$STATE/.paused"
	fi
	if [ "$stage" = switch ] && [ "$status" != 0 ]; then
		go_back
		status=1
	elif [ "$stage" != check ]; then
		repair_secrets
		rm -rf "$STATE/.secrets.new" "$STATE/.new-file" "$STATE/.previous.new" "$STATE/.before-test.new"
		[ "$status" = 0 ] || status=1
	elif [ "$status" != 0 ]; then
		status=2
	fi
	exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

# go_back brings the previous version back after an update that failed or was
# interrupted. The terminal may be gone, so it does not depend on its output.
go_back() {
	set +e
	trap '' HUP INT TERM PIPE
	say ""
	[ -n "$want_back" ] || say "The update failed."
	say "Going back to the previous version; this can take some minutes."
	log=$root/var/backups/motif/last-rollback.log
	(
		set -e
		repair_secrets # before the previous env: it tells by the present one
		docker compose --project-name "$PROJECT" logs --no-color --tail 200 || true # of the version that failed
		rm -rf "$STATE/.new-file" "$STATE/.secrets.new" "$STATE/compose"
		cp -a "$STATE/previous/compose" "$STATE/compose"
		for f in env release; do
			cp -p "$STATE/previous/$f" "$STATE/.new-file"
			mv -f "$STATE/.new-file" "$STATE/$f"
		done
		# A build of the same commit with other local changes took the names.
		while read -r id name; do docker tag "$id" "$name"; done <"$STATE/previous/images"
		if [ -n "$move_database" ]; then # its space may be what is missing
			docker stop "$PROJECT-db-1" || true
			docker rm "$PROJECT-db-1" || true
			files=$(database_files)
			rm -rf "${files:?}/$postgres_new"
		fi
		sh "$server_dir/backup.sh" restore --yes "$(cat "$STATE/previous/backup")"
	) </dev/null >"$log" 2>&1
	failed=$? # the subshell as a condition would run without its set -e
	if [ "$failed" = 0 ]; then
		# The version before the test runs again, so nothing leads back to it any more.
		if [ "$(image_commit "$before_test")" = "$(image_commit "$STATE")" ]; then
			saved=$(cat "$before_test/backup") backup=$(cat "$STATE/previous/backup")
			[ "$saved" = "$backup" ] || ! cmp -s "$saved" "$backup" || rm -f "$saved" # the second name
			rm -rf "$before_test"
		fi
		rm -rf "$STATE/previous" "$STATE/.paused"
		if [ -n "$spotify" ] && [ -z "$(setting MOTIF_SPOTIFY_IMAGE)" ]; then # made by the version that failed
			for volume in $spotify_run $spotify_data_new; do docker volume rm "$volume" >/dev/null 2>&1; done
		fi
		say "The previous version is running again, with the data saved before the update."
	else
		tail -n 15 "$log"
		say ""
		if [ -n "$want_back" ]; then
			say "Going back failed, so motif may not be running. The data from before the test is in"
			say "  $(cat "$STATE/previous/backup")"
			say "After fixing the cause, try to go back again:"
			say "  sudo $(quote "$server_dir/install.sh") --go-back"
		else
			say "Going back failed too, so motif may not be running. The data from before the update is in"
			say "  $(cat "$STATE/previous/backup")"
			say "After fixing the cause, run this script again."
		fi
	fi
	if [ -n "$want_back" ]; then say "Details: $log"; else say "Details and the messages of the failed version: $log"; fi
}

sum_of() { sha256sum "$1" 2>/dev/null | cut -d ' ' -f 1; }

# repair_secrets completes or undoes an exchange of the folder of secrets that
# was cut off. Until env names the certificate of the new folder, this script has
# started no service with it, so the old folder returns. backup.sh exchanges it
# likewise, with secrets.replaced.
repair_secrets() {
	if [ -d "$STATE/.secrets.old" ]; then
		if [ ! -e "$STATE/secrets" ] || [ "$(sum_of "$STATE/.secrets.old/browser.crt")" = "$(setting MOTIF_CERTIFICATE_SUM)" ]; then
			rm -rf "$STATE/.secrets.new"
			[ ! -e "$STATE/secrets" ] || mv "$STATE/secrets" "$STATE/.secrets.new"
			mv "$STATE/.secrets.old" "$STATE/secrets"
		else
			rm -rf "$STATE/.secrets.old"
		fi
	elif [ ! -e "$STATE/secrets" ] && [ -d "$STATE/secrets.replaced" ]; then
		mv "$STATE/secrets.replaced" "$STATE/secrets"
	fi
}

# Values of our own files are read, never executed.
setting() { sed -n "s/^$1='\(.*\)'\$/\1/p" "${2:-$STATE/env}" 2>/dev/null || true; }

released() { sed -n "s/^$1=//p" "$STATE/release" 2>/dev/null || true; }

# The first 12 characters of the commit that a folder's env and its release file
# name. In $STATE they differ while an update is not finished.
image_commit() { setting MOTIF_SERVER_IMAGE "$1/env" | sed 's/.*:installed-//'; }
release_commit() { sed -n 's/^commit=\(.\{12\}\).*/\1/p' "$1/release" 2>/dev/null || true; }
one_version() { [ "$(image_commit "$1")" = "$(release_commit "$1")" ]; }

have() { command -v "$1" >/dev/null 2>&1; }

quote() { printf "'%s'" "$(printf %s "$1" | sed "s/'/'\\\\''/g")"; }

# this_command prints how to run this script again, with this run's options
# that matter and the given ones added.
this_command() {
	printf 'sudo %s' "$(quote "$server_dir/install.sh")"
	[ -z "$music_given" ] || printf ' --music %s' "$(quote "$music_given")"
	[ -z "$no_music" ] || printf ' --no-music'
	[ -z "$sound_buffer" ] || printf ' --sound-buffer %s' "$sound_buffer"
	[ -z "$duckdns_given" ] || printf ' --duckdns %s' "$duckdns_given"
	[ -z "$own_domain_given" ] || printf ' --own-domain %s' "$own_domain_given"
	[ -z "$token_file" ] || printf ' --duckdns-token-file %s' "$(quote "$token_file")"
	[ -z "$no_duckdns" ] || printf ' --no-duckdns'
	[ -z "$allow_public" ] || printf ' --allow-public-address'
	[ -z "$build_here" ] || printf ' --build'
	[ -z "$spotify_given" ] || printf ' --spotify'
	[ -z "$no_spotify" ] || printf ' --no-spotify'
	[ -z "$monitoring_given" ] || printf ' --monitoring'
	[ -z "$no_monitoring_given" ] || printf ' --no-monitoring'
	[ $# = 0 ] || printf ' %s' "$@"
}

# answered reads an answer and succeeds on a yes.
answered() {
	read -r answer || answer=
	case $answer in y | Y | yes | Yes | YES) ;; *) return 1 ;; esac
}

# confirm <question> <what --yes does>: ends the script without a yes.
confirm() {
	[ -z "$yes" ] || return 0
	if [ ! -t 0 ]; then
		say "Nothing was changed: there is no terminal to ask on. Run again with --yes to $2." >&2
		exit 2
	fi
	printf '%s [y/N] ' "$1"
	if ! answered; then
		say "Nothing was changed."
		exit 2
	fi
}

# --- Spotify (ADR 0168) and test versions ----------------------------------------

spotify_run=${PROJECT}_spotify-run
spotify_data=${PROJECT}_spotify-data
before_test=$STATE/before-test

# spotify_volume prints the volume's name when it exists, and fails when Docker
# does not list its volumes: that is not "no data".
spotify_volume() { docker volume ls --quiet --filter "name=^$spotify_data\$"; }

# forget_spotify removes what the Spotify service left, once its container is
# gone: the key and the sign-ins only after a yes, never because of --yes.
forget_spotify() {
	docker volume rm "$spotify_run" >/dev/null 2>&1 || true
	if stored=$(spotify_volume) && [ -z "$stored" ]; then return 0; fi
	say ""
	if [ -z "$yes" ] && [ -t 0 ]; then
		printf 'Also delete the Spotify key and sign-ins that are stored on this machine? [y/N] '
		if answered && docker volume rm "$spotify_data" >/dev/null; then
			say "The Spotify key and sign-ins are deleted."
			return 0
		fi
	fi
	say "The Spotify key and sign-ins are still stored on this machine. To delete them:"
	say "  sudo docker volume rm $spotify_data"
}

# forget_monitoring deletes the charts and logs, once their containers are gone.
forget_monitoring() {
	for name in monitoring-data logs-data collector-data docker-logs-run; do
		docker volume rm "${PROJECT}_$name" >/dev/null 2>&1 || true
	done
}

# remove_old_images removes those of other commits: a Pi's disk is small, and an
# older server could not use the updated database anyway. One that a container
# still uses stays, and so does the version before a test.
remove_old_images() {
	keep=" $(setting MOTIF_SERVER_IMAGE) $(setting MOTIF_AUDIO_IMAGE) $(setting MOTIF_SPOTIFY_IMAGE) $(cut -d ' ' -f 2 "$before_test/images" 2>/dev/null | tr '\n' ' ')"
	docker image ls --format '{{.Repository}}:{{.Tag}}' --filter 'reference=motif-*:installed-*' |
		while read -r image; do
			case $keep in *" $image "*) continue ;; esac
			case $image in
			motif-server:installed-* | motif-audio:installed-* | motif-spotify:installed-*)
				[ -n "$(docker ps --all --quiet --filter "ancestor=$image")" ] ||
					docker image rm "$image" >/dev/null 2>&1 || true
				;;
			esac
		done
}

# --- the music folder --------------------------------------------------------

# mount_of prints the mount that holds a folder, from the same table the
# server reads: mount point, type and source, one per line. The last entry of
# a mount point is the visible one.
mount_of() {
	FOLDER=$1 awk '
		function plain(s) { gsub(/\\040/, " ", s); gsub(/\\043/, "#", s); return s }
		{ point = plain($5)
		  if (point != "/" && point != ENVIRON["FOLDER"] && index(ENVIRON["FOLDER"], point "/") != 1) next
		  if (length(point) < length(best)) next
		  for (i = 7; i < NF && $i != "-"; i++);
		  best = point; type = $(i + 1); source = plain($(i + 2)) }
		END { if (best != "") printf "%s\n%s\n%s\n", best, type, source }' "$root/proc/self/mountinfo" 2>/dev/null || true
}

# may_bind_parent refuses the folders whose other content is none of the
# server's business, and those that are empty after a restart (/run, /tmp).
may_bind_parent() {
	case $1 in
	/home/*/*) return 0 ;;
	/ | /home | /home/* | /opt | /tmp | /tmp/*) return 1 ;;
	/bin* | /boot* | /dev* | /etc* | /lib* | /proc* | /root* | /run* | /sbin* | /sys* | /usr* | /var*) return 1 ;;
	esac
}

# server_may <test> <folder> <path in it>: asks as the server's user from
# inside the folder, because only the folder is mounted and not the path to it.
server_may() {
	# shellcheck disable=SC2016 # the inner shell expands them
	(cd "$2" && setpriv --reuid="$SERVICE_UID" --regid="$SERVICE_UID" --clear-groups \
		sh -c 'test "$1" "$2" && test -x "$2"' sh "$1" "./$3") 2>/dev/null
}

# --- addresses -------------------------------------------------------------

is_ipv4() {
	case $1 in *[!0-9.]* | '') return 1 ;; esac
	printf '%s\n' "$1" | awk -F. '
		NF != 4 { exit 1 }
		{ for (i = 1; i <= 4; i++) if ($i !~ /^(0|[1-9][0-9]?[0-9]?)$/ || $i > 255) exit 1 }'
}

is_private_ipv4() {
	case $1 in
	10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].*) return 0 ;;
	esac
	return 1
}

# in_home <name or IPv4 address>: whether motif's own certificate authority may
# vouch for it (homeNames and homeNetworks in internal/keys/homeca.go).
in_home() {
	if is_ipv4 "$1"; then
		case $1 in 169.254.* | 127.*) return 0 ;; esac
		is_private_ipv4 "$1"
		return
	fi
	case .$1 in *.local | *.localhost | *.home.arpa | *.internal | *.lan | *.home) return 0 ;; esac
	return 1
}

is_host_name() {
	case $1 in *[!a-z0-9.-]* | '') return 1 ;; esac
	printf '%s\n' "$1" | awk -F. '
		length($0) > 253 || $NF ~ /^[0-9]+$/ { exit 1 }
		{ for (i = 1; i <= NF; i++) if (length($i) > 63 || $i !~ /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/) exit 1 }'
}

# lan_ipv4 prints the IPv4 address of the interface of the default route.
lan_ipv4() {
	route=$(ip -4 route show default 2>/dev/null | awk '
		{ dev = ""; src = ""; metric = 0
		  for (i = 1; i < NF; i++) {
			if ($i == "dev") dev = $(i + 1)
			if ($i == "src") src = $(i + 1)
			if ($i == "metric") metric = $(i + 1)
		  }
		  if (dev != "" && (best == "" || metric + 0 < low)) { best = dev " " src; low = metric + 0 } }
		END { print best }')
	[ -n "$route" ] || return 0
	if [ -n "${route#* }" ]; then
		say "${route#* }"
	else
		ip -4 -o addr show dev "${route%% *}" scope global 2>/dev/null |
			awk 'NR == 1 { sub("/.*", "", $4); print $4 }'
	fi
}

# --- arguments -------------------------------------------------------------

role=
address=
music=
no_music=
sound_buffer=
duckdns=
own_domain=
token_file=
no_duckdns=
allow_public=
yes=
no_backup=
build_here=
spotify=
no_spotify=
monitoring=
no_monitoring=
want_back=

while [ $# -gt 0 ]; do
	case $1 in
	--role | --address | --music | --sound-buffer | --duckdns | --own-domain | --duckdns-token-file)
		if [ $# -lt 2 ] || [ -z "$2" ]; then usage_error "$1 needs a value"; fi
		case $1 in
		--role) role=$2 ;;
		--address) address=$2 ;;
		--music) music=$2 ;;
		--sound-buffer) sound_buffer=$2 ;;
		--duckdns) duckdns=$2 ;;
		--own-domain) own_domain=$2 ;;
		--duckdns-token-file) token_file=$2 ;;
		esac
		shift
		;;
	--no-music) no_music=1 ;;
	--no-duckdns) no_duckdns=1 ;;
	--allow-public-address) allow_public=1 ;;
	--yes) yes=1 ;;
	--no-backup) no_backup=1 ;;
	--build) build_here=1 ;;
	--spotify) spotify=1 ;;
	--no-spotify) no_spotify=1 ;;
	--monitoring) monitoring=1 ;;
	--no-monitoring) no_monitoring=1 ;;
	--go-back) want_back=1 ;;
	--help | -h)
		usage
		exit 0
		;;
	*) usage_error "unknown option $1" ;;
	esac
	shift
done

case ${role:-server} in
server) ;;
speaker | both) usage_error "--role $role is not available: this script installs only the server (--role server). A speaker is the package motif-node; see the install guide" ;;
*) usage_error "--role must be server, speaker or both, not $role" ;;
esac
music_given=$music
[ -z "$music" ] || [ -z "$no_music" ] || usage_error "--music and --no-music exclude each other"
spotify_given=$spotify
[ -z "$spotify" ] || [ -z "$no_spotify" ] || usage_error "--spotify and --no-spotify exclude each other"
monitoring_given=$monitoring
no_monitoring_given=$no_monitoring
[ -z "$monitoring" ] || [ -z "$no_monitoring" ] || usage_error "--monitoring and --no-monitoring exclude each other"
case $sound_buffer in
'') ;;
*[!0-9]* | 0* | ??????*) usage_error "--sound-buffer must be a number from 100 to 10000 (milliseconds), not $sound_buffer" ;;
*)
	if [ "$sound_buffer" -lt 100 ] || [ "$sound_buffer" -gt 10000 ]; then
		usage_error "--sound-buffer must be a number from 100 to 10000 (milliseconds), not $sound_buffer"
	fi
	;;
esac
if [ -n "$address" ]; then
	address=$(printf '%s' "$address" | tr '[:upper:]' '[:lower:]')
	is_ipv4 "$address" || is_host_name "$address" ||
		usage_error "--address must be a host name or an IPv4 address without https:// and without a port, not $address"
fi
if [ -n "$duckdns$own_domain$token_file" ] && [ -n "$no_duckdns" ]; then
	usage_error "--no-duckdns excludes the other options of a public name"
fi
if [ -n "$duckdns" ]; then
	duckdns=$(printf '%s' "$duckdns" | tr '[:upper:]' '[:lower:]')
	duckdns=${duckdns%.duckdns.org}
	case $duckdns in *.*) false ;; *) is_host_name "$duckdns" ;; esac ||
		usage_error "--duckdns must be the name that you chose at duckdns.org, such as my-motif, not $duckdns"
fi
if [ -n "$own_domain" ]; then
	own_domain=$(printf '%s' "$own_domain" | tr '[:upper:]' '[:lower:]')
	case $own_domain in *.duckdns.org) false ;; *.*) is_host_name "$own_domain" && ! in_home "$own_domain" ;; *) false ;; esac ||
		usage_error "--own-domain must be a name in a domain of yours, such as music.example.org, not $own_domain"
fi
duckdns_given=$duckdns
own_domain_given=$own_domain

# --- checks: nothing is changed before stop_on_problems has passed -----------

case $(uname -s)/$(uname -m) in
Linux/x86_64 | Linux/aarch64) ;;
*) problem "This system is $(uname -s) on $(uname -m). motif needs 64-bit Linux on x86_64 or aarch64 (arm64), for example Raspberry Pi OS 64-bit or Debian 13." ;;
esac
if [ "$(id -u)" != 0 ]; then
	problem "The script needs root: run it with sudo. The other checks need root too, so they did not run."
	stop_on_problems
fi

lock=$root/run/motif-install.lock
exec 9>"$lock"
if ! flock -n 9; then
	problem "Another run of install.sh is still working. Wait until it has ended."
	stop_on_problems
fi

for tool in ip ss; do
	have "$tool" || problem "The command $tool is missing. Install the package iproute2."
done

# The announcer uses the name motif.local, so that it does not take the host's.
case $(uname -n) in
motif | motif.*) say "Warning: this machine is named motif, the name under which the server announces itself. Speakers still find it, but another host name avoids a conflict over motif.local." ;;
esac

# The clone, or an unpacked test bundle, which has no git history.
server_dir=$(cd "$(dirname "$0")" && pwd -P)
clone=$(dirname "$server_dir")
commit=
dirty=no
test_version=
bundle=$server_dir/deploy/install/test-bundle
in_bundle() { sed -n "s/^$1=//p" "$bundle"; }
if [ -f "$bundle" ] && [ ! -e "$clone/.git" ]; then
	test_version=$(in_bundle version)
	commit=$(in_bundle commit)
	(cd "$clone" && sha256sum --check --status SHA256SUMS) 2>/dev/null ||
		problem "The test bundle in $clone is damaged. Copy and unpack it again."
	case $(uname -m)/$(in_bundle arch) in
	x86_64/amd64 | aarch64/arm64) ;;
	*) problem "This test bundle is for $(in_bundle arch), and this machine is $(uname -m)." ;;
	esac
	[ -z "$build_here$no_backup" ] || problem "A test bundle has its own images and always saves the data first. Leave out --build and --no-backup."
elif ! have git; then
	problem "git is missing. Install the package git."
else
	# Root may read a clone that belongs to another user, and never writes to it.
	export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0="$clone"
	export GIT_OPTIONAL_LOCKS=0
	if commit=$(git -C "$server_dir" rev-parse --verify --quiet 'HEAD^{commit}' 2>/dev/null) &&
		[ "$(git -C "$server_dir" rev-parse --show-toplevel)" = "$clone" ]; then
		[ -z "$(git -C "$server_dir" status --porcelain)" ] || dirty=yes
	else
		commit=
		problem "$clone is not a git clone of motif. Clone the repository with git and run server/install.sh from there."
	fi
fi
short=$(printf %.12s "$commit")
server_image=motif-server:installed-$short
audio_image=motif-audio:installed-$short
spotify_image=motif-spotify:installed-$short
# version_of <commit>: what a person calls it, the number of a published version first.
version_of() {
	version=$(git -C "$server_dir" describe --tags --exact-match --match 'v[0-9]*' "$1" 2>/dev/null) || version=
	printf '%scommit %.12s' "${version:+${version#v}, }" "$1"
}

# Docker.
docker_ok=
docker_root=/var/lib/docker
if ! have docker; then
	problem "Docker is missing. Install Docker Engine as described at https://docs.docker.com/engine/install/ and run this script again."
elif ! info=$(docker info --format '{{.OperatingSystem}}|{{.DockerRootDir}}|{{.SecurityOptions}}' 2>/dev/null); then
	problem "Docker Engine does not answer. Start it with: sudo systemctl start docker"
else
	docker_ok=1
	docker_root=${info#*|}
	docker_root=${docker_root%%|*}
	case $info in
	*"Docker Desktop"*) problem "This is Docker Desktop. motif needs Docker Engine: https://docs.docker.com/engine/install/" ;;
	esac
	case $info in
	*name=rootless* | *name=userns*) problem "Docker runs rootless or with remapped users. motif needs Docker Engine in its normal mode." ;;
	esac
	case $(docker version --format '{{.Server.Arch}}' 2>/dev/null) in
	amd64 | arm64) ;;
	*) problem "Docker Engine is not a 64-bit version (amd64 or arm64)." ;;
	esac
	if ! compose_version=$(docker compose version --short 2>/dev/null); then
		problem "The Docker Compose plugin is missing. Install the package docker-compose-plugin (https://docs.docker.com/compose/install/linux/)."
	elif ! printf '%s\n' "${compose_version#v}" | awk -F. '{ exit !($1 > 2 || ($1 == 2 && $2 >= 25)) }'; then
		problem "Docker Compose $compose_version is too old. motif needs 2.25 or newer."
	fi
	if ! have systemctl; then
		say "Note: there is no systemd here. Make sure that Docker starts with the machine."
	elif [ "$(systemctl is-enabled docker.service 2>/dev/null)" != enabled ]; then
		problem "Docker does not start with the machine. Enable it with: sudo systemctl enable docker.service"
	fi
fi

# What is installed already.
old_commit=$(released commit)
old_address=$(setting MOTIF_ADDRESS)
old_origin=$(setting MOTIF_PUBLIC_ORIGIN)
old_lan=$(setting MOTIF_LAN_ADDRESS)
old_bind=$(setting MOTIF_MUSIC_BIND)
# The public name (ADR 0191). --duckdns alone gives up an own domain.
if [ -z "$no_duckdns$duckdns" ]; then
	duckdns=$(setting MOTIF_DUCKDNS_NAME)
	own_domain=${own_domain:-$(setting MOTIF_OWN_DOMAIN)}
fi
public_host=
[ -z "$duckdns" ] || public_host=${own_domain:-$duckdns.duckdns.org}
[ -z "$own_domain$token_file" ] || [ -n "$duckdns" ] ||
	problem "--own-domain and --duckdns-token-file need a name at DuckDNS too: add --duckdns."
stream_buffer=${sound_buffer:-$(setting MOTIF_STREAM_BUFFER_MS)}
tried_image=$(setting MOTIF_SERVER_IMAGE)
address_from="given with --address"
[ -n "$address" ] || address_from="kept from an earlier run"
address=${address:-$old_address}

# The way back from a test version. It uses the images and files that were kept.
move_database=
spotify_data_new=
if [ -n "$want_back" ]; then
	if [ ! -f "$before_test/backup" ] || [ ! -f "$(cat "$before_test/backup")" ]; then
		problem "There is no version from before a test to go back to."
	elif [ -n "$docker_ok" ]; then
		while read -r id name; do
			docker image inspect "$id" >/dev/null 2>&1 || problem "The image $name of the version before the test is gone."
		done <"$before_test/images"
		one_version "$before_test" ||
			problem "The files in $before_test are of two versions of motif, so they do not lead back to the one before the test. The data saved before a test is in $root/var/backups/motif, in the files that end in -before-test.tar."
	fi
	stop_on_problems
	say "This brings back the version before the test (commit $(release_commit "$before_test")) with the data saved then:"
	say "  $(cat "$before_test/backup")"
	say "What was changed since is saved in $root/var/backups/motif, but motif no longer shows it."
	confirm "Go back now?" "go back"
	stage=work
	rm -rf "$STATE/.previous.new" "$STATE/previous"
	cp -a "$before_test" "$STATE/.previous.new"
	mv "$STATE/.previous.new" "$STATE/previous"
	go_back
	[ "$failed" = 0 ] || exit 1
	remove_old_images
	forget_spotify
	exit 0
fi

# The Spotify experiment: as given, or as before.
old_spotify=$(setting MOTIF_SPOTIFY_IMAGE)
[ -z "$old_spotify" ] || [ -n "$no_spotify" ] || spotify=1
if [ -n "$spotify" ]; then
	[ -f "$server_dir/deploy/compose/compose.spotify.yaml" ] ||
		problem "This version of motif has no Spotify experiment. To install it without, use --no-spotify."
	if [ -n "$docker_ok" ]; then
		if ! stored=$(spotify_volume); then
			problem "Docker did not list its volumes, so it is not clear whether a Spotify key is stored here."
		elif [ -z "$stored" ]; then
			spotify_data_new=$spotify_data
		fi
	fi
fi

# The charts and logs (ADR 0183, ADR 0187): on, unless turned off now or before.
if [ -z "$no_monitoring" ] && { [ -n "$monitoring" ] || [ "$(setting MOTIF_MONITORING)" != off ]; }; then
	monitoring=1
	monitoring_images=$(sed -n 's/^ *image: *\([^$ ]*@sha256:[^ ]*\) *$/\1/p' "$server_dir/deploy/compose/compose.monitoring.yaml" | tr '\n' ' ')
else
	monitoring_images=
fi
old_monitoring_images=$(released monitoring_images)

containers=
db_volume=
if [ -n "$docker_ok" ]; then
	if ! containers=$(docker ps --format '{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.service"}}|{{.Ports}}') ||
		! db_volume=$(docker volume ls --quiet --filter "name=^$DB_VOLUME\$"); then
		problem "Docker did not list its containers and volumes."
	fi
fi

# db_state prints status, health and restarts of the database's container, or
# nothing when there is none. Healthy means that the server's role can sign in.
db_state() {
	docker inspect --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} {{.RestartCount}}' "$PROJECT-db-1" 2>/dev/null || true
}

# Whether the database was ever usable. PostgreSQL sets up an empty volume only
# once, so an interrupted first start leaves it broken for good. Only a clear
# "no" of our own settings counts; every doubt means that it holds data.
database_ready=yes
if [ -z "$db_volume" ]; then
	database_ready=no
elif [ "$(setting MOTIF_DATABASE_READY)" = no ] && [ ! -e "$STATE/release" ]; then
	case $(db_state) in
	*" healthy "*) ;;
	*) database_ready=no ;;
	esac
fi

# A new major version of PostgreSQL starts with an empty database in a folder
# of its own in the same volume and gets the data from the backup (ADR 0162).
postgres_image=$(sed -n 's/^ *image: *\(postgres:[^ ]*\) *$/\1/p' "$server_dir/deploy/compose/compose.yaml")
postgres_major() { printf %s "$1" | sed 's/^postgres:\([0-9]*\).*/\1/'; }
postgres_new=$(postgres_major "$postgres_image")

database_files() { docker volume inspect --format '{{.Mountpoint}}' "$DB_VOLUME" 2>/dev/null; }

# data_major prints the major version whose folder holds the data. env names it;
# before ADR 0162 the release file named the image, and an installation that
# never finished has only the folders themselves: several of them are "unclear".
data_major() {
	major=$(setting MOTIF_DATABASE_MAJOR)
	[ -n "$major" ] || major=$(postgres_major "$(released postgres_image)")
	if [ -z "$major" ] && files=$(database_files); then
		for folder in "$files"/[0-9]*; do
			[ -d "$folder" ] || continue
			if [ -z "$major" ]; then major=${folder##*/}; else major=unclear; fi
		done
	fi
	printf %s "$major"
}

# drop_databases_but <major version>: removes the folders of the others.
drop_databases_but() {
	files=$(database_files) && [ -d "$files/$1" ] || return 0
	for folder in "$files"/[0-9]*; do
		[ "$folder" = "$files/$1" ] || rm -rf "$folder" || return 1
	done
}

old_postgres=$(released postgres_image)
postgres_old=$(data_major)
recorded_major=$(setting MOTIF_DATABASE_MAJOR)
database_mb=0
if [ "$database_ready" = yes ] && [ -n "$postgres_old" ] && [ -n "$postgres_new" ] && [ "$postgres_old" != "$postgres_new" ]; then
	if [ "$postgres_old" = unclear ]; then
		problem "The volume $DB_VOLUME holds databases of several PostgreSQL versions, and the installation was never finished, so it is not clear which one has the data. Finish the installation first with the version that began it."
	elif [ "$postgres_old" -gt "$postgres_new" ]; then
		problem "The data is in PostgreSQL $postgres_old, and this version of motif has only PostgreSQL $postgres_new. Use a newer version of motif."
	elif [ ! -f "$STATE/release" ] || [ ! -d "$STATE/compose" ]; then
		problem "This version brings PostgreSQL $postgres_new, but the installation with PostgreSQL $postgres_old was never finished. Finish it first with the version that began it."
	elif [ -n "$test_version" ]; then
		problem "This test version brings PostgreSQL $postgres_new, and there is no way back from that. Use a test version with PostgreSQL $postgres_old."
	elif [ -n "$no_backup" ]; then
		problem "This version brings PostgreSQL $postgres_new, which gets the data from the backup. Run the script without --no-backup."
	else
		move_database=1
		database_mb=$(du -sm "$(database_files)" 2>/dev/null | cut -f 1)
		free=$(df -Pk "$root/var" 2>/dev/null | awk 'NR == 2 { print int($(NF - 2) / 1024) }')
		if [ -n "$free" ] && [ "$free" -lt "${database_mb:-0}" ]; then
			problem "Only $free MB are free on the disk of /var/backups. The backup of the database needs up to $database_mb MB."
		fi
	fi
fi

# The secrets are complete or absent: they are created in one step. After an
# exchange that was cut off they are in the old folder; repair_secrets moves it
# back once the checks have passed.
secrets=$STATE/secrets
for old in "$STATE/.secrets.old" "$STATE/secrets.replaced"; do
	[ -e "$secrets" ] || [ ! -d "$old" ] || secrets=$old
done
missing=
if [ -e "$secrets" ]; then
	for f in $SECRET_FILES; do
		[ -s "$secrets/$f" ] || missing="$missing $f"
	done
	if [ -e "$secrets/DEVELOPMENT-ONLY" ] ||
		head -qc 10 "$secrets/hmac.key" "$secrets/db-password" 2>/dev/null | grep -aq 'motif-dev-'; then
		problem "$secrets holds development keys, which anyone can know. Move the folder away."
	fi
fi
for pair in browser control; do
	case "$missing " in
	*" $pair.crt "*" $pair.key "*) ;;
	*" $pair.crt "* | *" $pair.key "*) problem "Only one half of the key pair $secrets/$pair.crt and $pair.key is there. Restore the other half from your backup; a new one would not match." ;;
	esac
done
if [ -n "$db_volume" ] && { [ ! -e "$secrets" ] || case "$missing " in *" db-password "*) true ;; *) false ;; esac; }; then
	problem "The database exists (Docker volume $DB_VOLUME), but its password file $secrets/db-password is missing. Restore $secrets from your backup; a new password would not open the database."
elif [ -n "$missing" ]; then
	problem "Secrets are missing in $secrets:$missing. Restore them from your backup. If this server was never used, move the folder away and run this script again."
elif [ -n "$docker_ok" ] && [ ! -e "$secrets" ]; then
	if [ -n "$(docker ps --all --quiet --filter "label=com.docker.compose.project=$PROJECT")$(docker volume ls --quiet --filter "label=com.docker.compose.project=$PROJECT")" ]; then
		problem "Docker already has a Compose project named $PROJECT, but its settings in $STATE are missing. Restore $STATE from your backup, or remove that project if it is not a motif server."
	fi
fi

# Ports. UDP 5353 is shared with Avahi, so it is not checked.
listening=
if have ss; then listening=$(ss -H -ltnp 2>/dev/null) || problem "ss did not list the ports in use."; fi
for port in $TCP_PORTS; do
	if printf '%s\n' "$containers" | grep "^$PROJECT|" | grep -q ":$port->"; then
		continue
	fi
	holder=$(printf '%s\n' "$listening" | awk -v port=":$port" '
		substr($4, length($4) - length(port) + 1) == port { print ($6 == "" ? "another program" : $6); exit }')
	case $holder in
	*'(("'*)
		holder=${holder#*\"}
		holder=${holder%%\"*}
		;;
	esac
	if [ -z "$holder" ] && printf '%s\n' "$containers" | grep -q ":$port->"; then
		holder="another container"
	fi
	[ -z "$holder" ] || problem "TCP port $port is in use by $holder. motif needs it; stop that program or move it to another port."
done

# Addresses.
lan=
if have ip; then
	lan=$(lan_ipv4)
	if ! is_ipv4 "$lan"; then
		problem "No IPv4 address of the local network was found (no default route). Connect the machine to your network."
		lan=
	fi
fi
for a in "$lan" "$address"; do
	if is_ipv4 "$a" && ! is_private_ipv4 "$a" && [ -z "$allow_public" ]; then
		problem "The address $a is not a private one, so the server could be reachable from the internet. motif belongs in a home network. To install anyway, add --allow-public-address."
	fi
	[ "$lan" != "$address" ] || break
done
if [ -n "$lan" ] && is_ipv4 "$address" && [ "$address" != "$lan" ] &&
	! ip -4 -o addr show 2>/dev/null | awk '{ sub("/.*", "", $4); print $4 }' | grep -Fqx "$address"; then
	problem "This machine does not have the address $address ($address_from); its address is $lan. Run: $(this_command --address "$lan")"
fi
origin=https://${address:-$lan}
[ -z "$public_host" ] || [ "$public_host" != "$address" ] ||
	problem "$address cannot be both the address in the home and the public name. Run: $(this_command --address "${lan:-motif.local}")"

# The token of DuckDNS. It is asked for below, so that a run that stops here
# asks nothing.
is_token() { printf '%s\n' "$1" | grep -Eqx '[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}'; }
token=
ask_token=
if [ -n "$token_file" ]; then
	token=$(tr -d '[:space:]' <"$token_file" 2>/dev/null) || token=
	is_token "$token" || problem "$token_file does not hold a DuckDNS token. It looks like 01234567-89ab-cdef-0123-456789abcdef and stands at the top of duckdns.org after signing in."
elif [ -n "$duckdns_given" ] || { [ -n "$duckdns" ] && [ ! -s "$secrets/duckdns-token" ]; }; then
	if [ -t 0 ]; then
		ask_token=1
	elif [ ! -s "$secrets/duckdns-token" ]; then
		problem "The token of DuckDNS is missing, and there is no terminal to ask on. Add --duckdns-token-file with a file that holds it."
	fi
fi

# The music folder. On the root file system it is mounted itself. On another
# disk or share the parent of the mount point is mounted instead: Docker does
# not start a container whose folder is missing, and the parent is there
# without the disk. A late mount then appears in the server (rslave).
if [ -n "$music" ]; then
	if resolved=$(cd "$music" 2>/dev/null && pwd -P); then
		music=$resolved
	else
		problem "The music folder $music does not exist or is not a folder."
		music=
	fi
elif [ -z "$no_music" ]; then
	music=$(setting MOTIF_MUSIC_DIR)
	if [ -n "$music" ] && [ ! -d "$music" ]; then
		problem "The music folder $music of the earlier installation is gone. Connect its disk, name another folder with --music, or add --no-music."
		music=
	fi
fi
music_bind=$music
music_rest=.                # its path below music_bind
music_path=/srv/motif-music  # its path in the server
music_mount=/
music_type=
music_source=
if [ -n "$music" ]; then
	case $music in
	/) problem "The music folder cannot be the whole file system (/)." ;;
	*[\'\\]* | *[[:cntrl:]]*) problem "The path of the music folder $music holds a quote, a backslash or a control character. Rename the folder." ;;
	*)
		mount=$(mount_of "$music")
		music_mount=$(printf '%s\n' "$mount" | sed -n 1p)
		music_mount=${music_mount:-/}
		music_type=$(printf '%s\n' "$mount" | sed -n 2p)
		music_source=$(printf '%s\n' "$mount" | sed -n 3p)
		if [ "$music_mount" != / ]; then
			parent=${music_mount%/*}
			if may_bind_parent "${parent:-/}" && server_may -r "$parent" "${music#"$parent"/}"; then
				music_bind=$parent
				music_rest=${music#"$parent"/}
				music_path=/srv/motif-music/$music_rest
			fi
		elif [ -z "$music_given" ] && [ -n "$old_bind" ] && [ "$old_bind" != "$music" ]; then
			problem "The disk or share of the music folder $music is not mounted. Connect it, or name the folder again with --music."
		fi
		[ "$music_bind" != "$music" ] || server_may -r "$music" . ||
			problem "The server (user $SERVICE_UID) cannot read the music folder $music. Allow everyone to read it, for example with: sudo chmod -R o+rX '$music'"
		;;
	esac
fi

# The images of a release: the commit that publishes it names them by digest, so
# Docker verifies what it downloads. A later commit or a local change is another
# version than the published one and is built here.
release_images=deploy/install/release-images
published() { sed -n "s/^$1=//p" "$server_dir/$release_images"; }
server_download=
audio_download=
spotify_built=motif-spotify:local
if [ -n "$test_version" ]; then
	server_download=motif-server:bundle-$short
	audio_download=motif-audio:bundle-$short
	spotify_built=motif-spotify:bundle-$short
elif [ -z "$build_here" ] && [ "$dirty" = no ] && [ -n "$commit" ] && [ -f "$server_dir/$release_images" ] &&
	[ "$(git -C "$server_dir" log -1 --format=%H -- "$release_images")" = "$commit" ]; then
	server_download=$(published server)
	audio_download=$(published audio)
	[ -z "$spotify" ] || spotify_built=$(published spotify)
	for name in "$server_download" "$audio_download" ${spotify:+"$spotify_built"}; do
		printf '%s\n' "$name" | grep -Eqx '[a-z0-9][a-z0-9./:_-]*@sha256:[0-9a-f]{64}' ||
			problem "The file server/$release_images does not name its images by digest. Clone the repository again, or add --build."
	done
fi

# Images of this very commit are used again; everything else is fetched: built
# or downloaded.
image_id() { docker image inspect --format '{{.Id}}' "$1" 2>/dev/null || true; }
fetch=build
fetch_spotify=$spotify
[ -z "$server_download" ] || fetch=download
if [ -n "$docker_ok" ] && [ "$dirty" = no ] && [ -n "$commit" ] && [ "$old_commit" = "$commit" ] && [ "$(released dirty)" = no ]; then
	id=$(image_id "$server_image")
	if [ -n "$id" ] && [ "$id" = "$(released server_image)" ]; then
		id=$(image_id "$audio_image")
		if [ -n "$id" ] && [ "$id" = "$(released audio_image)" ]; then fetch=; fi
	fi
	if [ -n "$spotify" ]; then
		id=$(image_id "$spotify_image")
		if [ -n "$id" ] && [ "$id" = "$(released spotify_image)" ]; then fetch_spotify=; fi
	fi
fi
build= # what is built here
[ "$fetch" != build ] || build="image:host image:audio"
if [ -n "$test_version" ]; then # its images are loaded together
	[ -z "$fetch_spotify" ] || fetch=download
	[ -z "$fetch" ] || fetch_spotify=$spotify
elif [ -n "$fetch_spotify" ] && [ -z "$server_download" ]; then
	build="${build:+$build }image:spotify"
fi
if [ -n "$fetch$fetch_spotify$move_database" ]; then
	need=0
	verb="Moving the database"
	work=${fetch:-${fetch_spotify:+download}}
	[ -z "$build" ] || work=build
	case $work in
	build) need=$MIN_FREE_DISK_MB verb=Building ;;
	download) need=$MIN_FREE_DISK_DOWNLOAD_MB verb=Downloading ;;
	esac
	need=$((need + 2 * ${database_mb:-0})) # the backup and the second database
	free=$(df -Pk "$docker_root" 2>/dev/null | awk 'NR == 2 { print int($(NF - 2) / 1024) }')
	if [ -n "$free" ] && [ "$free" -lt "$need" ]; then
		problem "Only $free MB are free on the disk of $docker_root. $verb needs $need MB."
	fi
fi
if [ -n "$build" ]; then
	free=$(awk '$1 == "MemAvailable:" { print int($2 / 1024) }' "$root/proc/meminfo")
	if [ -n "$free" ] && [ "$free" -lt "$MIN_FREE_MEMORY_MB" ]; then
		problem "Only $free MB of memory are free. Building needs $MIN_FREE_MEMORY_MB MB."
	fi
	[ -z "$docker_ok" ] || docker buildx version >/dev/null 2>&1 ||
		problem "The Docker Buildx plugin is missing. Install the package docker-buildx-plugin (https://docs.docker.com/engine/install/)."
fi

stop_on_problems

# --- what will happen ------------------------------------------------------

say "motif installer: role server$([ -n "$role" ] || printf ' (the default; a speaker is the package motif-node)')"
say "  Version:  $(version_of "$commit")$([ "$dirty" = no ] || printf ' with local changes that are not committed')"
say "  Address:  $origin"
say "  Music:    ${music:-no folder (--music adds one)}"
if [ -n "$public_host" ]; then
	say "  Name:     https://$public_host"
fi
[ -z "$spotify" ] || say "  Spotify:  on (an experiment; --no-spotify removes it)"
[ -n "$monitoring" ] || say "  Charts and logs: off (--monitoring turns them on)"
[ -z "$test_version" ] || say "  Test:     $test_version, which is not a release"
if [ -n "$duckdns_given$own_domain_given" ]; then
	say ""
	say "The certificate for $public_host comes from Let's Encrypt. Going on accepts its terms:"
	say "  https://letsencrypt.org/repository/"
	say "Everybody can see that this name has a certificate and that it leads to $lan, an address"
	say "that works only in your home. Nothing of motif opens to the internet."
fi
if [ -n "$ask_token" ]; then
	trap 'stty echo; exit 1' HUP INT TERM
	while :; do
		say ""
		if [ -s "$secrets/duckdns-token" ]; then
			printf 'Token of your DuckDNS account (Enter keeps the present one; it is not shown): '
		else
			printf 'Token of your DuckDNS account, from the top of duckdns.org (it is not shown): '
		fi
		stty -echo
		read -r token || token=stop
		stty echo
		say ""
		token=$(printf '%s' "$token" | tr -d '[:space:]')
		if [ -z "$token" ] && [ -s "$secrets/duckdns-token" ]; then break; fi
		if is_token "$token"; then break; fi
		[ "$token" != stop ] || exit 2
		say "That is no DuckDNS token. It looks like 01234567-89ab-cdef-0123-456789abcdef."
	done
	trap 'exit 1' HUP INT TERM
fi

# An update that failed on the way is one still: it asks again.
#
# $previous holds the files of the version that ran before an update and the
# path of its backup. It exists only during an update.
previous=$STATE/previous
update=
if [ "$database_ready" = yes ]; then
	[ "$tried_image" = "$server_image" ] || update=1
	[ -z "$old_commit" ] || [ "$old_commit" = "$commit" ] || update=1
	# So is one that was cut off, unless its server runs.
	server_state=$(docker inspect --format '{{.Config.Image}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$PROJECT-server-1" 2>/dev/null) || server_state=
	[ ! -d "$previous" ] || [ "$server_state" = "$tried_image healthy" ] || update=1
	# Other local changes are another version too.
	[ -z "$old_commit" ] || { [ "$dirty" = no ] && [ "$(released dirty)" = no ]; } || update=1
fi
if [ -n "$update" ]; then
	say ""
	say "This updates the installed server ($(version_of "${old_commit:-unknown}")). Music stops while it restarts."
	if [ -n "$no_backup" ]; then
		say "The data is not saved first (--no-backup), so there is no way back."
	else
		say "Accounts, speakers, settings and keys are saved first in $root/var/backups/motif."
		say "If the new version does not start, the present one comes back with them."
		[ -z "$move_database" ] ||
			say "The data moves from PostgreSQL $postgres_old to $postgres_new. motif is off meanwhile, for some minutes."
	fi
	confirm "Update now?" update
fi

# --- images: a running server keeps running ----------------------------------

stage=work
repair_secrets
secrets=$STATE/secrets
if [ -n "$build" ]; then
	say ""
	say "Building the images. The first time this can take more than half an hour on a Raspberry Pi."
	# shellcheck disable=SC2086 # one task per word
	sh "$server_dir/toolchain.sh" go tool task $build </dev/null ||
		die "building the images failed (see above). The installation was not changed."
fi
if [ "$fetch" = download ] && [ -n "$test_version" ]; then
	say ""
	say "Loading the images of the test bundle. This can take some minutes."
	for name in server audio ${spotify:+spotify}; do
		docker load --quiet --input "$server_dir/deploy/install/images/$name.tar" </dev/null >/dev/null ||
			die "loading the $name image failed (see above). The installation was not changed."
	done
elif [ -z "$build" ] && [ -n "$fetch$fetch_spotify" ]; then
	say ""
	say "Downloading the images."
	# shellcheck disable=SC2086 # no name has a space
	for name in ${fetch:+$server_download $audio_download} ${fetch_spotify:+$spotify_built}; do
		docker pull "$name" </dev/null ||
			die "downloading $name failed (see above). The installation was not changed.
Run this script again to go on with the download, or add --build to build the images here."
	done
fi
[ -n "$postgres_image" ] || die "no PostgreSQL image in compose.yaml"
if [ -z "$(image_id "$postgres_image")" ]; then
	docker pull "$postgres_image" </dev/null || die "downloading PostgreSQL failed. The installation was not changed."
fi
for name in $monitoring_images; do
	[ -n "$(image_id "$name")" ] || docker pull "$name" </dev/null ||
		die "downloading $name failed. The installation was not changed.
Run this script again, or add --no-monitoring to install without the charts and logs."
done

# --- keys: made in a folder of their own, which takes its place in one step ------

# init_secrets <image> [option]: creates in .secrets.new what is missing there,
# and replaces motif's own old browser certificate by a certificate authority
# (ADR 0149). It prints what it did.
init_secrets() {
	image=$1
	shift
	chown "$SERVICE_UID:$SERVICE_UID" "$STATE/.secrets.new"
	docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges:true \
		--user "$SERVICE_UID:$SERVICE_UID" --hostname "$(uname -n)" \
		--mount "type=bind,source=$STATE/.secrets.new,target=/secrets" \
		"$image" init --dir /secrets "$@" </dev/null
}

# close_secrets gives .secrets.new its owners and modes.
close_secrets() {
	for f in $SECRET_FILES; do
		[ -s "$STATE/.secrets.new/$f" ] || die "the server image did not create $f. No service was started."
		chown "$SERVICE_UID:$SERVICE_UID" "$STATE/.secrets.new/$f"
		chmod 0400 "$STATE/.secrets.new/$f"
	done
	# PostgreSQL reads its password through its group.
	chown "$SERVICE_UID:$DATABASE_GID" "$STATE/.secrets.new/db-password"
	chmod 0440 "$STATE/.secrets.new/db-password"
	chown 0:0 "$STATE/.secrets.new"
	chmod 0700 "$STATE/.secrets.new"
}

# The certificate of a version before ADR 0149 is replaced once, by an update:
# only that saves the old one first. A server that never ran has nothing to save.
# This only prepares the new folder, so a failure leaves everything as it was.
rm -rf "$STATE/.secrets.new"
new_authority=
if [ -e "$secrets" ] && { [ -n "$update" ] || [ "$database_ready" = no ]; }; then
	cp -a "$secrets" "$STATE/.secrets.new" || die "copying the keys failed. The installation was not changed."
	case $fetch in # a new image is not tagged yet
	build) image=motif-server:local ;;
	download) image=$server_download ;;
	*) image=$server_image ;;
	esac
	result=$(init_secrets "$image") || die "checking the keys failed. The installation was not changed."
	case $result in
	*"replaced "*)
		new_authority=1
		close_secrets
		;;
	*) rm -rf "$STATE/.secrets.new" ;;
	esac
fi

# --- the way back --------------------------------------------------------------

if [ -n "$move_database" ]; then
	# What people change after the backup would not be in the new database.
	say "Stopping the server."
	# After a power cut the ones that ran are known from the run before.
	[ ! -f "$STATE/.paused" ] || paused=$(cat "$STATE/.paused")
	for service in announcer server; do
		id=$(docker ps --quiet --filter "label=com.docker.compose.project=$PROJECT" --filter "label=com.docker.compose.service=$service")
		[ -n "$id" ] || continue
		paused="$paused $id"
		printf '%s\n' "$paused" >"$STATE/.paused"
		sync
		docker stop "$id" >/dev/null || die "the server could not be stopped. The installation was not changed."
	done
fi
if [ -n "$update" ]; then
	if [ -n "$no_backup" ]; then
		rm -rf "$previous"
	elif [ -f "$previous/backup" ] && [ -f "$(cat "$previous/backup")" ] && [ "$server_state" != "$tried_image healthy" ]; then
		# People may have used motif since then.
		db_image=$(docker inspect --format '{{.Config.Image}}' "$PROJECT-db-1" 2>/dev/null) || db_image=
		if [ -n "$move_database" ] && [ "$(postgres_major "$db_image")" = "$postgres_old" ]; then
			say "An earlier update did not finish, and the old database is still in use. Saving the data again."
			backup=$(sh "$server_dir/backup.sh" create --before-update </dev/null) ||
				die "the data could not be saved (see above). The installation was not changed."
			printf '%s\n' "$backup" >"$STATE/.new-file"
			mv -f "$STATE/.new-file" "$previous/backup"
			sync
		elif [ -z "$move_database" ] && [ ! -e "$previous/saved-after-move" ] && [ "$(setting MOTIF_DATABASE_MAJOR "$previous/env")" != "$postgres_new" ]; then
			# Going back ends in the old PostgreSQL, whose database lacks what came later.
			if backup=$(sh "$server_dir/backup.sh" create --before-update </dev/null); then
				say "Saved the data of PostgreSQL $postgres_new too: $backup"
				: >"$previous/saved-after-move"
			else
				say "The data of PostgreSQL $postgres_new could not be saved (see above). Its folder stays."
			fi
		fi
		say "An earlier update did not finish. Its backup is the way back: $(cat "$previous/backup")"
	else
		say "Saving the data."
		backup=$(sh "$server_dir/backup.sh" create --before-update </dev/null) ||
			die "the data could not be saved (see above). The installation was not changed.
To update without a way back, add --no-backup."
		say "  $backup"
		if [ -f "$previous/backup" ] && grep -Fqx "$(image_id "$tried_image") $tried_image" "$previous/images"; then
			# Cut off before the switch: the version in $previous still runs, but some
			# files in $STATE may be the new version's already.
			printf '%s\n' "$backup" >"$STATE/.new-file"
			mv -f "$STATE/.new-file" "$previous/backup"
			sync
		# Without a version that was once installed there is nothing to go back to.
		elif rm -rf "$previous" "$STATE/.previous.new" && [ -f "$STATE/release" ] && [ -d "$STATE/compose" ]; then
			mkdir "$STATE/.previous.new"
			cp -a "$STATE/env" "$STATE/release" "$STATE/compose" "$STATE/.previous.new/"
			# Cut off after the switch: the new version runs, and release is still the old one's.
			if ! one_version "$STATE"; then
				sed "s/^commit=.*/commit=$(image_commit "$STATE")/; s/^dirty=.*/dirty=yes/" "$STATE/release" >"$STATE/.previous.new/release"
				# With a way back from a test it may be the test, which must never become that way back.
				[ ! -d "$before_test" ] || grep -q '^test_version=' "$STATE/.previous.new/release" ||
					echo 'test_version=unknown' >>"$STATE/.previous.new/release"
			fi
			printf '%s\n' "$backup" >"$STATE/.previous.new/backup"
			for name in "$tried_image" "$(setting MOTIF_AUDIO_IMAGE)" ${old_spotify:+"$old_spotify"}; do
				id=$(image_id "$name")
				[ -z "$id" ] || printf '%s %s\n' "$id" "$name"
			done >"$STATE/.previous.new/images"
			mv "$STATE/.previous.new" "$previous"
			sync
		fi
	fi
	# The version before a test is kept with its images, before anything of it is
	# replaced. While env and release differ, a switch was cut off: what is kept
	# already is right then, and the present version may be a test.
	if [ -n "$test_version" ] && [ -d "$previous" ] && ! grep -q '^test_version=' "$previous/release" &&
		{ [ ! -d "$before_test" ] || one_version "$STATE"; }; then
		backup=$(cat "$previous/backup")
		# A second name, which the next updates do not remove.
		saved=$(printf %s "$backup" | sed 's/-update\(_[0-9]*\)\{0,1\}\.tar$/-before-test.tar/')
		[ "$saved" = "$backup" ] || ln -f "$backup" "$saved" 2>/dev/null ||
			{ cp -p "$backup" "$saved.new" && sync && mv -f "$saved.new" "$saved"; } ||
			die "the saved data could not be kept for the way back (see above). The installation was not changed."
		rm -rf "$STATE/.before-test.new"
		cp -a "$previous" "$STATE/.before-test.new"
		printf '%s\n' "$saved" >"$STATE/.before-test.new/backup"
		sync
		rm -rf "$before_test"
		mv "$STATE/.before-test.new" "$before_test"
		sync
	fi
	[ ! -d "$previous" ] || stage=switch
fi
case $fetch in
build)
	docker tag motif-server:local "$server_image"
	docker tag motif-audio:local "$audio_image"
	;;
download)
	# The name with the digest would keep the image on the disk after an update.
	docker tag "$server_download" "$server_image"
	docker tag "$audio_download" "$audio_image"
	docker image rm "$server_download" "$audio_download" >/dev/null 2>&1 || true
	;;
esac
if [ -n "$fetch_spotify" ]; then
	docker tag "$spotify_built" "$spotify_image"
	[ -z "$server_download" ] || docker image rm "$spotify_built" >/dev/null 2>&1 || true
fi

# --- state in /etc/motif ------------------------------------------------------

# put <mode> <file>: replace the file with standard input in one step.
put() {
	cat >"$STATE/.new-file"
	chmod "$1" "$STATE/.new-file"
	mv -f "$STATE/.new-file" "$2"
}

# Others may enter /etc/motif itself: the speaker agent reads its own file there.
if [ ! -d "$STATE" ]; then
	mkdir "$STATE"
	chmod 0755 "$STATE"
fi

new_secrets=
if [ ! -e "$secrets" ]; then
	new_secrets=1
	say "Creating the keys and the database password."
	mkdir "$STATE/.secrets.new"
	init_secrets "$server_image" --db-password >/dev/null || die "creating the keys failed. No service was started."
	close_secrets
	mv "$STATE/.secrets.new" "$secrets"
elif [ -n "$new_authority" ]; then
	say "Replacing motif's certificate by one that devices can trust."
	sync
	mv "$secrets" "$STATE/.secrets.old"
	mv "$STATE/.secrets.new" "$secrets"
	sync
fi

if [ ! -d "$STATE/compose" ]; then
	mkdir "$STATE/compose"
	chmod 0755 "$STATE/compose"
fi
for f in compose/compose.yaml compose/compose.install.yaml install/compose.music.yaml install/compose.duckdns.yaml install/db-owner.sql; do
	put 0644 "$STATE/compose/${f#*/}" <"$server_dir/deploy/$f"
done
rm -f "$STATE/compose/compose.monitoring.yaml" "$STATE/compose/scrape.yml" "$STATE/compose/vector.yaml"
monitoring_env="
MOTIF_MONITORING='off'"
if [ -n "$monitoring" ]; then
	for f in compose/compose.monitoring.yaml monitoring/scrape.yml monitoring/vector.yaml; do
		put 0644 "$STATE/compose/${f#*/}" <"$server_dir/deploy/$f"
	done
	monitoring_env="
MOTIF_MONITORING_DIR='$STATE/compose'
MOTIF_MONITORING_SUM='$(cat "$STATE/compose/scrape.yml" "$STATE/compose/vector.yaml" | sha256sum | cut -d ' ' -f 1)'"
fi
rm -f "$STATE/compose/compose.spotify.yaml"
spotify_env=
if [ -n "$spotify" ]; then
	put 0644 "$STATE/compose/compose.spotify.yaml" <"$server_dir/deploy/compose/compose.spotify.yaml"
	spotify_env="
MOTIF_SPOTIFY_IMAGE='$spotify_image'"
fi

if [ -n "$token" ]; then
	printf '%s\n' "$token" | put 0400 "$secrets/duckdns-token"
	chown "$SERVICE_UID:$SERVICE_UID" "$secrets/duckdns-token"
elif [ -n "$no_duckdns" ]; then
	rm -f "$secrets/duckdns-token"
fi
token_sum=
[ -z "$duckdns" ] || token_sum=$(sum_of "$secrets/duckdns-token")

certificate_sum=$(sum_of "$secrets/browser.crt")
# What browsers have met so far: after an update that was cut off, env may name
# the new certificate already.
new_certificate=
met=$STATE/env
[ ! -f "$previous/env" ] || met=$previous/env
met=$(setting MOTIF_CERTIFICATE_SUM "$met")
[ "$database_ready" = no ] || [ -z "$met" ] || [ "$met" = "$certificate_sum" ] || new_certificate=1
write_env() {
	put 0644 "$STATE/env" <<ENV
# Settings of the installed server, written by server/install.sh. No secrets.
MOTIF_SERVER_IMAGE='$server_image'
MOTIF_AUDIO_IMAGE='$audio_image'
MOTIF_SECRETS_DIR='$secrets'
MOTIF_INSTALL_DIR='$STATE/compose'
MOTIF_PUBLIC_ORIGIN='$origin'
MOTIF_LAN_ADDRESS='$lan'
MOTIF_ADDRESS='$address'
MOTIF_MUSIC_DIR='$music'
MOTIF_MUSIC_BIND='$music_bind'
MOTIF_CERTIFICATE_SUM='$certificate_sum'
MOTIF_STREAM_BUFFER_MS='${stream_buffer:-1000}'
MOTIF_DUCKDNS_NAME='$duckdns'
MOTIF_OWN_DOMAIN='$own_domain'
MOTIF_DUCKDNS_TOKEN_SUM='$token_sum'
MOTIF_DATABASE_READY='$database_ready'
MOTIF_DATABASE_MAJOR='$database_major'$spotify_env$monitoring_env
ENV
	sync
}
database_major=$postgres_new
[ -z "$move_database" ] || database_major=$postgres_old
write_env
rm -rf "$STATE/.secrets.old" # from here on the backup is the way back
# Without a database nothing is installed, whatever an older file says.
[ -n "$db_volume" ] || rm -f "$STATE/release"

# --- start -------------------------------------------------------------------

compose() {
	if [ -n "$music" ]; then set -- -f "$STATE/compose/compose.music.yaml" "$@"; fi
	if [ -n "$duckdns" ]; then set -- -f "$STATE/compose/compose.duckdns.yaml" "$@"; fi
	if [ -n "$spotify" ]; then set -- -f "$STATE/compose/compose.spotify.yaml" "$@"; fi
	if [ -n "$monitoring" ]; then set -- -f "$STATE/compose/compose.monitoring.yaml" "$@"; fi
	docker compose --project-name "$PROJECT" --env-file "$STATE/env" \
		-f "$STATE/compose/compose.yaml" -f "$STATE/compose/compose.install.yaml" "$@" </dev/null
}

# first_start sets up the database alone and records that it works, before any
# other service exists. While the record says no, no server has ever run, so no
# account can exist and an unusable database may be deleted.
first_start() {
	say "Setting up the database."
	compose up --detach --wait --wait-timeout "$START_TIMEOUT_SECONDS" db && return
	tries=60
	state=$(db_state)
	while [ "$state" = "running starting 0" ] && [ "$tries" -gt 0 ]; do
		[ "$tries" != 60 ] || say "Waiting for the database to finish its start."
		tries=$((tries - 1))
		sleep 5
		state=$(db_state)
	done
	case $state in
	*" healthy "*) return ;;
	"" | "created "*) ;;
	"running starting 0") die "the database is still starting. Wait some minutes, then run this script again. Its messages:
  sudo docker compose -p $PROJECT logs --tail 50 db" ;;
	*) die "the database is only half set up: its first start was interrupted or failed, and
PostgreSQL does not complete that later. The reason may be in its messages:

  sudo docker compose -p $PROJECT logs --tail 50 db

Then create the database again, with these three commands:

  sudo docker compose -p $PROJECT down
  sudo docker volume rm $DB_VOLUME
  $(this_command)

This loses nothing: the server has not run yet, so no account exists." ;;
	esac
	start_failed
}

start_failed() {
	[ "$stage" != switch ] || die "the new version did not start."
	die "the services did not start. Look at the messages with: sudo docker compose -p $PROJECT logs --tail 50
After fixing the cause, run this script again; keys and data are kept."
}

if [ "$database_ready" = no ]; then
	[ -z "$db_volume" ] || say "An earlier first start did not finish. Checking its database can take some minutes."
	first_start
	database_ready=yes
	write_env
fi
# The old database stays as it is until the new version runs. env names the new
# one only once it is complete, so a run after a power cut starts the move again.
if [ -n "$move_database" ]; then
	say "Moving the data to PostgreSQL $postgres_new. This can take some minutes."
	docker stop "$PROJECT-db-1" >/dev/null 2>&1 || true
	files=$(database_files) || die "the folder of the database was not found."
	rm -rf "${files:?}/$postgres_new"
	compose up --detach --force-recreate --wait --wait-timeout "$START_TIMEOUT_SECONDS" db || die "PostgreSQL $postgres_new did not start."
	sh "$server_dir/backup.sh" restore --into-new-database "$(cat "$previous/backup")" </dev/null ||
		die "the data could not be moved to PostgreSQL $postgres_new (see above)."
	database_major=$postgres_new
	write_env
fi
say "Starting the services."
compose up --detach --remove-orphans --wait --wait-timeout "$START_TIMEOUT_SECONDS" || start_failed

# Only now is this commit the installed one.
more=
[ -z "$spotify" ] || more="
spotify_image=$(image_id "$spotify_image")"
[ -z "$monitoring" ] || more="$more
monitoring_images=$monitoring_images"
[ -z "$test_version" ] || more="$more
test_version=$test_version"
put 0644 "$STATE/release" <<RELEASE
commit=$commit
dirty=$dirty
server_image=$(image_id "$server_image")
audio_image=$(image_id "$audio_image")
postgres_image=$postgres_image$more
RELEASE
sync

fingerprints=$(compose exec -T server /motif-server fingerprint) || fingerprints=
fingerprint=$(say "$fingerprints" | sed -n 's/^browser certificate SHA-256 (as browsers show it): //p')
# Only motif's own certificate authority has this one.
authority=$(say "$fingerprints" | sed -n 's/^home certificate authority SHA-256 (as devices show it): //p')
[ -n "$fingerprint" ] || die "the server runs, but its certificate fingerprint could not be read."

# Without a terminal the command only loads its configuration and keys, then
# refuses: that proves it is installed and can run (FR-OPS-003).
setup_check=$(compose exec -T server /motif-server setup-admin 2>&1) || true
case $setup_check in
*"input is not a terminal"*) ;;
*) die "the server runs, but its command for the first administrator (setup-admin) does not work: $setup_check" ;;
esac
# The new version works: from here on a failure does not take it back.
stage=work
paused=
rm -rf "$previous" "$STATE/.paused"
[ -n "$test_version" ] || rm -rf "$before_test"
# Only a database whose data was moved, by this run or by one that was cut off.
if [ -n "$move_database" ] || [ "$recorded_major" = "$postgres_new" ]; then
	drop_databases_but "$postgres_new" || say "The old database could not be removed from the volume $DB_VOLUME. The next run tries again."
fi
if [ -n "$old_postgres" ] && [ "$old_postgres" != "$postgres_image" ]; then
	id=$(image_id "$old_postgres")
	[ -z "$id" ] || docker image rm "$id" >/dev/null 2>&1 || true # another program may use it
fi
if [ ! -d "$before_test" ]; then # the version before a test needs its own
	for name in $old_monitoring_images; do
		case " $monitoring_images" in *" $name "*) continue ;; esac
		docker image rm "$name" >/dev/null 2>&1 || true # another program may use it
	done
fi
administrator=$(compose exec -T db psql --username=motif --dbname=motif --no-align --tuples-only \
	--command='SELECT EXISTS (SELECT 1 FROM users WHERE is_admin)' 2>/dev/null) || administrator=

# The certificate of the public name: the first one takes a minute or two.
public_state=
public_ready=
if [ -n "$public_host" ]; then
	say "Waiting for the certificate of $public_host."
	if public_state=$(compose exec -T server /motif-server public-certificate --wait 6m); then public_ready=1; fi
elif [ -n "$no_duckdns" ]; then
	docker volume rm "${PROJECT}_public-certificate" >/dev/null 2>&1 || true
fi

remove_old_images
[ -z "$no_spotify" ] || forget_spotify
[ -n "$monitoring" ] || forget_monitoring

# --- hand-off ----------------------------------------------------------------

say ""
say "The motif server is running."
say ""
if [ -n "$public_host" ]; then
	say "Web address:   https://$public_host"
	if [ -n "$public_ready" ]; then
		say "No device needs a setup there. The server renews the certificate by itself."
	else
		say "Its certificate is not in order yet:"
		say "$public_state" | sed 's/^/  /'
		say "The server tries again by itself. This command shows the state:"
		say "  sudo docker compose -p $PROJECT exec server /motif-server public-certificate"
	fi
	if ! getent ahostsv4 "$public_host" 2>/dev/null | grep -q "^$lan "; then
		say "This machine does not find $public_host at $lan. Many routers hide names that lead into"
		say "the home (DNS rebind protection): enter $public_host there as an exception. In a FRITZ!Box:"
		say "Home Network, Network, Network Settings, DNS Rebind Protection."
		[ -z "$own_domain" ] || say "Your domain also needs an A record from $own_domain to $lan."
	fi
	say ""
	say "Without internet that name may not open. This address always does:"
	say ""
fi
say "Web address:   $origin"
if [ -n "$public_host" ]; then
	say "Each of the two has its own sign-in."
elif [ "$address" = motif.local ]; then
	say "Signing in works only at this address."
else
	say "Signing in works only at this address. https://motif.local may open too, but signing in"
	say "fails there; to use that name instead, run this script with --address motif.local."
fi
host=${origin#https://}
say ""
if [ -n "$authority" ] && [ -n "$public_host" ] && in_home "$host"; then
	say "A device warns there about motif's own certificate until it is set up: http://$host/trust"
	say "The device shows the fingerprint (SHA-256) of the certificate that it installs. Go on only"
	say "if it is exactly this one:"
	say "  $authority"
elif [ -n "$authority" ] && in_home "$host" && [ -n "$update" ] && [ "$administrator" = t ] &&
	[ -z "$new_certificate" ] && [ "$old_origin" = "$origin" ]; then
	say "Your phones and computers stay set up. A new one is set up at: http://$host/trust"
	say "The command that prints the certificate's fingerprint for it:"
	say "  sudo docker compose -p $PROJECT exec server /motif-server fingerprint"
	say ""
	say "Speakers have an update of their own: install the new speaker package on each."
elif [ -n "$authority" ] && in_home "$host"; then
	say "Set up each phone and computer once: http://$host/trust"
	say "Without that, its browser warns about motif's certificate."
	[ -z "$new_certificate" ] || say "The certificate is new: every device warns once more until it is set up."
	say "The device shows the fingerprint (SHA-256) of the certificate that it installs. Go on only"
	say "if it is exactly this one:"
	say "  $authority"
elif [ -n "$authority" ]; then
	say "Browsers keep warning about the certificate at this address: motif can vouch only for"
	say "addresses of a home network, such as motif.local, music.home.arpa or a private IP address."
	say "Go on only if the browser shows exactly this fingerprint (SHA-256), which changes once a year:"
	say "  $fingerprint"
else
	say "If the browser warns about the certificate, go on only if it shows exactly this"
	say "fingerprint (SHA-256):"
	say "  $fingerprint"
	if [ -z "$new_secrets" ] && [ -n "$old_origin" ] && { [ "$old_origin" != "$origin" ] || [ "$old_lan" != "$lan" ]; }; then
		say "motif did not make this certificate for its new address, so it may not name it."
	fi
fi
say ""
if [ "$administrator" = t ]; then
	say "An administrator exists already: sign in at the web address."
else
	say "Create the first administrator now, with this command:"
	say "  sudo docker compose -p $PROJECT exec server /motif-server setup-admin"
fi
say ""
if [ -n "$music" ]; then
	# The server compares the source only at a mount point (type NAS).
	share=
	if [ "$music_mount" != / ] && { [ "$music" = "$music_mount" ] || [ "$music_bind" = "$music" ]; }; then
		case $music_type in nfs | nfs4 | cifs | smb3 | fuse.sshfs | fuse.rclone | fuse.davfs | 9p | ceph | glusterfs | fuse.glusterfs) share=1 ;; esac
	fi
	say "Your music: add a library in the web interface with"
	if [ -n "$share" ]; then
		say "  Type:                   NAS share mounted on the server"
		say "  Path:                   $music_path"
		say "  Expected mount source:  $music_source"
	else
		say "  Type:  Folder on the server"
		say "  Path:  $music_path"
	fi
	if [ "$music_mount" != / ]; then
		if [ "$music_bind" = "$music" ]; then
			say "Warning: $music is on a disk or share of its own ($music_mount). If that is missing when"
			say "the machine starts, the server may not start. Once it is back, start the server with:"
			say "  sudo docker compose -p $PROJECT restart server"
			say "A mount point such as /mnt/music avoids this."
		elif [ "$music" = "$music_mount" ] && [ -z "$share" ]; then
			say "Without its disk this path is an empty folder. If you name a folder on the disk instead,"
			say "motif shows the library as unavailable then."
		fi
		if server_may -w "$music_bind" "$music_rest"; then
			say "Everybody may write to $music. To be sure that motif cannot, mount it"
			say "read-only (option ro)."
		fi
	fi
	say ""
fi
if [ -n "$spotify" ]; then
	say "Spotify (an experiment): enter your key in the administration, under Spotify."
	say "Its receivers use this machine's own network. If a firewall runs here, it must let in"
	say "UDP 5353 and the TCP ports that Spotify's program chooses at each start."
	say ""
fi
if [ -n "$test_version" ] && [ -f "$before_test/backup" ]; then
	say "This is a test version. Back to the version before it, with the data saved before the test:"
	say "  sudo $(quote "$server_dir/install.sh") --go-back"
	say "Keep this folder until then. The saved data is in"
	say "  $(cat "$before_test/backup")"
	say ""
fi
say "Ports motif needs from your local network:"
say "  TCP 443   web interface          TCP 80    setup page, redirect"
say "  TCP 9443  speakers               TCP 1704  audio to the speakers"
say "  UDP 5353  speakers find the server (multicast DNS)"
say "The firewall was not changed. Ports published by Docker bypass ufw, so a ufw rule does not"
say "close the TCP ports. Never forward any of them in your router."
say ""
say "Give this machine a fixed address in your router: speakers and browsers use $lan."
say "If the address changes, run this script again."
