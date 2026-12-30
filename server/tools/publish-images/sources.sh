#!/bin/sh
# Collect the source packages of every Debian package in the images of a release:
# they hold Snapcast, FFmpeg and other programs under the GPL, whose sources have
# to be offered beside them (ADR 0069).
#
#   server/tools/publish-images/sources.sh <new file.tar> <image>...
#
# The images are the uploaded ones, with both platforms: each has a few packages
# that the other lacks. All are made from the same Debian base image. Runs on the host and needs only Docker: of the other
# platform's image only dpkg's list is read. apt checks each file against Debian's
# signed lists. It asks the present mirror and, for what that has dropped, the
# archive of the day on which the base image was made.
set -eu

[ $# -ge 2 ] || {
	echo "usage: sources.sh <new file.tar> <image>..." >&2
	exit 1
}
file=$1
shift
image=$1
[ ! -e "$file" ] || {
	echo "sources.sh: $file exists already" >&2
	exit 1
}

container=
trap '[ -z "$container" ] || docker rm "$container" >/dev/null' EXIT
packages=
newline='
'
for from in "$@"; do
	for platform in linux/amd64 linux/arm64; do
		container=$(docker create --platform "$platform" "$from")
		# shellcheck disable=SC2016 # the container's shell expands it
		list=$(docker cp "$container:/var/lib/dpkg/status" - |
			docker run --rm --interactive --entrypoint sh "$image" -euc '
				mkdir /tmp/dpkg && tar -xf - -C /tmp/dpkg
				dpkg-query --admindir=/tmp/dpkg --show --showformat='"'"'${source:Package}=${source:Version}\n'"'"'')
		[ -n "$list" ] || { echo "sources.sh: $from ($platform) lists no packages" >&2 && exit 1; }
		docker rm "$container" >/dev/null
		container=
		packages="$packages$list$newline"
	done
done

docker run --rm --interactive --user 0 --env PACKAGES="$packages" --entrypoint sh "$image" -s >"$file.part" <<'INSIDE'
set -eu
exec 3>&1 1>&2 # only the archive goes to the output
keyring=/usr/share/keyrings/debian-archive-keyring.gpg
[ -e "$keyring" ] || keyring=/usr/share/keyrings/debian-archive-keyring.pgp
archive=$(grep -ohE 'https?://snapshot\.debian\.org/archive/debian/[0-9TZ]+' /etc/apt/sources.list.d/debian.sources | head -n 1)
[ -n "$archive" ] || { echo "sources.sh: the base image does not name its day in the archive"; exit 1; }
day=${archive##*/}
{
	for at in "http://deb.debian.org/debian trixie trixie-updates" "$archive trixie trixie-updates" \
		"http://deb.debian.org/debian-security trixie-security" \
		"http://snapshot.debian.org/archive/debian-security/$day trixie-security"; do
		printf 'Types: deb-src\nURIs: %s\nSuites: %s\nComponents: main\nSigned-By: %s\nCheck-Valid-Until: no\n\n' \
			"${at%% *}" "${at#* }" "$keyring"
	done
} >/etc/apt/sources.list.d/debian.sources
apt-get -qq update
mkdir -p /tmp/sources && cd /tmp/sources
printf %s "$PACKAGES" | LC_ALL=C sort -u >PACKAGES
echo "$(wc -l <PACKAGES) source packages"
# Without a sandbox user apt may write here as root.
xargs apt-get -qq -o APT::Sandbox::User=root source --download-only <PACKAGES
# Every package must be there, not only most of them.
while IFS== read -r name version; do
	[ -e "${name}_$(printf %s "$version" | sed 's/^[0-9]*://').dsc" ] || { echo "sources.sh: no source of $name $version"; exit 1; }
done <PACKAGES
tar -cf - ./* >&3
INSIDE
mv "$file.part" "$file"
echo "$file: $(($(wc -c <"$file") / 1048576)) MB"
