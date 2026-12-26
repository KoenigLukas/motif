#!/usr/bin/env bash
# The checks of the Home Assistant integration, in Docker (ADR 0152). Needs only Docker and git.
#
#   ./check.sh                 lint and test
#   ./check.sh lint            ruff: rules and format
#   ./check.sh fix             ruff: repair and format
#   ./check.sh test [ARGS...]  pytest: the integration in a real Home Assistant, against a motif
#                              server that is checked against the App API
#
# MOTIF_HA_IMAGE names an image built from Dockerfile.dev before, for a machine whose builds
# cannot reach PyPI.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash would rewrite the paths in the container.

cd "$(dirname "$0")"
root=$(git rev-parse --show-toplevel) # C:/Users/... in Git Bash
image=${MOTIF_HA_IMAGE:-}
if [[ -z "$image" ]]; then
  image=motif-home-assistant-dev
  docker build --quiet -t "$image" -f Dockerfile.dev . >/dev/null
fi

# The checkout is read-only, so nothing lands in it, except for fix.
run() { docker run --rm -v "$root:/repo:$1" "$image" "${@:2}"; }

lint() { run ro sh -c 'ruff check --no-cache . && ruff format --no-cache --check .'; }
fix() { run rw sh -c 'ruff check --no-cache --fix .; ruff format --no-cache .'; }
tests() { run ro pytest "$@"; }

case "${1:-}" in
  '') lint && tests ;;
  lint | fix) "$1" ;;
  test) tests "${@:2}" ;;
  *) sed -n '2,/^set/p' "$0" | sed '$d; s/^# \{0,1\}//' >&2; exit 2 ;;
esac
