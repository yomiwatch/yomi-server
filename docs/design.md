# Yomi Server: design decisions

Why yomi-server is built the way it is. How to install it is at [yomi.watch/docs](https://yomi.watch/docs), development in [development.md](development.md) and the full API in [api.md](api.md). Update this file when one of these decisions changes.

## The product

Yomi is a free media server for your own movies and series, with apps to watch them: a TV app ([yomi-tv](https://github.com/yomiwatch/yomi-tv), first on Titan OS, where Jellyfin does not run), a web version for computer and phone, and an iOS app. It is meant for people who run a home server (Unraid first, also Synology, any Linux box, a Raspberry Pi, or a rented VPS) and want covers, "Continue watching" and smooth 4K playback for their household, and later for friends and family outside the home.

The pairing service [yomi-connect](https://github.com/yomiwatch/yomi-connect) gives every server a name with a valid certificate and pairs TVs with a short code; its [design.md](https://github.com/yomiwatch/yomi-connect/blob/main/docs/design.md) covers that side. **No video ever goes through Yomi Connect**, and it never learns who watches.

## Architecture

- **Our own server in Go, not Jellyfin's.** Building our own server was the goal from the start. Go is small and frugal and good at managing many ffmpeg processes. The protocol types of Yomi Connect come from its Go client package, so the contract lives in one place.
- **SQLite through a pure-Go driver** (modernc.org/sqlite). The binary is static (`CGO_ENABLED=0`), runs on any Linux distribution, and the image needs no C toolchain. Schema changes are embedded migrations.
- **One binary carries everything.** The admin screen (`web/admin`) and the web version (`web/app`) are Solid + TypeScript + Vite apps, built into `internal/adminui/dist` and `internal/webapp/dist` and embedded with `go:embed`. A committed placeholder keeps `go build` working without Node. Fonts and assets are bundled: the admin screen must work on a LAN without internet.
- **The web version shares its core with the TV app.** The API client, player session and recovery, capability detection, pairing and i18n live in `yomi-tv/src/core`, which `web/app` imports as a sibling folder (`@core`). So the web version always matches the server it is served by, at the cost of CI checking out yomi-tv and yomi-connect next to this repo.
- **English everywhere, Dutch as a translation.** Errors are `{"error": "<English>", "code": "<snake_case>"}`; the apps translate by `code` (generated from `internal/apierr/codes.go`), and the English text is only a fallback.

## Playback

- **HLS with fMP4 segments, made by ffmpeg, the lightest step that works.** fMP4 is needed for H.265 in HLS. Per request the server picks (1) remux, (2) transcode audio only, or (3) transcode video. Converting what could have been copied costs quality and load, so it counts as a failure even when it plays.
- **The app says what it can play.** At every start the client measures its own codecs (`MediaSource.isTypeSupported`, `MediaCapabilities.decodingInfo`) and sends that profile with each play request. The TV trial on Titan OS (Chromium 112) showed it copies H.264, H.265 Main/Main10 up to 4K HDR10, AAC, AC-3, E-AC-3, FLAC, Opus and DTS core, so in practice only TrueHD/DTS-HD audio, AV1 video and burned-in image subtitles need converting.
- **A safety net for browsers that lie.** When playback fails, the client asks for the next heavier step; the server remembers per device which combinations really do not work.
- **Hardware is detected, not configured.** At every start a short trial encode decides between VAAPI, QSV, NVENC and the CPU; the result is shown in the admin screen. The number of concurrent video transcodes is limited (`YOMI_MAX_TRANSCODES` or the setting), and video transcoding can be switched off entirely for weak hardware (then `409 transcoding_off`, while remux and audio conversion still work).
- **Subtitles:** text subtitles go out as WebVTT; image subtitles (PGS, VobSub) can only be burned in, which means a video transcode, and the apps say so.
- **Subtitle providers.** Downloaded subtitles come from an ordered list of providers (today only OpenSubtitles.com), tried in order.
  - A provider that fails (quota, login, unreachable) is skipped for the rest of that run.
  - The OpenSubtitles API key is built into Yomi at build time (`-X main.builtinOpenSubtitlesKey`, from the release secret `YOMI_OPENSUBTITLES_KEY`); `YOMI_OPENSUBTITLES_KEY` overrides it at run time.
  - OpenSubtitles is on by default. An account (user name and password, under Settings → Providers) is optional: without one OpenSubtitles allows only a few downloads a day.
- **Segments (intro, recap, credits, preview)** let viewers skip parts of an episode or movie. Sources are tried in the admin's order: the chapters in the file, then TheIntroDB (on by default; asked with the TMDB id, season, episode and duration, only for matched titles, and used only for a release within 30 s of the file). A segment is certain when it is a named chapter, or from TheIntroDB with enough agreeing submissions for a release within 5 s: a certain recap is skipped by itself, and reaching certain end credits counts the item as watched; intros and the other segments get a Skip button. Segments are stored per file and forgotten when the file is replaced or its match or episode number changes.
- **Audio analysis finds segments the other sources do not have.** Built-in source `audio` (on by default, after TheIntroDB): per season of at least 2 episodes it compares the Chromaprint fingerprints of the episodes' audio (jellyfin-ffmpeg, one ffmpeg at a time at the lowest priority, cached per file) to find intros and credits, and compares the start with the previous episodes for recaps. A segment is certain when several other episodes agree; a certain segment from any enabled source beats an unsure one from an earlier source, so audio also confirms what TheIntroDB is unsure about. It waits while someone watches and does not cover movies.
- **Settings submenu.** Settings has pages General, Providers, Metadata, Subtitles, Segments, Transcoding and Network, at `/admin/settings/<section>`. Providers (TMDB, OpenSubtitles, TheIntroDB) are added, set up and removed in one place, Settings → Providers; the other pages use the ones added.
- **HDR:** HDR10 is passed through to devices that take it. Dolby Vision without an HDR10 base layer is passed through to a TV without Dolby Vision, or transcoded when the step requires it; either way the app gets a warning that colours may be off.
- **Private Network Access.** The TV app is an https page on another origin calling a LAN address, and the TV sends a preflight before every request, segments included. Every `OPTIONS` gets `204` with `Access-Control-Allow-Private-Network` and a 10-minute `Max-Age` before routing, or every segment would cost a round trip.

## Library and metadata

- **Folders, file names, ffprobe.** The admin picks folders inside the media root; the server parses names (title, year, `SxxEyy`) and probes codecs, HDR and tracks. Libraries must lie inside `YOMI_MEDIA_DIR` after symlinks are resolved, so the folder browser can never wander through the whole disk.
- **TMDB for titles, art and age ratings**, images stored locally. The server ships with a built-in key and fetches the current one from Yomi Connect, so a revoked key can be replaced without a release; users may enter their own. Yomi is free, so TMDB's non-commercial terms apply and TMDB attribution is shown.
- **Manual matching by title search**, never by typing TMDB ids: the admin screen is meant for a non-technical household member.
- **Age ratings by country.** A server-wide rating country (NL, US, GB, DE, FR, BE) chooses which certifications are used and which labels are shown. Profiles and items store ages, not labels, so switching countries keeps data valid. A manual rating per title wins over TMDB.

## Accounts, households and profiles

- **One kind of account.** Everyone signs in as a user; a server administrator is a user with an extra right (`is_admin`), not a second account. Only a whole-household user can be admin, nobody can revoke their own right, and the last admin can be neither revoked nor deleted. Passwords are at least 10 characters (PBKDF2-SHA256, 600,000 iterations), with lockouts per source and per username. A forgotten admin password is reset on the console with `yomi-server reset-password`, which forces a new password at the next sign-in.
- **Households** group profiles and devices so several families can share one server without seeing each other. There is always at least one (named "Home" or "Thuis" after the setup language) and it is always shown. The first setup creates the admin, that household, and a profile named after the admin.
- **A user belongs to a whole household or to exactly one profile.** A profile-only user, and a TV that user pairs, can never reach the household's other profiles. One switch per household user, *Manage household*, lets them manage profiles, PINs, age limits, invitations and devices of their own household only, and never give more than they have. Library visibility per household, creating households and that switch stay with the server admin.
- **A PIN is always asked**, also for a profile-only user and a single-profile household, every time an app is opened fresh: a PIN is not set for nothing. A manager's changes in *Manage household* (and locking or removing TVs) need their password again, valid for 10 minutes, so a browser left signed in cannot be used to lift a PIN or age limit.
- **Age filtering happens on the server, on every route** (rows, search, favorites, detail, up next, play). A title above the limit answers as not found, and titles without a rating are hidden from limited profiles.
- **Invitations and password links are shared by people**, not mailed: the server sends no email and Connect stores no accounts. They are single-use, valid for 7 days and revocable.
- **Sessions:** the web version uses an HttpOnly, `SameSite=Strict` cookie (`__Host-yomi_user` on https, `yomi_user` on plain http at home), 30 days with *Stay signed in*, otherwise 12 hours idle. The iOS app gets a bearer token (`yu_`) instead, living 90 days from last use; it never works on the admin API. TVs use their own device and profile tokens.

## One port

- **The admin screen (`/admin/`), the web version (`/web/`) and the TV API (`/api/v1`) share one port, 8098**, which speaks plain http and https on the same socket: the first byte decides (`0x16` starts TLS). At home `http://<ip>:8098/admin/` works without a name, certificate or DNS; TVs and everyone outside use https. 8098 avoids 8096 (Jellyfin, Emby) and 8443 (UniFi and many others), because Yomi runs next to them.
- **One rule for "from outside".** Local is loopback, private, link-local and 100.64/10 (Tailscale); on a VPS only loopback. Behind a proxy, `X-Forwarded-For` is read only from `YOMI_TRUSTED_PROXIES`, and forwarded headers from any other peer count as outside: the rule fails closed. A request from outside must use https (`https_required`), is refused while internet access is off (`internet_off`), and does not reach the admin screen unless *Admin screen from outside* is on (`admin_lan_only`). That switch is off by default and only changeable from home, because a strong password is then the only protection.
- **DNS rebinding:** browser requests are only answered on known names (IP literals, names without a dot, `.local`, the server's own names, `YOMI_ADMIN_HOSTS`). The TVs' bearer API answers on any name, because a token is needed anyway and TVs may be paired by a typed address. The `lan.<id>` name is for TVs only.
- **Cookies are not trusted to SameSite.** Other services on another port of the same name, and other servers under `yomi.direct`, can be the same site. So the TV API never allows credentials in CORS, a changing cookie request must be JSON and carry the request's own `Origin` (`origin_mismatch` otherwise), and the `__Host-` prefix stops a sibling host from planting a cookie.

## Address and Yomi Connect

- **Https is not optional.** The TV app is an https page and may not call an http server (mixed content), so every server needs a name with a valid certificate. Yomi Connect gives it `<id>.yomi.direct` and `lan.<id>.yomi.direct`; the server runs its own ACME client and asks Connect only to set the DNS-01 TXT record, so the private key never leaves the house.
- **Nothing is contacted until the owner chooses.** The address mode starts as *not set up*: no Connect registration and no certificate. The admin then picks *Automatic via Yomi Connect*, *Own address* (an https URL behind their own reverse proxy, such as Nginx Proxy Manager, SWAG or Caddy), or *Later*; the choice takes effect without a restart. VPS mode is the one exception (below).
- **Own address.** The port then speaks plain http to the proxy, which must pass the original `Host`. Requests on that host count as from outside whatever the peer, because the proxy usually sits on the LAN and would otherwise expose the admin screen. Connect's pages only trust a custom URL after the server has proven there, with its key, that it is this Yomi server (`/api/v1/connect-proof`, so the proxy must pass that route).
- **Pairing:** the TV shows a 6-character code (and a QR code to Connect's `/p/<code>`); a signed-in user or admin enters it, and the server claims it at Connect. A typed address with a local code works without Connect. The code is bound to the TV with a secret only the TV knows, so someone who read it off the screen cannot take its place. A TV paired by a profile-only user is locked to that profile.
- **Reachable over the internet: a direct connection, never a relay.** The owner forwards one port in the router and turns it on. Connect then verifies the server answers on the public address before pointing `<id>` at it, while `lan.<id>` keeps the LAN address so TVs at home take the short way. There is **one web address** inside and outside, so one cookie, one home-screen icon, one link; inside it relies on NAT loopback, which the admin screen checks and explains but does not require. Only IPv4: Connect publishes A records only.
- **Turning it off** points the name back at the LAN and makes the port refuse every non-local client, so a forgotten router rule exposes nothing.

## Viewers outside the home

- **At home nothing changes**: the original, always. A viewer outside shares the owner's upload. When the owner fills in their upload speed, remote streams together use at most 80 % of it; a newcomer gets what is left and running streams keep their quality. The client's own measured speed is a second limit. A source that fits is copied; otherwise it is transcoded to 1080p, 720p, 480p or 360p, never refused for bandwidth.
- **One transcode slot stays free for home** (unless the maximum is 1).
- **No upload filled in means no server budget**, not a guessed default, and there is **no manual quality picker**: quality is automatic, and the player only shows what it plays.

## Hosting and packaging

- **Unraid is the main platform**: a Community Applications template (`unraid/yomi.xml`) with host networking, so the server sees its LAN address.
- **Found on the home network over Bonjour.** The server announces `_yomi._tcp` (instance name = server name, TXT `url=<https address>` and `v=1`) so the iPhone app can list it; an admin can turn this off. Multicast DNS needs host networking (as in the Unraid template; a bridged container is not seen), shares UDP 5353 with Avahi, and is off on a VPS, which has no home network.
- **One multi-arch image** (`ghcr.io/yomiwatch/yomi-server`, amd64 and arm64, each built natively) with jellyfin-ffmpeg. A failing arm64 build never blocks the amd64 image Unraid needs. `deploy/compose.yaml` works for Docker Compose and as a Synology Container Manager project.
- **A plain binary** (release tarballs for amd64 and arm64) with a hardened systemd unit and an example env file, using ffmpeg from Jellyfin's apt repository: fewer moving parts than .deb packages, and we do not distribute ffmpeg ourselves. It never runs as root, and its transcode folder (emptied at every start) is a folder only for Yomi.
- **Files are private.** The container drops to `PUID`/`PGID` and the process uses `umask 0077`: the database holds password hashes.
- **Raspberry Pi** (64-bit only): remux and audio conversion work, video transcoding runs on the CPU, 4K does not.
- **A fixed IP is advised.** Connect follows a new LAN address within minutes, but port forwards, `YOMI_ADVERTISE_IP` and bookmarks do not.
- **VPS mode.** When the default-route interface has a public IPv4 and no private one (or `YOMI_HOSTING=public` for NAT clouds), the server registers with Connect at the first start under a public-only name, keeps internet access and *Admin screen from outside* always on, and counts only loopback as local. The first administrator is created through a one-time setup link printed in the log: a random token kept only in memory and gone after setup, so whoever finds the server first cannot take it over. Plain http from outside stays refused. Only servers with root are supported; on a shared seedbox loopback would let other customers in.

## Not done on purpose

- Relaying video through Yomi Connect, now or later.
- Sending email from the server.
- Two-factor authentication or passkeys; roles between administrators (every admin can do everything).
- A manual quality picker, and stepping up quality during a running stream.
- IPv6 for the public address.
- Serving Yomi under a subpath (`https://domain/yomi`).
- 32-bit ARM, Windows and macOS binaries, .deb/.rpm packages, and hardware encoding on the Raspberry Pi.
- Music, photos, live TV, recording and downloads.
