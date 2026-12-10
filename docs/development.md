# Developing yomi-server

See also: [releasing.md](releasing.md) · [api.md](api.md) · [design.md](design.md)

## Quick start (Docker)

```sh
YOMI_ADVERTISE_IP=$(ipconfig getifaddr en0) docker compose up --build
```

Then open `http://localhost:8098/admin/`.

| What | How |
|------|-----|
| Media | `~/Movies`, read-only. Set `YOMI_MEDIA_DIR` for another folder |
| `YOMI_ADVERTISE_IP` | the Mac's address on the home network. Docker Desktop has no host network, so without it a TV cannot pair |
| Start over | `docker compose down -v` deletes the volumes `yomi-config` and `yomi-transcode` |
| GPU | none in Docker Desktop, so everything is transcoded on the CPU |

## Without Docker

Requires Go, Node 24, and ffmpeg/ffprobe ≥ 6.1 in your `PATH` (or set `YOMI_FFMPEG`/`YOMI_FFPROBE`).

```sh
cd web/admin && npm ci && npm run build && cd ../..   # optional: the admin UI
go build ./cmd/yomi-server
```

- Without the UI build, the server shows a placeholder page and the API works as usual.
- **Don't commit the built `internal/adminui/dist/index.html` or `internal/webapp/dist/index.html`.**
  Restore them with `git checkout`.
- The environment variables are described in [Configuration](https://yomi.watch/docs/configuration).

## Docker image

```sh
YOMI_TMDB_KEY=<key> docker build -t yomi-server --build-arg VERSION=0.1.0 \
  --secret id=YOMI_TMDB_KEY,env=YOMI_TMDB_KEY .
```

- **Built-in keys** (`YOMI_TMDB_KEY`, `YOMI_OPENSUBTITLES_KEY`) go in as `--secret`, never as
  `--build-arg`: build args end up in the image's provenance attestation.

- The image also builds both web UIs.
- `YOMI_TMDB_KEY` is optional: it is the built-in fallback key.
- `Dockerfile.dockerignore` lists what stays out of the build context.
- The shared code comes from the SDKs
  [yomi-connect-sdk-go](https://github.com/yomiwatch/yomi-connect-sdk-go) (`go.mod`) and
  [yomi-sdk-typescript](https://github.com/yomiwatch/yomi-sdk-typescript) (`@yomiwatch/sdk`).

## Web UIs

Both are Solid + TypeScript + Vite on Node 24. Start a server on port 8098 first.

| | Admin screen | Web version |
|-|--------------|-------------|
| Folder | `web/admin` | `web/app` |
| Dev server | `npm ci && npm run dev` → `http://localhost:5173/admin/` | `npm ci && npm run dev` |
| Proxies | `/admin/api` → `127.0.0.1:8098` | `/api` → `YOMI_DEV_API` (default `http://localhost:8098`) |
| Builds into | `internal/adminui/dist` | `internal/webapp/dist` |

Checks, in either folder:

```sh
npm run typecheck
npm test                          # Vitest
npx playwright install chromium   # once
npm run e2e                       # Playwright against the real server
npm run e2e -- smoke              # only the smoke test
```

- `npm run e2e` builds the real server and starts it on an empty database with a small test video.
  `YOMI_CUSTOM_URL=https://example.org` keeps it away from Yomi Connect and Let's Encrypt.
- The specs need `go`, `ffmpeg` and `ffprobe`; without them they are skipped.
- `web/app/e2e/connect.spec.ts` also needs a `yomi-connect` checkout next to this repository (or
  `YOMI_CONNECT_DIR`).

## Checks on the Unraid server

These can't be tested on a Mac (no GPU):

- [ ] `ffmpeg -version` in the container shows jellyfin-ffmpeg 7.
- [ ] The hardware test (`"msg":"hardware"` in the log) finds VAAPI or QSV with `h264: true`, and
      `hevc`/`tonemap` match the GPU. This covers AMD (radeonsi) and Intel (iHD, or i965 on
      older chips).
- [ ] 4K HEVC Main10 HDR10 → H.264 and → HEVC run at realtime or faster (`speed=` ≥ 1x).
- [ ] Hardware tone mapping (`tonemap_vaapi`, `vpp_qsv`) gives the right colours at realtime.
- [ ] Burning PGS subtitles into 4K runs at realtime.
- [ ] Remuxing FLAC and DTS into fMP4 plays on the TV.
- [ ] A long remux fills the transcode folder no faster than ~2× realtime.
- [ ] After `yomi-server reset-password <name>` from the container console (as root), the server
      can still write its database: there are no root-owned `yomi.db-wal`/`-shm` files in
      `/mnt/user/appdata/yomi-server`.
