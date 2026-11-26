# Design: users, web version and friends (version 2)

Date: 2026-11-25
Builds on: [2026-11-21-yomi-design.md](2026-11-21-yomi-design.md) (product design, including "Prepared for version 2") and [2026-11-22-admin-ui-design.md](2026-11-22-admin-ui-design.md) (admins, households, age limits).
Screens: canvas https://claude.ai/artifact/JYdAfNcap5QPYPNZjdmyoV, pages "Webversie" (new), "Server · beheerscherm" (new: Gebruikers, Iemand uitnodigen; changed: Huishouden bewerken) and "Tv-app" (changed: Koppelen). Artboard names are Dutch; the screen table at the end maps them.
Web paths: renamed from Dutch to English (owner, 2026-11-26), e.g. `/inloggen` is now `/login`, `/koppelen?code=` is `/pair?code=`, `/uitnodiging/<token>` is `/invite/<token>`; this document uses the new paths.

## Why

Today Yomi can only be watched on a paired TV in the owner's home. The owner wants two things that turn out to be one project:

1. **A web version** for computer and phone, so people can watch in a browser.
2. **Version 2 (friends and family)**: invite people outside the home, decide per household which libraries they see, let them watch over the internet and pair their own TVs.

Both need the same foundation: **real user accounts** that log in with a username and password and are tied to a household or to a single profile. A friend who has an account can watch in the browser and can pair their own TV without the owner typing codes for them.

The mobile web design is also meant to become the mobile app later (wrapped with web technology such as Capacitor, or rebuilt natively on the same design), so it is drawn as an app: bottom tab bar, full-screen player, safe areas.

## Goals

- **Users** (Dutch UI: *Gebruikers*): accounts with username + password, separate from administrators. Each user belongs to either a whole household or exactly one profile.
- **Invitations**: an admin, or a user who may manage a household, creates a single-use invitation link that the inviter shares themselves (share sheet, copy, QR code, `mailto:`). The invitee picks a username and password.
- **Household management by users**: one per-user switch "Mag beheren" (may manage). Such a user can, inside their own household only: create/edit/delete profiles, set/clear PINs, set age limits, invite users for that household, see and unpair the household's devices.
- **Library visibility per household**, set only by the server admin.
- **Web version** served by the server itself, same origin as the TV API: login, "Wie kijkt er?", PIN, Start, Films, Series, Favorieten, Zoeken, detail, player (audio/subtitles, next episode), account pages (Apparaten, Huishouden beheren, Wachtwoord), invitation accept. Desktop and mobile layouts (see canvas).
- **Self-pairing of TVs**: a logged-in user enters the TV's code (or scans its QR code) and the TV joins their household; for a user tied to one profile the TV is **locked to that profile**.
- **QR code on the TV pairing screen**, two routes: scan inside Yomi (already logged in, so the server is known) or scan with the phone's camera app (opens Yomi Connect, which forwards to a remembered server).
- **yomi.watch entry page** "Naar je server": remembers, in that browser only, which servers were used, and forwards to the server's login. Stores no accounts.
- **Add to home screen** prompt (PWA manifest + install hint) after first login on a phone.
- **Reachable over the internet** (direct connection, port open in the router; no relay).
- **Quality matched to the owner's upload speed** for viewers outside the home.

## Non-goals

- Relaying video through Yomi Connect (not now, not later).
- The server sending email (no SMTP setup, no mail through Yomi Connect). Links are shared by people.
- Logging in a phone by scanning a QR code from another logged-in device (considered, dropped by the owner).
- A native mobile app or app-store release. The mobile web is designed so it can become one.
- Downloads/offline viewing.
- Casting is not built now, but the mobile player **keeps a cast button** as a placeholder (owner's choice) — it may be hidden until casting exists; see "Left to the builder".
- Roles between administrators (unchanged: every admin can do everything).

## Anti-goals (a failure even if it technically works)

- **A profile-only user reaching other profiles** of the household in any way: through the web, through a TV they paired, or through the API.
- **A PIN that can be skipped.** A PIN is always asked, even when a user is tied to that one profile and even when it is the only profile. The owner: "je stelt die niet voor niks in."
- **A household user seeing anything of another household** (profiles, devices, users, progress, libraries not granted).
- **Two addresses for one server in the browser** (double login, two icons, links that only work in one place).
- **The admin screen exposed to the internet.** The admin UI stays on its own LAN port with its own accounts; a user account never works on the admin API and an admin account is not a user account.
- **Yomi Connect learning who watches**: it may know servers and pairing codes, never usernames, passwords or email addresses.
- A TV app that becomes slower because of this work (the shared core must not pull web-only code into the TV bundle).

## Constraints

- Server: Go, SQLite, Docker on Unraid; build context is the folder above the repos (`yomi-server`, `yomi-connect`, and from now on `yomi-tv`).
- Ports (README "Ports"): admin screen **8097** (http, LAN), TV API **8098** (https, the server's own certificate via Yomi Connect or the owner's own address). The web version lives on **8098**, because that is the https origin that will also be reachable from outside.
- The TV API today authenticates with bearer tokens (`yd_` device, `ys_` session) and sends `Access-Control-Allow-Origin: *` because it never uses cookies (`internal/httpapi/cors.go`). Adding cookie auth on the same origin must keep that safe (see Security).
- Front-ends are Solid + Vite + TypeScript (TV app, admin UI); the web version uses the same stack.
- UI text in English with Dutch translation, errors shown via machine `code` (same rule as the admin UI).
- Yomi Connect DNS today points `<id>.s.yomi.watch` at the server's **private** IPv4 address.

## Approaches

The open question was where the web version's code lives and how it shares the TV app's non-UI code (`api/`, `player/`, `caps/`, `pairing/`, `i18n/`).

| | Approach | Trade-off |
|---|---|---|
| **A (chosen)** | Web app in `yomi-server/web/app`; the TV app's non-UI code moves to `yomi-tv/src/core/` and the web app imports it as a sibling folder (Vite/TS path alias), exactly like `yomi-server` uses `../yomi-connect` through `replace`. The server embeds the built web app like the admin UI. | Web version always matches the server it is served by; no package publishing; reuses an existing pattern. A change in `yomi-tv/src/core` can break the server build, so CI must check out both repos. |
| B | Workspace inside `yomi-tv` (`apps/tv`, `apps/web`, `packages/core`); the server downloads a built web zip at Docker build. | One place for all app code, but web and server versions can drift; needs release artifacts and a version check. |
| C | A separate `yomi-web` repo, core copied or published as a package. | A third front-end repo and duplicated or published core. Rejected. |

The owner chose **A**.

## Decisions made with the owner

1. Users are tied to a **household** (→ "Wie kijkt er?" with that household's profiles) or to **one profile** (→ straight into that profile).
2. **PIN always respected**, also for profile-only users and single-profile households. The PIN is asked again every time the app/page is opened fresh; the password login is remembered ("Ingelogd blijven"), the chosen profile lives only as long as the tab/app run. Same as the TV today (`src/state/app.ts`: auto-select only for a single profile *without* PIN; session in memory).
3. A TV paired by a **profile-only user is locked to that profile**: it skips "Wie kijkt er?", can never switch, asks the PIN at every start if the profile has one.
4. A TV paired by a **household user** belongs to the household and shows all its profiles.
5. One switch per household user: **"Mag beheren"**. Rights listed under Goals. Never for profile-only users. **Only the server admin turns it on or off.** A managing user can invite users for their own household but can never give more than they have (no manage switch, no extra libraries, no new household).
6. Profile-only users cannot change their own PIN (otherwise a child removes the parent's PIN). Every user can change their own password.
7. Library visibility, creating/deleting households and the manage switch stay with the server admin.
8. **Invitation links are shared by people**, not mailed by the server. Single use, valid **7 days**, revocable, re-shareable while open. Each invitation has a label ("Voor wie?", e.g. "Oma") to recognise it.
9. Getting to the web app: first time **via the invitation link** (contains the server address), afterwards via **yomi.watch "Naar je server"** or the home-screen icon. No QR login from another device.
10. **Admins and users stay separate accounts.** The owner logs in to the admin screen as admin and has a separate user (e.g. on household "Thuis") to watch.
11. UI wording: **"Gebruikers"** (not "Logins") everywhere.
12. Self-pairing: a user can pair TVs into their own household (profile-locked for profile-only users). Admins can still pair from the admin screen as today.
13. Cast button stays in the mobile player.
14. Build in five parts, each testable before the next (see Parts), in the order listed there.
15. **One server address** inside and outside the home (relies on NAT loopback, checked and explained in the admin screen); the TV still prefers the LAN address.
16. **yomi.watch is the product's marketing website** (not built in this project). Its menu has an **Inloggen** button that links to Yomi Connect's page "Naar je server" at the stable URL `https://connect.yomi.watch/`, which forwards to the entry page `/go` (paths renamed to English for an international app, owner, 2026-11-26). Connect does not answer or redirect `yomi.watch` (owner, 2026-11-26).
17. **No password before self-pairing.** Being signed in is enough to pair a TV into the own household, also when the pairing locks the TV to a profile-only user's profile (owner, 2026-11-26).
18. **Users see and may unpair the TVs they paired themselves** (within their own household), without a password; they cannot lock or unlock them. Managers keep their rights over all household devices, with the password rule below (owner, 2026-11-26).
19. **Several friends at once: a newcomer gets what is left** of the upload budget; running streams keep their quality (owner, 2026-11-26).
20. **No upload speed filled in means no server budget**, as today (no assumed default). The admin field stays empty with a hint that filling it in helps friends. The viewer's own measured speed and the step-down after stalls still apply to viewers outside the home (owner, 2026-11-26).
21. **One transcode slot stays free for home:** viewers outside the home together use at most the maximum minus one (owner, 2026-11-26; with a maximum of 1 they may use it, builder's call).
22. **No manual quality picker:** quality is automatic; the player only shows which quality it plays (owner, 2026-11-26).

## Design

### Data model (server)

New schema version (the builder picks the number). Proposed tables and columns; names are the builder's to refine.

- `users`: `id`, `username` (unique, same rules as admin usernames), `password_hash`, `household_id` (not null, → `households`), `profile_id` (null = whole household; else → `profiles`, must be in `household_id`), `can_manage` (0/1; must be 0 when `profile_id` is set), `created_at`, `last_login_at`, `created_by` (admin id or user id, for the event log).
- `user_sessions`: like `admin_sessions` (token hash, user, created, last seen, user agent, stay signed in).
- `invitations`: `id`, `token_hash`, `label`, `household_id` (null when it creates a new household), `new_household_name`, `new_household_libraries` (or a join table), `profile_id` (null = whole household), `can_manage`, `created_by_admin` / `created_by_user`, `created_at`, `expires_at` (7 days), `used_at`, `revoked_at`, `user_id` (set when used).
- `password_links`: single-use "choose a new password" links for a user, made by an admin or a managing user of that household; same lifetime/sharing rules as invitations (builder picks the lifetime; 7 days like invitations is fine).
- `household_libraries` (`household_id`, `library_id`): which libraries a household sees. Migration: every existing household gets every existing library (nothing changes for current TVs). A new library: the admin chooses which households see it (canvas: "Bij een nieuwe bibliotheek kies je welke huishoudens hem zien"); the default selection is the builder's call.
- `devices`: add `kind` (`tv` | `browser`), `locked_profile_id` (null or a profile in the device's household), `paired_by_user_id` (null when paired by an admin).
- `pairing_codes`: add `profile_id` (for profile-locked pairing) and `claimed_by_user_id`.

Every query that lists or returns items, profiles, progress, favorites, search results or play sessions must filter by the device's household **and** its `household_libraries`; a locked device only ever acts as its locked profile.

### Authentication on the TV API origin (8098)

- **Browser login** (`POST /api/web/login` or similar): username + password (+ "stay signed in") → the server creates a `devices` row with `kind = 'browser'` (household from the user, `locked_profile_id` from a profile-only user) and a `user_sessions` row, and sets an **HttpOnly, Secure, SameSite=Strict cookie** holding the session. The device token never reaches JavaScript.
- From then on the browser uses the **same API as the TV** (profiles of its household, select profile with PIN → session, catalog, play). The middleware accepts either the bearer token (TV) or the web cookie (browser); both resolve to a device. The profile session for the browser lives in memory/`sessionStorage` per tab, so the PIN is asked again on a fresh open.
- Logging out, password change, user deletion or removing the user's household access revokes the user's sessions and their browser devices. TVs a user paired stay paired (they are household devices) unless the builder finds a reason to unpair them; the household manager, the admin, or the user who paired the TV can unpair (decision 18).
- Password hashing, lockout after failed attempts and session handling reuse `internal/admins` (extract the shared parts rather than copy). Lockout shows as "Tijdelijk geblokkeerd" on the Gebruikers page.
- The admin API on 8097 never accepts user cookies or tokens; the web API on 8098 never accepts admin cookies.

### Rights of a managing user over other users (my call, for the owner to check)

Inside their own household a managing user can, for users **without** "Mag beheren": edit (change between whole household and one of the household's profiles), delete, make a Wachtwoordlink, and see/end their browser sessions. They can revoke **any** open invitation for their household, whoever made it. They **cannot** touch other managing users (only the admin can), cannot set "Mag beheren", and cannot move a user to another household. The admin can do all of this for every user, including moving a user to another household (which ends the user's sessions and browser devices; TVs stay with their household).

**Password before changes (owner's decision, 2026-11-26).** Before every change in *Huishouden beheren* (profiles, PINs, age limits, users, invitations) and before a manager locks/unlocks or removes a TV or removes another user's browser, Yomi asks the user's own password (not for the lock that comes with self-pairing, decision 17, and not when a user unpairs a TV they paired themselves, decision 18); after a correct password it is not asked again for 10 minutes in that browser session. The server enforces it (`POST /web/me/confirm-password`, otherwise `403 password_confirmation_required`), so a manager's browser left signed in ("Ingelogd blijven") cannot be used to remove a PIN or lift an age limit and then pick that profile.

### When a profile, household or locked TV changes (my call)

- **Deleting a profile** that has profile-only users or locked TVs: the confirmation lists them, and on confirm those users are deleted and those TVs unpaired (database: `ON DELETE CASCADE` for `users.profile_id`; locked devices removed in the same transaction). A missing locked profile never means "whole household".
- **Deleting a household** stays blocked while it has profiles or TVs (as today); its users and invitations go with it once it is empty.
- **Moving a locked TV** to another household is refused (`device_locked_to_profile`); the admin unlocks it first.
- The admin can **lock a TV to a profile or unlock it** in the device's *Wijzigen* dialog in the admin screen, and choose a profile lock when pairing from the admin screen. A managing user can unlock/lock TVs of their own household in the web version.

### Self-pairing and the TV QR code

- TV pairing screen ("Koppelen"): code + **QR code** + "Scan met je telefoon · met de camera of in Yomi". The text now points to *Apparaten › Tv koppelen* in Yomi.
- The QR code encodes a Yomi Connect URL with the code, e.g. `https://connect.yomi.watch/p/K7MQ2F` (exact path is the builder's). Reason: an unpaired TV does not know its server, so the QR cannot point at it.
- **Route 1, in Yomi** ("Mobiel · QR-code scannen in Yomi"): *Apparaten › Tv koppelen › QR-code scannen* opens the camera (`getUserMedia` + `BarcodeDetector`, with a small JS fallback where `BarcodeDetector` is missing, e.g. iOS Safari); it reads the code from the URL and fills it in.
- **Route 2, camera app** ("Mobiel · QR via camera-app"): the Connect page shows the code and the servers this browser used before (stored in that browser's `localStorage` on the Connect origin), plus a field for another address. Choosing one forwards to `<server>/…/pair?code=K7MQ2F`; the user logs in if needed and presses **Koppelen**. Connect stores no accounts.
- **Claiming**: the server claims the code with Yomi Connect as today (`POST /v1/pair/claim`), with the household of the user and, for a profile-only user, `locked_profile_id`. The local-code flow (address typed on the TV) works the same: the user enters the server's local code in the web version.
- The confirm screen says where the TV goes: "De tv komt in het huishouden Familie Jansen en toont alle profielen daarvan" or "Deze tv wordt vastgezet op je profiel Tom. Bij het starten vraagt hij je pincode."
- Rate limit code attempts per user (codes are short-lived: 10 minutes). Exact limits are the builder's.

### yomi.watch "Naar je server" and installing

- The Connect origin (`https://connect.yomi.watch/`, forwarding to `/go`; one origin with the QR route so the remembered list is shared) hosts "Naar je server"; the yomi.watch website's **Inloggen** links there (decision 16). The page has remembered servers, an address field, and the text that the password is entered on the user's own server, not here.
- **Filling the remembered list (my call):** after accepting an invitation and after each fresh login, the web app passes once through that origin (a top-level redirect, e.g. `yomi.watch/remember?server=<address>&back=<url>`, that only accepts server addresses Connect knows, stores it in `localStorage` and returns). No data beyond the address is sent.
- **Installed app on iPhone:** a home-screen app keeps its storage apart from Safari, and the camera app opens Safari. Accepted: for someone who installed Yomi the in-app scanner (route 1) is the main route; the Connect page after a camera scan says "Heb je Yomi op je beginscherm? Open Yomi en kies *QR-code scannen*", next to the remembered list and the address field.
- After the first login on a phone, the web app shows the "Zet Yomi op je beginscherm" sheet: iOS steps (Deel → Zet op beginscherm), on Android the native install button. "Niet nu" hides it (builder decides for how long).
- The web app ships a manifest and icons from `yomi-tv/assets/brand` (the "Ribbon Y" mark with the fold, `yomi-mark.svg`), and a service worker only as far as installability needs (no offline video).

### Invitations

- Created from: admin screen *Gebruikers › Iemand uitnodigen* (can create a **new household** with a name and libraries, and set *Mag dit huishouden beheren*), or web *Huishouden beheren › Iemand uitnodigen* by a managing user (existing own household only; whole household or one profile).
- A new household has no profiles yet, so an invitation for it is always for the whole household; with "Mag beheren" the invitee creates their own profiles.
- Result: link (`<server address>/invite/<token>`), **Kopiëren**, **Delen** (Web Share API), **QR-code tonen**, **Mailen** (`mailto:` in the user's own mail app). Listed as "Uitnodiging open · nog N dagen" with *Link opnieuw delen* and *Intrekken*.
- Accepting: shows who invited, the server name, the household/profile; the invitee chooses username + password (minimum length: the admin UI uses 8 for admins; the canvas shows 10 for users — builder aligns them, at least 10 for accounts that are reachable from the internet). Then they are logged in.
- "Wachtwoord vergeten?": ask whoever invited you; they make a **Wachtwoordlink** (same mechanism as an invitation).

### Web app (`yomi-server/web/app`)

- Served on 8098 at the root path (builder may choose a prefix, but the invitation and pairing URLs must be stable). The TV API stays where it is.
- Shared code from `yomi-tv/src/core` (API client, player session/recovery/timeline/tracks, capability detection, pairing flows, i18n and generated error codes). Moving it must not change the TV app's behaviour or bundle size meaningfully; the TV app imports the same code from its new place.
- Desktop layout: top menu (Start, Films, Series, Favorieten), search field, profile avatar; banner and rows (wide "Verder kijken" cards, poster rows); detail with seasons/episodes; player with audio/subtitle menu and next episode; account area with Apparaten, Huishouden beheren (only with "Mag beheren"), Wachtwoord, Uitloggen.
- Mobile layout: bottom tab bar (Start, Films, Series, Zoeken, Favorieten), profile top right, landscape player with cast button, same account pages as full screens.
- Browsers decode less than the TV (e.g. Chrome/Firefox often no HEVC). The existing capability detection and play decision handle this; expect more transcoding.

### Admin screen changes

- New menu item **Gebruikers** (all admin screens): users grouped by household with the household's libraries; per user: whole household / profile, last active, *Mag beheren* (disabled for profile users and open invitations), *Wachtwoordlink*, *Verwijderen*; badges *Uitnodiging open* and *Tijdelijk geblokkeerd*.
- **Iemand uitnodigen** (admin version) with new-household option.
- **Huishouden bewerken** gets "Bibliotheken die dit huishouden ziet" and a "N gebruikers · bekijken" link.
- Devices list shows whether a TV is locked to a profile and who paired it.

### Reachable over the internet (part 3)

What is decided: direct connection, the owner opens a port; no relay; the address record in Yomi Connect can hold a public address (prepared in v1); the owner's own domain (NPM/SWAG/Caddy) keeps working.

**One address for everything (owner's decision).** When internet access is on, the server's single web address points at the public IP, and the web version, invitation links, password links and pairing all use it: one login cookie, one "Ingelogd blijven", one home-screen icon, one entry in the remembered list. Inside the home this relies on the router's **NAT loopback** (hairpin); the "Bereikbaar via internet" check tests it and warns, in plain words, when it fails (with the options: router setting, or the owner's own address). The **TV keeps trying the LAN address first** (it only stores a server URL; the Connect address record keeps the LAN IP next to the public one) and falls back to the public address, because LAN is faster and the TV is not affected by cookies.

The builder decides how Connect serves this (e.g. the existing `<id>.s.yomi.watch` name switching to the public IP when internet access is on, with the LAN address given to TVs separately, or a new name that the certificate also covers). Constraint: links made before internet access was switched on must keep working after (or the switch-over must say clearly that open invitations are re-issued); invitations live 7 days, so re-issuing is acceptable.

The admin screen gets a "Bereikbaar via internet" section in Instellingen: turn on, which external port, and a live check (via Yomi Connect) whether the port is reachable from outside and whether NAT loopback works, with a plain explanation when not. With the owner's own address nothing extra is needed. Until this part is built, everything from parts 1–2 works only inside the owner's home.

Hardening that comes with exposure: rate limits on login, invitation, password-link and pairing endpoints; lockout; no user enumeration in error messages; Host check for the TV/web origin; security headers on the web app.

### Quality matched to upload speed (part 5)

What is decided: the play decision takes a maximum bitrate (the v1 design planned this, but it was not built; part 5 adds it). An admin setting for the home upload speed (Mbit/s, optional: not set = no server budget, decision 20), a per-session limit for viewers outside the LAN derived from it and from the remote streams already running (a newcomer gets what is left, decision 19), plus the client's measured bandwidth (measured by the shared player from hls.js fragment loads) sent with the play request; the server transcodes to a lower rung when the source does not fit. Remote transcodes leave one slot free for home (decision 21). No manual quality picker (decision 22). Within the LAN nothing changes. Exact ladder and division between streams are the builder's (see the part 5 plan).

## Parts (build order)

1. **Users and invitations (server + admin screen)**: tables, auth, invitations, password links, household libraries, Gebruikers page, admin invitation, Huishouden bewerken changes, filtering by household libraries. Testable with the API and admin UI.
2. **Web version**: move core to `yomi-tv/src/core`, build `web/app`, login, PIN, browse, player, account pages, invitation accept, managing household, PWA bits. Docker/CI take `yomi-tv` along.
3. **Reachable over the internet**: one public address, port and NAT-loopback check, hardening, TV LAN-first fallback. From here friends outside the home can accept invitations and use the web version.
4. **Self-pairing and QR**: claim with user household/profile lock, locked devices on the TV, QR on the TV screen, in-app scanner, Connect route and "Naar je server" on yomi.watch (changes in `yomi-connect` and `yomi-tv`).
5. **Quality by upload speed**.

(Order agreed with the owner: internet access moved before self-pairing so friends can test early.)

## Left to the builder

- Table/column/route names, schema version number, exact URLs (`/invite/…`, `/pair?code=`, Connect's `/p/…`).
- Default library selection for a new library and lifetime of password links.
- Whether the cast button is hidden until casting works or shown disabled.
- How long "Niet nu" hides the home-screen sheet.
- Rate-limit numbers and lockout window (reuse the admin values where sensible).
- QR scanning library for browsers without `BarcodeDetector`.
- Whether yomi.watch's "Naar je server" lives on `yomi.watch` or on the Connect origin (one origin, shared remembered list).

## Screens

| Canvas artboard | What |
|---|---|
| Web desktop · inloggen / Mobiel · inloggen | Log in on the server |
| Web desktop · wie kijkt er? / Mobiel · wie kijkt er? | Profile choice (household user) |
| Mobiel · pincode (gebruiker met één profiel) | PIN, also for profile-only users |
| Web desktop · start / Mobiel · start | Home: banner, Verder kijken, Recent toegevoegd |
| Web desktop · detail serie / Mobiel · detail serie | Series detail with seasons and episodes |
| Web desktop · speler / Mobiel · speler (liggend) | Player |
| Web desktop · apparaat koppelen en mijn apparaten / Mobiel · tv koppelen (na QR-code) | Self-pairing and own devices |
| Mobiel · QR-code scannen in Yomi | In-app scanner |
| Mobiel · QR via camera-app (Yomi Connect) | Connect page after camera scan |
| Mobiel · yomi.watch, naar je server | Entry page, remembered servers |
| Mobiel · zet Yomi op je beginscherm | Install sheet |
| Web desktop · huishouden beheren / Mobiel · huishouden beheren | Managing user: profiles and users |
| Web desktop · iemand uitnodigen (venster) / Mobiel · iemand uitnodigen (link delen) | Invitation by a managing user |
| Web desktop · uitnodiging accepteren / Mobiel · uitnodiging accepteren | Accept invitation |
| Beheer · gebruikers | Admin: all users |
| Beheer · iemand uitnodigen (venster) | Admin invitation, incl. new household |
| Beheer · huishouden bewerken (venster) | + libraries per household |
| Koppelen · eerste keer openen (code en QR-code) | TV pairing screen with QR |
