# Lab node relay (deploy/noderelay, FEAT-031). Lab only: never shipped in a
# release, never in production. It forwards TCP so the staging server in Docker
# Desktop can reach a real node on the LAN.
#
# Build context: server/. `go tool task image:noderelay` builds the binary into
# dist/noderelay first; nothing is built inside the image.
#
# Base: the same distroless static image as deploy/Dockerfile (deploy/pins_test.go
# checks that).
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# Set by BuildKit to the architecture being built (amd64 or arm64).
ARG TARGETARCH

COPY --chmod=0555 dist/noderelay/linux_${TARGETARCH}/noderelay /noderelay

LABEL org.opencontainers.image.title="motif-noderelay" \
      org.opencontainers.image.description="motif lab node relay (TCP forwarder, lab only, never shipped)" \
      org.opencontainers.image.licenses="Apache-2.0"

USER 65532:65532
ENTRYPOINT ["/noderelay"]
