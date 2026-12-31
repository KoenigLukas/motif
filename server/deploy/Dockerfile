# Server image (ADR 0009, ADR 0018): a minimal non-root image around the binary
# that `go tool task build` cross-compiled. Nothing is built inside the image,
# so the image holds exactly the binary the tests and scans ran against.
#
# Build context: server/. Run `go tool task image` rather than calling docker
# directly; the task builds the binaries first and passes the build arguments.
#
# Base: distroless static (Debian 13), nonroot variant, pinned by the digest of
# its multi-arch index; Dependabot's docker ecosystem bumps it (ADR 0018). It
# has no shell and no package manager, hence `motif-server healthcheck`. Keep
# the FROM line literal: Dependabot reads it, the image job of server.yml scans
# the reference it names, and deploy/pins_test.go checks its shape.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# Set by BuildKit to the architecture being built (amd64 or arm64).
ARG TARGETARCH
# Folder holding linux_<arch>/motif-server: dist (release build) or dist/dev
# (development build, ADR 0021); dist/race holds the race builds of both (FEAT-139).
ARG BINARY_DIR=dist

COPY --chmod=0555 ${BINARY_DIR}/linux_${TARGETARCH}/motif-server /motif-server
# Configuration without secrets (ADR 0028). The secrets are mounted read-only
# under /run/secrets; every other key is overridden with MOTIF_* variables.
COPY deploy/config/motif-server.yaml /etc/motif/motif-server.yaml
# The speaker-log directory (ADR 0044) must belong to the non-root user, or a
# new named volume mounted on it would be root-owned and unwritable. The base
# has no shell to mkdir with, so a copied empty file creates the directory.
COPY --chown=65532:65532 deploy/speaker-logs/.keep /var/lib/motif/speaker-logs/.keep
# The library data root (ADR 0063, library.data_root) likewise: uploads and
# server-created libraries go to a volume mounted here. The file is hidden, so
# the folder listing never shows it.
COPY --chown=65532:65532 deploy/speaker-logs/.keep /var/lib/motif/library-data/.keep
# The certificate of a public name (ADR 0191, compose.duckdns.yaml) likewise.
COPY --chown=65532:65532 deploy/speaker-logs/.keep /var/lib/motif/public-certificate/.keep

# The license texts of everything linked (NFR-SEC-006). Only build:release writes
# them, so other builds find nothing here; .keep is there for the COPY to match.
COPY deploy/speaker-logs/.keep dist/license[s]/* /licenses/

# Build information (OCI annotations; ADR 0020, ADR 0025). Placed last so that
# a changed label never invalidates the layers above.
ARG VERSION=dev
ARG BRANCH=unknown
ARG REVISION=unknown
ARG DIRTY=unknown
ARG CREATED=unknown
LABEL org.opencontainers.image.title="motif-server" \
      org.opencontainers.image.description="motif central server" \
      org.opencontainers.image.source="https://github.com/KoenigLukas/motif" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}" \
      org.opencontainers.image.created="${CREATED}" \
      io.motif.build.branch="${BRANCH}" \
      io.motif.build.dirty="${DIRTY}"

# 65532 is "nonroot" in the distroless base.
USER 65532:65532
EXPOSE 8443 8080 9443
ENTRYPOINT ["/motif-server"]
CMD ["-config", "/etc/motif/motif-server.yaml"]
