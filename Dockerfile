# syntax=docker/dockerfile:1
# Build from this folder; the shared code comes from the SDKs (go.mod:
# github.com/yomiwatch/yomi-connect-sdk-go; web/app and web/admin:
# @yomiwatch/sdk from yomiwatch/yomi-sdk-typescript):
#
#   docker build -t yomi-server --build-arg VERSION=0.1.0 \
#     --secret id=YOMI_TMDB_KEY,env=YOMI_TMDB_KEY --secret id=YOMI_OPENSUBTITLES_KEY,env=YOMI_OPENSUBTITLES_KEY .
#
# The built-in keys are BuildKit secrets, not build args: build args end up
# in the image's provenance attestation, readable by anyone who can pull it.
# A missing secret builds without that key.
#
# What does not need to be included is listed in Dockerfile.dockerignore.

# The admin web UI (web/admin). Vite writes the build to
# ../../internal/adminui/dist, which is copied over the placeholder in the
# Go stage and embedded. codes.go is read by the UI build (the error-code
# list for the translation check).
# The UI and Go stages run on the build machine's own platform and
# cross-compile, so an amd64 image builds quickly on an arm64 Mac (and the
# other way round) instead of running npm and the Go compiler under emulation.
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS ui
WORKDIR /src/yomi-server/web/admin
COPY web/admin/package.json web/admin/package-lock.json ./
RUN npm ci
COPY internal/apierr/codes.go /src/yomi-server/internal/apierr/codes.go
COPY web/admin/ ./
RUN npm run build

# The web version (web/app, served on the TV port). Its build imports the
# SDK (@yomiwatch/sdk); Vite writes to ../../internal/webapp/dist, which is
# copied over the placeholder below.
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS webapp
WORKDIR /src/yomi-server/web/app
COPY web/app/package.json web/app/package-lock.json ./
RUN npm ci
COPY internal/apierr/codes.go /src/yomi-server/internal/apierr/codes.go
COPY web/app/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src/yomi-server
COPY go.mod go.sum ./
RUN go mod download
COPY ./ ./
COPY --from=ui /src/yomi-server/internal/adminui/dist/ ./internal/adminui/dist/
COPY --from=webapp /src/yomi-server/internal/webapp/dist/ ./internal/webapp/dist/
RUN --mount=type=secret,id=YOMI_TMDB_KEY,env=YOMI_TMDB_KEY \
    --mount=type=secret,id=YOMI_OPENSUBTITLES_KEY,env=YOMI_OPENSUBTITLES_KEY \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.builtinTMDBKey=${YOMI_TMDB_KEY} -X main.builtinOpenSubtitlesKey=${YOMI_OPENSUBTITLES_KEY}" \
      -o /out/yomi-server ./cmd/yomi-server

FROM debian:bookworm-slim
# ffmpeg: jellyfin-ffmpeg 7 from the official Jellyfin repository (amd64
# and arm64). Debian bookworm has ffmpeg 5.1; Yomi needs >= 6.1
# (-readrate_initial_burst, tonemap in vpp_qsv, FLAC/DTS in fMP4).
# jellyfin-ffmpeg7 has zscale, VAAPI, QSV (oneVPL), NVENC and brings its own
# libva with the VA drivers in /usr/lib/jellyfin-ffmpeg/lib/dri: iHD and
# i965 (Intel) and radeonsi (AMD). Debian's mesa-va-drivers and
# intel-media-va-driver-non-free are therefore not installed: they were
# duplicates and pulled in LLVM, z3 and ICU (about 220 MB).
# The key is stored as .asc, so gnupg is not needed. setpriv (util-linux)
# is already in the base image.
RUN set -eu; \
    arch="$(dpkg --print-architecture)"; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl; \
    install -d -m 0755 /etc/apt/keyrings; \
    curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key -o /etc/apt/keyrings/jellyfin.asc; \
    printf 'Types: deb\nURIs: https://repo.jellyfin.org/debian\nSuites: bookworm\nComponents: main\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jellyfin.asc\n' "$arch" \
      > /etc/apt/sources.list.d/jellyfin.sources; \
    apt-get update; \
    apt-get install -y --no-install-recommends jellyfin-ffmpeg7; \
    apt-get purge -y --auto-remove curl; \
    rm -rf /var/lib/apt/lists/* /var/cache/apt/* /var/log/apt/* /var/log/dpkg.log \
      /usr/share/doc/* /usr/share/man/* /usr/share/info/*; \
    ln -s /usr/lib/jellyfin-ffmpeg/ffmpeg /usr/local/bin/ffmpeg; \
    ln -s /usr/lib/jellyfin-ffmpeg/ffprobe /usr/local/bin/ffprobe; \
    /usr/lib/jellyfin-ffmpeg/ffmpeg -hide_banner -version | head -n 1; \
    mkdir -p /config /transcode /media; \
    chown 99:100 /config /transcode
COPY --from=build /out/yomi-server /usr/local/bin/yomi-server
COPY --chmod=0755 docker/entrypoint.sh /usr/local/bin/entrypoint.sh

# The container starts as root; entrypoint.sh fixes the owner of /config
# and /transcode and starts the server as PUID:PGID (default 99:100,
# nobody:users on Unraid) with the groups of /dev/dri.
ENV YOMI_CONFIG_DIR=/config \
    YOMI_MEDIA_DIR=/media \
    YOMI_TRANSCODE_DIR=/transcode \
    YOMI_INSTALL=docker \
    YOMI_FFMPEG=/usr/lib/jellyfin-ffmpeg/ffmpeg \
    YOMI_FFPROBE=/usr/lib/jellyfin-ffmpeg/ffprobe \
    PUID=99 \
    PGID=100
VOLUME ["/config", "/transcode"]
EXPOSE 8098
HEALTHCHECK --interval=1m --timeout=10s --start-period=2m \
  CMD ["/usr/local/bin/yomi-server", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
