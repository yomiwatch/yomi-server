# Bouwen vanuit de map boven yomi-server en yomi-connect (go.mod gebruikt
# replace => ../yomi-connect):
#
#   cd .. && docker build -f yomi-server/Dockerfile -t yomi-server \
#     --build-arg VERSION=0.1.0 --build-arg YOMI_TMDB_KEY=... .
#
# Wat niet mee hoeft, staat in yomi-server/Dockerfile.dockerignore.

FROM golang:1.27-bookworm AS build
ARG VERSION=dev
ARG YOMI_TMDB_KEY=
WORKDIR /src
COPY yomi-connect/ ./yomi-connect/
COPY yomi-server/go.mod yomi-server/go.sum ./yomi-server/
WORKDIR /src/yomi-server
RUN go mod download
COPY yomi-server/ ./
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.builtinTMDBKey=${YOMI_TMDB_KEY}" \
      -o /out/yomi-server ./cmd/yomi-server

FROM debian:bookworm-slim
# ffmpeg: jellyfin-ffmpeg 7 uit de officiële Jellyfin-repository (amd64 en
# arm64). Debian bookworm heeft ffmpeg 5.1; Yomi heeft ≥ 6.1 nodig
# (-readrate_initial_burst, tonemap in vpp_qsv, FLAC/DTS in fMP4).
# jellyfin-ffmpeg7 heeft zscale, VAAPI, QSV (oneVPL), NVENC en een eigen
# Intel-mediadriver. mesa-va-drivers (AMD) en, op amd64,
# intel-media-va-driver-non-free blijven erbij omdat niet zeker is dat de
# afhankelijkheden van jellyfin-ffmpeg7 die dekken (op de Unraid-server te
# controleren, zie README). De sleutel wordt als .asc bewaard, zodat gnupg
# niet nodig is. setpriv (util-linux) zit al in het basisimage.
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

# De container start als root; entrypoint.sh regelt de eigenaar van /config
# en /transcode en start de server als PUID:PGID (standaard 99:100,
# nobody:users op Unraid) met de groepen van /dev/dri.
ENV YOMI_CONFIG_DIR=/config \
    YOMI_MEDIA_DIR=/media \
    YOMI_TRANSCODE_DIR=/transcode \
    YOMI_FFMPEG=/usr/lib/jellyfin-ffmpeg/ffmpeg \
    YOMI_FFPROBE=/usr/lib/jellyfin-ffmpeg/ffprobe \
    PUID=99 \
    PGID=100
VOLUME ["/config", "/transcode"]
EXPOSE 8443 8096
HEALTHCHECK --interval=1m --timeout=10s --start-period=2m \
  CMD ["/usr/local/bin/yomi-server", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
