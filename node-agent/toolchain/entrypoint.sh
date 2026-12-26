#!/bin/sh
# Entrypoint of a Go toolchain container (ADR 0036, ADR 0040). The wrappers
# mount the checkout and the scratch volume under the Docker Engine's own paths
# for them ($MOTIF_REPO, $TMPDIR); this links /repo to the checkout and points
# git at the read-only git directory. server/toolchain/ and
# node-agent/toolchain/ hold the same file (MIRROR_FILES in
# scripts/check_duplicates.py).
set -eu

die() {
	echo "motif-toolchain: $*" >&2
	exit 1
}

[ -n "${MOTIF_REPO:-}" ] && [ -d "$MOTIF_REPO" ] || die "MOTIF_REPO is not the mounted checkout: run toolchain.sh or toolchain.ps1 of this folder"
[ -n "${TMPDIR:-}" ] && [ -d "$TMPDIR" ] || die "TMPDIR is not the mounted scratch volume: run toolchain.sh or toolchain.ps1 of this folder"
ln -sfn "$MOTIF_REPO" /repo

# A worktree's own git folder is worktrees/<name> inside the common one.
# Bind-mounted files belong to another user, hence safe.directory; the stat
# data written by the host's git differs from Linux's, hence checkStat=minimal.
export GIT_DIR="/git/${MOTIF_GIT_DIR_REL:-.}"
export GIT_WORK_TREE="$MOTIF_REPO"
export GIT_CONFIG_COUNT=2
export GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
export GIT_CONFIG_KEY_1=core.checkStat GIT_CONFIG_VALUE_1=minimal
[ -f "$GIT_DIR/HEAD" ] || die "$GIT_DIR is not a git directory (MOTIF_GIT_COMMON_DIR, MOTIF_GIT_DIR_REL)"

# On a native Linux engine (not Docker Desktop) the wrapper passes the host
# user's IDs: whatever the command leaves in the checkout as root is handed
# back to that user, so the host can read and remove it (TI-057).
[ -n "${MOTIF_HOST_UID:-}" ] || exec "$@"
status=0
"$@" || status=$?
find "$MOTIF_REPO" -xdev -user 0 -exec chown -h "$MOTIF_HOST_UID:${MOTIF_HOST_GID:-$MOTIF_HOST_UID}" {} + 2>/dev/null || true
exit "$status"
