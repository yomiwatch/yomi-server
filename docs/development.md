# Developing yomi-server

Building, running and testing the server and its web UIs. Releasing is in [releasing.md](releasing.md), the API in [api.md](api.md), the design decisions in [design.md](design.md).

## Building it yourself

The code shared with Yomi Connect and the TV app comes from two SDKs:
[yomi-connect-sdk-go](https://github.com/yomiwatch/yomi-connect-sdk-go) (in `go.mod`) and
[yomi-sdk-typescript](https://github.com/yomiwatch/yomi-sdk-typescript) (`@yomiwatch/sdk` in
`web/app` and `web/admin`). So this repository builds on its own:

```sh
docker build -t yomi-server \
  --build-arg VERSION=0.1.0 --build-arg YOMI_TMDB_KEY=<built-in key> .
```

`YOMI_TMDB_KEY` is optional: it is the built-in fallback key (see [TMDB](https://yomi.watch/docs/configuration#tmdb)).
`Dockerfile.dockerignore` lists the files that stay out of the build context (BuildKit
reads that file next to the Dockerfile).

The Docker build also builds the admin web UI (a Node stage); nothing else is needed.

## Running it on a development machine

`compose.yaml` builds the image from the local checkouts for the machine's own platform
(arm64 on a Mac with Apple silicon) and starts it on port 8098:

```sh
YOMI_ADVERTISE_IP=$(ipconfig getifaddr en0) docker compose up --build
```

Open `http://localhost:8098/admin/`. Media comes from `~/Movies` (read-only); set
`YOMI_MEDIA_DIR` for another folder. `YOMI_ADVERTISE_IP` is the Mac's address on the home
network: Docker Desktop has no host network, so without it the server only sees its 172.x
bridge address and a TV cannot pair. Config and transcode files live in the Docker volumes
`yomi-config` and `yomi-transcode`; `docker compose down -v` starts over with an empty
server. Docker Desktop passes no GPU through, so everything is transcoded on the CPU.

Without Docker: build the admin web UI first (Node 24), then the server:

```sh
cd web/admin && npm ci && npm run build && cd ../..   # writes internal/adminui/dist
go build ./cmd/yomi-server
```

`go build` also works without Node: the server then embeds a placeholder page that says the UI
has not been built, and the admin API works as usual. The build overwrites the committed
placeholder `internal/adminui/dist/index.html`; do not commit that change (`git checkout
internal/adminui/dist/index.html` restores it). Run the server with the environment variables
from [Configuration](https://yomi.watch/docs/configuration). ffmpeg and ffprobe (version ≥ 6.1) must then be in the `PATH` or be pointed to with
`YOMI_FFMPEG` and `YOMI_FFPROBE`.

## Developing the admin web UI

The admin web UI lives in `web/admin` (Solid + TypeScript + Vite, Node 24). Start a server on
port 8098 (for example `go run ./cmd/yomi-server` with the environment variables from [Configuration](https://yomi.watch/docs/configuration)), then:

```sh
cd web/admin && npm ci && npm run dev
```

Vite serves the UI at `http://localhost:5173/admin/` with hot reload and proxies `/admin/api`
to the server on `127.0.0.1:8098`. Checks:

```sh
npm run typecheck   # TypeScript
npm test            # unit tests (Vitest, jsdom)
npx playwright install chromium   # once: the browser for the end-to-end tests
npm run e2e         # builds the UI and the web version, then runs the Playwright specs in web/admin/e2e
```

`npm run e2e` builds the real server with the UI and the web version embedded and starts it
with an empty database in temporary folders, a tiny test video made by ffmpeg and
`YOMI_CUSTOM_URL=https://example.org` (so nothing is sent to Yomi Connect or Let's Encrypt).
`smoke.spec.ts` walks through first start, sign-in, profiles, pairing and a second admin;
`a11y.spec.ts` runs axe on the main screens. Both are skipped when `go`, `ffmpeg` or `ffprobe`
is missing. `npm run e2e -- smoke` runs only the smoke test.

## Developing the web version

The web version lives in `web/app` (Solid + TypeScript + Vite, Node 24) and shares its core
(API client, translations, playback) with the TV app through the SDK `@yomiwatch/sdk`
([yomi-sdk-typescript](https://github.com/yomiwatch/yomi-sdk-typescript)). Start a server on
port 8098, then:

```sh
cd web/app && npm ci && npm run dev
```

Vite serves the app with hot reload and proxies `/api` to `YOMI_DEV_API` (default
`http://localhost:8098`). `npm run build` writes to `internal/webapp/dist` (do not commit that
change: `git checkout internal/webapp/dist/index.html` restores the placeholder); `npm test` and
`npm run typecheck` check the code.

`npm run e2e` runs the Playwright specs in `web/app/e2e` against the real server, started the
same way as for the admin UI. `smoke.spec.ts` covers invitations, profiles, playback and
pairing a TV, and fails on any console error or CSP violation; `a11y.spec.ts` runs axe;
`qr.spec.ts` decodes the TV's QR code; `connect.spec.ts` runs against the sibling `yomi-connect`
checkout (or `YOMI_CONNECT_DIR`) and is skipped without it.

For now the web version lives at the server's own address (the one port, under `/web/`; the root `/` redirects there), so it only works
inside the home network: phones and laptops on the same network open it there (the address is
in the admin screen's Settings). To reach it from outside the home, see
[Reachable over the internet](https://yomi.watch/docs/remote-access).

## Checks on the Unraid server

These points cannot be tested on the development machine (no Docker, no GPU) and have to
be checked on the real server:

- [ ] Run `yomi-server reset-password <name>` once from the container console (which runs
      as root) and confirm that the server can still write its database afterwards: no
      root-owned `yomi.db-wal` or `yomi.db-shm` in `/mnt/user/appdata/yomi-server`
      (`ls -l`), and a change in the admin API (for example renaming a profile) still works.

- [ ] The image builds; `ffmpeg -version` in the container shows jellyfin-ffmpeg 7.
- [ ] The hardware test (`"msg":"hardware"` in the log) finds VAAPI or QSV with
      `h264: true`, and `hevc`/`tonemap` match the GPU.
- [ ] AMD: VAAPI works with jellyfin-ffmpeg's bundled radeonsi driver. Intel: QSV and
      VAAPI work with the bundled iHD driver (i965 for older chips).
- [ ] 4K HEVC Main10 HDR10 → H.264 and → HEVC on the hardware reaches at least realtime
      (`speed=` ≥ 1x). Note: decoding happens in software for now; only encoding and tone
      mapping run on the GPU.
- [ ] Tone mapping on the hardware (VAAPI `tonemap_vaapi`, QSV `vpp_qsv`) gives correct
      colours and reaches realtime.
- [ ] Burning in PGS subtitles on 4K reaches realtime.
- [ ] Remuxing with FLAC and DTS audio in fMP4 works and plays on the TV.
- [ ] A long remux in the transcode folder grows no faster than ~2× realtime.
