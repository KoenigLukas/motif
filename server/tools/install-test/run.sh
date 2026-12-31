#!/usr/bin/env bash
# The install test (FEAT-004): the real server/install.sh of the checkout's
# commit on a machine of its own, with the real speaker agent beside it.
#
#   scripts/heavy-lock.sh run -- server/toolchain.sh go tool task test:install [FULL=1 | SPOTIFY=1]
#
# The machine is a privileged container with its own Docker daemon and a clone
# of HEAD, the second device a plain container; both sit on a private Docker
# network. Nothing is published on this host. Everything created carries the
# label motif.install-test and is removed at the end, also after a failure.
#
# Default: the machine gets the images built on this host (docker-prebuilt.sh).
# --full: the machine builds them itself from the clone, as a user's does, and
# the run prints the peak use of memory and disk.
# --spotify: only the Spotify experiment and its test bundle (spotify.sh).
#
# Runs in the toolchain container, one run at a time (the Docker lock).
# shellcheck disable=SC2016 # commands in single quotes run in the containers
set -euo pipefail

full=
spotify=
case ${1:-} in
--full) full=1 ;;
--spotify) spotify=1 ;;
'') ;;
*) echo "usage: run.sh [--full | --spotify]" >&2 && exit 2 ;;
esac

cd "$(dirname "$0")/../.."
here=tools/install-test
out=dist/install-test
id=motif-install-test-$(date +%s)
machine=$id-machine
device=$id-device
clone=/home/pi/motif
label=motif.install-test
# What a Raspberry Pi with 4 GB leaves to the server and its build.
memory=3500m
started=$SECONDS

say() { printf '%s\n' "$*"; }
step() { printf '\n== %4ds  %s\n' $((SECONDS - started)) "$*"; }
ok() { printf '   ok     %s\n' "$*"; }
fail() {
	printf '\nFAILED: %s\n' "$*" >&2
	exit 1
}

remove_all() {
	docker ps --all --quiet --filter "label=$label" | xargs -r docker rm --force --volumes >/dev/null
	docker volume ls --quiet --filter "label=$label" | xargs -r docker volume rm >/dev/null
	docker network ls --quiet --filter "label=$label" | xargs -r docker network rm >/dev/null
	docker image ls --format '{{.Repository}}:{{.Tag}}' --filter 'reference=motif-install-test-*' | xargs -r docker image rm >/dev/null
}

sampler=
finish() {
	local status=$?
	trap - EXIT
	set +e
	[ -z "$sampler" ] || kill "$sampler" 2>/dev/null
	if [ "$status" != 0 ]; then
		say "--- the machine at the failure"
		docker logs --tail 20 "$machine" 2>&1
		docker exec "$machine" sh -c 'docker ps -a; docker compose -p motif logs --no-color --tail 15; tail -n 30 /root/node-*.log' 2>&1
		say "--- the second device"
		docker exec "$device" sh -c 'tail -n 30 /root/*.log' 2>&1
	fi
	remove_all
	exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

# root and other run a command on the machine and on the second device; pi runs
# a shell command line as the machine's normal user, in the clone.
root() { docker exec -i "$machine" "$@"; }
other() { docker exec -i "$device" "$@"; }
jq() { other jq "$@"; } # the toolchain container has none
pi() { docker exec -i --user pi --workdir "$clone" "$machine" bash -c "$1"; }

# within <seconds> <what> <command...>: repeats the command until it succeeds.
within() {
	local limit=$1 what=$2 t0=$SECONDS
	shift 2
	until "$@" >/dev/null 2>&1; do
		[ $((SECONDS - t0)) -lt "$limit" ] || fail "$what: not within $limit s"
		sleep 1
	done
	ok "$what ($((SECONDS - t0)) s)"
}

# must <what> <command...>
must() {
	local what=$1
	shift
	"$@" >/dev/null || fail "$what"
	ok "$what"
}

same() { [ "$2" = "$3" ] || fail "$1: got '$3', want '$2'"; ok "$1"; }
holds() { case $2 in *"$3"*) ok "$1" ;; *) fail "$1: '$3' is not in:
$2" ;; esac; }
lacks() { case $2 in *"$3"*) fail "$1: '$3' is in:
$2" ;; *) ok "$1" ;; esac; }

# install <wanted exit status> <command line>: runs it as the user pi without a
# terminal; the output is in $output.
output=
install() {
	local want=$1 status=0
	output=$(pi "$2" </dev/null 2>&1) || status=$?
	[ "$status" = "$want" ] || fail "$2: exit $status, want $want
$output"
	ok "$2: exit $status"
}

# api <method> <path> [body]: a request of the second device's browser.
api() {
	printf '%s' "${3:-}" | other curl --silent --show-error --fail-with-body --max-time 20 \
		--cacert /root/server.pem --cookie /root/cookies --cookie-jar /root/cookies \
		--header "Origin: $origin" --header 'Content-Type: application/json' \
		--request "$1" ${3:+--data-binary @-} "$origin/api/v1$2"
}

sign_in() {
	local body
	body=$(root sh -c 'jq -n --rawfile u /home/pi/admin/admin-username --rawfile p /home/pi/admin/admin-password \
		"{username: (\$u | rtrimstr(\"\n\")), password: (\$p | rtrimstr(\"\n\"))}"')
	api POST /auth/login "$body" >/dev/null
}

# served_fingerprint: the second device downloads the certificate authority from
# the setup page, as a phone does. It is then the only one its requests trust, so
# each of them also proves that the server's certificate is accepted.
served_fingerprint() {
	other sh -c "curl --silent --show-error --fail --max-time 20 --output /root/motif.crt http://$ip/trust/motif.crt &&
		openssl x509 -inform DER -in /root/motif.crt -out /root/server.pem &&
		openssl x509 -in /root/server.pem -noout -fingerprint -sha256" | sed 's/.*=//'
}

# opens <address>: the web address on the second device, without a warning. The
# device finds a name without a name server.
opens() {
	other curl --silent --show-error --fail --max-time 20 --cacert /root/server.pem \
		--resolve "$1:443:$ip" --output /dev/null "https://$1/"
}

# The services: running, and healthy where Compose checks it. Spotify is one more,
# and without the charts and logs there are two fewer.
all_healthy() {
	local list
	list=$(root docker ps --filter label=com.docker.compose.project=motif \
		--format '{{.Label "com.docker.compose.service"}} {{.Status}}')
	[ "$(printf '%s\n' "$list" | grep -c '(healthy)$')" = "${1:-6}" ] &&
		grep -q '^announcer Up' <<<"$list"
}

# events <+|-|+app|-app>: how often the server, or its App API, was announced or
# withdrawn so far.
events() { other grep -c "^$1 motif pi-lounge" /root/watch.log || true; }
more_events() { [ "$(events "$1")" -gt "$2" ]; }

secrets() { root sh -c 'cd /etc/motif/secrets && sha256sum * && stat -c "%n %a %u:%g" . *'; }
state() { root sh -c 'find /etc/motif -type f -exec sha256sum {} + | sort -k 2; docker ps -a --no-trunc --format "{{.ID}} {{.State}}" | sort; docker volume ls -q; docker image ls -q | sort'; }

# speaker <container> <address> <name>: the real agent's setup finds the server
# by itself, is pending within 60 s with the right address, is adopted with its
# pairing code, and then answers a call of the server.
pending() {
	identity=$(docker exec "$1" sed -n 's/^Key of this speaker: //p' /root/node-setup.log | tr -d ' ')
	[ -n "$identity" ] || return 1
	speaker=$(api GET /pending-speakers | jq -ce --arg i "$identity" '.items[] | select(.nodeIdentity == $i)')
}
adopted() { docker exec "$1" grep -q '^Adopted: speaker ' /root/node-setup.log; }
online() { api GET /speakers/"$1" | jq -e .online; }
start_agent() { docker exec --detach "$1" sh -c 'exec motif-node run >/root/node-run.log 2>&1'; }
speaker() {
	local where=$1 address=$2 name=$3 id code
	docker exec "$where" sh -c 'mkdir -p /etc/motif && touch /etc/motif/motif-node.yaml'
	docker exec --detach "$where" sh -c 'exec motif-node setup >/root/node-setup.log 2>/root/node-setup-err.log'
	within 60 "$name: pending" pending "$where"
	holds "$name: found the server by itself" "$(docker exec "$where" cat /root/node-setup.log)" " at https://$ip:9443"
	same "$name: the server recorded its LAN address" "$address" "$(jq -r .address <<<"$speaker")"
	id=$(jq -r .id <<<"$speaker")
	code=$(docker exec "$where" sed -n 's/^Pairing code: \([^ ]*\) .*/\1/p' /root/node-setup.log | tail -n 1)
	must "$name: the pairing code is accepted" \
		api POST "/pending-speakers/$id/adopt" "{\"name\": \"$name\", \"pairingCode\": \"$code\"}"
	within 60 "$name: adopted" adopted "$where"
	start_agent "$where"
	within 60 "$name: online" online "$id"
	within 30 "$name: the server reaches the agent" api GET "/speakers/$id/outputs"
	speaker_id=$id
}

# --- the parts, built on this host -------------------------------------------

step "building the test's own parts"
remove_all
mkdir -p "$out"
CGO_ENABLED=0 go build -o "$out/stackadmin" ./deploy/stackadmin
CGO_ENABLED=0 go build -o "$out/dnssdwatch" "./$here/dnssdwatch"
# The agent from its own toolchain image (ADR 0027), for this architecture. Its
# toolchain.sh cannot run in this container, which does not know the host's paths.
docker build --quiet -t motif-node-toolchain:local ../node-agent/toolchain >/dev/null
docker run --rm --label "$label" --volume "$MOTIF_REPO:$MOTIF_REPO" --volume motif-go-mod:/go/pkg/mod \
	--volume motif-go-cache:/root/.cache --workdir "$MOTIF_REPO/node-agent" --env CGO_ENABLED=0 --env GOFLAGS=-trimpath \
	--entrypoint go motif-node-toolchain:local build -buildvcs=false -o "$MOTIF_REPO/server/$out/motif-node" ./cmd/motif-node
docker build --quiet -t "$id" "$here" >/dev/null
rm -f "$out/clone.bundle"
git bundle create --quiet "$out/clone.bundle" HEAD
if [ -z "$full" ]; then
	# One check of a gate run builds the images at a time (BUILD_LOCK in Taskfile.yml).
	flock "$TMPDIR/motif-build.lock" go tool task image:host image:audio ${spotify:+image:spotify} ${WEB_DIST:+WEB_DIST="$WEB_DIST"} >"$out/images.log" 2>&1 ||
		fail "building the images: $(tail -n 40 "$out/images.log")"
fi
commit=$(git rev-parse HEAD)
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
	[ -n "$full" ] || fail "uncommitted changes: the images would hold them, install.sh and the Compose files would not. Commit first"
	say "   note   the test installs the commit $commit; the uncommitted changes are not in it"
fi

step "starting the machine and the second device"
# A small network of its own; another range when one is taken.
for try in 1 2 3 4 5 0; do
	[ "$try" != 0 ] || fail "no free network range"
	net=10.$((RANDOM % 100 + 100)).$((RANDOM % 250))
	docker network create --label "$label" --subnet "$net.0/24" "$id" >/dev/null 2>&1 && break
done
ip=$net.20
origin=https://$ip
docker volume create --label "$label" "$id" >/dev/null
docker run --detach --name "$machine" --label "$label" --hostname pi-lounge --init --privileged \
	--network "$id" --ip "$ip" --memory "$memory" --memory-swap "$memory" --tmpfs /run:mode=755 --env "TEST_ROUTER=$net.1" \
	--log-opt max-size=5m --volume "$id:/var/lib/docker" "$id" >/dev/null
docker run --detach --name "$device" --label "$label" --hostname second-device --init --cap-add NET_ADMIN \
	--network "$id" --ip "$net.30" --log-opt max-size=5m "$id" sleep infinity >/dev/null
within 60 "Docker runs on the machine" root docker info
other iptables --insert INPUT --source "$net.1" --protocol udp --dport 5353 --jump DROP # as in machine.sh
for c in "$machine" "$device"; do docker cp --quiet "$out/motif-node" "$c:/usr/local/bin/motif-node"; done
docker cp --quiet "$out/stackadmin" "$machine:/usr/local/bin/stackadmin"
docker cp --quiet "$out/dnssdwatch" "$device:/usr/local/bin/dnssdwatch"
docker cp --quiet "$out/clone.bundle" "$machine:/home/pi/clone.bundle"
docker exec --user pi --workdir /home/pi "$machine" sh -ec "
	git -c init.defaultBranch=main -c advice.detachedHead=false clone --quiet clone.bundle '$clone'
	cd '$clone' && git checkout --quiet -B main '$commit'
	git config user.name pi && git config user.email pi@example.invalid"
if [ -z "$full" ]; then
	postgres=$(sed -n 's/^ *image: *\(postgres:[^ ]*\) *$/\1/p' deploy/compose/compose.yaml)
	docker save motif-server:local motif-audio:local ${spotify:+motif-spotify:local} | root docker load --quiet >/dev/null
	# Saves a download; without it (or when the archive loses the digest)
	# install.sh pulls the image itself.
	for image in "$postgres" $(sed -n 's/^ *image: *\([^$ ]*@sha256:[^ ]*\) *$/\1/p' deploy/compose/compose.monitoring.yaml); do
		if docker image inspect "$image" >/dev/null 2>&1; then docker save "$image" | root docker load --quiet >/dev/null || true; fi
	done
	for name in server audio ${spotify:+spotify}; do
		root docker tag "motif-$name:local" "motif-test-prebuilt-$name:local"
		root docker image rm "motif-$name:local" >/dev/null
	done
	docker cp --quiet "$here/docker-prebuilt.sh" "$machine:/usr/local/sbin/docker"
	root chmod 0755 /usr/local/sbin/docker
	ok "loaded the images built on this host"
fi
docker exec --detach "$device" sh -c 'exec dnssdwatch >/root/watch.log 2>&1'

# The machine's own memory (without the page cache) and the disk of its Docker,
# in MB, sampled while it builds.
measure() {
	local round=0
	while :; do
		root sh -c 'awk -v now="$(cat /sys/fs/cgroup/memory.current)" "
				\$1 ~ /^(active_file|inactive_file|slab_reclaimable)\$/ { now -= \$2 }
				END { print \"memory\", int(now / 1048576) }" /sys/fs/cgroup/memory.stat
			[ "$1" != 0 ] || echo "disk $(du -xsm /var/lib/docker 2>/dev/null | cut -f1)"' sh $((round++ % 5)) </dev/null >>"$out/samples" 2>/dev/null || true
		sleep 2
	done
}
peak() { awk -v k="$1" '$1 == k && $2 > m { m = $2 } END { print m + 0 }' "$out/samples"; }
disk() { root du -xsm /var/lib/docker | cut -f1; }

# --- smoke: everything below needs it -----------------------------------------

step "smoke: install on the fresh machine"
if [ -n "$full" ]; then
	: >"$out/samples"
	measure &
	sampler=$!
	t0=$SECONDS
fi
install 0 "sudo server/install.sh"
if [ -n "$full" ]; then
	kill "$sampler"
	sampler=
	say "   MEASURED first install: $((SECONDS - t0)) s, peak memory $(peak memory) MB, peak disk $(peak disk) MB, disk afterwards $(disk) MB"
fi
say "$output" | sed -n '/^The motif server is running/,$p' | sed 's/^/   | /'
same "the printed address" "$origin" "$(sed -n 's/^Web address: *//p' <<<"$output")"
holds "the printed setup address" "$output" ": http://$ip/trust"
must "the setup page opens without encryption" other curl --silent --show-error --fail --max-time 20 "http://$ip/trust"
printed_fingerprint() { grep -oE '([0-9A-F]{2}:){31}[0-9A-F]{2}' <<<"$output"; }
fingerprint=$(printed_fingerprint)
same "the certificate that a device downloads has the printed fingerprint" "$fingerprint" "$(served_fingerprint)"
must "a device that trusts it opens the web address" opens "$ip"
setup_admin=$(sed -n 's/^  \(sudo docker .* setup-admin\)$/\1/p' <<<"$output")
[ -n "$setup_admin" ] || fail "install.sh printed no setup-admin command"
pi "stackadmin -dir /home/pi/admin -username admin -- $setup_admin"
must "the server is ready" api GET /health/ready
must "signed in from the second device" sign_in
must "created a room" api POST /rooms '{"name": "Lounge"}'
within 30 "the server is announced" more_events + 0
# Of this server alone: the Go tests that run beside this one announce too, and
# the host's end of the network brings theirs here (BUG-178).
same "announced with the LAN address only" "+ motif pi-lounge 9443 [$ip]" "$(other grep '^[+-] motif pi-lounge' /root/watch.log)"
within 30 "the App API is announced" more_events +app 0
same "announced with the public origin" "+app motif pi-lounge 443 [origin=https://$ip path=/api/v1]" "$(other grep '^+app motif pi-lounge' /root/watch.log)"

if [ -n "$spotify" ]; then
	# shellcheck disable=SC1091 # checked by itself
	. "$here/spotify.sh"
	printf '\nPASSED in %d s (Spotify)\n' $((SECONDS - started))
	exit 0
fi

step "smoke: a speaker on another device"
speaker "$device" "$net.30" "Speaker elsewhere"
step "smoke: a speaker on the server's own machine"
speaker "$machine" "$ip" "Speaker beside the server"
own_speaker=$speaker_id

step "smoke: the charts and logs"
must "all services are healthy" all_healthy
charts_and_logs() {
	api GET '/admin/monitoring?range=hour' | jq -e .history &&
		api GET '/admin/logs?source=server&limit=1' | jq -e '.items | length == 1'
}
within 60 "the server has its charts and its own lines" charts_and_logs
same "only the filter has the Docker socket" "/motif-docker-logs-1" \
	"$(root sh -c 'docker inspect --format "{{.Name}} {{range .Mounts}}{{.Source}} {{end}}" $(docker ps --quiet)' | sed -n 's/ .*docker\.sock.*//p')"

# still_there <what>: keys, session, data and services after an event.
keys=$(secrets)
still_there() {
	same "$1: same keys, modes and owners" "$keys" "$(secrets)"
	same "$1: same certificate" "$fingerprint" "$(served_fingerprint)"
	must "$1: the session still holds" api POST /auth/refresh
	must "$1: sign-in works" sign_in
	same "$1: the data is there" "Lounge 2" \
		"$(api GET /rooms | jq -r '.items[0].name') $(api GET /speakers | jq '.items | length')"
}

step "a second run"
install 0 "sudo server/install.sh"
lacks "it builds nothing" "$output" "Building the images"
holds "it prints the same fingerprint" "$output" "$fingerprint"
holds "it knows the administrator" "$output" "An administrator exists already"
still_there "second run"

step "another address"
install 0 "sudo server/install.sh --address music.home.arpa"
holds "the printed setup address" "$output" ": http://music.home.arpa/trust"
same "the certificate authority is the same" "$fingerprint" "$(printed_fingerprint)"
# With the file that the device has from its setup.
must "a device that was set up before opens the new address" opens music.home.arpa
install 0 "sudo server/install.sh --address $ip"
still_there "back at the first address"

step "a public name"
# DuckDNS is closed off: the test asks nobody on the internet, and what is left
# is what an installation does when DuckDNS is down.
root iptables -I DOCKER-USER -p tcp --dport 443 -j REJECT --reject-with tcp-reset
root sh -c 'echo 01234567-89ab-cdef-0123-456789abcdef >/root/duckdns-token'
install 0 "sudo server/install.sh --duckdns motif-install-test --duckdns-token-file /root/duckdns-token"
holds "it says why there is no certificate yet" "$output" "last attempt: DuckDNS does not answer"
holds "the home address stays" "$output" "Web address:   https://$ip"
lacks "the token is not in the server's log" "$(root docker logs motif-server-1 2>&1)" "01234567-89ab"
same "the certificate of the home is the same" "$fingerprint" "$(served_fingerprint)"
must "sign-in works at the home address" sign_in
install 0 "sudo server/install.sh --no-duckdns"
lacks "the volume of its certificate is gone" "$(root docker volume ls --quiet)" "public-certificate"
if root test -e /etc/motif/secrets/duckdns-token; then fail "the token is still there"; fi
root iptables -D DOCKER-USER 1
still_there "without the public name"
step "without the charts and logs, and with them again"
install 0 "sudo server/install.sh --no-monitoring"
must "the other services are healthy" all_healthy 4
same "nothing of them is left" "" "$(root docker volume ls --quiet | grep -E 'monitoring|logs-data|collector|docker-logs')"
holds "the server says so" "$(api GET '/admin/monitoring?range=hour')" '"history":false'
install 0 "sudo server/install.sh"
must "a later run leaves them out" all_healthy 4
install 0 "sudo server/install.sh --monitoring"
must "they are back" all_healthy

step "secrets and ports"
for f in browser.key db-password hmac.key; do
	if pi "cat /etc/motif/secrets/$f" >/dev/null 2>&1; then fail "the user pi reads $f"; fi
done
if pi "ls /etc/motif/secrets" >/dev/null 2>&1; then fail "the user pi lists the secrets"; fi
ok "a normal user cannot read the secrets"
for port in 443 80 9443 1704; do
	other timeout 5 bash -c "</dev/tcp/$ip/$port" || fail "port $port is closed"
done
for port in 5432 1780; do
	holds "port $port is refused" "$(other timeout 5 bash -c "</dev/tcp/$ip/$port" 2>&1 || true)" "refused"
done

step "a restart of the machine"
up=$(events +)
docker restart --time 90 "$machine" >/dev/null
within 60 "Docker is back" root docker info
within 180 "all services are healthy without a command" all_healthy
still_there "restart"
within 60 "the server is announced again" more_events + "$up"
start_agent "$machine"
within 90 "the speaker beside the server is back without a setup" api GET "/speakers/$own_speaker/outputs"

step "a stop, a busy port and a missing password file"
down=$(events -)
down_app=$(events -app)
root docker compose -p motif stop >/dev/null 2>&1
# A record that only runs out takes 75 s and more.
within 15 "the stop withdraws the announcement" more_events - "$down"
within 5 "and that of the App API with it" more_events -app "$down_app"
docker exec --detach "$machine" perl -MIO::Socket::INET -e \
	'$s = IO::Socket::INET->new(LocalPort => 443, Listen => 1, ReuseAddr => 1) or die; sleep 600'
within 10 "another program holds port 443" root sh -c "ss -Hltn | grep -q ':443 '"
before=$(state)
install 2 "sudo server/install.sh"
holds "the busy port is named" "$output" "TCP port 443 is in use by perl"
same "nothing changed" "$before" "$(state)"
root pkill perl
root mv /etc/motif/secrets/db-password /root/db-password
before=$(state)
install 2 "sudo server/install.sh"
holds "the missing password file is named" "$output" "password file /etc/motif/secrets/db-password is missing"
same "nothing changed" "$before" "$(state)"
root mv /root/db-password /etc/motif/secrets/db-password
up=$(events +)
install 0 "sudo server/install.sh"
still_there "start after a stop"
within 60 "the server is announced again" more_events + "$up"

step "a certificate of a version before ADR 0149"
root sh -ec 'cd /etc/motif/secrets
	printf "[req]\ndistinguished_name = dn\nx509_extensions = ext\n[dn]\n[ext]\nbasicConstraints = critical, CA:FALSE\nsubjectAltName = IP:%s\n" "$1" >/root/old.cnf
	openssl req -x509 -config /root/old.cnf -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 7300 \
		-subj "/O=motif/CN=motif.local" -keyout /root/old.key -out /root/old.crt 2>/dev/null
	cat /root/old.crt >browser.crt
	cat /root/old.key >browser.key' sh "$ip" # keeps owners and modes
old_pair=$(secrets)
install 0 "sudo server/install.sh"
same "the same version keeps it" "$old_pair" "$(secrets)"
same "it prints the fingerprint that a browser shows" \
	"$(other sh -c "openssl s_client -connect $ip:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256" | sed 's/.*=//')" \
	"$(printed_fingerprint)"
lacks "it offers no setup page" "$output" "/trust"

step "an update to another commit"
old=$(pi 'git rev-parse --short=12 HEAD')
pi 'git commit --quiet --allow-empty -m "the next version"'
new=$(pi 'git rev-parse --short=12 HEAD')
before=$(state)
install 2 "sudo server/install.sh"
holds "without a terminal it does not update" "$output" "no terminal to ask on"
install 2 "printf 'n\n' | script --quiet --return --command 'sudo server/install.sh' /dev/null"
holds "it asks" "$output" "Update now? [y/N]"
same "nothing changed" "$before" "$(state)"
up=$(events +)
t0=$SECONDS
install 0 "printf 'y\n' | script --quiet --return --command 'sudo server/install.sh' /dev/null"
[ -z "$full" ] || say "   MEASURED update: $((SECONDS - t0)) s, disk afterwards $(disk) MB"
holds "it announces the new certificate" "$output" "every device warns once more"
other_secrets() { grep -Ev '^[0-9a-f]{64}  browser\.' <<<"$1"; } # all but the content of the browser pair
same "the update replaced only the browser certificate and key" "$(other_secrets "$old_pair")" "$(other_secrets "$(secrets)")"
keys=$(secrets)
[ "$keys" != "$old_pair" ] || fail "the update kept the old certificate"
[ "$(printed_fingerprint)" != "$fingerprint" ] || fail "the update brought the first certificate authority back"
fingerprint=$(printed_fingerprint)
still_there "update"
all_healthy || fail "the services are not healthy after the update"
within 60 "the server is announced again" more_events + "$up"
same "the new commit runs" "motif-server:installed-$new" "$(root docker inspect --format '{{.Config.Image}}' motif-server-1)"
same "the images of the old commit $old are gone" "motif-audio:installed-$new
motif-server:installed-$new" "$(root docker image ls --format '{{.Repository}}:{{.Tag}}' --filter 'reference=motif-*:installed-*' | sort)"
[ -n "$full" ] || same "both builds went through the prebuilt images" 2 "$(root sh -c 'wc -l </var/log/motif-test-builds')"

step "an update that fails goes back"
backups() { root find /var/backups/motif -name "motif-*-$1.tar" | wc -l; }
same "the update saved the data first" 1 "$(backups update)"
# The server refuses a setting that it does not know.
pi "sed -i 's/^\( *\)MOTIF_DISCOVERY_ENABLED: .*/&\n\1MOTIF_NO_SUCH_SETTING: x/' server/deploy/compose/compose.install.yaml &&
	git commit --quiet --all --message 'a broken version'"
broken=$(pi 'git rev-parse --short=12 HEAD')
# What a version leaves that changed the database before it failed.
(
	until [[ $(root docker inspect --format '{{.Config.Image}}' motif-server-1 2>/dev/null </dev/null) == *"$broken" ]]; do sleep 1; done
	root docker exec motif-db-1 psql --username=motif --dbname=motif --quiet --set=ON_ERROR_STOP=1 </dev/null \
		--command='INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)' --command='DELETE FROM rooms'
) &
damage=$!
install 1 "sudo server/install.sh --yes"
wait "$damage" || fail "the test could not change the database during the update"
sed -n '/^install.sh:/,$ s/^/   | /p' <<<"$output"
holds "it says so" "$output" "The previous version is running again"
still_there "failed update"
all_healthy || fail "the services are not healthy after the failed update"
same "the old commit runs" "motif-server:installed-$new" "$(root docker inspect --format '{{.Config.Image}}' motif-server-1)"
holds "the failed version's messages are kept" "$(root cat /var/backups/motif/last-rollback.log)" "MOTIF_NO_SUCH_SETTING"
pi 'git reset --quiet --hard HEAD~1'
install 0 "sudo server/install.sh"
lacks "the old commit is still the installed one" "$output" "This updates"

step "an update to another major version of PostgreSQL"
# The pinned PostgreSQL under two later numbers, each with the data folder that
# the number brings (TestMoveToAnotherPostgres has two real versions). The
# second one does not start.
db_files() { root sh -c 'cd "$(docker volume inspect --format "{{.Mountpoint}}" motif_db-data)" && echo *'; }
pinned=$(sed -n 's/^ *image: *\(postgres:[^ ]*\) *$/\1/p' deploy/compose/compose.yaml)
major=${pinned#postgres:}
major=${major%%.*}
next=$((major + 1))
printf 'FROM %s\nENV PGDATA=/var/lib/postgresql/%s/docker\n' "$pinned" "$next" | root /usr/local/bin/docker build --quiet -t "postgres:$next.0" - >/dev/null
printf 'FROM %s\nENTRYPOINT ["false"]\n' "$pinned" | root /usr/local/bin/docker build --quiet -t "postgres:$((next + 1)).0" - >/dev/null
use_postgres() { pi "sed -i 's/^\( *image: \)postgres:.*/\1$1/' server/deploy/compose/compose.yaml && git commit --quiet --all --message 'PostgreSQL $1'"; }
use_postgres "postgres:$((next + 1)).0"
install 1 "sudo server/install.sh --yes"
holds "a PostgreSQL that does not start is taken back" "$output" "The previous version is running again"
same "only the database of version $major is there" "$major" "$(db_files)"
still_there "failed move"
pi 'git reset --quiet --hard HEAD~1'
use_postgres "postgres:$next.0"
new=$(pi 'git rev-parse --short=12 HEAD')
install 0 "sudo server/install.sh --yes"
holds "it says that the data moves" "$output" "from PostgreSQL $major to $next"
same "only the database of version $next is left" "$next" "$(db_files)"
still_there "move"
all_healthy || fail "the services are not healthy after the move"

step "an update that downloads its images"
# A registry on the machine itself stands for the public one (ADR 0150).
registry=localhost:5000/release
root docker run --detach --name registry --network host \
	registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373 >/dev/null
images=
for name in server audio; do
	root docker tag "motif-$name:installed-$new" "$registry/motif-$name:9.9.9"
	within 60 "uploaded the $name image" root docker push --quiet "$registry/motif-$name:9.9.9"
	images+="$name=$(root docker image inspect --format '{{join .RepoDigests "\n"}}' "$registry/motif-$name:9.9.9" | grep "^$registry/")"$'\n'
	root docker image rm "$registry/motif-$name:9.9.9" >/dev/null
done
pi "printf %s '$images' >server/deploy/install/release-images &&
	git add server/deploy/install/release-images && git commit --quiet --message 'a published version'"
new=$(pi 'git rev-parse --short=12 HEAD')
builds=$(root sh -c 'cat /var/log/motif-test-builds 2>/dev/null | wc -l')
install 0 "sudo server/install.sh --yes"
holds "it downloads" "$output" "Downloading the images"
same "it builds nothing" "$builds" "$(root sh -c 'cat /var/log/motif-test-builds 2>/dev/null | wc -l')"
still_there "update by download"
all_healthy || fail "the services are not healthy after the update by download"
same "the published commit runs" "motif-server:installed-$new" "$(root docker inspect --format '{{.Config.Image}}' motif-server-1)"
same "no image keeps a second name" "" "$(root docker image ls --format '{{.Repository}}' --filter "reference=$registry/*")"
root docker rm --force --volumes registry >/dev/null
# The rest of the test installs without the registry.
pi 'git commit --quiet --allow-empty --message "after the published version"'
install 0 "sudo server/install.sh --yes"
holds "a later commit is built again" "$output" "Building the images"
still_there "update after the published version"

step "a backup by hand and its restore"
root mkdir /mnt/usb
install 0 "sudo server/backup.sh create --to /mnt/usb"
backup=$(tail -n 1 <<<"$output")
if pi "cat $backup" >/dev/null 2>&1; then fail "the user pi reads the backup"; fi
must "deleted the room" api DELETE "/rooms/$(api GET /rooms | jq -r '.items[0].id')"
same "the room is gone" 0 "$(api GET /rooms | jq '.items | length')"
install 0 "sudo server/backup.sh restore --yes $backup"
still_there "restore"

step "a music disk that is missing at boot"
music_disk() { root sh -ec 'mkdir -p /mnt/disk && mount -t tmpfs -o mode=755 music /mnt/disk && mkdir /mnt/disk/music && echo x >/mnt/disk/music/song.flac'; }
# Read inside the server's container, which has no shell.
music_readable() {
	root sh -ec 'cat "/proc/$(docker inspect --format "{{.State.Pid}}" motif-server-1)/root$1/song.flac"' sh "$music_path"
}
server_start() { root docker inspect --format '{{.State.StartedAt}} {{.RestartCount}}' motif-server-1; }
music_disk
install 0 "sudo server/install.sh --music /mnt/disk/music"
music_path=$(sed -n 's/^  Path:  *//p' <<<"$output")
must "the server sees the music at the printed path $music_path" music_readable
docker restart --time 90 "$machine" >/dev/null
within 60 "Docker is back" root docker info
if root test -e /mnt/disk/music; then fail "the disk is still mounted after the restart"; fi
within 180 "all services are healthy without the disk" all_healthy
if music_readable >/dev/null 2>&1; then fail "the music is there without its disk"; fi
before=$(server_start)
music_disk
within 30 "the music is there once the disk is mounted" music_readable
same "the server was not restarted for it" "$before" "$(server_start)"
still_there "music disk"

step "a power cut during the first database start"
root docker compose -p motif down --volumes >/dev/null 2>&1
same "nothing is left of the server" "" "$(root docker volume ls --quiet --filter name=motif_)"
root mv /etc/motif /root/motif-before
root mv "$backup" /root/
docker exec --detach --user pi --workdir "$clone" "$machine" bash -c 'exec sudo server/install.sh >/home/pi/cut.log 2>&1 </dev/null'
# From this message on the database's files exist, and its role does not.
root timeout 300 sh -c 'until docker logs motif-db-1 2>&1 | grep -q "running bootstrap script"; do sleep 0.05; done' ||
	fail "the first database start was not seen: $(root tail -n 20 /home/pi/cut.log)"
docker kill "$machine" >/dev/null
docker start "$machine" >/dev/null
within 60 "Docker is back" root docker info
install 1 "sudo server/install.sh"
sed -n '/^install.sh:/,$ s/^/   | /p' <<<"$output"
holds "the cause is named" "$output" "the database is only half set up"
recovery=$(sed -n 's/^  \(sudo .*\)$/\1/p' <<<"$output")
holds "the recovery ends with the script itself" "$(tail -n 1 <<<"$recovery")" "server/install.sh"
while IFS= read -r command <&3; do
	install 0 "$command"
done 3<<<"$recovery"
within 30 "all services are healthy after the recovery" all_healthy
holds "it offers to create the administrator" "$output" "$setup_admin"
install 0 "sudo server/install.sh"

step "the backup on the new installation"
install 0 "sudo server/backup.sh restore --yes /root/$(basename "$backup")"
same "the certificate is back" "$fingerprint" "$(served_fingerprint)"
must "sign-in works" sign_in
same "the data is there" "Lounge 2" \
	"$(api GET /rooms | jq -r '.items[0].name') $(api GET /speakers | jq '.items | length')"
all_healthy || fail "the services are not healthy after the restore"

how="images built on this host"
[ -z "$full" ] || how="full build on the machine"
printf '\nPASSED in %d s (%s)\n' $((SECONDS - started)) "$how"
