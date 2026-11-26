# Build from the folder above yomi-server, yomi-connect and yomi-tv (go.mod
# uses replace => ../yomi-connect; the web version builds on yomi-tv's
# shared core):
#
#   cd .. && docker build -f yomi-server/Dockerfile -t yomi-server \
#     --build-arg VERSION=0.1.0 --build-arg YOMI_TMDB_KEY=... .
#
# What does not need to be included is listed in yomi-server/Dockerfile.dockerignore.

# The admin web UI (web/admin). Vite writes the build to
# ../../internal/adminui/dist, which is copied over the placeholder in the
# Go stage and embedded. codes.go is read by the UI build (the error-code
# list for the translation check).
# The UI and Go stages run on the build machine's own platform and
# cross-compile, so an amd64 image builds quickly on an arm64 Mac (and the
# other way round) instead of running npm and the Go compiler under emulation.
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS ui
WORKDIR /src/yomi-server/web/admin
COPY yomi-server/web/admin/package.json yomi-server/web/admin/package-lock.json ./
RUN npm ci
COPY yomi-server/internal/apierr/codes.go /src/yomi-server/internal/apierr/codes.go
COPY yomi-server/web/shared/ /src/yomi-server/web/shared/
COPY yomi-server/web/admin/ ./
RUN npm run build

# The web version (web/app, served on the TV port). Its build imports the
# shared core from yomi-tv/src/core; Vite writes to
# ../../internal/webapp/dist, which is copied over the placeholder below.
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS webapp
WORKDIR /src/yomi-server/web/app
COPY yomi-server/web/app/package.json yomi-server/web/app/package-lock.json ./
RUN npm ci
COPY yomi-server/internal/apierr/codes.go /src/yomi-server/internal/apierr/codes.go
COPY yomi-tv/src/core/ /src/yomi-tv/src/core/
COPY yomi-server/web/shared/ /src/yomi-server/web/shared/
COPY yomi-server/web/app/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG YOMI_TMDB_KEY=
WORKDIR /src
COPY yomi-connect/ ./yomi-connect/
COPY yomi-server/go.mod yomi-server/go.sum ./yomi-server/
WORKDIR /src/yomi-server
RUN go mod download
COPY yomi-server/ ./
COPY --from=ui /src/yomi-server/internal/adminui/dist/ ./internal/adminui/dist/
COPY --from=webapp /src/yomi-server/internal/webapp/dist/ ./internal/webapp/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.builtinTMDBKey=${YOMI_TMDB_KEY}" \
      -o /out/yomi-server ./cmd/yomi-server

FROM debian:bookworm-slim
# ffmpeg: jellyfin-ffmpeg 7 from the official Jellyfin repository (amd64
# and arm64). Debian bookworm has ffmpeg 5.1; Yomi needs >= 6.1
# (-readrate_initial_burst, tonemap in vpp_qsv, FLAC/DTS in fMP4).
# jellyfin-ffmpeg7 has zscale, VAAPI, QSV (oneVPL), NVENC and its own
# Intel media driver. mesa-va-drivers (AMD) and, on amd64,
# intel-media-va-driver-non-free stay because it is not certain that
# jellyfin-ffmpeg7's dependencies cover them (to be checked on the Unraid
# server, see README). The key is stored as .asc, so gnupg is not needed.
# setpriv (util-linux) is already in the base image.
RUN set -eu; \
    arch="$(dpkg --print-architecture)"; \
    extra=""; \
    if [ "$arch" = amd64 ]; then \
      sed -i 's/^Components: main$/Components: main non-free non-free-firmware/' /etc/apt/sources.list.d/debian.sources; \
      extra="intel-media-va-driver-non-free"; \
    fi; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl; \
    install -d -m 0755 /etc/apt/keyrings; \
    curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key -o /etc/apt/keyrings/jellyfin.asc; \
    printf 'Types: deb\nURIs: https://repo.jellyfin.org/debian\nSuites: bookworm\nComponents: main\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jellyfin.asc\n' "$arch" \
      > /etc/apt/sources.list.d/jellyfin.sources; \
    apt-get update; \
    apt-get install -y --no-install-recommends jellyfin-ffmpeg7 mesa-va-drivers $extra; \
    apt-get purge -y --auto-remove curl; \
    rm -rf /var/lib/apt/lists/*; \
    ln -s /usr/lib/jellyfin-ffmpeg/ffmpeg /usr/local/bin/ffmpeg; \
    ln -s /usr/lib/jellyfin-ffmpeg/ffprobe /usr/local/bin/ffprobe; \
    /usr/lib/jellyfin-ffmpeg/ffmpeg -hide_banner -version | head -n 1; \
    mkdir -p /config /transcode /media; \
    chown 99:100 /config /transcode
COPY --from=build /out/yomi-server /usr/local/bin/yomi-server
COPY --chmod=0755 yomi-server/docker/entrypoint.sh /usr/local/bin/entrypoint.sh

# The container starts as root; entrypoint.sh fixes the owner of /config
# and /transcode and starts the server as PUID:PGID (default 99:100,
# nobody:users on Unraid) with the groups of /dev/dri.
ENV YOMI_CONFIG_DIR=/config \
    YOMI_MEDIA_DIR=/media \
    YOMI_TRANSCODE_DIR=/transcode \
    YOMI_FFMPEG=/usr/lib/jellyfin-ffmpeg/ffmpeg \
    YOMI_FFPROBE=/usr/lib/jellyfin-ffmpeg/ffprobe \
    PUID=99 \
    PGID=100
VOLUME ["/config", "/transcode"]
EXPOSE 8098 8097
HEALTHCHECK --interval=1m --timeout=10s --start-period=2m \
  CMD ["/usr/local/bin/yomi-server", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
