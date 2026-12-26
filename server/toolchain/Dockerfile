# Go toolchain image of milestone A (ADR 0036, ADR 0040). Run it through
# server/toolchain.sh or server/toolchain.ps1, never directly.
#
# Keep both FROM lines literal and pinned by tag and digest: Dependabot's
# docker ecosystem bumps them (.github/dependabot.yml), and
# deploy/pins_test.go checks that the golang tag is the `toolchain` line of
# go.mod, so a bump of one fails until both match.

# Docker CLI with the Compose and Buildx plugins, for the tasks that call
# docker (image, dev, dev:stack, staging:*, test:e2e) and for testcontainers-go.
FROM docker:29.10.1-cli@sha256:4e60c31615e83523afbb59773b25d055c0da9edcd5f80a4c6a6eebad49de1a25 AS docker-cli

# The bookworm variant has gcc, which -race needs.
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f

COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker-cli /usr/local/libexec/docker/cli-plugins/ /usr/local/libexec/docker/cli-plugins/
COPY --chmod=0755 entrypoint.sh /usr/local/bin/motif-toolchain-entrypoint

ENTRYPOINT ["motif-toolchain-entrypoint"]
CMD ["bash"]
