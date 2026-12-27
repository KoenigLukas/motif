#!/bin/bash
# The lifecycle test of the node package (FEAT-039, ADR 0121): installs, runs,
# upgrades, removes and purges the real package in a Debian 13 container with
# systemd. Run it on the host (Linux, or Git Bash on Windows); it needs only
# Docker and git. The steps are in steps.sh.
#
#   packaging/test/run.sh                   build the packages into dist/, then test
#   packaging/test/run.sh --packages DIR    test the packages of an earlier build
#
# DIR holds motif-node_0.0.1_<arch>.deb and motif-node_0.0.2_<arch>.deb for this
# engine's architecture and one or more arm64 packages, of which the newest file
# is inspected. Exit code: 0 all steps passed, 1 a step failed, 2 no result.
set -euo pipefail

PREV_VERSION=0.0.1
NEW_VERSION=0.0.2

die() {
	echo "run.sh: $*" >&2
	exit 2
}

packages=
case "${1:-}" in
'') ;;
--packages)
	[ $# -eq 2 ] || die "--packages needs one directory"
	packages=$(cd "$2" && pwd) || die "no directory $2"
	;;
*) die "unknown argument $1 (usage: run.sh [--packages DIR])" ;;
esac

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
node_agent=$(cd "$here/../.." && pwd)

# Git Bash would rewrite /pkg-style arguments into Windows paths; host paths
# are therefore given to docker relative to the current directory.
export MSYS_NO_PATHCONV=1

arch=$(docker version -f '{{.Server.Arch}}') || die "no Docker engine"
case "$arch" in
amd64 | arm64) ;;
*) die "no package for the engine's architecture $arch" ;;
esac

# --- Clean up on every exit --------------------------------------------------

name=motif-node-pkgtest-$$-$RANDOM
tmp=$(mktemp -d)
# Called by the EXIT trap.
# shellcheck disable=SC2317,SC2329
cleanup() {
	trap '' INT TERM HUP
	docker rm -f -v "$name" >/dev/null 2>&1 || true
	# The layers stay in the build cache, so the next build is fast.
	docker rmi "$name" >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

took() { echo "$1: $((SECONDS - $2)) s"; }

# --- The packages --------------------------------------------------------------

if [ -z "$packages" ]; then
	start=$SECONDS
	echo "Building the packages (log on failure) ..."
	# One container and one license scan: the pair takes the notices of the
	# arm64 package, which nothing here installs or distributes.
	# The container's shell expands the variables.
	# shellcheck disable=SC2016
	"$node_agent/toolchain.sh" sh -euc '
		# Once for all: on Docker Desktop it can take a minute.
		changes=$(git status --porcelain)
		if [ -n "$changes" ]; then BUILD_DIRTY=true; else BUILD_DIRTY=false; fi
		export BUILD_DIRTY
		go tool task package ARCH=arm64
		cp dist/package/arm64/THIRD_PARTY_NOTICES "$TMPDIR/notices.$$"
		trap "rm -f \"$TMPDIR/notices.$$\"" EXIT
		arch=$1
		shift
		for v in "$@"; do
			PACKAGE_VERSION=$v PACKAGE_NOTICES=$TMPDIR/notices.$$ go tool task package ARCH="$arch"
		done
	' sh "$arch" "$PREV_VERSION" "$NEW_VERSION" >"$tmp/build.log" 2>&1 || {
		tail -n 40 "$tmp/build.log" >&2
		die "the package build failed"
	}
	packages=$node_agent/dist
	took "Package build" "$start"
fi

prev=motif-node_${PREV_VERSION}_$arch.deb
new=motif-node_${NEW_VERSION}_$arch.deb
arm64=
for f in "$packages"/motif-node_*_arm64.deb; do
	[ -f "$f" ] || continue
	# On an arm64 engine the pair is no candidate.
	case "${f##*/}" in "$prev" | "$new") continue ;; esac
	if [ -z "$arm64" ] || [ "$f" -nt "$packages/$arm64" ]; then arm64=${f##*/}; fi
done
[ -n "$arm64" ] || die "no arm64 package in $packages"
for f in "$prev" "$new"; do [ -f "$packages/$f" ] || die "no $f in $packages"; done
echo "arm64 package: $arm64"

# --- The container --------------------------------------------------------------

start=$SECONDS
cd "$here"
docker build --quiet --platform "linux/$arch" -t "$name" . >"$tmp/image.log" 2>&1 || {
	cat "$tmp/image.log" >&2
	die "the image build failed"
}
took "Image" "$start"

start=$SECONDS
# No network: everything is in the image. The tmpfs mounts are what systemd
# expects of a container manager.
docker run -d --name "$name" --platform "linux/$arch" ${MOTIF_RUN_ID:+--label "motif.run=$MOTIF_RUN_ID"} \
	--privileged --cgroupns=private --network none \
	--tmpfs /run --tmpfs /run/lock --tmpfs /tmp \
	"$name" >/dev/null || die "the container did not start"
docker exec "$name" mkdir /pkg
docker cp steps.sh "$name:/pkg/steps.sh" >/dev/null
cd "$packages"
for f in "$arm64" "$prev" "$new"; do docker cp "$f" "$name:/pkg/$f" >/dev/null; done
# --wait returns when the boot has ended; "degraded" (exit 1) is a unit of the
# distribution that a container cannot run.
# shellcheck disable=SC2016
docker exec "$name" timeout 60 sh -c '
	until [ -S /run/systemd/private ]; do sleep 0.1; done
	state=$(systemctl is-system-running --wait) || [ "$state" = degraded ]' || {
	docker logs --tail 30 "$name" >&2
	die "systemd did not finish its boot"
}
took "Boot" "$start"

start=$SECONDS
status=0
# In the background: a signal to this script then ends the wait at once, and
# the clean-up stops the container.
docker exec "$name" timeout 900 bash /pkg/steps.sh \
	"/pkg/$arm64" "/pkg/$prev" "/pkg/$new" "$PREV_VERSION" "$NEW_VERSION" &
wait $! || status=$?
took "Steps" "$start"
case "$status" in
0 | 1) exit "$status" ;;
*) die "the steps ended with status $status" ;;
esac
