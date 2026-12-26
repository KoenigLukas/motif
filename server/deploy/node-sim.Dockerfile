# node-sim image (ADR 0019, ADR 0043): the simulated speaker nodes the
# end-to-end tests and the `sim` profile of the development stack run next to
# the server. Test infrastructure only: never shipped, never part of the
# server image (ADR 0027).
#
# Build context: server/. Run `go tool task image:node-sim`; it builds the
# binary into dist/node-sim first. Nothing is built inside the image.
#
# Base: the same distroless static nonroot image as deploy/Dockerfile, pinned
# by the digest of its multi-arch index (deploy/pins_test.go checks both).
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# Set by BuildKit to the architecture being built (amd64 or arm64).
ARG TARGETARCH
# Folder holding linux_<arch>/node-sim: dist/node-sim, or dist/race/node-sim (`task images:race`).
ARG BINARY_DIR=dist/node-sim

COPY --chmod=0555 ${BINARY_DIR}/linux_${TARGETARCH}/node-sim /node-sim
# Scenario files (README.md, "Running"); Compose names one with -scenario.
COPY deploy/node-sim/ /etc/node-sim/

# The state directory (-state-dir, README.md) must belong to the non-root user,
# or a new named volume mounted on it would be root-owned and unwritable. The
# base has no shell to mkdir with, so a copied empty file creates the directory.
COPY --chown=65532:65532 deploy/node-sim-state/.keep /var/lib/node-sim/.keep

ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="motif-node-sim" \
      org.opencontainers.image.description="motif simulated speaker nodes (test infrastructure, never shipped)" \
      org.opencontainers.image.source="https://github.com/KoenigLukas/motif" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

# 65532 is "nonroot" in the distroless base.
USER 65532:65532
EXPOSE 9090
ENTRYPOINT ["/node-sim"]
