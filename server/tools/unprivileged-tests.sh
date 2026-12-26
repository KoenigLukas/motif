#!/bin/sh
# Run the tests that skip as root (read-only roots, unreadable folders: root
# ignores permission bits) as an unprivileged user (FEAT-024). The toolchain
# container runs as root, so each package's test binary is compiled as usual
# and then run as uid 65534, all in a scratch directory inside the container:
# a bind mount of a Windows folder lets no other user run a program.
# Usage (from server/, inside the toolchain): tools/unprivileged-tests.sh
set -eu

pkgs="library speakerlogs"
scratch=$(mktemp -d)
chmod 777 "$scratch"
trap 'rm -rf "$scratch"' EXIT

status=0
for p in $pkgs; do
	bin=$scratch/$p.test
	go test -c -o "$bin" "./internal/$p"
	chmod 755 "$bin"
	(
		cd "internal/$p"
		setpriv --reuid=65534 --regid=65534 --clear-groups \
			env HOME="$scratch" TMPDIR="$scratch" "$bin" -test.count=1 -test.v
	) >"$scratch/$p.log" 2>&1 || {
		status=1
		cat "$scratch/$p.log"
	}
	echo "$p: $(grep -c -- '--- PASS' "$scratch/$p.log") passed, $(grep -c -- '--- SKIP' "$scratch/$p.log") skipped, $(grep -c -- '--- FAIL' "$scratch/$p.log") failed"
	grep -- '--- SKIP' "$scratch/$p.log" || true
	# A binary that did not start is a failure, not "0 failed".
	grep -q -- '--- PASS' "$scratch/$p.log" || status=1
done
exit "$status"
