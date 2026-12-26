# Go toolchain image of the node agent (ADR 0027, ADR 0036). Run it through
# node-agent/toolchain.sh or node-agent/toolchain.ps1, never directly. It has
# no Docker CLI and no Docker socket: the agent's checks never start containers.
#
# Keep the FROM line literal and pinned by tag and digest: Dependabot's docker
# ecosystem bumps it, and toolchain/pins_test.go checks that the golang tag is
# the `toolchain` line of go.mod, so a bump of one fails until both match.

# The bookworm variant has gcc, which -race needs.
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f

COPY --chmod=0755 entrypoint.sh /usr/local/bin/motif-toolchain-entrypoint

ENTRYPOINT ["motif-toolchain-entrypoint"]
CMD ["bash"]
