#!/bin/sh
# Run a command in the node agent toolchain container (ADR 0027, ADR 0036),
# in node-agent/ of this checkout. Needs only Docker and git on the host.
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
image=motif-node-toolchain:local
docker build --quiet -t "$image" toolchain >/dev/null

# The path under which the Docker Engine knows the checkout: the container
# mounts it there, so the paths that Compose and testcontainers-go pass to the
# engine resolve. Docker Desktop for Windows (WSL 2) knows drive X: as
# /run/desktop/mnt/host/x; elsewhere it is the host path.
engine_path() {
	case "$1" in
	[A-Za-z]:/*)
		drive=$(printf %s "$1" | cut -c1 | tr '[:upper:]' '[:lower:]')
		printf %s "/run/desktop/mnt/host/$drive/${1#?:/}"
		;;
	*) printf %s "$1" ;;
	esac
}
engine=$(engine_path "$root")
case "$root" in
[A-Za-z]:/*)
	docker run --rm --entrypoint test -v "$engine:/probe" "$image" -f /probe/node-agent/go.mod ||
		die "the Docker Engine does not see $root as $engine (Docker Desktop with the WSL 2 backend expected)"
	;;
esac

# The cache volumes and the scratch space (TMPDIR), which is mounted at the
# engine's own path for the volume.
for v in motif-go-mod motif-go-cache motif-go-tmp; do docker volume create "$v" >/dev/null; done
tmp=$(docker volume inspect -f '{{.Mountpoint}}' motif-go-tmp)

# Docker Desktop maps file ownership; a native Linux engine does not
# (TI-057). Ownership goes back to the host user when the command ends.
if ! docker info -f '{{.OperatingSystem}}' 2>/dev/null | grep -q 'Docker Desktop'; then
	export MOTIF_HOST_UID="$(id -u)" MOTIF_HOST_GID="$(id -g)"
fi

export MOTIF_REPO="$engine" MOTIF_TMP="$tmp" MOTIF_GIT_COMMON_DIR="$common" MOTIF_GIT_DIR_REL="$rel"

# The lab Pi's key and known_hosts for the hardware checks (FEAT-035), each
# file alone and read-only: no other key of ~/.ssh enters the container.
# They are mounted only for the tasks that need them (test:hardware, lab:*)
# or with MOTIF_LAB_SSH=1 set on the host; every other command runs without
# the key.
lab=0
for a in "$@"; do
	case "$a" in test:hardware | lab:*) lab=1 ;; esac
done
[ "${MOTIF_LAB_SSH:-}" = 1 ] && lab=1
if [ "$lab" = 1 ] && [ -f "$HOME/.ssh/motif_pi_ed25519" ] && [ -f "$HOME/.ssh/known_hosts" ]; then
	# pwd -W prints C:/Users/... in Git Bash; elsewhere it fails and pwd is used.
	ssh=$(cd "$HOME/.ssh" && { pwd -W 2>/dev/null || pwd; })
	ssh=$(engine_path "$ssh")
	exec docker compose -f toolchain/compose.yaml run --rm \
		-v "$ssh/motif_pi_ed25519:/run/motif-ssh/motif_pi_ed25519:ro" \
		-v "$ssh/known_hosts:/run/motif-ssh/known_hosts:ro" \
		go "$@"
fi
# A gate run marks its containers, so that it can remove them when it is stopped.
exec docker compose -f toolchain/compose.yaml run --rm ${MOTIF_RUN_ID:+--label "motif.run=$MOTIF_RUN_ID"} go "$@"
