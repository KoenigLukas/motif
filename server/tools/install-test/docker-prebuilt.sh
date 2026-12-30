#!/bin/sh
# In front of `docker` on the test machine in the default mode (run.sh installs
# it as /usr/local/sbin/docker): the image build of server/install.sh takes the
# images built on the host instead of half an hour of compiling. Everything else
# goes to the real docker. It exists only on the test machine, so no option or
# variable of install.sh can skip a build.
#
# Like a real build it makes other images for another commit, and it refuses any
# other use of the toolchain, so a changed build step cannot go unnoticed.
set -eu
case "$*" in
"build --quiet -t motif-go-toolchain:local toolchain") exit 0 ;;
"compose -f toolchain/compose.yaml run --rm go go tool task image:host image:audio" | \
	"compose -f toolchain/compose.yaml run --rm go go tool task image:host image:audio image:spotify" | \
	"compose -f toolchain/compose.yaml run --rm go go tool task image:spotify")
	commit=$(git rev-parse --verify HEAD)
	for name in server audio spotify; do
		case "$name $* " in "server "*" image:host "* | *" image:$name "*) ;; *) continue ;; esac
		printf 'FROM motif-test-prebuilt-%s:local\nLABEL motif.install-test.commit=%s\n' "$name" "$commit" |
			/usr/local/bin/docker build --quiet -t "motif-$name:local" - >/dev/null
	done
	echo "$commit" >>/var/log/motif-test-builds
	exit 0
	;;
"buildx version") ;;
build* | compose\ -f\ toolchain/*)
	echo "docker-prebuilt.sh: unexpected build step: docker $*" >&2
	exit 1
	;;
esac
exec /usr/local/bin/docker "$@"
