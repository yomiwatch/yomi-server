# Design: Yomi — own media server + TV app (Titan OS first)

Date: 2026-11-21

> **Language decision (2026-11-22):** as of 2026-11-22 all code, docs and user-facing text are English. User-facing errors are translatable via machine codes (`{"error": "...", "code": "..."}`); the TV app localizes them (Dutch first). Screen names in this document are the English UI names; see the glossary at the end for the mapping from the original Dutch names used in earlier design artifacts.

## Why

The owner has a TV running Titan OS. Jellyfin is not available there and never will be. Goal: an own media server plus TV app for watching your own movies and series, with covers and "Continue watching". The app is submitted to the Titan OS store and must later be able to reach other TVs/platforms. The owner explicitly wants to build an **own server** (not reuse the Jellyfin server).

## Goals (version 1)

- Show movies and series from local folders with covers, descriptions, seasons/episodes.
- "Continue watching": progress per profile, per movie/episode; suggest the next episode.
- Multiple profiles within one household, each with their own progress.
- Smooth playback of MKV with H.264 and H.265, in 1080p and 4K, on the Titan OS TV.
- Use **within the home network**.
- TV app suitable for approval in the Titan OS store.
- Easy pairing: the TV shows a code, the user enters it on the server, done.

## Non-goals (version 1)

- Watching outside the home network / sharing with friends (that is version 2, see below).
- Relaying video through the online service — not in version 2 either.
- Music, photos, live TV, recording, downloading/offline.
- Apps for phones or other TV platforms (but: write the code so that this is possible later).

## Anti-goals (would be a failure, even if it works technically)

- A TV app that navigates slowly or choppily with the remote control.
- Needlessly converting video (quality loss, high load) when remuxing would have sufficed.
- A pairing service that sees or relays video, or that becomes expensive as more users join.
- A design that has to be rebuilt for version 2 (friends).

## Prepared for version 2 (friends)

Version 2 adds: inviting friends, deciding per friend which libraries are visible, a direct connection over the internet (port open in the router), transcoding to lower quality depending on upload speed. No relay. That is why version 1 already has:

- Accounts/profiles as real users with their own tokens (not "one shared key").
- Library access per user in the data model (in v1 the default: everything).
- The playback decision takes a maximum bitrate into account (in v1 unlimited).
- The pairing service keeps an address record per server that can later also contain a public address.

## Constraints

- **Server hardware:** PC running Unraid. The server runs as a Docker container; an Unraid Community Applications template is desired. A GPU/iGPU may be present (unknown) — the server detects this itself.
- **Files:** mostly MKV, H.264 and H.265, 1080p and 4K.
- **Titan OS:** apps are hosted HTML5 apps (one URL for everyone), running in Chromium. Submission through the Titan OS Partner Portal with test and production URL, icon and description; QA review takes 2–4 weeks, focused on playback, navigation, deeplinks. No emulator — test on the real TV. Points of attention: remote control key codes, user agent, and if there is a CSP then `*.titanos.tv` must be allowed. Source: docs.titanos.tv.
- **Mixed content:** the TV app runs on https; an https page may not talk to an http server on the home network. So the server must be reachable over https with a valid certificate → pairing service (below).

## Chosen approach

### Considered

- **A. Own server in TypeScript** — one language for everything, shared types; somewhat heavier.
- **B. Own server in Go** — small, frugal, strong at managing many ffmpeg processes; two languages.
- **C. Reuse the Jellyfin server, only an own TV app + pairing service** — fastest, proven; but no own server.

**Chosen: B** (by the owner). C was dropped because an own server is the goal.

### Components

1. **Server** (Go, Docker on Unraid) — repo `yomi-server` (github.com/yomiwatch/yomi-server)
2. **TV app** (TypeScript web app, hosted by the owner) — repo `yomi-tv` (github.com/yomiwatch/yomi-tv)
3. **Pairing service "Yomi Connect"** (small online service in Go, hosted by the owner) — repo `yomi-connect` (github.com/yomiwatch/yomi-connect). It also contains a small Go client package with the API contracts, which `yomi-server` uses as a library so that the contracts live in one place.

## 1. Server

- **Language/storage:** Go; SQLite as the database (pure-Go driver, so the container needs no C toolchain — *designer's choice*).
- **Library:** the user picks folders for movies and series (in the admin screen). The server scans at startup and then periodically + on file changes. File names are parsed (title, year, SxxEyy). ffprobe reads codecs, resolution, HDR, audio and subtitle tracks per file.
- **Metadata:** TMDB (titles, descriptions, covers, backdrops). Images are stored locally and delivered in suitable sizes. Manually correcting a wrong match in the admin screen.
- **Users/profiles:** one admin + profiles in the household; optional PIN per profile (*designer's choice*). Progress per profile per item.
- **Admin screen (design):** same style as the TV app (dark, amber, Inter), responsive for computer and phone. A menu on the left: Overview, Libraries, Profiles, Devices, Settings; server name and version at the bottom. *Overview*: status ("Everything works"), cards for library, now watching, transcoding (detected hardware), pairing service (certificate); a "Busy" list (scanning, TMDB) with progress; a "Recent" list with events and actions (e.g. "match manually" for an unrecognized file). *Devices*: enter the pairing code in 6 boxes (2×3) + "Pair"; list of paired devices with what they can play, status and "Unpair". *Libraries*: per library the type, folder (in the container, e.g. `/media/movies`), count, last scan or scan progress, "Scan now"/"Edit"; an "Unrecognized" list with "Match manually"; explanation of the Unraid folder mapping. *Profiles*: list (color, name, role, lock icon for a PIN) next to an edit panel (name, color, PIN toggle, save/change/delete); the first profile = admin. *Settings*: General (server name, metadata language), TMDB (built-in or own key + mandatory TMDB attribution), Transcoding (hardware acceleration automatic/CPU only, max. concurrent, temporary folder, "Retest hardware"), Pairing service (status, address, certificate). Designs are on the page "Server · admin screen" of the canvas.
- **Admin screen:** web interface that the server itself serves (folders, profiles, entering the pairing code, status). Reachable via the local address.
- **Hardware detection at startup:** check which ffmpeg accelerators are available (Intel QuickSync/VAAPI via `/dev/dri`, Nvidia NVENC, otherwise CPU), with a short trial encode to confirm what really works and how fast. The outcome is stored and visible in the admin screen.
- **Playback via HLS**, generated by ffmpeg, with fMP4 segments (needed for H.265 in HLS). For each playback request the server picks the lightest working step:
  1. **Remux** (video and audio unchanged, only a different container format)
  2. **Transcode audio only** (e.g. DTS/TrueHD → AAC or AC3, depending on what the TV can do)
  3. **Transcode video** (only if the TV cannot handle the video; via hardware if present)
- Seeking to an arbitrary point must work quickly, also when transcoding.
- **Subtitles (v1):** text subtitles (SRT, and ASS/SSA without styling) are delivered as WebVTT. Image subtitles (PGS/VobSub) in v1 only by burning them in, which requires video transcoding (*designer's choice*).
- **Https:** the server requests its own address and certificate through the pairing service and serves the API on it.

## 2. TV app

- **Technology:** TypeScript, a light UI library (Solid or Preact — builder's choice), hls.js for playback via Media Source Extensions, own spatial navigation for arrow keys/OK/back. No heavy framework; TV browsers are slow.
- **Platform layer:** platform-specific things (key codes, user agent, exiting the app, deeplinks) behind one small layer, so that LG/Samsung/Vidaa later only need a new layer.
- **Visual direction (chosen by the owner): A, banner with rows.** A large banner at the top (background, logo, description, buttons), rows below it. No top menu, but a narrow icon bar on the left (profile switch at the top; vertically centered Search, Home, Movies, Series, Favorites; the app icon at the bottom left). When focus moves to the menu, it slides out with labels and the rest of the screen is dimmed. Home screen in two steps: (1) on entry only the last watched title full-screen (background, logo, description, focus on the white "Continue watching" button, without a focus ring), with at the bottom a dimmed sliver of the "Continue watching" row so you can see where down leads; (2) after one press down the hero disappears and "Continue watching" is at the top; the title's background stays visible, strongly dimmed. The active block is 50% of the screen width (960×540), the inactive blocks are the same height in poster format (360×540). All rows (Continue watching, Recently added, …) work this way: the row with focus is at the top (48px from the edge), only the block with focus is wide, rows without focus are dimmed (40%). The block with focus is always at the front of the row; the other blocks slide left or right. The block with focus is always in the same place (content starts 162px from the left edge, so that the outside of the focus ring — 5px thick, 5px gap — falls at 152px: 48px to the right of the profile/app icon, which are 48px from the screen edge). Previous blocks slide left under the semi-transparent menu and stay visible there, strongly dimmed (35%). Logos are the same size in wide and narrow blocks. There is 96px between rows. "Continue watching" row: background images cropped to poster format (2:3); the card with focus expands to a wide block (16:9, same height). Each block shows the title's logo at the bottom (fallback: title as text). Below each block: line 1 the episode title (series) or movie title, line 2 "S1 · E4 · 24 min left" or "Movie · X min left". Dark theme (background and slide-out menu `#0B0D10`), amber accent `#F2B544` (dark text/icons on amber in the background color), Inter, white focus ring outside the block (5px, 5px gap). Text on buttons never spans two lines. Designs: https://claude.ai/artifact/JYdAfNcap5QPYPNZjdmyoV
- **Detail pages (series/movie)** follow the same pattern as the home screen: menu bar on the left (active item amber), full-screen background with hero (logo, info, buttons including a favorite heart) and at the bottom a dimmed preview; one press down shows the rows. Series: a "Season N" row with episodes (large episode number instead of a logo, checkmark when watched, progress); the row starts at the next episode, earlier ones slide left under the menu. Movie: rows "More from your library" and "Recently added". Player: no menu bar, logo at the bottom left above the timeline, name at the top right (series: name + S·E + episode title), back as a round icon at the top left, technical playback info only behind Settings, only a white play/pause button (no focus ring, no 10-second buttons; seeking via left/right on the timeline), on the right "Audio & subtitles" and "Settings".
- **Pairing screen:** app icon + name at the top left, heading "Pair your server", short explanation (admin screen → Pair devices), a 6-character code in separate amber boxes (groups of 3, without confusing characters such as 0/O and 1/I), status "Waiting for your server…" with validity time, a "New code" button and a small "Enter address manually", at the bottom right a pointer to installation instructions.
- **Entering the address manually:** heading "Address of your server" + explanation; large input field (monospace) with amber cursor; status line (explanation / "Connecting to …" / red error message for an invalid address); on-screen keyboard of 10 columns with a–z, 0–9, `. / : -` and shortcut keys `https://`, `.nl`, `.com`, delete-last; on the right an explanation block (https + valid certificate, NPM/SWAG on Unraid, or back to pairing with a code); buttons "Connect" (white) and "Back".
- **Profile selection:** "Who's watching?" with round profiles (letter in dark on a pastel color of its own, lock icon for a PIN), "Add" as a dotted circle, at the bottom which server you are connected to. Focus = a white ring around the profile.
- **Movies / Series overview:** menu bar (active item amber), heading + count, filter buttons (All, Unwatched, Genre ▾, Sort ▾), a 6-column grid that runs to the right margin (~96px), with real posters 248×372 (35px horizontal, 44px vertical spacing) (after one press down: row with focus at the top, next row in full, ~60px of a third row visible). Only the row with focus is bright; all other rows are dimmed to 40%, just like on the home screen. (TMDB poster, no logo on top; progress, checkmark when watched, amber label "New"/"2 new"), title and year (series: number of seasons + next episode) below it (no A–Z quick-jump). Plain background (`#0B0D10`), no backdrop. When scrolling, everything above the row with focus is cut off, so that no remnants (e.g. years) of the previous row remain at the top. The grid does not enlarge on focus (only a white border), so the grid stays calm. Down: focus to the poster below; from the second row the heading and filters slide out of view and the row with focus is at the top (as on the home screen). Up from the top row: to the filters.
- **Favorites:** same structure as the overview (Favorites amber in the menu), movies and series mixed, filters All / Movies / Series / Sort ▾. Adding/removing via the heart on the detail page.
- **Search:** menu bar (Search amber), search field across the full width at the top, on the left an on-screen keyboard (6 columns: a–z, 0–9, space, delete-last, clear-all; key with focus white), on the right the results as posters (4 columns, 248×372) that filter immediately while typing. Without a search term: "Recently added". No result: short explanation. V1 searches by title; searching by actor/genre and voice search later.
- **Player · Audio & subtitles:** panel on the right (640px, app color) over the dimmed picture; sections AUDIO and SUBTITLES, chosen option with an amber checkmark, focus = white row. Image subtitles (PGS) get the warning "video will be transcoded".
- **Player · Settings:** same panel; Quality, Subtitle size, Playback speed, Autoplay (switch), and a PLAYBACK INFO block with what the server is doing (method, video, audio, file, connection) — handy when testing.
- **Screens:** pairing (show code) → choose profile → home screen (rows: Continue watching, Movies, Series) → detail page (movie / series with seasons and episodes) → player (play/pause, seeking, audio and subtitle choice, next episode).


- **Capability detection (owner's idea):** at every startup the app asks the browser what it can do (`MediaSource.isTypeSupported`, `MediaCapabilities.decodingInfo`): H.264, H.265 (profiles/levels), 4K, HDR, AAC/AC3/EAC3, etc. This profile accompanies every playback request.
- **Safety net:** TV browsers sometimes give wrong answers. If playback fails or keeps stuttering, the app automatically requests the next, heavier step. The server remembers per device which combinations really do not work and adjusts the profile accordingly.
- **Progress** is sent to the server regularly while watching and on stopping.
- **Store requirements:** works fully with the remote control, proper error and loading screens, deeplinks according to Titan guidelines.

## 3. Pairing service

- **Purpose:** (a) pair TV and server; (b) give every server its own address and a valid certificate. **No video.**
- **Address:** every server gets a fixed ID and an address like `<id>.s.yomi.watch` (a separate subzone, so that it can be on the Public Suffix List on its own and the main site on `yomi.watch` does not suffer from it — *designer's choice*), with a DNS record pointing to the server's local IP.
- **Certificate:** the server runs its own ACME client (Let's Encrypt) and asks the pairing service to set the DNS-01 TXT record. The private key stays at home.
- **Pairing:** the TV app asks the service for a short code and shows it; the user enters the code in the server's admin screen; the server tells the service "this code is mine"; the TV app (which polls the service) gets the server address back and then connects directly to the server, where a profile/token is obtained.
- **Own address (advanced users):** anyone who has their own domain with a reverse proxy and their own certificate (e.g. Nginx Proxy Manager, SWAG, Caddy) chooses in the admin screen *Settings → Pairing service → Use own address* and enters the https address. The server then does not request its own subdomain/certificate. Pairing with the code keeps working: the pairing service then passes on that own address. An extra advantage: such an address often also works outside the home network (basis for version 2).
- **Without the pairing service:** on the TV's pairing screen there is a small "Enter address manually" at the bottom. The user then types an https address of the server (on-screen keyboard); after that it continues on the server with a profile choice. A safety net if the pairing service is unreachable, and for those who do not want to use an external service.
- **Known risk:** some routers (among others FRITZ!Box, popular in NL) block DNS answers that point to local IP addresses (DNS rebinding protection). This must be detected with a clear explanation for the user (e.g. allow the domain in the router settings).
- **Technology:** Go (same language as the server), small, with DNS at a provider with an API (e.g. Cloudflare) — *designer's choice*. Domain: `yomi.watch` (registered by the owner).

## Public product

Because the app ends up in the Titan OS store, people other than the owner also install the server. Consequences:

- **Certificates:** Let's Encrypt allows about 50 certificates per registered domain per week. Apply for an entry on the Public Suffix List for the pairing domain as early as possible, so that every server subdomain counts separately (*designer's choice*).
- **Abuse:** the pairing service only issues subdomains to servers that register with their own key pair. Limits apply per server and per IP. A DNS record may only point to private IP addresses (in v1), so that the domain cannot be used for phishing (*designer's choice*).
- **TMDB:** the server ships with one application key and periodically fetches the current key from the pairing service, so that a revoked key can be replaced without an update. Users can enter their own key in the admin screen. The app is **free** (owner's decision), so the free non-commercial TMDB terms suffice. TMDB attribution is mandatory in the app and admin screen.
- **No demo server in the app** (owner's decision). If Titan OS needs a server for the review, the testers get access to a test server of the owner (e.g. via "Own address" with a public https address, or a pairing code).
- **HDR/Dolby Vision:** just play HDR10. Dolby Vision without an HDR10 fallback is only transcoded if there is hardware acceleration; otherwise play it with a notice that colors may deviate. No HDR→SDR conversion on the CPU (owner agreed).
- **Name:** the app is called **Yomi**, domain `yomi.watch` (owner's decision).
- **Still open:** TV model and browser version (Philips, the owner is finding this out).

## First step: test on the real TV

Before real building starts, first a short test on the Titan OS TV:
- Does it play H.265 and 4K via Media Source Extensions?
- May an https page call a server on a local IP address? Newer Chromium versions have checks on the local network (Private/Local Network Access).
- Key codes and user agent.

If one of these tests fails, the plan changes substantially, so this test comes before everything.

## TV trial results (2026-11-22, round 1: TV browser, page via GitHub Pages)

Report: `yomi-test/probe/results/2026-11-22-1415-61b1db5f.json` (moved there from `yomi-app/proef/resultaten/`).

- **Browser:** Chromium 112 (Opera TV/OMI base, `armv7l`), user agent contains `TitanOS/3.0`, `Philips, OLED760`. Viewport 1920×1080, pixel ratio 1 — the design at 1920×1080 fits 1-to-1.
- **Public https → LAN https works.** From `https://flowan.github.io` the TV fetched `https://192-168-2-6.local-ip.sh:8443/ping` (HTTP 200) and played videos from the Mac. The router (gateway `192.168.2.254`) did not block the DNS answer pointing to a private IP. **The pairing approach of Yomi Connect (own subdomain pointing to the LAN IP + valid certificate) is thereby confirmed.**
- **PNA preflight:** before *every* request to the LAN (including every HLS segment) the TV sends an `OPTIONS` with `Access-Control-Request-Private-Network: true`. Consequence for the server: answer a preflight on all routes (API, playlists, segments, images) with `Access-Control-Allow-Private-Network: true` and a generous `Access-Control-Max-Age` (e.g. 600 s), otherwise every segment costs an extra round trip.
- **Http to the LAN is blocked** (mixed content), as expected — https is mandatory.
- **Codecs via MSE:** H.264 (up to 4K), H.265 Main and Main10 up to 4K (hvc1 and hev1), VP9 profile 2, AAC, AC-3, E-AC-3, Opus, FLAC and DTS (core) ✓. **Not:** AV1, TrueHD. `decodingInfo` reports H.265 4K60 SDR and 4K24 HDR10 as supported/smooth/power-efficient, and really reads the HDR fields (check "respected").
- **Playback (HLS, fMP4):** all six test videos play, both via **hls.js/MSE** and natively: H.264 1080p (AAC, AC-3), H.265 1080p, H.265 4K SDR, H.265 4K HDR10 (AAC and E-AC-3). Despite `muted` the test tone was audible: the TV's video player ignores `muted` and the sound is really decoded (which variant exactly was not established).
- **HDR:** the media queries `dynamic-range: high` and `video-dynamic-range: high` return `false` (the browser UI runs in SDR). Whether the video layer really shows HDR10 in HDR still has to be confirmed visually.
- **Keys (measured):** Red `ColorF0Red`/403, Green `ColorF1Green`/404, Yellow `ColorF2Yellow`/405, Blue `ColorF3Blue`/406, Back = `Backspace`/8 (so **not** 461). Arrows, OK, Play/Pause and Info were pressed but did **not** reach the page: the TV browser intercepts them itself (presumably its own spatial navigation). **Biggest open risk:** the app needs these keys. The expectation is that the app environment (DevView/store) does pass them on — the DevView round must confirm this before the TV app is built.
- **`navigator.permissions` does not know `local-network-access`** (Chromium 112) — no permission prompt needed.

### Consequences for the design

- **Remuxing suffices for almost all files:** H.264/H.265 (also 4K, 10-bit, HDR10) pass through unchanged; so do AAC, AC-3, E-AC-3, FLAC, Opus and DTS core. **Transcode audio only for TrueHD** (and presumably DTS-HD MA/DTS:X, not yet measured). **Transcode video only for AV1** and for burned-in image subtitles.
- **The TV app plays via hls.js (MSE)** — works for all variants and gives the app control over audio and subtitle tracks.
- **Target platform for the TV app:** Chromium 112 on armv7l. Build target ES2020; no APIs newer than Chromium 112; watch performance on a slow ARM CPU (anti-goal "slow navigation").
- **Key layer (Titan):** Back = keyCode 8, color keys 403–406; arrows/OK/media keys still to be confirmed.
- **Server:** PNA preflight on all routes with caching (`Access-Control-Max-Age`).
- **Still open from the trial:** (1) **DevView round — blocking for the TV app:** do arrows, OK, Play/Pause and Info get through in the app environment? (2) HDR visually, (3) which audio codecs are audible — both later with real files in the app.

## Hosting

- TV app: static hosting (test and production URL, as Titan asks).
- Pairing service: a small VPS or similar; costs a few euros per month.

## Left to the builder

- Project structure; API shape (REST/JSON recommended). *(Framework decided 2026-11-22: **Solid** for the TV app and the admin UI — see [2026-11-22-admin-ui-design.md](2026-11-22-admin-ui-design.md).)*
- Exact HLS segment length, bitrates, ffmpeg parameters.
- Internal design of the scanner and metadata matching.
- Test strategy, with the caveat that playback ultimately has to be tested on the real TV.

## Glossary: original Dutch names → English names

Earlier design artifacts (canvas, mock-ups) use the Dutch names. Use this table to match them.

| Original (Dutch) | English |
|---|---|
| Verder kijken | Continue watching |
| Recent toegevoegd | Recently added |
| Meer uit je bibliotheek | More from your library |
| Koppelen / Koppelscherm | Pairing / Pairing screen |
| Koppel je server | Pair your server |
| Nieuwe code | New code |
| Adres zelf invoeren | Enter address manually |
| Adres van je server | Address of your server |
| Verbinden | Connect |
| Terug | Back |
| Profielen | Profiles |
| Profielkeuze / Wie kijkt er? | Profile selection / Who's watching? |
| Toevoegen | Add |
| Beheer / Beheerscherm | Admin / Admin screen |
| Overzicht | Overview |
| Bibliotheken | Libraries |
| Apparaten | Devices |
| Instellingen | Settings |
| Niet herkend | Unrecognized |
| Zelf koppelen | Match manually |
| Ontkoppelen | Unpair |
| Nu scannen / Bewerken | Scan now / Edit |
| Video omzetten | Transcoding |
| Hardware opnieuw testen | Retest hardware |
| Koppeldienst | Pairing service (Yomi Connect) |
| Eigen adres gebruiken | Use own address |
| Start | Home |
| Films | Movies |
| Series | Series |
| Favorieten | Favorites |
| Zoeken | Search |
| Alle / Alles | All |
| Niet gezien | Unwatched |
| Sorteer | Sort |
| Nieuw / 2 nieuw | New / 2 new |
| Seizoen N | Season N |
| Audio & ondertitels | Audio & subtitles |
| Kwaliteit | Quality |
| Ondertitelgrootte | Subtitle size |
| Afspeelsnelheid | Playback speed |
| Automatisch doorspelen | Autoplay |
| Afspeelinfo | Playback info |
| Server · beheerscherm (canvas page) | Server · admin screen |
