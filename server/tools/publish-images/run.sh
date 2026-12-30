#!/bin/sh
# Build the images of a release for amd64 and arm64, upload them and write their
# digests to deploy/install/release-images, from which server/install.sh
# downloads them (ADR 0150):
#
#   server/tools/publish-images/run.sh <registry/owner> <X.Y.Z> [<other registry/owner>]
#   server/tools/publish-images/run.sh ghcr.io/koeniglukas 0.1.0
#
# With the third argument the images are uploaded there, and release-images
# names the first registry all the same: release/release.py copies them to it
# later, with the same digests.
#
# Commit the written file as the release: install.sh downloads only while the
# checked-out commit is the one that changed it.
#
# It runs on the host and not in the toolchain container, because only the host
# is signed in to the registry (docker login). Docker must run the other
# architecture too, for the packages of the audio and Spotify images: Docker Desktop and a
# builder of the driver docker-container (BUILDX_BUILDER) do; elsewhere on Linux
# install the package qemu-user-static.
set -eu

die() {
	printf 'publish-images: %s\n' "$*" >&2
	exit 1
}

[ $# = 2 ] || [ $# = 3 ] || die "usage: run.sh <registry/owner> <X.Y.Z> [<other registry/owner>]"
registry=$1
upload=${3:-$1}
version=${2#v}
printf '%s\n' "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?' || die "$2 is not a version X.Y.Z"

cd "$(dirname "$0")/../.."
[ -z "$(git status --porcelain)" ] || die "there are changes that are not committed; a release is built from a commit"
# The release commit holds the digests of these images, so they cannot name it;
# they name its tag.
revision=v$version
for name in server audio spotify; do
	# A published version never changes (ADR 0020).
	if docker buildx imagetools inspect "$registry/motif-$name:$version" >/dev/null 2>&1; then
		die "$registry/motif-$name:$version exists already. Use a new version."
	fi
done

sh ./toolchain.sh go tool task build:release VERSION="$version" BUILD_REVISION="$revision"

metadata=$(mktemp)
images=$(mktemp)
trap 'rm -f "$metadata" "$images"' EXIT
printf '# The images of motif %s, written by tools/publish-images/run.sh. Do not edit.\nversion=%s\n' "$version" "$version" >"$images"
for name in server audio spotify; do
	file=deploy/$name.Dockerfile
	[ "$name" != server ] || file=deploy/Dockerfile
	docker buildx build --platform linux/amd64,linux/arm64 -f "$file" \
		--build-arg VERSION="$version" --build-arg REVISION="$revision" --build-arg DIRTY=false \
		--build-arg CREATED="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
		--metadata-file "$metadata" --push -t "$upload/motif-$name:$version" .
	digest=$(sed -n 's/^ *"containerimage.digest": *"\(sha256:[0-9a-f]*\)".*/\1/p' "$metadata")
	[ -n "$digest" ] || die "Docker did not report the digest of motif-$name"
	printf '%s=%s/motif-%s@%s\n' "$name" "$registry" "$name" "$digest" >>"$images"
done
cat "$images" >deploy/install/release-images
cat deploy/install/release-images
