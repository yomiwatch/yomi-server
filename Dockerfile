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
# ffmpeg uit Debian bookworm heeft zscale (libzimg), VAAPI, QSV (libmfx) en
# NVENC. intel-media-va-driver-non-free staat in de component non-free.
RUN sed -i 's/^Components: main$/Components: main non-free non-free-firmware/' /etc/apt/sources.list.d/debian.sources \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      ffmpeg intel-media-va-driver-non-free mesa-va-drivers ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /config /transcode /media \
 && chown 99:100 /config /transcode
COPY --from=build /out/yomi-server /usr/local/bin/yomi-server

ENV YOMI_CONFIG_DIR=/config \
    YOMI_MEDIA_DIR=/media \
    YOMI_TRANSCODE_DIR=/transcode
# Unraid: nobody:users
USER 99:100
VOLUME ["/config", "/transcode"]
EXPOSE 8443 8096
HEALTHCHECK --interval=1m --timeout=10s --start-period=2m \
  CMD ["/usr/local/bin/yomi-server", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/yomi-server"]
