# Audio image `motif-audio` (FEAT-040.4, ADR 0073 points 1 and 9, ADR 0069): one
# pinned image that Compose runs as two services in every stack,
#   audio    snapserver 0.31.0 (command: snapserver -c /etc/snapserver.conf)
#   decoder  motif-decoder with FFmpeg and ffprobe (command: motif-decoder ...)
# They share the volume mounted at /run/motif-audio with the server (FIFOs and
# the decoder socket). The decoder parses untrusted media and runs with no
# network, no capabilities and no library mounts (FR-AUDIO-015).
#
# Build context: server/. Run `go tool task image:audio`. As in
# receiver.Dockerfile the Go program is built in the image, because the runtime
# stage needs a Debian base for snapserver and FFmpeg.
#
# snapserver 0.31.0-1 and ffmpeg come from Debian 13 (trixie). snapserver is
# pinned exactly (ADR 0069), so a Debian update fails the build instead of
# changing it silently. ffmpeg is pinned to the FFmpeg 7.1 series only
# (7:7.1.*): Debian's security updates come in with each build, and the build
# does not break when the mirror drops the previous revision (BUG-073).

# The Go stage matches go.mod's toolchain line (deploy/pins_test.go checks it
# against toolchain/Dockerfile; keep this tag and digest equal to it).
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/motif-decoder/ ./cmd/motif-decoder/
COPY internal/decoder/ ./internal/decoder/
COPY internal/logging/ ./internal/logging/
COPY internal/version/ ./internal/version/
# RACE=1 builds the decoder with the race detector, statically linked (`task images:race`,
# FEAT-139); empty is the shipped, cgo-free build.
ARG RACE=
RUN CGO_ENABLED=${RACE:-0} go build ${RACE:+-race -tags=netgo,osusergo} -trimpath \
    -ldflags="-s -w -X github.com/KoenigLukas/motif/server/internal/version.Version=${VERSION}${RACE:+ -linkmode=external -extldflags=-static}" \
    -o /out/motif-decoder ./cmd/motif-decoder

# The digest is the one of receiver.Dockerfile (deploy/pins_test.go checks it).
FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

RUN apt-get update \
    && apt-get install -y --no-install-recommends snapserver=0.31.0-1 'ffmpeg=7:7.1.*' \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 65532 nonroot \
    && useradd --uid 65532 --gid 65532 --no-create-home --shell /usr/sbin/nologin nonroot \
    && mkdir -p /run/motif-audio /var/lib/snapserver \
    && chown 65532:65532 /run/motif-audio /var/lib/snapserver

COPY --from=build --chmod=0555 /out/motif-decoder /usr/local/bin/motif-decoder
COPY deploy/audio/snapserver.conf /etc/snapserver.conf
# The license texts of everything linked into motif-decoder (NFR-SEC-006). Only build:release
# writes them, so other builds find nothing here; .keep is there for the COPY to match.
COPY deploy/speaker-logs/.keep dis[t]/license[s]/* /licenses/

ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="motif-audio" \
      org.opencontainers.image.description="motif audio pipeline: snapserver 0.31.0 and the confined decoder (motif-decoder with FFmpeg)" \
      org.opencontainers.image.source="https://github.com/KoenigLukas/motif" \
      org.opencontainers.image.licenses="GPL-3.0-or-later AND Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

# The shared socket and FIFO folder. A new named volume mounted here takes this
# folder's owner (65532), so both services can write to it. The snapserver state
# directory is a tmpfs in Compose.
VOLUME /run/motif-audio
USER 65532:65532
EXPOSE 1704 1780
# Compose names the command of each service; the default is the audio service.
CMD ["snapserver", "-c", "/etc/snapserver.conf"]
