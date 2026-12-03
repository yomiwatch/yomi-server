# yomi-server

Yomi's media server (Go).
The TV app ([yomi-tv](https://github.com/yomiwatch/yomi-tv)) plays movies and series from it;
the pairing service ([yomi-connect](https://github.com/yomiwatch/yomi-connect)) gives the server
its own https address with a certificate and pairs TV and server with a code.

- Design decisions and why: [docs/design.md](docs/design.md)

**Installing and using Yomi:** the documentation is on the website, [yomi.watch/docs](https://yomi.watch/docs)
(its source is [yomiwatch/docs](https://github.com/yomiwatch/docs)):

- Install on [Unraid](https://yomi.watch/docs/unraid) (the main platform), with [Docker Compose](https://yomi.watch/docs/docker), on
  [Synology](https://yomi.watch/docs/synology), as a [Linux binary](https://yomi.watch/docs/linux), on a [VPS or seedbox](https://yomi.watch/docs/vps) or a
  [Raspberry Pi](https://yomi.watch/docs/raspberry-pi); then the [first start](https://yomi.watch/docs/first-start) and
  [updating](https://yomi.watch/docs/updating).
- [Network and ports](https://yomi.watch/docs/network), [reachable over the internet](https://yomi.watch/docs/remote-access),
  [custom URL](https://yomi.watch/docs/custom-url), [behind a reverse proxy](https://yomi.watch/docs/reverse-proxy).
- [Configuration](https://yomi.watch/docs/configuration) (environment variables, TMDB, metadata language, age
  ratings, log), [hardware acceleration](https://yomi.watch/docs/hardware-acceleration),
  [households and age limits](https://yomi.watch/docs/households), [pairing](https://yomi.watch/docs/pairing),
  [forgot your password?](https://yomi.watch/docs/password-reset).

This README is for developing Yomi: building, releasing and the API.

## Development

### Building it yourself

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

### Running it on a development machine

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
below. ffmpeg and ffprobe (version ≥ 6.1) must then be in the `PATH` or be pointed to with
`YOMI_FFMPEG` and `YOMI_FFPROBE`.

### Releasing

**Step 0, once, before the first signed release.** `yomi-server update` only installs a release
whose `SHA256SUMS` is signed with a key built into the running binary. Make two ed25519 key pairs:
one for the release workflow and a backup kept offline (a password manager or a printout, never
in the repository):

```sh
go run ./tools/releasesign -genkey   # the CI key
go run ./tools/releasesign -genkey   # the backup key; store its private line offline
```

On GitHub: yomi-server → Settings → Environments → New environment `release-signing`, with the
secret `RELEASE_SIGNING_KEY` = the `private:` value of the CI key, required reviewers (yourself),
and deployment branches and tags limited to the tag rule `v*`. Then put both `public:` values in
`internal/selfupdate/keys.go` (`PublicKeys`) and release. Until then `PublicKeys` is empty and
`yomi-server update` refuses with "this build cannot verify updates". To change keys later: add
the new public key in one release, sign with it only in a later one (servers must have the new
key before they see a release signed with it), and remove the old key after that.

Publishing a GitHub release builds and pushes the image `ghcr.io/yomiwatch/yomi-server`
(`.github/workflows/release.yml`):

1. Create a release on GitHub with a tag `vMAJOR.MINOR.PATCH` or `vMAJOR.MINOR.PATCH-suffix`
   (for example `v0.1.0`, `v0.2.0-rc.1`). Any other tag format fails the run.
2. The workflow runs `go vet` and `go test ./...`, then builds the image for `linux/amd64` and
   `linux/arm64`, each natively on its own runner (GitHub's ARM runner for arm64, no
   emulation), and merges both into one image with the tag `:<version>` (tag without the `v`).
   `:latest` is only moved for releases that are not marked as prerelease. A provenance
   attestation is attached to the image.
3. When only arm64 fails, the tags still get the amd64 image (Unraid keeps working) and the run
   ends red with "arm64 image missing". Use *Re-run failed jobs*: arm64 is built again, from the
   same commit and SDK versions as the first attempt, and the tags then point at both
   architectures. Until then arm64 users (Raspberry Pi, ARM Synology) cannot pull the new
   version. `:latest` only moves when the release is still GitHub's latest release, so re-running
   an older release never moves it back. A cancelled run tags nothing.
4. Separately from the image, the workflow builds `yomi-server_<version>_linux_amd64.tar.gz` and
   `..._linux_arm64.tar.gz` (`deploy/package.sh`, see
   [Installing the Linux binary](https://yomi.watch/docs/linux)) and attaches them and
   `SHA256SUMS` to the release. That only works on a published release when GitHub's
   *immutable releases* setting is **off** for this repository (Settings, General): keep it off.
5. The `sign` job, in the protected environment `release-signing` (it waits for a required
   reviewer's approval), signs `SHA256SUMS` with `go run ./tools/releasesign -sign` and attaches
   `SHA256SUMS.sig`: the base64 of the raw ed25519 signature over the exact bytes of
   `SHA256SUMS`. Each tarball holds `SCHEMA_VERSION`, the database schema version the release
   migrates to, so `yomi-server update --version` can refuse an older release that cannot open the
   database.
6. The last job, `announce`, runs when the image tags and the signature are both done. It sends a
   `server-released` event with the tag to `yomiwatch/website`, whose workflow then updates
   `versions.json` (the update check). A failed or skipped `announce` does not affect the
   release; use *Re-run failed jobs* once the cause is fixed.

GitHub's "Generate release notes" lists merged pull requests only, and this repository commits to
`main` directly, so the release workflow drafts them from the commits instead: publish a release
with an empty description and its `notes` job fills it in with the output of
`scripts/release-notes.sh` (Markdown, grouped by the `Area:` prefix of the commit subjects, since
the previous release tag; prereleases do not count as one). Edit the description afterwards if you
like. A description you wrote yourself is left alone; to start from the draft, run
`scripts/release-notes.sh --tag v0.2.0 > notes.md` locally and publish with
`gh release create v0.2.0 --notes-file notes.md`. The first release without a `-suffix` has no
earlier release to start from: its `notes` job fails (nothing else does), so give that one a
description, for example from `scripts/release-notes.sh --from v0.1.0-rc.2 --tag v0.1.0`.

The build checks out `yomi-server` at the release commit; the SDKs come in at the versions in
`go.mod` and the web package-locks. To build against a new SDK version, update it here first
(`go get github.com/yomiwatch/yomi-connect-sdk-go@vX.Y.Z`; in `web/app` and `web/admin`
`npm install @yomiwatch/sdk@github:yomiwatch/yomi-sdk-typescript#vX.Y.Z`).

Settings in the repository (Settings, Secrets and variables, Actions):

- Secret `WEBSITE_DISPATCH_TOKEN` (required for `announce`): a fine-grained personal access token
  with `Contents: read and write` on `yomiwatch/website` (sending a repository dispatch needs
  write access to Contents).
- Secret `YOMI_TMDB_KEY` (optional): the built-in TMDB key (see [TMDB](https://yomi.watch/docs/configuration#tmdb)).

The first push creates the package as private. Open the package settings on GitHub (the
`yomi-server` package of the `yomiwatch` account, Package settings, Danger Zone) and change its
visibility to public. Otherwise Unraid cannot pull it without a `docker login ghcr.io`.

Unraid pulls `:latest` (see `unraid/yomi.xml`): after a release, use "Check for updates" and
"Apply update" on the Docker tab. Prereleases are only available by their own tag.

`.github/workflows/ci.yml` runs the Go and web tests on every push to `main`, with the same
secret.

### Developing the admin web UI

The admin web UI lives in `web/admin` (Solid + TypeScript + Vite, Node 24). Start a server on
port 8098 (for example `go run ./cmd/yomi-server` with the environment variables below), then:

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

`npm run e2e` builds the real server (`go build`) with the UI and the web version embedded
(signing in and out happens on the web version's pages) and starts it with an
empty database in temporary folders, a tiny test video made by ffmpeg and
`YOMI_CUSTOM_URL=https://example.org` (so nothing is sent to Yomi Connect or Let's Encrypt).
`smoke.spec.ts` walks through the first start, signing out and in again through the web
version's sign-in page, a profile, pairing a TV with a local code, and a second server admin:
an invitation accepted in the web version (whose new user first sees the admin screen's
*No access* page), *Server admin* granted on the *Users* page, and signing in as that user
at `/web/login?next=/admin/` to reach the overview; `a11y.spec.ts` checks the main screens
and the *No access* page with axe at 1280 and 390 px wide. Both are skipped when `go`, `ffmpeg` or `ffprobe` is missing.
`npm run e2e -- smoke` runs only the smoke test.

### Developing the web version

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

`npm run e2e` builds the web version and the admin UI and runs the Playwright specs in
`web/app/e2e` against the real server, started the same way as for the admin UI (see above;
the web version is opened at `http://localhost:<port>/web/` over plain http, so it gets the plain
`yomi_user` cookie). `smoke.spec.ts` accepts an invitation into a new household,
adds profiles, chooses one with a PIN, plays the test video, checks that a reload keeps the
profile and a new browser asks for the PIN again, and signs out, with any console error or CSP
violation failing it, and then pairs a TV as a profile-only user (see
[Pairing from the web version](https://yomi.watch/docs/pairing#pairing-from-the-web-version)); `a11y.spec.ts` checks the main
pages with axe at 1280 and 390 px wide. Both are skipped when `go`, `ffmpeg` or `ffprobe` is
missing.

The pairing path in `smoke.spec.ts`: a profile-only user opens `/web/pair?code=…` while signed out, signs in, and pairs the TV
without a password. The TV, a plain `fetch` client there, then sees only that profile, locked.
After *Unpair*, its device token gets `401`. `qr.spec.ts` renders the TV's QR code (the shared
generator `@yomiwatch/sdk/qr`) in Chromium and decodes it with `qr-scanner`.
`connect.spec.ts` builds and starts the sibling `yomi-connect` checkout (or `YOMI_CONNECT_DIR`)
with in-memory DNS on a local port. It then opens `/p/K7MQ2F`, `/go` and a refused
`/remember` under their CSP, and fails on any console error or CSP violation. It is skipped
without that checkout or without `go`.

For now the web version lives at the server's own address (the one port, under `/web/`; the root `/` redirects there), so it only works
inside the home network: phones and laptops on the same network open it there (the address is
in the admin screen's Settings). To reach it from outside the home, see
[Reachable over the internet](https://yomi.watch/docs/remote-access).

### Checks on the Unraid server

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

## API overview

All JSON is camelCase. Every error has the same shape:

```json
{"error": "playback session not found", "code": "session_not_found"}
```

`error` is an English message for logs and developers; the TV app and the admin UI
translate `code`. The codes are stable (see [Error codes](#error-codes)).

### Origin check

On the one port, a changing request (any method but `GET`, `HEAD` and `OPTIONS`) to the
admin API (`/admin/api/...`) or the web API (`/api/v1/web/...`), and anywhere else one that
carries a user cookie (`__Host-yomi_user` or `yomi_user`), must have an `Origin` header equal to
the request's own origin; a missing or other `Origin` gets `403 origin_mismatch`. The own
origin is `https://<Host>` over TLS, the custom URL's origin on its host in custom-URL mode,
and `http://<Host>` otherwise (`X-Forwarded-Proto` is never read). Scheme and host are
compared without case, and `:80` (http) and `:443` (https) count as no port. Browsers send
`Origin` with every such request; bearer-token requests without cookies (the TVs) are
exempt everywhere else, but not under `/api/v1/web` and `/admin/api`: the iOS app sends
`Origin: <server origin>` there too. The user cookie is the only session cookie; the admin
API uses it too.

### TV API (`/api/v1`, port 8098)

CORS is open (`Access-Control-Allow-Origin: *`), with Private Network Access. Every
`OPTIONS` request gets 204.

For browsers (web app pages under `/web/`, the web API `/api/v1/web/...` and any request with a user cookie,
`__Host-yomi_user` or `yomi_user`) the `Host` must be known, as for the admin screen: an IP address, a name without
a dot, a `.local` name, the Yomi Connect name, its LAN name, the custom URL's host or a name
from `YOMI_ADMIN_HOSTS`; any other name gets `403 host_not_allowed`. Bearer-token requests
answer on any name. On the Yomi Connect LAN name the web app's pages, the web API and the
admin screen answer `403 wrong_address`: that name is for the TVs only. From outside the home network (see
[Ports](https://yomi.watch/docs/network#ports)) a request over plain http gets `403 https_required` (except on the custom
URL's host), and while internet access is off every request gets `403 internet_off`. Every
response has `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`, and over
TLS `Strict-Transport-Security: max-age=31536000` (no `includeSubDomains`, no `preload`);
the web app's pages also have `X-Frame-Options: DENY`, `Cross-Origin-Opener-Policy:
same-origin` and `Permissions-Policy: camera=(self), microphone=(), geolocation=()`. TVs authenticate with `Authorization: Bearer <token>`. A
user in a browser on the server's own address signs in with `/web/login` and gets the
user cookie: over https (or on the custom URL's host when that URL is https) `__Host-yomi_user`
(`HttpOnly; Secure; SameSite=Strict; Path=/`, no `Domain`), over plain http (`http://<ip>:8098`
on the home network, where a browser refuses a `Secure` cookie) `yomi_user` (`HttpOnly;
SameSite=Strict; Path=/`, no `Secure`). A request only counts the name of its own scheme; the
other one means signed out. With `staySignedIn` it
lasts 30 days, otherwise it is a browser-session cookie that the server forgets after
12 h without use); the session token of a web sign-in is never in a response body. A server administrator
signs in here too; the same cookie opens the admin API. While a user must still change a
temporary password (after `yomi-server reset-password`, see
[Forgot your password?](https://yomi.watch/docs/password-reset)), the cookie only works for `GET /web/me`,
`PUT /web/me/password`, `POST /web/logout` and `GET /web/server`; every other request with
it (web API, the TV API routes marked "device", admin API) answers
`403 password_change_required`. Each sign-in makes a
browser device in the user's household, locked to the user's profile when the user has
one; it always follows the user's current household and profile (a browser device that
disagrees is removed, and the request answers `401`). The cookie counts as that device on the routes marked "device" when there is no
bearer token (a bearer token always wins); a cookie request with a method other than
`GET`/`HEAD` must have `Content-Type: application/json` (otherwise `415 json_required`).
The browser then selects a profile and uses the `ys_…` session token like a TV. That token
only works while the user session lives, and using it keeps the user session alive (it
counts as use, so watching without cookie requests does not sign the user out); once the
user session has ended, the token answers `401` and the browser device is removed, and
its playback stops. Against
other sites (including other Yomi servers under `yomi.direct`, which can count as the
same site, so `SameSite` alone is not relied on): CORS never allows credentials, so a
cross-site request that needs a preflight (every JSON request) is never sent with the
cookie; changing cookie requests must be JSON; the `__Host-` prefix stops another
host from planting the cookie; and the Origin check (see [Origin check](#origin-check))
stops pages of other services on the same name (another port, such as Unraid on 443 of
the Connect name), which browsers send the cookie to and count as the same site. A request
with more than one user cookie of its name counts as signed out. On plain http the cookie has
no `__Host-` prefix, so another service on the same IP could plant it; that is an accepted
tradeoff on the home network.

The iOS app signs in on the same three routes (below) with `"client": "ios"` and
`"deviceName"`, and gets an app session instead: the answer is `{user, token}` with a
`yu_…` user token and no cookie. The app sends it as `Authorization: Bearer yu_…` on the web
API (`/api/v1/web/...`) and on the device routes (`GET /server`, `POST /profiles/{id}/select`,
`PUT /capabilities`), and then uses the `ys_…` session token like a browser does. An app
session ends 90 days after its last use (a web session: 30 days with `staySignedIn`, 12 h
otherwise); it is otherwise like a web session (same `403 password_change_required` rule,
ended by logout, a password change, `DELETE /web/devices/{id}`, and so on). Each token only
works through its own transport: an app token never works as a cookie and a web token never
as a bearer (both count as signed out), and an app token never opens the admin API
(`401 admin_unauthorized`). The app's device is a browser device named after `deviceName`
(`iPhone` when empty) and shows in `GET /web/devices`. An app sign-in from a request that
already has a session (cookie or bearer) ends that session first.

HSTS on the Connect name covers every port of that name: after visiting
`https://<id>.yomi.direct` the browser no longer uses plain http on that name, so at home use
the server's IP address for plain http.

In the Token column, `cookie` means the user session: the cookie of a browser, or on `/web/...` routes also the app's `yu_…` bearer token (never on the admin API).

| Request | Token | Purpose |
|---------|-------|---------|
| `POST /devices/request` `{deviceName, secretHash}` | – | local pairing code `{code, expiresAt}`; at most 5 per address per minute (an IPv6 address counts per /64). `secretHash` (optional, but sent by current TV apps): base64url without padding of SHA-256 over a secret only the TV knows; it binds the code to this TV |
| `POST /devices/exchange` `{code, deviceName, secret}` | – | approved code → `{deviceToken}` (`yd_…`). For a code with a secret hash (local, or given to Yomi Connect), `secret` must match; otherwise `invalid_pairing_code`, and the code stays usable for the TV. At most 10 attempts per address per minute (an IPv6 address counts per /64) and 60 failed exchanges per minute from all addresses together, then `429 rate_limited` |
| `GET /connect-proof?nonce=<nonce>` | – | Yomi Connect's check of the public address before it publishes the name there: `{signature}`, Ed25519 with the server's Connect key over `Yomi-Connect-Proof-v1\n<id>\n<nonce>` (nothing else, nothing about users). At most 30 per address per minute; `400 invalid_query` for a nonce that is not 16 to 64 base64url characters, `404 not_found` while not registered with Yomi Connect |
| `GET /server` | device | `{name, version, apiLevel, notice, profiles, url, lanUrl, lockedProfileId}`: `apiLevel` is the API level of this server (a whole number, 1 for now; the apps support a server level for at least 12 months); `notice` is `null` or `{kind: "server_too_old_soon", date}` when the TV app plans to require a higher level from `date` (`YYYY-MM-DD`); the TV app may add `?client=tv/<version>` (URL-encoded), which the server logs once per distinct value; the profiles of the TV's household only (see [Households](https://yomi.watch/docs/households)), each `{id, name, color, hasPin, maxAge}`; `maxAge` is the profile's age limit (an age of [Age ratings](https://yomi.watch/docs/configuration#age-ratings), 0–18) or `null` (no limit). `url` is the server's web address (the custom URL, or `https://<id>.yomi.direct` with the external port while internet access is on and the server's port otherwise); `lanUrl` is its address on the local network, `https://lan.<id>.yomi.direct:<port>` (with Yomi Connect, once Connect gave the LAN name). Each is `""` when there is none. `lockedProfileId` is the profile the device is locked to (then the only one in `profiles`), `null` when none; a browser of a user with a profile reports that profile |
| `POST /profiles/{id}/select` `{pin}` | device | → `{sessionToken}` (`ys_…`); at most 5 PIN attempts per minute; every 5 wrong PINs in a row lock the profile on that TV, for 1 minute, then 2, 4 … at most a day (also after a restart; the right PIN or a new PIN resets this, and every lock is a `pin_locked` event). A browser counts for its user instead of its device: all the user's browsers share these limits, and signing out and in again does not reset them. A device locked to another profile answers `403 profile_locked`. A session token unused for 12 hours expires (`401`): choose the profile again |
| `PUT /capabilities` | device | what the TV can play |
| `POST /web/login` `{username, password, staySignedIn, client?, deviceName?}` | – | → `{user}` and the cookie; with `client: "ios"` → `{user, token}` (`yu_…`, no cookie, an app session named after `deviceName`); ends the session the request's cookie had. Sign-in, accepting an invitation and using a password link each allow 5 attempts per address per minute (an IPv6 address counts per /64); a successful sign-in does not count. After 10 failed sign-ins for one username from one address within 15 minutes that address is locked out for that username, and after 50 from all addresses together every sign-in for it is, also with the right password, until the 15 minutes have passed (sessions that are already signed in keep working). Unknown usernames lock and answer the same way. **Errors:** `401 invalid_credentials` (also for an unknown username), `429 rate_limited` |
| `POST /web/logout` | cookie or app bearer | → `204`; deletes the session and its browser device (also `204` without a valid cookie) |
| `GET /web/me` | cookie | → `{user, household: {id, name}, profile}`; `user` is `{id, username, householdId, profileId, canManage, createdAt, lastLoginAt, locked, isAdmin, mustChangePassword}` (`isAdmin`: server administrator; `mustChangePassword`: a temporary password must be changed first); `profile` is the user's profile (as in `GET /server`) or `null` for the whole household. **Errors:** `401 user_unauthorized` |
| `GET /web/invitations/{token}` | – | → `{label, serverName, household, newHouseholdName, profile, invitedBy, expiresAt}`; `household` is `{name}` of an existing household or `null` when `newHouseholdName` is made on acceptance; `profile` `null` for the whole household; `invitedBy` the user who made it (`null` when gone or unknown). At most 30 per address per minute. **Errors:** `410 invitation_invalid`, `429 rate_limited` |
| `POST /web/invitations/{token}/accept` `{username, password, client?, deviceName?}` | – | → `201 {user}` and the cookie (browser session), or with `client: "ios"` `201 {user, token}` and no cookie (app session): makes the account (and the household) and signs in; a refusal leaves the invitation open. **Errors:** `410 invitation_invalid`, `400 invalid_username`, `400 password_too_short` (at least 10), `400 password_too_long`, `409 username_taken`, `429 rate_limited` |
| `GET /web/password-links/{token}` | – | → `{username}`. At most 30 per address per minute. **Errors:** `410 password_link_invalid`, `429 rate_limited` |
| `POST /web/password-links/{token}` `{password, client?, deviceName?}` | – | → `{user}` and the cookie, or with `client: "ios"` `{user, token}` and no cookie: sets the password, ends all the user's sessions and browser devices (their playback stops), and signs in anew. **Errors:** `410 password_link_invalid`, `400 password_too_short`, `400 password_too_long`, `429 rate_limited` |
| `GET /web/server` | – | → `{name}`: the server name, for the sign-in page |
| `PUT /web/me/password` `{currentPassword, newPassword}` | cookie | → `204`; ends the user's other sessions and their browser devices. At most 5 wrong current passwords per user per minute; wrong passwords here and at `POST /web/me/confirm-password` also count in the user's sign-in lockout, all their sessions together: after 10 within 15 minutes the check is refused (also with the right password) and the session that tried is signed out (`429 rate_limited`, the cookie is cleared). **Errors:** `401 invalid_credentials`, `429 rate_limited`, `400 password_too_short` / `password_too_long`, `400 password_unchanged` (the new password equals the current one, so a forced change cannot keep a temporary password) |
| `POST /web/me/confirm-password` `{password}` | cookie | → `204`: confirms the current browser session with the user's own password for 10 minutes; changes to the household and to TV locks need it. Wrong passwords count toward the same limits as `PUT /web/me/password` (5 per user per minute, and 10 within 15 minutes for all sessions together, after which the session is signed out). **Errors:** `401 invalid_credentials`, `429 rate_limited` |
| `GET /web/devices` | cookie | → `{devices: [{id, name, kind: "tv"\|"browser", lockedProfileId\|null, lockedProfileName\|null, lastSeen, current, username\|null, canRemove, canLock}]}`: a household manager sees every device of the household, anyone else their own browser devices and the TVs of their household they paired themselves (`POST /web/devices/claim`; `canRemove` true, `canLock` false; for a user with a profile only while the TV is locked to that profile). `lockedProfileName` is the name of the profile in `lockedProfileId` |
| `DELETE /web/devices/{id}` | cookie | → `204`: removes an own browser device (the current one signs out), or unpairs a TV of the user's household that they paired themselves (for a user with a profile: while it is locked to that profile), without a confirmed password; a manager also removes any TV of the household and the browser devices of users who cannot manage, which needs a confirmed password (also for a TV the manager paired). Unpairing a TV ends its sessions and plays (event `device_removed` with `byUser`). **Errors:** `404 device_not_found` (also another household's device, or, for a non-manager, a TV they did not pair), `403 user_is_manager` (the browser of another managing user), `403 user_is_admin` (the browser of a server administrator), `403 password_confirmation_required` |
| `PUT /web/devices/{id}` `{lockedProfileId}` | cookie, manager | → `204`: locks a TV of the household to one of its profiles (sessions of other profiles end at once), `null` unlocks; needs a confirmed password. **Errors:** `403 not_household_manager`, `403 password_confirmation_required`, `404 device_not_found`, `404 profile_not_found` |
| `POST /web/devices/claim` `{code}` | cookie | → `{source: "local"\|"connect"}`: pairs a TV by the code it shows (lower case, spaces and one dash are fine) into the user's own household; for a user with a profile the TV is locked to that profile (also when the user is later moved to another profile before the TV fetches its token). Any signed-in user may, without a password confirmation. A local code is approved here unless an administrator or another user already approved it (`409 pairing_code_used`, the code stays as it is); otherwise the code is claimed at Yomi Connect. The code no longer works when the user is removed before the TV fetches its token. At most 5 claims per user per minute and 10 wrong codes per user per hour (a successful claim, or Yomi Connect being unavailable, does not count as wrong), then `429 rate_limited`. The `device_paired` event has `byUser`. **Errors:** `404 pairing_code_unknown`, `404 pairing_code_expired`, `409 pairing_code_used`, `503 connect_not_registered`, `503 connect_no_address`, `502 connect_unreachable`, `429 rate_limited` |
| `GET /web/household` | cookie, manager (a server administrator too) | → `{household: {id, name}, ages, ratingSystem, profiles: [{id, name, color, hasPin, maxAge\|null}], users: [{id, username, profileId\|null, canManage, isAdmin, lastLoginAt\|null, locked, self}], invitations: [{id, label, profileId\|null, createdBy\|null, expiresAt}]}`: the own household only; `ages` are the age limits a profile can get under the server's rating country (as in the admin screen), `ratingSystem` that country's system (`{country, name, levels: [{label, age}]}`, as in `GET /rating-systems`) for their labels; `invitations` are the open ones, whoever made them. Every `/web/household/...` route answers `403 not_household_manager` to a user who cannot manage, and a 404 with the resource's code for an id of another household. Every `/web/household/...` route that changes something (all but the two `GET`s) also needs a password confirmed in the last 10 minutes by this browser session (`POST /web/me/confirm-password`), otherwise `403 password_confirmation_required` |
| `POST /web/household/profiles` `{name, color?, pin?, maxAge?}` | cookie, manager | → `201 {id, name, color, hasPin, maxAge}`: a profile of the own household (a `householdId` is ignored). **Errors:** `400 profile_name_required`, `400 invalid_profile_name`, `400 invalid_color`, `400 invalid_max_age`, `400 invalid_pin` |
| `PUT /web/household/profiles/{id}` `{name?, color?, maxAge?}` | cookie, manager | → `204`; absent fields stay, `maxAge: null` removes the limit; playback that is no longer allowed stops. **Errors:** `404 profile_not_found`, `400 invalid_profile_name`, `400 invalid_color`, `400 invalid_max_age` |
| `DELETE /web/household/profiles/{id}` | cookie, manager | → `204`: removes the profile with the users tied to it and the TVs locked to it (their playback stops; event `device_removed` with `byUser`). **Errors:** `404 profile_not_found` |
| `GET /web/household/profiles/{id}/dependents` | cookie, manager | → `{users: [{id, username}], devices: [{id, name}]}`: what deleting the profile removes with it. **Errors:** `404 profile_not_found` |
| `PUT /web/household/profiles/{id}/pin` `{pin}` / `DELETE /web/household/profiles/{id}/pin` | cookie, manager | → `204`: sets (4 digits) or removes the PIN. **Errors:** `404 profile_not_found`, `400 invalid_pin` |
| `PUT /web/household/users/{id}` `{profileId}` | cookie, manager | → the user (as in `GET /web/household`): ties them to a profile of the household, `null` the whole household; a user never gets the manage right here (`canManage` and `householdId` are ignored); a change ends the user's sessions and browser devices, and their playback stops. **Errors:** `404 not_found`, `403 user_is_manager` (a user who may manage, the caller too: only the server admin changes them), `403 user_is_admin` (a server administrator), `404 profile_not_found` |
| `DELETE /web/household/users/{id}` | cookie, manager | → `204`: removes the user (event `user_removed` with `byUser`). **Errors:** `404 not_found`, `403 user_is_manager`, `403 user_is_admin` |
| `POST /web/household/users/{id}/password-link` | cookie, manager | → `{url, expiresAt}`: a single-use link (7 days) to set a new password; an earlier unused link stops working. **Errors:** `404 not_found`, `403 user_is_manager`, `403 user_is_admin`, `409 address_not_set` |
| `DELETE /web/household/users/{id}/sessions` | cookie, manager | → `204`: signs the user out everywhere. **Errors:** `404 not_found`, `403 user_is_manager`, `403 user_is_admin` |
| `POST /web/household/invitations` `{label, profileId}` | cookie, manager | → `201 {invitation, url}`: invites someone to the own household (`profileId: null`: the whole household), never with the manage right nor to another or a new household (`canManage`, `householdId`, `newHouseholdName` and `libraryIds` are ignored); event `invitation_created` with `byUser`. **Errors:** `404 profile_not_found`, `409 address_not_set` |
| `POST /web/household/invitations/{id}/reissue` | cookie, manager | → `{url}`: a new link for an open invitation of the household; the old one stops working. **Errors:** `404 invitation_not_found`, `409 address_not_set` |
| `DELETE /web/household/invitations/{id}` | cookie, manager | → `204`: withdraws an open invitation of the household, whoever made it. **Errors:** `404 invitation_not_found` |
| `GET /home` | session | rows `{continueWatching, recentlyAdded}` |
| `GET /items?kind=movie\|series&filter=all\|unwatched&sort=recent\|title&offset=&limit=` | session | overview `{total, items}` |
| `GET /items/{id}` | session | detail (movie, series, season, episode); also `video` `{width, height, hdr?}` (`hdr10`, `hlg`, `dv`, `dv-hdr10`) of the played file (for a series: of the next episode's file), and `rating` (the effective age rating of the movie or series, absent when unknown) with `ratingLabel`, its label in the server's rating country (`12`, `PG-13`), for the badges on the title page |
| `GET /search?q=` | session | search by title `{items}` |
| `GET /favorites`, `PUT/DELETE /favorites/{id}` | session | favourites (movies and series) |
| `PUT /progress/{itemId}` `{positionS, durationS, sessionId?}` | session | progress (watched from 90 %); with `sessionId` also a keepalive for that session |
| `POST /play` `{itemId, startSeconds, audioIndex, subtitleIndex, bandwidthKbps}` | session | starts an HLS session → `{sessionId, playlistUrl, startSeconds, actualStartSeconds, durationS, decision, subtitles}`; `actualStartSeconds` is where the stream really starts, in title time (see below); `bandwidthKbps` (optional whole number) is the viewer's measured speed in kbit/s, only used outside the home (see [Viewers outside the home](https://yomi.watch/docs/remote-access#viewers-outside-the-home)) |
| `POST /play/{session}/failed` `{stage: "video"\|"audio"}` | session | playback failed (omit `stage` = both); 204, or 409 if there is no heavier step |
| `POST /play/{session}/keepalive` | session | keep the session alive (204, 404 if it has already stopped) |
| `DELETE /play/{session}` | session | stop the session |
| `GET /stream/{key}/{session}/{file}` | key in the path | playlist and fMP4 segments (4 s) |
| `GET /stream/{key}/{session}/subtitles/{index}.vtt` | key in the path | a text subtitle of the session's file as WebVTT |
| `GET /images/{key}?w=<width>` | – | poster, backdrop, logo, still; without `w` the original, with `w` a resized WebP (see below) |

Images: with `w`, `GET /images/{key}` serves a resized WebP version (`Content-Type:
image/webp`, same caching and security headers as the original). The server makes each
version once, in the background at the lowest priority, soon after it downloads an image
from TMDB, with quality 80; logos keep their transparency. A source narrower than a width
is never upscaled (that version keeps the source size).

| Kind | Widths (`w`) | Downloaded from TMDB at |
|------|--------------|-------------------------|
| backdrop | `1920`, `960` | `original` |
| poster | `248` | `w780` |
| logo | `640`, `300` | `original` |
| still | `960` | `original` |

A `w` without a version of exactly that width gets the nearest larger version of that
image. If there is none (yet), the original is served with `Cache-Control: max-age=300`
instead of a day, so the WebP is picked up once it exists; that is also the answer for
SVG logos, which get no WebP versions, and for a `w` above the largest width. A `w` that is
not a positive whole number is ignored (the original, cached for a day). Images from
before an upgrade get their versions in a first background pass about two minutes after
startup. An image that fails to resize keeps being served as the original and is tried
again after a restart. This needs an ffmpeg with the `libwebp` encoder (the Docker image
has one); without it the originals are served. An image over 25 MiB is skipped when
matching: the title is matched without it, and keeps the image it had if it was already
matched to the same TMDB title.

Age limits: for a session whose profile has `maxAge`, titles without a rating or above the
limit are left out of every list and `GET /items/{id}` answers `404 item_not_found` for
them; `POST /play` answers `403 age_restricted`.

Values the TV app works with:

- Item `kind`: `movie`, `series`, `season`, `episode`. Seasons and episodes the scanner
  could not name get the English placeholders `Season N` and `Episode N`; episode files
  directly in the library folder land in the series `Unknown` (TMDB titles replace these
  when an item is matched).
- `POST /play` → `decision`:
  `{method, videoCodec, audioCodec, audioIndex, audioChannels, subtitle, subtitleIndex, warnings, quality}`,
  with `method` `remux` (copy video and audio), `audio` (transcode audio only) or `video`
  (transcode video); `videoCodec` `copy`, `h264` or `hevc`; `audioCodec` `copy`, `eac3` or
  `aac`; `subtitle` `""`, `vtt` (separate WebVTT track) or `burnIn` (burned into the
  video). `warnings` is a list of `{code, message}`; the codes are
  `subtitle_track_missing` (the requested subtitle track does not exist, playing without
  subtitles) and `dolby_vision_without_hdr10` (Dolby Vision without an HDR10 base layer
  on a TV without Dolby Vision: colours may be off). `quality` is `{height, kbps}` when the
  stream is matched to the connection of a viewer outside the home (transcoded to a
  quality step: the output height and the estimated video + audio kbit/s), else `null`
  (also when a remote source fits and is copied unchanged).

A session without requests is stopped after 60 s, or after 30 minutes if ffmpeg has
already finished (the playlist then has `#EXT-X-ENDLIST` and the player fetches nothing
more). **The app sends `POST /play/{session}/keepalive` every 30 s while the player is
paused** (or `PUT /progress` with `sessionId`). Seeking outside the part already made is
done with a new `POST /play` with `startSeconds`.

Start position: `startSeconds` in the response echoes the request; `actualStartSeconds` is
the title time (seconds, never negative) where stream time 0 really is. A video transcode
starts exactly at `startSeconds`, and `startSeconds` 0 always gives 0. When the video is
copied (`method` `remux` or `audio`), ffmpeg starts the video at a keyframe: in MKV and MP4
the one before `startSeconds` (up to one keyframe interval earlier); in containers without
an index (MPEG-TS) the stream starts about at `startSeconds` and the first keyframe can
follow a few seconds into it. The server measures this: it finds that keyframe in the
file and its time in the first segment. If that fails or takes longer than 3 s,
`actualStartSeconds` equals `startSeconds`. The app maps stream time 0 to
`actualStartSeconds` for the timeline, the progress it reports, subtitle cue offsets and
its "is this seek inside the part already made" check.

Stream and subtitle URLs (`playlistUrl`, `subtitles[].url`) do not contain the session
token but a random key of that playback session: HLS players send no headers, and a URL
that ends up in a proxy log only opens that one session, until it stops. A wrong key
gives `404 session_not_found`.

A device has one playback session at a time: `POST /play` stops the device's previous
session (of any profile), and requests of one device start one after the other.

`POST /play` returns `503` (`transcoder_busy`) with too many video transcodes or more than
8 running sessions in total (outside the home also when the remote video transcodes already
take all slots but one, see [Viewers outside the home](https://yomi.watch/docs/remote-access#viewers-outside-the-home)), `507`
(`transcode_dir_full`) if the transcode folder has less than 2 GiB free, `502`
(`ffmpeg_failed`) if ffmpeg exited with an error, and `502` (`stream_not_ready`) if ffmpeg
did not deliver a playlist within 15 s; the app may simply try again then. With
`transcodeVideo` off it returns `409` (`transcoding_off`) when the file can only be played by
transcoding the video. Only when
ffmpeg actually **exited with an error** does the server retry once right away with the
next heavier step, taking the lightest one available in this order: first the encoder (a
video being encoded to HEVC is encoded to H.264 instead), then the audio (copied audio
is transcoded to E-AC-3 or stereo AAC, E-AC-3 output becomes stereo AAC), then the video
(copied video is transcoded; not with `transcodeVideo` off: then `409 transcoding_off`). If the retry works, the server remembers that step for this device. A plain
timeout is not a definite failure: no retry and nothing is remembered.

Reports via `/failed` count per device and per signature (e.g. `hevc-main10-hdr10`,
`audio-dts`, `video-hevc`); only from **two** reports (from different sessions) on does
the server choose a heavier step. They can be cleared in the admin API
(`DELETE /devices/{id}/failures`).

### Admin API (`/admin/api/v1`)

Only from the home network (from outside `403 admin_lan_only`, see [Ports](https://yomi.watch/docs/network#ports)), and
only with the user cookie of a server administrator: the session of `POST /setup`, or of
signing in at `POST /api/v1/web/login` (see [TV API](#tv-api-apiv1-port-8098); signing out,
changing the password and the session list are there too). Without a valid session the
admin API answers `401 admin_unauthorized`, for a user without the server administrator
right `403 admin_required`, and while the user still has to change a temporary password
`403 password_change_required` (change it with `PUT /api/v1/web/me/password`).
**Every** request except `GET` (so also `POST /hardware/test` and `DELETE`) must have
`Content-Type: application/json`, even without a body; otherwise `415`.

Every route is listed once. Routes need a server administrator's session, except `GET /session`, `GET /setup`, `POST /setup` and `GET /rating-systems` (static data the setup page shows before anyone is signed in). Ids are numbers. Errors are `{error, code}`; the codes, with their status and meaning, are in
[Error codes](#error-codes). Each row lists the errors specific to that route. These apply
to every route and are not repeated: `403 host_not_allowed`, `403 admin_lan_only`, `403 https_required`, `403 internet_off`, `403 origin_mismatch` (see [Origin check](#origin-check)), `415 json_required` (a
changing request without `Content-Type: application/json`), `401 admin_unauthorized` (no
session), `403 admin_required` and `403 password_change_required` (not for the open routes
above), `400 invalid_json` (a body that is not
valid JSON), `404 not_found` (a malformed id in the path, or an unknown route) and `500
internal_error`.

| Request | Body | Response | Purpose |
|---------|------|----------|---------|
| `GET /session` | | `200 {setUp, onboardingDone, user}` | everything the web UI needs at startup in one call: `setUp` and `onboardingDone` as in `GET /setup`; `user` is the signed-in user `{id, username, isAdmin, mustChangePassword}` (`null` without a valid user cookie; never `401`), also when that user is not a server administrator (`isAdmin: false`) or must still change a temporary password |
| `GET /setup` | | `200 {setUp, onboardingDone, apiLevel}` | is the server set up, that is: does a user with the server administrator right exist; `onboardingDone` is whether the web UI's first-run onboarding is finished (`false` after a fresh setup, `true` on an install upgraded from an earlier version); `apiLevel` is the API level of this server |
| `POST /setup` | `{serverName, username, password, language?}` | `201 {user}` (as in `GET /session`) | create the first server administrator (a user of household 1 for the whole household, password at least 10 characters), a profile in household 1 named as the username was typed (no age limit, no PIN, default colour; not bound to the administrator, who is for the whole household) and the server name, once; signs in with the user cookie (stay signed in, a browser device in that household); `language` is the admin screen's language (`nl` or `en`; absent: the browser's `Accept-Language`) and sets the name of the default household ("Thuis" or "Home"); optional `metadataLanguage` (as in `PUT /settings`) and `ratingCountry` (a country of `GET /rating-systems`, case-insensitive) are stored as given, and when absent follow `language`: `nl` → `nl-NL` and `NL`, otherwise `en-US` and `US`; invalid values are refused before anything is created **Errors:** `409 already_set_up`, `409 username_taken`, `400 invalid_server_name`, `400 invalid_metadata_language`, `400 invalid_rating_country`, `400 invalid_username`, `400 password_too_short`, `400 password_too_long`, `429 rate_limited` |
| `GET /users` | | `200 {users: [{id, username, householdId, profileId, canManage, createdAt, lastLoginAt, locked, isAdmin, mustChangePassword}]}` | the users, by household and name; `profileId` is `null` for a user of the whole household; `locked` is `true` while sign-ins are blocked after too many wrong passwords; `isAdmin`: server administrator; `mustChangePassword`: a temporary password must be changed first |
| `PUT /users/{id}` | `{householdId, profileId, canManage}` | `200` (the user) | set household, profile (`null`: the whole household) and manage right; `canManage` needs `profileId: null`; any change ends the user's sessions and browser devices, and their playback stops **Errors:** `404 not_found`, `404 household_not_found`, `404 profile_not_found`, `400 invalid_binding` (profile of another household, `canManage` with a profile, or a profile for a server administrator) |
| `PUT /users/{id}/admin` | `{isAdmin}` | `200` (the user) | grant or revoke the server administrator right (event `admin_granted` / `admin_revoked` with `byUser`); only for a user of the whole household; nobody changes their own right **Errors:** `404 not_found`, `400 invalid_binding` (the user has a profile), `409 cannot_change_own_admin`, `409 last_admin` (the last server administrator cannot lose the right) |
| `DELETE /users/{id}` | | `204` | remove a user with their sessions and browser devices (their playback stops) **Errors:** `404 not_found`, `409 cannot_delete_self`, `409 last_admin` (the last server administrator) |
| `POST /users/{id}/password-link` | | `200 {url, expiresAt}` | a single-use link (7 days) to set a new password, to pass on to the user; an earlier unused link stops working **Errors:** `404 not_found`, `409 address_not_set` |
| `DELETE /users/{id}/sessions` | | `204` | sign the user out everywhere: their sessions and browser devices end, and their playback stops **Errors:** `404 not_found` |
| `GET /invitations` | | `200 {invitations: [{id, label, householdId, newHouseholdName, libraryIds, profileId, canManage, createdAt, expiresAt, createdBy}]}` | the open invitations, newest first; `householdId` is `null` when accepting makes a new household (`newHouseholdName`, with `libraryIds`); `createdBy` is the name of who made it (`null` when that account is gone) |
| `POST /invitations` | `{label, householdId, newHouseholdName, libraryIds, profileId, canManage}` | `201 {invitation, url}` | invite someone; `householdId: null` makes a new household called `newHouseholdName` (1 to 40 characters) that sees `libraryIds` (no `profileId` then); the link in `url` is valid for 7 days and is shown only here and after a reissue **Errors:** `404 household_not_found`, `404 profile_not_found`, `404 library_not_found`, `400 invalid_binding`, `400 invalid_household_name`, `409 address_not_set` |
| `POST /invitations/{id}/reissue` | | `200 {url}` | a new link for an open invitation; the old link stops working and the expiry stays **Errors:** `404 invitation_not_found`, `409 address_not_set` |
| `DELETE /invitations/{id}` | | `204` | withdraw an open invitation **Errors:** `404 invitation_not_found` |
| `GET /libraries` | | `200 [{id, kind, path, itemCount, scanning, progress, lastScanAt, lastScanResult}]` | libraries (see below) |
| `POST /libraries` | `{kind: "movies"\|"series", path, householdIds?}` | `201` (a library as in `GET /libraries`) | add a library; the path must be inside the media folder; `householdIds` are the households that can see it (absent: every household) **Errors:** `400 invalid_library_kind`, `404 household_not_found`, `400 path_not_absolute`, `400 path_outside_media`, `400 path_not_folder`, `400 path_overlaps_library`, `409 library_exists` |
| `PUT /libraries/{id}` | `{kind?, path?}` | `200` (a library; scan fields only reliable in `GET /libraries`) | change a library **Errors:** `404 library_not_found`, `400 invalid_library_kind`, the path errors of `POST /libraries`, `409 library_exists` |
| `DELETE /libraries/{id}` | | `204` | remove a library **Errors:** `404 library_not_found`, `409 library_scanning` |
| `POST /libraries/{id}/scan` | | `202 {status: "started"}` | scan and TMDB enrichment in the background **Errors:** `404 library_not_found`, `409 library_scanning`, `503 scan_unavailable` |
| `POST /libraries/{id}/scan/stop` | | `204` | stop the running scan of this library (from the admin API or the scan loop); the scan records `lastScanResult {error: "scan_stopped"}`. After the folder walk of an admin scan, a stop only stops the TMDB matching that follows (nothing new is recorded); a scan still waiting for another library's scan stops when it gets its turn **Errors:** `404 library_not_found`, `409 scan_not_running` |
| `GET /folders?path=&q=` | | `200 {path, parent, folders: [{name, path, hasSubfolders, inUse}], videoFiles, subfolders, truncated}` | folder browser for choosing a library path; `path` defaults to the media folder; `parent` is `null` at the media folder; `q` keeps the folders whose name contains it (case-insensitive); hidden folders are left out; `videoFiles` and `subfolders` count what is directly in `path` (not filtered by `q`); nothing below the listed folders is counted, `hasSubfolders` only looks one level down (`true` when a very large folder could not be checked); `inUse` = inside or around a library; at most 1000 folders (`truncated`: more match, filter with `q`) **Errors:** `400 path_outside_media`, `400 path_not_folder`, `404 folder_not_found`, `403 folder_not_readable` |
| `GET /unmatched` | | `200 [{id, kind, title, year, libraryId, path, tmdbId, rating, ratingSource, status, suggestedQuery, suggestedYear}]` | unrecognised items (`year` is `null` when unknown; the suggestions come from the file name, or the series folder, to pre-fill the search) |
| `POST /items/{id}/assign` | `{tmdbId}` | `204` | match an item by hand; `404 item_not_found`, `404 tmdb_id_not_found` **Errors:** `400 invalid_tmdb_id`, `404 item_not_found` (also for seasons and episodes), `404 tmdb_id_not_found`, `503 tmdb_no_key`, `503 tmdb_unavailable`, `502 tmdb_failed` |
| `GET /tmdb/search?kind=movie\|series&q=&year=` | | `200 [{tmdbId, title, year, overview, posterUrl}]` | search TMDB by title for manual matching, at most 20 (`year` and `posterUrl` may be `null`); `q` is 1-200 characters, `year` (optional) 1870-2100 **Errors:** `400 invalid_query` (bad `kind`, `q` or `year`), `503 tmdb_no_key`, `502 tmdb_failed` |
| `GET /items?unrated=true&offset=&limit=` | | `200 {items, total}` | movies and series without an age rating, by title (items as in `/unmatched`; `path` is the first file or the series folder; `limit` default 50, max 200) **Errors:** `400 invalid_query` (without `unrated=true`), `400 invalid_paging` |
| `GET /items/{id}` | | `200` (item as in `/unmatched`) | one movie or series; `404 item_not_found` **Errors:** `404 item_not_found` |
| `PUT /items/{id}/rating` | `{rating}` (required; `null` clears) | `200` (the item) | set the age rating by hand (an age of [Age ratings](https://yomi.watch/docs/configuration#age-ratings): `0`, `6`, `7`, `8`, `9`, `10`, `12`, `13`, `14`, `15`, `16`, `17` or `18`; `null` clears it so TMDB's applies again); seasons and episodes inherit the series' rating **Errors:** `404 item_not_found`, `400 not_rateable` (season or episode), `400 invalid_rating` (also when `rating` is missing) |
| `GET /households` | | `200 [{id, name, profileCount, deviceCount, libraryIds}]` | households; `libraryIds` are the libraries the household's TVs and profiles can see |
| `POST /households` | `{name, libraryIds?}` | `201 {id, name, libraryIds}` | add a household (name 1-40 characters); `libraryIds` absent: every library **Errors:** `400 invalid_household_name`, `404 library_not_found` |
| `PUT /households/{id}` | `{name, libraryIds?}` | `200 {id, name, profileCount, deviceCount, libraryIds}` | rename a household; `libraryIds` (when present) replaces the libraries it can see (titles of other libraries disappear from its TVs and its playback stops) **Errors:** `404 household_not_found`, `400 invalid_household_name`, `404 library_not_found` |
| `DELETE /households/{id}` | | `204` | remove a household without profiles or TVs; its pending pairing codes are dropped (users and invitations of the household go with it, and so do the users' browsers: their playback stops) **Errors:** `404 household_not_found`, `409 household_not_empty`, `409 last_household`, `409 last_admin` (no server administrator would be left) |
| `GET /profiles` | | `200 [{id, name, color, hasPin, householdId, maxAge}]` | profiles |
| `POST /profiles` | `{name, color?, householdId?, maxAge?, pin?}` | `201 {id, name, color, hasPin, householdId, maxAge}` | add a profile (optional `pin`: 4 digits); `color` is a colour key (default `amber`); `householdId` is required when there is more than one household (`400 household_required`); `maxAge` is an age of [Age ratings](https://yomi.watch/docs/configuration#age-ratings) other than `0` and `18` (`6`, `7`, `8`, `9`, `10`, `12`, `13`, `14`, `15`, `16`, `17`) or `null` (no limit) **Errors:** `400 profile_name_required`, `400 invalid_profile_name`, `400 invalid_color`, `400 invalid_max_age`, `400 invalid_pin`, `400 household_required`, `404 household_not_found` |
| `PUT /profiles/{id}` | `{name?, color?, householdId?, maxAge?}` | `204` | change a profile; absent fields stay; `maxAge: null` removes the limit; changing `householdId` signs the profile out on TVs of other households; playback that is no longer allowed stops **Errors:** `404 profile_not_found`, `400 invalid_profile_name`, `400 invalid_color`, `400 invalid_max_age`, `404 household_not_found`, `409 profile_has_dependents` (moving a profile that has a locked device or a tied user) |
| `DELETE /profiles/{id}` | | `204` | remove a profile; the devices locked to it and the users tied to it are removed with it (see `/dependents`), and playback on those devices stops **Errors:** `404 profile_not_found` |
| `GET /profiles/{id}/dependents` | | `200 {users: [{id, username}], devices: [{id, name}]}` | what deleting the profile deletes too: the users tied to it and the TVs locked to it, for the confirmation **Errors:** `404 profile_not_found` |
| `PUT /profiles/{id}/pin` | `{pin}` | `204` | set the PIN (exactly 4 digits) **Errors:** `404 profile_not_found`, `400 invalid_pin` |
| `DELETE /profiles/{id}/pin` | | `204` | clear the PIN **Errors:** `404 profile_not_found` |
| `GET /devices` | | `200 [{id, name, householdId, lockedProfileId, createdAt, lastSeen, capabilities, activeFailures, lastFailedAt, pairedBy}]` | paired TVs (never browsers: a browser of a signed-in user takes its household and profile from the user, and none of the `/devices` routes see it); `lockedProfileId` is the only profile the device may use (`null`: none; a locked device lists and accepts only that profile, which still asks its PIN); `activeFailures` is the number of playback failures that count (the `active` ones of `GET /devices/{id}/failures`), `lastFailedAt` the latest failure of any kind (`null` without one, and also when all failures were recorded before schema version 3, which had no time); `pairedBy` is who paired the TV: `null` for an administrator, otherwise `{userId, username}` (`username` is `null` once that user is removed) |
| `POST /devices/claim` | `{code, householdId?, lockedProfileId?}` | `200 {source: "local"\|"connect"}` | pair a TV by its code; it joins the chosen household (`householdId` is required when there is more than one), locked to `lockedProfileId` (a profile of that household; absent or `null`: all profiles) when given (if that profile has left the household before the TV fetches its token, the code no longer works); a local code is approved here, otherwise the code is claimed at Yomi Connect **Errors:** `400 household_required`, `404 household_not_found`, `404 profile_not_found` (not a profile of the household), `404 pairing_code_unknown`, `404 pairing_code_expired`, `409 pairing_code_used`, `503 connect_not_registered`, `503 connect_no_address`, `502 connect_unreachable`, `429 rate_limited` |
| `PUT /devices/{id}` | `{name?, householdId?, lockedProfileId?}` | `200` (the device) | rename a TV (1-60 characters), move it to another household (sessions of profiles of the old household end at once), or lock it to a profile of its household (`lockedProfileId`; sessions of other profiles end at once; `null` unlocks) **Errors:** `404 device_not_found`, `400 invalid_device_name`, `404 household_not_found`, `404 profile_not_found`, `409 device_locked_to_profile` (moving a locked device) |
| `DELETE /devices/{id}` | | `204` | remove a TV (an unknown id, or a browser, is left alone) |
| `GET /devices/{id}/failures` | | `200 [{signature, count, lastFailedAt, active}]` | playback failures **Errors:** `404 device_not_found` |
| `DELETE /devices/{id}/failures` | | `204` | clear a device's failures **Errors:** `404 device_not_found` |
| `GET /settings` | | `200 {serverName, hasOwnTmdbKey, tmdbKeySource, customUrl, customUrlEffective, customUrlSource, customUrlRejected, addressMode, hardwareMode, maxTranscodes, maxTranscodesSource, transcodeVideo, transcodeDir, onboardingDone, ratingCountry, metadataLanguage, updateCheck}` | settings; `updateCheck` is `false` when the server may not look up the latest version (default `true`); `metadataLanguage` is the TMDB language of titles and overviews (stored at setup, default `en-US`, see [Metadata language](https://yomi.watch/docs/configuration#metadata-language)); `ratingCountry` is a country of `GET /rating-systems` (stored at setup, default `US`); `onboardingDone` as in `GET /setup`; `tmdbKeySource` is `own`, `connect`, `builtin` or `""`; `customUrl` is the stored setting, `customUrlEffective` the custom URL in use (`""` if none) and `customUrlSource` where that came from: `env` (`YOMI_CUSTOM_URL`, wins), `setting` or `""`; `customUrlRejected` is `true` when the stored `customUrl` was rejected as invalid at startup and has not been changed since; `addressMode` is how TVs reach the server: `unset` (not set up: no Yomi Connect, no certificate, plain http only), `connect` (Yomi Connect) or `custom` (own address; always with `YOMI_CUSTOM_URL`); `hardwareMode` is `auto` or `cpu`; `transcodeVideo` is `false` when video is never transcoded (default `true`); `maxTranscodesSource` is `setting`, `env` or `default`; `transcodeDir` is read-only |
| `PUT /settings` | any of `{serverName, tmdbKey, customUrl, addressMode, hardwareMode, maxTranscodes, transcodeVideo, uploadMbps, onboardingDone, ratingCountry, metadataLanguage, updateCheck}` | `200` (as `GET /settings`) | change settings; absent fields stay; `updateCheck` `false` stores `update_check` = `off` (no request to the update server at all) and `true` removes it; `maxTranscodes` is 1 to 8 (`null` clears it); `transcodeVideo` is `true` or `false`; `uploadMbps` is the home upload speed in Mbit/s, a whole number from 1 to 10000 (`0` or `null` clears it; `GET` returns `0` while it is not set, and then there is no server budget); `onboardingDone` is `true` or `false`; a changed `addressMode` (or `customUrl` while the mode is `custom`) takes effect right away: Yomi Connect starts or stops in the background, see `connect.state` in `GET /status`; `custom` needs a valid `customUrl` (sent along, or stored); with `YOMI_CUSTOM_URL` the change is stored but not applied; a new `ratingCountry` (case-insensitive) looks up all TMDB ratings again in the background (see [Age ratings](https://yomi.watch/docs/configuration#age-ratings)); a new `metadataLanguage` (`xx-YY`, e.g. `de-DE`) fetches all titles and overviews again in the background (see [Metadata language](https://yomi.watch/docs/configuration#metadata-language)) **Errors:** `400 invalid_server_name`, `400 invalid_tmdb_key`, `400 invalid_custom_url`, `400 invalid_address_mode`, `400 invalid_hardware_mode`, `400 invalid_max_transcodes`, `400 invalid_upload_speed`, `400 invalid_rating_country`, `400 invalid_metadata_language` |
| `GET /internet` | | `200 {available, reason, enabled, port, suggestedPort, internalPort, lanIp, publicIp, hostname, webUrl, active, lastError, publicCheck, openInvitations, openPasswordLinks, adminAvailable, adminEnabled}` | internet access (see [Reachable over the internet](https://yomi.watch/docs/remote-access)); `available` is `false` with a `reason`: `custom` (own address), `unset` (no address), `connect_unsupported` (Yomi Connect gave no LAN name: an older Connect) or `connect_not_ready` (no address set at Yomi Connect yet); `port` is the external port (`0`: off), `suggestedPort` and `internalPort` the server's port (`YOMI_PORT`), `lanIp` the address the router forwards to; `active` is `true` once Yomi Connect points the name at `publicIp`; `lastError` is Yomi Connect's code for the last failed update (e.g. `no_public_ip` or `server_blocked`, `""` after a success); `publicCheck` is Yomi Connect's check that this server answers on the public address (`ok`, or `refused`, `timeout`, `no_tls`, `wrong_certificate`, `no_proof`, `rate_limited`: the name then still points at the LAN address; `""` from an older Yomi Connect or while off); `webUrl` is the address links start with; `openInvitations` and `openPasswordLinks` count the links that still work, which must be shared again when another port changes `webUrl`; `adminAvailable` is `true` with an own address and with Yomi Connect while internet access is on, `adminEnabled` is the admin switch (the admin screen from outside) |
| `PUT /internet` | `{enabled, port}` | `200` (as `GET /internet`) | turn internet access on with the external `port` (1 to 65535), or off (`enabled: false`); Yomi Connect is updated right away, its failures show in `lastError` and are retried in the background **Errors:** `409 internet_unavailable` (with `reason`, as in `GET /internet`), `400 invalid_internet_port` |
| `PUT /internet/admin` | `{enabled}` | `200` (as `GET /internet`) | turn the admin screen from outside on or off (off by itself; turning internet access off or changing the address mode turns it off) **Errors:** `409 internet_admin_unavailable` (turning on without an address, or with Yomi Connect while internet access is off) |
| `POST /internet/check` | `{port}` | `200 {publicIp, outside, loopback}` | check the router rule for the external `port` before or after turning it on; `outside` (Yomi Connect reached the server from the internet) is `ok`, `port_closed`, `timeout`, `other_device` (another device answers, e.g. the router itself), `no_public_ip`, `connect_unsupported` or `certificate_pending` (no certificate yet; Yomi Connect is not asked); `loopback` (the server reaches itself through its public address, which a TV at home needs) is `ok`, `failed`, `other_device` or `skipped`; Yomi Connect allows 10 checks per hour **Errors:** `409 internet_unavailable`, `400 invalid_internet_port`, `429 rate_limited`, `502 connect_unreachable` |
| `GET /rating-systems` | | `200 [{country, name, levels: [{label, age}]}]` | open (no session needed); the supported rating countries with their labels, by age ascending (one label per age); see [Age ratings](https://yomi.watch/docs/configuration#age-ratings) |
| `POST /hardware/test` | | `200` (the hardware result) | test the hardware again (max. 2 min; on timeout the previous result stays) **Errors:** `503 hardware_test_unavailable`, `504 hardware_test_timeout` |
| `GET /status` | | `200` (see below) | everything the overview shows in one call |
| `GET /events?limit=` | | `200 {now, events: [{id, at, kind, itemId, libraryId, deviceId, data}]}` | the "Recent" list: newest events first (`limit` default 50, max 200; see below) **Errors:** `400 invalid_paging` |

#### Libraries

`itemCount` counts movies and series. `scanning` is true while a scan (from the admin API
or the scan loop that runs every 15 minutes) is running, including the TMDB matching after
an admin scan; `progress` (0..1) is set while the files are being walked (`0`) and probed,
else `null`. `GET /status` has the phase of every scan (see [Status](#status)).
`lastScanAt` (RFC 3339) and `lastScanResult` describe the last finished scan and are
`null` before the first one. A scan cut off because the server stops is not recorded (the
previous result stays). `lastScanResult` is `{added, updated, removed, problems}`
(numbers of files; `problems` are files probed in that scan that turned out unplayable) or
`{error: code}`:

| `error` | Meaning |
|---------|---------|
| `scan_stopped` | the scan was stopped with `POST /libraries/{id}/scan/stop` |
| `scan_failed` | the scan failed, for example the folder could not be read or was empty while it had files before (details only in the server log) |

#### Status

`GET /status` →

```
{ok, problems: [code], version, install, update, compatNotice, deprecatedEnv, now,
 counts: {movies, series, episodes},
 watching: [{deviceId, deviceName, profileName, itemId, title, method, remote, quality}],
 hardware: {kind, h264, hevc, speed4K, mode} | null, hardwareTesting,
 connect: {state, registered, address, hostname, certificateExpiresAt, lastError, lastErrorDetail} | null,
 scans: [{libraryId, phase, done, total}],
 enrichment: {running, done, total},
 ratingRefetch: {running, done, total},
 metadataRefetch: {running, done, total}}
```

- `ok` is true when `problems` is empty.
- `install` is how the server was installed: `unraid`, `docker`, `synology` or `linux`
  (`YOMI_INSTALL`).
- `update` is `null` or `{version, date, notes, highlights}` of the newer release on the
  server's own channel (stable, or prerelease for a prerelease server), from the daily
  check of `versions.json` (a failed check is tried again after an hour; turning `updateCheck`
  back on checks within a few minutes); `null` without a result and while `updateCheck` is off.
  For a prerelease on a container install, the admin banner says to set the image tag to that
  version instead of the normal step (`latest` only follows stable releases).
- `compatNotice` is `null` or `{component: "tv" | "connect", date}` when that component
  plans a minimum server API level above this server's from `date`.
- `deprecatedEnv` lists environment variables in use under an old name,
  `[{old, new}]`, empty when none.
- `now` is the server time (RFC 3339, UTC), so the UI shows relative times against the
  server's clock (`GET /events` has it too).
- `counts` are playable titles for the whole server (no age limits): movies with a usable
  file, series with at least one such episode, and such episodes. Once they are 5 seconds
  old, a status answers with them and counts again in the background, so the first status
  after a quiet while can show counts that are older than 5 seconds; the next one has the
  fresh ones. The very first status after a start waits for the count, and so does the
  first status after a scan or after deleting a library, so it shows what changed.
- `GET /status` never waits for the disk: the free space of the transcode folder is checked
  in the background at most every 30 seconds, so `transcode_dir_full` appears (and goes
  away) with the status after that check.
- `watching` lists the running playback sessions (a session the TV stopped using is left
  out once it is idle beyond its timeout, and is then stopped); `title` is the movie's or episode's own
  title and `method` is as in the TV API (`remux`, `audio` or `video`). `remote` is `true`
  for a viewer outside the home; `quality` is `{height, kbps}` as `decision.quality` in the
  TV API (`null` when the stream is not matched to the connection).
- `hardware` is the last hardware test (`kind` `vaapi`, `qsv`, `nvenc` or `cpu`;
  `speed4K` × realtime, `0` = unknown) with `mode` from the settings (`auto` or `cpu`); it
  is `null` while the hardware test at startup still runs (`hardwareTesting` is then
  `true`; playback meanwhile uses the result stored at the previous start). `POST
  /hardware/test` during that time ends it: its result counts and the startup test's later
  result is dropped.
- `connect` is `null` without Yomi Connect. `state` is `not_set_up` while no address is set
  up (`addressMode` `unset`, `custom` without a usable URL, or a change of address that
  failed and could not restore the previous one; then there are no Yomi Connect problems
  and the other fields are empty), `starting` while the server registers,
  `registered` once it is registered (check `certificateExpiresAt` for the certificate)
  and `error` while `lastError` is set. `address` is the address last set at Yomi
  Connect (`<ip>:<port>` or the custom URL), `hostname` the server's name
  (`<id>.yomi.direct`, `""` while not registered), `certificateExpiresAt` (RFC 3339) the
  expiry of the TV API certificate (`null` when there is none yet, and always with a custom
  URL). `lastError` is the code of the last failed call to Yomi Connect (`""` when none);
  it is cleared by the next successful call of the same kind and by any fully successful
  sync. `lastErrorDetail` is Yomi Connect's own machine code for that failure (e.g.
  `internal_error`), or `null` when it sent none or was not reached:

  | `lastError` | Meaning |
  |-------------|---------|
  | `register_failed` | registering with Yomi Connect failed |
  | `lan_address_failed` | no LAN address could be found to hand to Yomi Connect (set `YOMI_ADVERTISE_IP`) |
  | `address_failed` | setting the address at Yomi Connect failed |
  | `config_failed` | fetching the configuration (TMDB key) from Yomi Connect failed |
| `server_too_old` | Yomi Connect refused a signed call (426): this server's API level is below its minimum; update Yomi |
- `scans` lists every started scan (admin scans and the scan loop's), by library id, with
  its `phase`:

  | `phase` | Meaning | `done` / `total` |
  |---------|---------|------------------|
  | `queued` | waiting for another library's scan (one scan runs at a time) | `0` / `null` |
  | `walking` | looking for video files | files found so far / `null` |
  | `probing` | comparing the found files with the database and probing new and changed ones | files handled / files found |
  | `matching` | TMDB matching after an admin scan (the scan loop matches once after all libraries; see `enrichment`) | as `enrichment` while it runs, else `0` / `null` |

  `total: null` means the end is not known yet (show an indeterminate bar).
- `enrichment` is the current or last TMDB matching round: `done` of `total` movies, series
  and series with new episodes.
- `ratingRefetch` is the current or last round of looking up all age ratings again (after
  the rating country changed, or after the upgrade to this version): `done` of `total`
  movies and series (see [Age ratings](https://yomi.watch/docs/configuration#age-ratings)).
- `metadataRefetch` is the current or last round of fetching all titles and overviews
  again after the metadata language changed: `done` of `total` movies and series (see
  [Metadata language](https://yomi.watch/docs/configuration#metadata-language)).

Problem codes, in this order:

| Code | Meaning |
|------|---------|
| `no_libraries` | no library has been added yet |
| `no_tmdb_key` | no TMDB key (own, from Yomi Connect or built in): titles are not recognised |
| `connect_not_registered` | the server is not registered with Yomi Connect (yet); not with a custom URL in effect, and not while no address is set up |
| `connect_server_too_old` | Yomi Connect refuses this server's signed calls because its API level is too old (`lastError` is `server_too_old`); update Yomi. Cleared by the next successful call |
| `certificate_missing` | the server is registered but has no certificate for the TV API yet (not with a custom URL) |
| `certificate_expiring` | the certificate expires within 14 days (or has expired) |
| `transcode_dir_full` | the free space in the transcode folder is below the minimum playback needs |

#### Events

Events are data, not sentences: the admin UI turns `kind` and `data` into text. The
server keeps the newest 500. `itemId`, `libraryId` and `deviceId` are `null` when they do
not apply or the item, library or device is gone.

| `kind` | `data` | ids |
|--------|--------|-----|
| `items_added` | `{count, title?}`: files a scan added; `title` only when that is one movie or episodes of one series | `libraryId` |
| `unrecognized` | `{path, reason}`: a newly added movie, episode or series that is not recognised, written after the TMDB matching that follows the scan (at most 5 per scan). `reason` is `name` when the file name could not be understood (the item was already unrecognised right after the scan) or `no_match` when TMDB found nothing for the title. `path` is the first file (of a series: of its episodes) | `itemId`, `libraryId` |
| `unrecognized` | `{count}`: summary when a scan added more than 5 of those (total count) | `libraryId` |
| `scan_failed` | `{code: "scan_failed"}` | `libraryId` |
| `device_paired` / `device_removed` | `{name, byUser?}`: `byUser` is the username of the user who paired the TV (`POST /web/devices/claim`; absent when an administrator paired it or the user has since been removed) or removed it in the web version | `deviceId` (paired only) |
| `hardware_tested` | `{kind}` (`vaapi`, `qsv`, `nvenc` or `cpu`) | |
| `certificate_renewed` | `{expiresAt?}` (RFC 3339) | |
| `certificate_failed` | `{code: "certificate_failed"}` | |
| `admin_granted` / `admin_revoked` | `{username, byUser}` | a user became / stopped being server administrator, by the administrator `byUser` |
| `pin_locked` | `{profile, device}` (names) | `deviceId` |
| `user_added` | `{username, household}` (names): someone accepted an invitation | |
| `user_removed` | `{username, byUser?}`: `byUser` is the username of the managing user who removed them in the web version | |
| `invitation_created` | `{label, household, byUser?}`: `household` is the name of the new household when the invitation makes one; `byUser` is the username of the managing user who made it in the web version | |

### Error codes

The `code` of an error, with its HTTP status. The constants are in
[`internal/apierr/codes.go`](internal/apierr/codes.go).

Both APIs:

| Code | Status | Meaning |
|------|--------|---------|
| `not_found` | 404 | unknown route, or malformed id in the path |
| `internal_error` | 500 | unexpected server error (details in the log) |
| `invalid_json` | 400 | the request body is not valid JSON |
| `rate_limited` | 429 | too many attempts (pairing request or exchange per address, admin setup per address (an IPv6 address counts per /64), claims at Yomi Connect, user sign-in, invitation acceptance or password link per address); try again in a minute. Also 10 failed sign-ins for one username from one address within 15 minutes (other addresses can still sign in; 50 from all addresses together lock every address), and 5 wrong current passwords per user within a minute (10 wrong passwords of a signed-in user within 15 minutes also sign that session out). Also failed pairing exchanges from all addresses together (60 per minute) and opening invitations or password links (30 per address per minute) |
| `json_required` | 415 | a changing request without `Content-Type: application/json` (admin API; TV API requests with the user cookie) |
| `invalid_credentials` | 401 | incorrect username or password (the same for an unknown username); for `PUT /web/me/password`: the current password is incorrect |
| `invalid_username` | 400 | a username has 2 to 32 characters: `a-z`, `0-9`, `.`, `_` or `-` (upper case is lowered) |
| `username_taken` | 409 | another user already has this username |
| `password_too_short` | 400 | the password has fewer than 10 characters |
| `password_too_long` | 400 | the password is longer than 1024 bytes |
| `password_unchanged` | 400 | the new password equals the current one (a forced change cannot keep a temporary password) |
| `internet_off` | 403 | internet access is off (no address chosen yet, or Yomi Connect without *Reachable over the internet*), so the server only answers local addresses (loopback, private, link-local, 100.64.0.0/10; not in VPS mode: there only loopback is local); the client is outside the home network (see [Ports](https://yomi.watch/docs/network#ports)) |
| `https_required` | 403 | plain http from outside the home network (see [Ports](https://yomi.watch/docs/network#ports)); use https. With an own address, requests on the custom URL's host are exempt (the proxy did the https) |
| `origin_mismatch` | 403 | a changing request on the admin API or the web API, or with a user cookie, without an `Origin` header equal to the request's own origin (see [Origin check](#origin-check)): a page of another site, or of another port or service on the same name, sent it |

TV API:

| Code | Status | Meaning |
|------|--------|---------|
| `unauthorized` | 401 | no, or an invalid or expired, device/session token |
| `invalid_pairing_code` | 400 | pairing code unknown, not approved yet, expired or already used, or the secret of a bound code is missing or wrong |
| `invalid_secret_hash` | 400 | `secretHash` is not base64url (no padding) of a SHA-256 hash |
| `profile_not_found` | 404 | the profile does not exist |
| `wrong_pin` | 403 | PIN missing or incorrect |
| `too_many_pin_attempts` | 429 | 5 wrong PINs on this device (in a browser: by this user) within a minute, or the profile is locked on this device (for this user) after repeated wrong PINs |
| `profile_locked` | 403 | the device is locked to another profile |
| `item_not_found` | 404 | the item does not exist (for `POST /play`: or has no playable file) |
| `invalid_query` | 400 | invalid `kind`, `filter` or `sort` |
| `invalid_paging` | 400 | `offset` or `limit` is not a non-negative number |
| `invalid_progress` | 400 | position or duration invalid |
| `not_playable` | 400 | progress for an item that is not a movie or episode |
| `not_favoritable` | 400 | only movies and series can be favourites |
| `image_not_found` | 404 | unknown image key |
| `invalid_start_position` | 400 | `startSeconds` negative or not a number |
| `age_restricted` | 403 | the title is above the profile's age limit, or has no age rating while the profile has a limit |
| `file_unreadable` | 409 | the file could not be read properly (ffprobe failed, or no video stream) |
| `transcoder_busy` | 503 | too many concurrent video transcodes, or too many playback sessions in total (8) |
| `transcode_dir_full` | 507 | less than 2 GiB free in the transcode folder |
| `ffmpeg_failed` | 502 | ffmpeg exited with an error for this file (also after the retry) |
| `transcoding_off` | 409 | the file can only be played by transcoding the video, and `transcodeVideo` is off |
| `stream_not_ready` | 502 | ffmpeg did not deliver a playlist in time; try again |
| `session_not_found` | 404 | unknown playback session, not of this device and profile, or a wrong key in a stream or subtitle URL |
| `session_stopped` | 404 | the playback session has stopped (or was reaped) |
| `invalid_stage` | 400 | `stage` is not `video` or `audio` |
| `no_heavier_step` | 409 | `/failed`: there is nothing heavier left to fall back to |
| `stream_file_not_found` | 404 | not a playlist or segment name of this session |
| `stream_file_not_ready` | 404 | the segment does not exist (yet) |
| `subtitle_not_found` | 404 | unknown file or subtitle track |
| `subtitle_is_image` | 404 | the track is an image subtitle (PGS, VobSub): burn-in only, no WebVTT |
| `subtitle_conversion_failed` | 502 | converting the track to WebVTT failed |
| `user_unauthorized` | 401 | `/web/...`: no, or an invalid or expired, user cookie |
| `invitation_invalid` | 410 | the invitation is unknown, already used, revoked or expired |
| `password_link_invalid` | 410 | the password link is unknown, already used or expired |
| `wrong_address` | 403 | a web app page, the web API (`/api/v1/web/...`) or the admin screen and admin API on the Yomi Connect LAN name (`lanUrl` of `GET /server`), which is for the TVs only |
| `password_change_required` | 403 | the user must change a temporary password first (`PUT /web/me/password`): the web API, the TV API with the user cookie and the admin API answer this to every other request with that cookie |

Web API (`/api/v1/web/...`, besides `user_unauthorized`):

| Code | Status | Meaning |
|------|--------|---------|
| `not_household_manager` | 403 | the user may not manage the household |
| `user_is_manager` | 403 | the target user may manage the household; only the server admin changes them |
| `user_is_admin` | 403 | the target user is a server administrator; household managers cannot change them |
| `password_confirmation_required` | 403 | the change needs the user's own password first (`POST /web/me/confirm-password`); a confirmation holds 10 minutes for that browser session |
| `device_not_found` | 404 | the device does not exist (for a user: or is not one they may handle) |
| `profile_name_required` | 400 | `name` missing when creating a profile |
| `invalid_profile_name` | 400 | the name must have 1 to 64 characters |
| `invalid_color` | 400 | the colour must be one of `amber`, `green`, `blue`, `purple`, `pink`, `coral`, `lime`, `sand` |
| `invalid_max_age` | 400 | `maxAge` must be an age of `GET /rating-systems` other than `0` and `18`, or `null` (no limit) |
| `invalid_pin` | 400 | a PIN must be exactly 4 digits |
| `invitation_not_found` | 404 | the invitation does not exist, or is already used, withdrawn or expired |
| `invalid_binding` | 400 | the household, profile and `canManage` do not go together: a profile of another household, `canManage` with a profile, or a new household without a name or with a profile |
| `address_not_set` | 409 | no address is chosen yet, so there is no link to give out; choose one in the settings first |
| `pairing_code_unknown` | 404 | the code is unknown here and at Yomi Connect (or has expired locally) |
| `pairing_code_expired` | 404 | the code has expired at Yomi Connect |
| `pairing_code_used` | 409 | the code has already been used (`POST /web/devices/claim`: or another administrator or user has already approved it) |
| `connect_not_registered` | 503 | the server is not registered with Yomi Connect yet |
| `connect_no_address` | 503 | the server has no address at Yomi Connect yet |
| `connect_unreachable` | 502 | Yomi Connect is unreachable or returned an unexpected error |

Admin API:

| Code | Status | Meaning |
|------|--------|---------|
| `vps_fixed` | 409 | the setting cannot be changed in VPS mode: internet access and *Admin screen from outside* are always on, and the address cannot be *Not set up* (see [Hosting on a VPS](https://yomi.watch/docs/vps)) |
| `admin_lan_only` | 403 | the admin screen and the admin API only answer local addresses (loopback, private, link-local, 100.64.0.0/10 for Tailscale; not in VPS mode: there only loopback is local); the client is outside (see [Ports](https://yomi.watch/docs/network#ports)): its address is public, or unknown (`X-Forwarded-For`/`Forwarded` from a proxy not in `YOMI_TRUSTED_PROXIES`, or a trusted proxy without a usable `X-Forwarded-For`), or with an own address the request is on the custom URL's host (through your proxy) |
| `host_not_allowed` | 403 | unknown `Host` for a browser request: the admin screen, the web app, `/api/v1/web/...` or a request with a user cookie (DNS rebinding protection); use the server's IP address or `YOMI_ADMIN_HOSTS` |
| `admin_unauthorized` | 401 | not signed in (no valid user cookie) |
| `admin_required` | 403 | signed in, but the user does not have the server administrator right |
| `already_set_up` | 409 | the first administrator has already been created |
| `cannot_delete_self` | 409 | you cannot delete your own account |
| `cannot_change_own_admin` | 409 | nobody can grant or revoke their own server administrator right |
| `last_admin` | 409 | the last server administrator cannot be deleted or lose the right, and the household that holds the last ones cannot be deleted |
| `invalid_library_kind` | 400 | `kind` is not `movies` or `series` |
| `path_not_absolute` | 400 | the library path is empty or not absolute |
| `path_outside_media` | 400 | the library path is not inside the media folder (also after following symlinks) |
| `path_not_folder` | 400 | the library path does not exist or is not a folder |
| `folder_not_found` | 404 | the folder to browse does not exist |
| `folder_not_readable` | 403 | the folder to browse cannot be read (permissions, or a symlink loop) |
| `path_overlaps_library` | 400 | the library path is inside or around another library |
| `library_exists` | 409 | this folder already is a library |
| `library_not_found` | 404 | the library does not exist |
| `library_scanning` | 409 | the library is being scanned (delete, or a second scan) |
| `scan_unavailable` | 503 | scanning is not available |
| `scan_not_running` | 409 | `POST /libraries/{id}/scan/stop` while the library is not being scanned |
| `item_not_found` | 404 | `assign`, `GET /items/{id}`, `PUT /items/{id}/rating`: no movie or series with this id |
| `invalid_tmdb_id` | 400 | `tmdbId` is not a positive number |
| `tmdb_unavailable` | 503 | TMDB matching is not available |
| `tmdb_no_key` | 503 | no TMDB key configured |
| `tmdb_id_not_found` | 404 | this id does not exist at TMDB |
| `tmdb_failed` | 502 | matching failed; TMDB may be unreachable |
| `invalid_query` | 400 | `GET /items` without `unrated=true` (the only filter so far) |
| `invalid_paging` | 400 | `GET /items`: `offset` or `limit` is not a non-negative number; `GET /events`: `limit` is not |
| `invalid_rating` | 400 | `rating` must be an age of `GET /rating-systems` (`0`, `6`, `7`, `8`, `9`, `10`, `12`, `13`, `14`, `15`, `16`, `17`, `18`) or `null` |
| `not_rateable` | 400 | only movies and series have a rating; seasons and episodes use the rating of their series |
| `profile_not_found` | 404 | the profile does not exist |
| `profile_has_dependents` | 409 | a device is locked to the profile or a user is tied to it, so the profile cannot move to another household |
| `invalid_device_name` | 400 | a device name must have 1 to 60 characters |
| `device_locked_to_profile` | 409 | the device is locked to a profile and cannot move to another household; unlock it first |
| `household_not_found` | 404 | the household does not exist |
| `household_not_empty` | 409 | the household still has profiles or TVs; move or remove them first |
| `last_household` | 409 | the last household cannot be deleted |
| `household_required` | 400 | `householdId` is required when there is more than one household |
| `invalid_household_name` | 400 | a household name must have 1 to 40 characters |
| `invalid_server_name` | 400 | the server name must have 1 to 64 characters |
| `invalid_rating_country` | 400 | `ratingCountry` must be a country of `GET /rating-systems` |
| `invalid_metadata_language` | 400 | `metadataLanguage` must be a TMDB language like `nl-NL` or `en-US` |
| `invalid_tmdb_key` | 400 | the TMDB key is too long or contains whitespace |
| `invalid_custom_url` | 400 | the custom URL is not acceptable (the message says why); also when `addressMode` `custom` has no custom URL |
| `invalid_address_mode` | 400 | `addressMode` must be `unset`, `connect` or `custom` |
| `internet_admin_unavailable` | 409 | the admin screen cannot be opened to the internet: no address is set up, or with Yomi Connect internet access is off |
| `internet_unavailable` | 409 | internet access cannot be set up: not with an own address or without an address, or Yomi Connect gave no LAN name (yet); the body also has a `reason` (see `GET /internet`) |
| `invalid_internet_port` | 400 | the external port must be 1 to 65535 |
| `invalid_hardware_mode` | 400 | `hardwareMode` must be `auto` or `cpu` |
| `invalid_max_transcodes` | 400 | `maxTranscodes` must be a whole number from 1 to 8, or `null` |
| `invalid_upload_speed` | 400 | `uploadMbps` must be a whole number from 1 to 10000 (or `0`/`null` to clear) |
| `hardware_test_unavailable` | 503 | hardware testing is not available |
| `hardware_test_timeout` | 504 | the hardware test took longer than 2 minutes; the previous result stays |

## License

Yomi Server is licensed under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0). If you run a modified version of the server for others over a network, you must
offer them its source code.

The code it shares with Yomi Connect and the TV app comes from two SDKs under the Mozilla Public
License 2.0, which is compatible with the AGPL:
[yomi-connect-sdk-go](https://github.com/yomiwatch/yomi-connect-sdk-go) and
[yomi-sdk-typescript](https://github.com/yomiwatch/yomi-sdk-typescript). The Docker image also ships jellyfin-ffmpeg, which is licensed under the GPL.
