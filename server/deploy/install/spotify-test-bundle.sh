#!/bin/sh
# Build a test version of motif with the Spotify experiment as one file, for a
# machine that shall neither build nor use a registry (FEAT-066, ADR 0168):
#
#   scripts/heavy-lock.sh run -- server/toolchain.sh go tool task bundle:spotify-test [BUNDLE_ARCH=amd64]
#
#   spotify-test-bundle.sh build <arm64|amd64>   writes dist/motif-<version>-<arch>.tar
#   spotify-test-bundle.sh check <archive>...    fails when an image holds Spotify Soloist
#
# The file holds the images, server/install.sh with its files and the guide
# spotify-test.md. It is for the owner's own test and is never published.
# Spotify Soloist must not be in it, because Spotify forbids to pass it on; each installation downloads its own.
#
# Runs in the toolchain container, from a clean checkout. For the other
# architecture it uses a builder of its own, which brings the emulation along.
set -eu

die() {
	printf 'spotify-test-bundle.sh: %s\n' "$*" >&2
	exit 1
}

# The version that would follow the 0.3.0. A version X.Y.Z-... sorts
# before X.Y.Z, so every later release counts as newer than a test.
NEXT_VERSION=0.3.1

work=$(mktemp -d)
builder=
finish() {
	status=$?
	trap - EXIT
	rm -rf "$work"
	[ -z "$builder" ] || docker buildx rm --force "$builder" >/dev/null 2>&1 || true
	exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

# check <archive>: lists the files of every layer of a saved image.
check() {
	rm -rf "$work/image" && mkdir "$work/image"
	tar -xf "$1" -C "$work/image" || die "$1 cannot be read"
	find "$work/image" -type f | while IFS= read -r blob; do
		tar -tf "$blob" 2>/dev/null || true # the others are JSON
	done >"$work/files"
	rm -rf "$work/image"
	[ -s "$work/files" ] || die "no layer was found in $1, so it could not be checked for Spotify Soloist"
	if found=$(grep -Ei '(^|/)[^/]*soloist[^/]*(/|$)' "$work/files"); then
		die "$1 holds Spotify Soloist, which must not be passed on:
$found"
	fi
}

build() {
	arch=$1
	cd "$(dirname "$0")/../.."
	[ -f deploy/compose/compose.spotify.yaml ] || die "this checkout has no Spotify experiment"
	[ -z "$(git status --porcelain)" ] || die "there are changes that are not committed; the test version is named after its commit"
	commit=$(git rev-parse HEAD)
	short=$(printf %.12s "$commit")
	version=$NEXT_VERSION-spotify-test.$(git log -1 --date=format:%Y%m%d --format=%cd).g$short

	go tool task build:release VERSION="$version" ${WEB_DIST:+WEB_DIST="$WEB_DIST"}

	set --
	if [ "$arch" != "$(go env GOARCH)" ]; then
		# Four processors at most, so that the emulated build fits into the memory.
		# The numbers have gaps on a host that is a container itself.
		cpus=$(sed -n 's/^Cpus_allowed_list:[[:space:]]*//p' /proc/self/status | tr ',' '\n' |
			awk -F- '{ for (i = $1; i <= $NF && n < 4; i++) printf "%s%d", n++ ? "," : "", i }')
		docker buildx create --name motif-spotify-bundle --driver docker-container --driver-opt memory=3g \
			--driver-opt "\"cpuset-cpus=$cpus\"" --driver-opt network=host >/dev/null
		builder=motif-spotify-bundle
		set -- --builder "$builder"
	fi
	name=motif-$version-$arch
	folder=$work/$name
	mkdir -p "$folder/server/deploy/compose" "$folder/server/deploy/monitoring" "$folder/server/deploy/install/images"
	for image in server audio spotify; do
		file=deploy/$image.Dockerfile
		[ "$image" != server ] || file=deploy/Dockerfile
		archive=$folder/server/deploy/install/images/$image.tar
		docker buildx build "$@" --platform "linux/$arch" --provenance=false -f "$file" \
			--build-arg VERSION="$version" --build-arg REVISION="$short" --build-arg DIRTY=false \
			--build-arg BRANCH="$(git rev-parse --abbrev-ref HEAD)" --build-arg CREATED="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
			--output "type=docker,name=motif-$image:bundle-$short,dest=$archive" .
		check "$archive"
	done
	cp install.sh backup.sh "$folder/server/"
	cp deploy/compose/compose.yaml deploy/compose/compose.install.yaml deploy/compose/compose.spotify.yaml deploy/compose/compose.monitoring.yaml "$folder/server/deploy/compose/"
	cp deploy/monitoring/scrape.yml deploy/monitoring/vector.yaml "$folder/server/deploy/monitoring/"
	cp deploy/install/compose.music.yaml deploy/install/compose.duckdns.yaml deploy/install/db-owner.sql "$folder/server/deploy/install/"
	cp deploy/install/spotify-test.md "$folder/README.md"
	printf 'version=%s\ncommit=%s\narch=%s\n' "$version" "$commit" "$arch" >"$folder/server/deploy/install/test-bundle"
	(cd "$folder" && find . -type f ! -name SHA256SUMS -exec sha256sum {} + >"$work/sums" && mv "$work/sums" SHA256SUMS)
	mkdir -p dist
	tar -cf "dist/$name.tar" --owner=0 --group=0 -C "$work" "$name"
	printf 'server/dist/%s.tar, %s MB\n' "$name" "$(($(stat -c %s "dist/$name.tar") / 1000000))"
}

command=${1:-}
[ $# = 0 ] || shift
case $command/$# in
build/1)
	case $1 in arm64 | amd64) build "$1" ;; *) die "the architecture is arm64 or amd64, not $1" ;; esac
	;;
check/[1-9]*) for archive; do check "$archive"; done ;;
*) die "usage: spotify-test-bundle.sh build <arm64|amd64> | check <archive>..." ;;
esac
