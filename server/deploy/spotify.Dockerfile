# Spotify image `motif-spotify` (FEAT-066, ADR 0082, ADR 0168): the program
# motif-spotify, PipeWire and WirePlumber without a sound card, and the libraries
# Spotify Soloist needs. The program runs one PipeWire, one WirePlumber and one
# Soloist for each receiver the server asks for (internal/spotifyd).
#
# SOLOIST IS NOT IN THIS IMAGE. Spotify forbids redistributing it, and each
# build expires 90 days after its build date. motif-spotify downloads it from
# Spotify into /var/lib/motif-spotify/soloist after the administrator gave a key
# and accepted the terms (ADR 0168 point 7), and renews it there, so it must
# never be copied in here. That volume must allow programs to run (no noexec).
#
# Build context: server/. Run `go tool task image:spotify`. As in audio.Dockerfile
# the Go program is built in the image.

# The Go stage matches go.mod's toolchain line (deploy/pins_test.go checks it
# against toolchain/Dockerfile; keep this tag and digest equal to it).
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/motif-spotify/ ./cmd/motif-spotify/
COPY internal/ ./internal/
# RACE=1 builds the program with the race detector, as in audio.Dockerfile
# (`task images:race`, FEAT-139). Never shipped.
ARG RACE=
RUN CGO_ENABLED=${RACE:-0} go build ${RACE:+-race -tags=netgo,osusergo} -trimpath \
    -ldflags="-s -w -X github.com/KoenigLukas/motif/server/internal/version.Version=${VERSION}${RACE:+ -linkmode=external -extldflags=-static}" \
    -o /out/motif-spotify ./cmd/motif-spotify

# The digest is the one of audio.Dockerfile (deploy/pins_test.go checks it).
FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

# Pinned to the upstream series, not to a Debian revision, so that security
# updates come in with each build (BUG-073). Soloist itself needs libatomic1 and
# ca-certificates and loads libpipewire-0.3.so.0 at run time. D-Bus comes in
# only as a dependency of Debian's wireplumber and pipewire; nothing starts it.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        'pipewire-bin=1.4.*' 'wireplumber=0.5.*' libatomic1 ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 65532 nonroot \
    && useradd --uid 65532 --gid 65532 --no-create-home --shell /usr/sbin/nologin nonroot \
    && install -d -o 65532 -g 65532 -m 0700 /run/motif-spotify /var/lib/motif-spotify

COPY --from=build --chmod=0555 /out/motif-spotify /usr/local/bin/motif-spotify

COPY deploy/spotify/pipewire.conf.in /usr/share/motif-spotify/pipewire.conf.in
COPY deploy/spotify/wireplumber.conf.d/ /etc/wireplumber/wireplumber.conf.d/
# The license texts of everything linked into motif-spotify (NFR-SEC-006). Only build:release
# writes them, so other builds find nothing here; .keep is there for the COPY to match.
COPY deploy/speaker-logs/.keep dis[t]/license[s]/* /licenses/

# The licenses label covers motif's files (Apache-2.0) and the packages named
# above: PipeWire (MIT, parts LGPL), WirePlumber (MIT), ca-certificates (MPL-2.0,
# scripts GPL-2.0-or-later) and libatomic1 (GPL-3.0-or-later with the runtime
# exception). Debian's base and the packages they pull in keep theirs in
# /usr/share/doc/*/copyright.
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="motif-spotify" \
      org.opencontainers.image.description="motif Spotify Connect receiver (experimental): PipeWire and WirePlumber without a sound card. Spotify Soloist is not included, because Spotify forbids its redistribution; each installation downloads it from Spotify" \
      org.opencontainers.image.source="https://github.com/KoenigLukas/motif" \
      org.opencontainers.image.licenses="Apache-2.0 AND MIT AND LGPL-2.0-or-later AND LGPL-2.1-or-later AND MPL-2.0 AND GPL-2.0-or-later AND GPL-3.0-or-later WITH GCC-exception-3.1" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

USER 65532:65532
# /run/motif-spotify is shared with the server: the socket and the sound of the
# receivers. /var/lib/motif-spotify holds the key, the sign-ins and Soloist.
HEALTHCHECK --interval=5s --timeout=4s --retries=12 --start-period=5s \
    CMD ["test", "-S", "/run/motif-spotify/service.sock"]
# Without -soloist it downloads Soloist itself.
CMD ["motif-spotify"]
