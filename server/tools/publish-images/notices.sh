#!/bin/sh
# Write the license texts that the release images carry to dist/licenses/
# (NFR-SEC-006): motif's LICENSE and THIRD_PARTY_NOTICES with the texts of every
# linked Go module, the bundled npm packages, the icons and the font. Runs in
# the toolchain container as part of `task build:release`.
#
#   notices.sh <web bundle folder> <own module> <allowed licenses> <package>...
set -eu

bundle=$1
module=$2
allowed=$3
shift 3
out=dist/licenses
texts=dist/license-texts
[ -s "$bundle/licenses.md" ] || {
	echo "notices.sh: $bundle has no licenses.md; build the web bundle again" >&2
	exit 1
}

# The tool is built for this machine; the scan is for the shipped platform.
licenses=$(go tool -n go-licenses)
linked() { GOOS=linux CGO_ENABLED=0 GOROOT="$(go env GOROOT)" "$@"; }
linked "$licenses" check --allowed_licenses="$allowed" --ignore "$module" "$@"
rm -rf "$out"
linked "$licenses" save "$@" --ignore "$module" --save_path="$texts" --force
mkdir -p "$out"
cp ../LICENSE "$out/LICENSE"
{
	printf 'Third-party notices of the motif server images\n\n'
	printf 'Linked into motif-server, motif-decoder and motif-spotify: the Go standard library and these modules.\n\n'
	linked go list -deps -f '{{with .Module}}{{if not .Main}}  {{.Path}} {{.Version}}{{end}}{{end}}' "$@" | LC_ALL=C sort -u
	printf '\nThe web interface holds the npm packages, icons and font named at the end. The audio\n'
	printf 'and Spotify images also hold Debian packages; their license texts are in /usr/share/doc/<package>/copyright.\n'
	printf '\n==== Go standard library and runtime (%s) ====\n\n' "$(go env GOVERSION)"
	cat "$(go env GOROOT)/LICENSE"
	(cd "$texts" && find . -type f \( -iname 'LICEN[CS]E*' -o -iname 'NOTICE*' -o -iname 'COPYING*' -o -iname 'PATENTS*' \) |
		LC_ALL=C sort | while IFS= read -r f; do
		printf '\n==== %s ====\n\n' "${f#./}"
		cat "$f"
	done)
	printf '\n==== Icons of the web interface ====\n\n'
	cat ../web/src/icons/LICENSE
	printf '\n==== Font of the web interface ====\n\n'
	cat ../web/src/styles/fonts/OFL-instrument-sans.txt
	printf '\n==== npm packages of the web interface ====\n\n'
	cat "$bundle/licenses.md"
} >"$out/THIRD_PARTY_NOTICES"
chmod -R u+w "$texts"
rm -rf "$texts"
