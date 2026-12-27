#!/bin/sh
# Run a command in the milestone A toolchain container (ADR 0036, ADR 0040),
# in server/ of this checkout. Needs only Docker and git on the host.
#
#   ./toolchain.sh go tool task test     # any command
#   ./toolchain.sh                        # a shell
#
# Git Bash, Linux and macOS. PowerShell: toolchain.ps1 does the same.
set -eu

die() {
	echo "toolchain.sh: $*" >&2
	exit 1
}

cd "$(dirname "$0")"
root=$(git rev-parse --show-toplevel) # C:/Users/... in Git Bash
common=$(git rev-parse --path-format=absolute --git-common-dir)
gitdir=$(git rev-parse --path-format=absolute --git-dir)
rel=.
[ "$gitdir" = "$common" ] || rel=${gitdir#"$common"/}

# Git Bash would rewrite /repo-style arguments into Windows paths.
export MSYS_NO_PATHCONV=1
image=motif-go-toolchain:local
docker build --quiet -t "$image" toolchain >/dev/null

# The path under which the Docker Engine knows the checkout: the container
# mounts it there, so the paths that Compose and testcontainers-go pass to the
# engine resolve. Docker Desktop for Windows (WSL 2) knows drive X: as
# /run/desktop/mnt/host/x; elsewhere it is the host path.
engine=$root
case "$root" in
[A-Za-z]:/*)
	drive=$(printf %s "$root" | cut -c1 | tr '[:upper:]' '[:lower:]')
	engine="/run/desktop/mnt/host/$drive/${root#?:/}"
	docker run --rm --entrypoint test -v "$engine:/probe" "$image" -f /probe/server/go.mod ||
		die "the Docker Engine does not see $root as $engine (Docker Desktop with the WSL 2 backend expected)"
	;;
esac

# The cache volumes and the scratch space (TMPDIR), which is mounted at the
# engine's own path for the volume.
for v in motif-go-mod motif-go-cache motif-go-tmp; do docker volume create "$v" >/dev/null; done
tmp=$(docker volume inspect -f '{{.Mountpoint}}' motif-go-tmp)
# The temporary folders of the test tasks, in memory: test programs, and many small files that the
# tests copy and sync. On a slow disk they stall whatever else runs. It uses only what it holds,
# 0.6 GB at most so far, and is empty whenever no toolchain container runs.
docker volume create -o type=tmpfs -o device=tmpfs -o o=size=3g,mode=1777 motif-test-tmp >/dev/null
test_tmp=$(docker volume inspect -f '{{.Mountpoint}}' motif-test-tmp)

# Docker Desktop maps file ownership and offers host.docker.internal; a native
# Linux engine does neither (TI-057). Ownership goes back to the host user
# when the command ends; the container shares the host network, so
# published ports are on localhost. The host user is a preset MOTIF_HOST_UID and
# MOTIF_HOST_GID, else the caller, or for root (sudo) the checkout's owner.
if ! docker info -f '{{.OperatingSystem}}' 2>/dev/null | grep -q 'Docker Desktop'; then
	if [ -z "${MOTIF_HOST_UID:-}" ]; then
		MOTIF_HOST_UID=$(id -u)
		MOTIF_HOST_GID=$(id -g)
		if [ "$MOTIF_HOST_UID" = 0 ]; then
			MOTIF_HOST_UID=$(stat -c %u "$root")
			MOTIF_HOST_GID=$(stat -c %g "$root")
		fi
	fi
	export MOTIF_HOST_UID MOTIF_HOST_GID="${MOTIF_HOST_GID:-$MOTIF_HOST_UID}"
	export MOTIF_TESTCONTAINERS_HOST=localhost
fi

export MOTIF_REPO="$engine" MOTIF_TMP="$tmp" MOTIF_TEST_TMP="$test_tmp" MOTIF_GIT_COMMON_DIR="$common" MOTIF_GIT_DIR_REL="$rel"
# A gate run marks its containers, so that it can remove them when it is stopped.
exec docker compose -f toolchain/compose.yaml run --rm ${MOTIF_RUN_ID:+--label "motif.run=$MOTIF_RUN_ID"} go "$@"
