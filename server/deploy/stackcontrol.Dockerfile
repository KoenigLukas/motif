# Stack-control sidecar of the integration stack (deploy/stackcontrol,
# docs/integration.md). Test infrastructure only: never shipped, never in
# staging or production. It mounts the Docker socket, so it runs as root: the
# socket belongs to root in the Docker VM.
#
# Build context: server/. `go tool task integration:up` builds the binary into
# dist/stackcontrol first; nothing is built inside the image.
#
# Base: the same distroless static image as deploy/Dockerfile (deploy/pins_test.go
# checks that).
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# Set by BuildKit to the architecture being built (amd64 or arm64).
ARG TARGETARCH

COPY --chmod=0555 dist/stackcontrol/linux_${TARGETARCH}/stackcontrol /stackcontrol

LABEL org.opencontainers.image.title="motif-stackcontrol" \
      org.opencontainers.image.description="motif integration stack control sidecar (test infrastructure, never shipped)" \
      org.opencontainers.image.licenses="Apache-2.0"

USER 0:0
EXPOSE 8080
ENTRYPOINT ["/stackcontrol"]
