# Software receiver image (deploy/receiver, FEAT-040.7, ADR 0073 point 8): runs
# several snapclient 0.31.0 instances on demand, each writing what it receives
# to a capture file, controlled over a small HTTP test interface. Test
# infrastructure only: never shipped, never part of the server image (ADR 0027).
#
# Build context: server/. Unlike the other images the Go program is built in
# the image, because the runtime stage needs a Debian base for snapclient.
#
# snapclient comes from Debian 13 (trixie), which ships 0.31.0-1; the apt
# install pins that exact version, so a Debian update to another version
# fails the build instead of changing it silently. Its program is then replaced
# by the same version built from source with one upstream fix for the file
# player, which only this image uses (ADR 0151). Speakers and the audio image
# keep Debian's build.

# The Go stage matches go.mod's toolchain line (deploy/pins_test.go checks the
# toolchain image; keep this tag and digest equal to toolchain/Dockerfile's).
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY internal/contract/common/ ./internal/contract/common/
COPY internal/contract/nodeapi/ ./internal/contract/nodeapi/
COPY deploy/receiver/ ./deploy/receiver/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/receiver ./deploy/receiver

# snapclient 0.31.0 plus receiver/snapclient-file-player.patch. FLAC is the only
# codec our snapserver sends (deploy/audio/snapserver.conf).
FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS snapclient
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        cmake g++ libasound2-dev libboost-dev libflac-dev libsoxr-dev libssl-dev make patch pkg-config \
    && rm -rf /var/lib/apt/lists/*
ADD --checksum=sha256:d38d576f85bfa936412413b6860875ba3b462a8e67405f3984a0485778f2fdac \
    https://github.com/badaix/snapcast/archive/refs/tags/v0.31.0.tar.gz /src/snapcast.tar.gz
COPY deploy/receiver/snapclient-file-player.patch /src/
WORKDIR /src/snapcast
RUN tar -xzf ../snapcast.tar.gz --strip-components=1 \
    && patch -p1 --fuzz=0 < ../snapclient-file-player.patch \
    && cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_SERVER=OFF -DBUILD_TESTS=OFF \
        -DBUILD_WITH_AVAHI=OFF -DBUILD_WITH_EXPAT=OFF -DBUILD_WITH_JACK=OFF -DBUILD_WITH_OPUS=OFF \
        -DBUILD_WITH_PULSE=OFF -DBUILD_WITH_TREMOR=OFF -DBUILD_WITH_VORBIS=OFF \
    && cmake --build build --parallel \
    && install -D -m 0755 -s bin/snapclient /out/snapclient

FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

RUN apt-get update \
    && apt-get install -y --no-install-recommends snapclient=0.31.0-1 \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 65532 nonroot \
    && useradd --uid 65532 --gid 65532 --no-create-home --shell /usr/sbin/nologin nonroot \
    && mkdir /captures \
    && chown 65532:65532 /captures

COPY --from=build --chmod=0555 /out/receiver /usr/local/bin/receiver
COPY --from=snapclient /out/snapclient /usr/bin/snapclient
# A library the Debian package does not bring fails here, not in a test.
RUN snapclient --version | grep -F 0.31.0

ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="motif-receiver" \
      org.opencontainers.image.description="motif software receiver, snapclient 0.31.0 with the file player fix (test infrastructure, never shipped)" \
      org.opencontainers.image.source="https://github.com/KoenigLukas/motif" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

# Captures are written here; mount a volume or tmpfs (owned by 65532) on it.
VOLUME /captures
USER 65532:65532
EXPOSE 9091
ENTRYPOINT ["/usr/local/bin/receiver"]
CMD ["-listen", ":9091", "-captures", "/captures"]
