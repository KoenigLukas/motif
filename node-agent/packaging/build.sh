#!/bin/sh
# Build dist/motif-node_<version>_<arch>.deb (`go tool task package`, ADR 0121).
# Runs in node-agent/ in the toolchain container. ARCH is arm64 or amd64;
# PACKAGE_VERSION overrides the version from git. With it, PACKAGE_NOTICES may
# name a THIRD_PARTY_NOTICES file to take instead of scanning the licenses: for
# the test packages of test/run.sh, never for a package that is distributed.
set -eu

ARCH=${ARCH:-arm64}
case "$ARCH" in
arm64 | amd64) ;;
*)
	echo "build.sh: ARCH must be arm64 or amd64, not $ARCH" >&2
	exit 1
	;;
esac
: "${ALLOWED_LICENSES:?}" "${MODULE:?}"
if [ -n "${PACKAGE_NOTICES:-}" ] && [ -z "${PACKAGE_VERSION:-}" ]; then
	echo "build.sh: PACKAGE_NOTICES needs PACKAGE_VERSION: only test packages skip the license scan" >&2
	exit 1
fi

VERSION=$(go run ./tools/pkgversion)
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)
STAGE=dist/package/$ARCH
export ARCH VERSION STAGE SOURCE_DATE_EPOCH

# Read first: it may lie in the stage folder.
if [ -n "${PACKAGE_NOTICES:-}" ]; then
	notices=$(mktemp)
	trap 'rm -f "$notices"' EXIT
	cp "$PACKAGE_NOTICES" "$notices"
fi
rm -rf "$STAGE"
mkdir -p "$STAGE"

# The binary reports the package's version.
go tool task build ARCH="$ARCH" BUILD_VERSION="$VERSION"
cp "dist/linux_$ARCH/motif-node" "$STAGE/motif-node"

# copyright: the DEP-5 header and the full license text (NFR-SEC-006), with
# its lines indented and empty lines marked as that format asks.
{
	cat packaging/copyright.head
	sed -e 's/\r$//' -e 's/^[[:space:]]*$/./' -e 's/^/ /' ../LICENSE
} >"$STAGE/copyright"

write_notices() {
	# Third-party notices from the same scan as `task licenses` (ADR 0018), for
	# the architecture that is packaged; a license off the list stops the build.
	# The tool is built for this machine first: `go tool` under another GOARCH
	# would build it for the target (as BUG-062).
	licenses=$(go tool -n go-licenses)
	linked() {
		GOOS=linux GOARCH="$ARCH" CGO_ENABLED=0 GOROOT="$(go env GOROOT)" "$@"
	}
	linked "$licenses" check --allowed_licenses="$ALLOWED_LICENSES" --ignore "$MODULE" ./cmd/motif-node/...
	linked "$licenses" save ./cmd/motif-node/... --ignore "$MODULE" --save_path="$STAGE/licenses" --force
	{
		cat packaging/notices.head
		linked go list -deps \
			-f '{{with .Module}}{{if not .Main}}  {{.Path}} {{.Version}}{{end}}{{end}}' ./cmd/motif-node | LC_ALL=C sort -u
		printf '\n==== Go standard library and runtime (%s) ====\n\n' "$(go env GOVERSION)"
		cat "$(go env GOROOT)/LICENSE"
		(cd "$STAGE/licenses" && find . -type f \( -iname 'LICEN[CS]E*' -o -iname 'NOTICE*' -o -iname 'COPYING*' -o -iname 'PATENTS*' \) |
			LC_ALL=C sort | while IFS= read -r f; do
			printf '\n==== %s ====\n\n' "${f#./}"
			cat "$f"
		done)
	} >"$STAGE/THIRD_PARTY_NOTICES"
}
if [ -n "${PACKAGE_NOTICES:-}" ]; then
	cp "$notices" "$STAGE/THIRD_PARTY_NOTICES"
else
	write_notices
fi

{
	printf 'motif-node (%s) unstable; urgency=medium\n\n' "$VERSION"
	printf '  * Built from %s.\n\n' "${BUILD_REVISION:-commit $(git rev-parse --short=12 HEAD)}"
	printf ' -- motif project <noreply@localhost.invalid>  %s\n' "$(date -u -R -d "@$SOURCE_DATE_EPOCH")"
} | gzip -9n >"$STAGE/changelog.gz"

deb="dist/motif-node_${VERSION}_${ARCH}.deb"
rm -f "$deb"
go tool nfpm package --config packaging/nfpm.yaml --packager deb --target "$deb"
