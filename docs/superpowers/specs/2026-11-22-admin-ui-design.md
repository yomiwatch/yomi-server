# Design: Yomi admin web UI (plan 2)

Date: 2026-11-22
Builds on: [2026-11-21-yomi-design.md](2026-11-21-yomi-design.md) (the product design) and the core server (plan 1, merged).
Screens: canvas https://claude.ai/artifact/JYdAfNcap5QPYPNZjdmyoV, page "Server · beheerscherm" (artboards are named in Dutch; see the glossary in the product design and the screen table below).

## Why

The server works, but today it can only be managed with `curl` against the admin API. The owner wants a real admin screen in the browser (`http://tower:8096/admin`) that a non-technical household member could also use: set up the server the first time, add libraries, pair TVs, manage profiles, see at a glance whether everything works. While designing it the owner added three things the core server does not have yet: **multiple administrators**, **households** (so several families can share one server without seeing each other's profiles) and **age limits per profile**.

## Goals

- A browser admin UI served by the server itself on port 8096 under `/admin`, matching the canvas screens, usable on computer and phone.
- A guided first start: account → library → pair a TV.
- Multiple administrator accounts with username and password; each admin manages their own password and sessions.
- Households: profiles and TVs belong to a household; a TV only sees the profiles of its own household.
- Age limits per profile, based on Kijkwijzer ratings from TMDB, with a manual rating per title.
- An Overview that shows what is going on: library counts, now watching, hardware, pairing service/certificate, running work with progress, and a "Recent" list of events with actions.
- All UI text in English with a Dutch translation; server errors are shown via their machine `code`.

## Non-goals

- Access from outside the home network, inviting friends, library visibility per household (that is version 2; the data model is prepared, see Households).
- Roles/permissions between administrators: every admin can do everything.
- Editing metadata beyond match + age rating (no editing titles, posters, descriptions).
- A mobile app; the web UI is responsive instead.

## Anti-goals

- An admin UI that leaks: the admin port must stay protected exactly as today (cookie-only auth, Host check, JSON content-type for changes, rate limits). A TV token must never work on the admin API.
- A kids profile that can still see 16+ titles through some route (search, "Continue watching", series detail, direct item id). Filtering happens on the server, never only in the TV app.
- Losing data when moving to the new model: existing profiles, devices and the existing admin password must survive the migration.
- A first start that leaves someone stuck (no library visible because the Docker folder mapping is missing) without explaining why.

## Constraints

- Everything English (code, docs, UI strings, API); Dutch is a translation catalog. API errors stay `{"error": "<English>", "code": "<snake_case>"}`; the UI translates by `code`.
- The UI must work without internet on the LAN (no Google Fonts or CDNs at runtime): fonts and assets are bundled.
- One binary/container: the built UI is embedded in the Go server.
- Same look as the TV app: dark background `#0B0D10`, surfaces `#15181E`/`#101317`, amber `#F2B544`, Inter. Profile colours (8): amber `#F2B544`, green `#7CC8B8`, blue `#8FB3F0`, purple `#C3A8F0`, pink `#F0A8C0`, coral `#F29B7E`, lime `#B9D77E`, sand `#D8C8A4`.
- Accessible: real buttons/inputs/labels, keyboard usable, dialogs trap focus and close on Escape, text contrast ≥ 4.5:1.

## Approaches

Considered for building the UI:

- **A. Solid + TypeScript + Vite, embedded in the Go binary** — a small single-page app in `yomi-server/web/admin`, built to static files and served by the server via `go:embed`. Talks to the existing JSON admin API. Costs a Node build step (Docker multi-stage) and a `package.json` in the repo.
- **B. Server-rendered Go templates + htmx** — no JS build, everything in Go; but live progress, dialogs, folder picker and the 6-box code input need a lot of glue, nothing is shareable with the TV app, and translation has to live in Go templates.
- **C. Plain TypeScript without a framework** — no dependencies, but you rewrite what a framework gives you, across 11 screens and 7 dialogs.

**Chosen: A, with Solid** (by the owner). Solid was chosen over Preact because the TV app (same framework, decided now) runs on a low-power ARM TV in Chromium 112 where focus moves on every remote key press: Solid updates exactly the changed elements without a virtual DOM. The admin UI has no such performance needs, but using the same framework lets the TV app reuse design tokens, the i18n setup and the API types. *This also settles "Solid or Preact" for the TV app in the product design.*

The work is split into two plans that share this design:

- **Plan 2a — server**: accounts, households, age ratings, TMDB title search, editable transcoding settings, events, status, folder browser, setup changes, `reset-password` command. Fully testable through the API.
- **Plan 2b — admin UI**: the Solid app, embedding, Docker build, translations.

## Screens (canvas artboard → English screen)

| Canvas artboard | Screen | Notes |
|---|---|---|
| BeheerInstellen | First start · 1. Account | server name, username, password + repeat; steps indicator |
| BeheerInstellenBibliotheek | First start · 2. Library | movies/series, folder input + folder browser under `/media`, "Add and scan", added list with scan progress, "Later", "Next: pair a TV" |
| BeheerInstellenTv | First start · 3. Pair a TV | 3 instructions, 6-box code, success message, "Done, go to overview" |
| BeheerInloggen | Sign in | username + password, generic error, "Stay signed in on this device", "Forgot password?" help |
| BeheerOverzicht | Overview | status pill, 4 cards, "Busy" with progress, "Recent" events with actions |
| BeheerBibliotheken | Libraries | per library: kind, folder, count, last scan / progress, "Scan now"/"Stop"/"Edit"; "Unrecognized" with "Match manually"; "Without age rating" with "Set rating"; Unraid mapping hint |
| BeheerBibliothekenToevoegen | Add library (dialog) | kind, folder + browser; folders already in use are marked |
| BeheerTitelBewerken | Edit title (dialog) | file, TMDB match + "Find match", age rating select |
| BeheerProfielen | Profiles | grouped per household (name, TV and profile counts, "Edit household"); rows with age chip, PIN lock, "Edit"; buttons "Add household", "Add profile" |
| BeheerProfielenToevoegen / BeheerProfielenBewerken | Add / Edit profile (dialog) | name, household, age limit, colour (8), PIN toggle; edit: "Change PIN", "Delete" |
| BeheerHuishouden | Edit household (dialog) | name, what is in it, delete only when empty (add = same dialog without contents) |
| BeheerBeheerders | Administrators | list (self marked "You", cannot delete self), "New password", "Delete"; "Add administrator" button |
| BeheerBeheerdersToevoegen | Add administrator (dialog) | username + generated temporary password |
| BeheerApparaten | Devices | pair: 6-box code + household; list with capabilities, household chip, now watching / last active, "Change", "Unpair" |
| BeheerInstellingen | Settings | general (server name, metadata language), TMDB key, transcoding, address/pairing service |
| BeheerAccount | My account | change password (current + new ×2), signed-in sessions with "Sign out" / "Sign out everywhere else", sign out |

Navigation (left, collapses on phone): Overview, Libraries, Profiles, Administrators, Devices, Settings; at the bottom the signed-in user (link to My account) with "Sign out", server name and version.

## Server changes (plan 2a)

### Administrator accounts

- New table `admins(id, username UNIQUE, password_hash, password_salt, must_change_password, created_at, last_login_at)`. Usernames: lowercase `[a-z0-9._-]{2,32}`. Passwords: ≥ 8 characters, PBKDF2-SHA256 600 000 iterations, 16-byte salt (as today).
- Admin sessions move from memory to a table `admin_sessions(token_hash, admin_id → admins ON DELETE CASCADE, created_at, last_seen_at, user_agent, stay_signed_in)`. This fixes "re-login after every restart" and feeds the "Signed in on" list. Cookie as today (`HttpOnly; SameSite=Strict; Path=/admin`); 30 days with "stay signed in", otherwise a browser-session cookie whose server record expires after 12 h without use.
- **Migration:** if the old single admin password exists, it becomes admin `admin` with the same hash (no forced change); the old setting is removed. No password → setup is still pending.
- `POST /setup {serverName, username, password}` — only while no admin exists (409 `already_set_up` afterwards). Signs the new admin in.
- `POST /login {username, password, staySignedIn}`; the error never says which of the two was wrong (`invalid_credentials`). Rate limits stay (per peer IP), plus a per-username limit of 10 failures per 15 min.
- `GET /me`, `PUT /me/password {currentPassword, newPassword}` — revokes the admin's other sessions. `GET /me/sessions`, `DELETE /me/sessions/{id}`, `DELETE /me/sessions?others=true`.
- `GET/POST /admins`, `DELETE /admins/{id}` (not yourself, never the last admin), `POST /admins/{id}/reset-password` → `{temporaryPassword}`; new and reset accounts get `must_change_password`. While set, every admin API call except `/me/password`, `/me`, `/logout` answers 403 `password_change_required`; the UI shows a "choose your own password" screen (same layout as My account → change password).
- Temporary passwords: generated by the server, three short words + two digits (e.g. `lamp-river-stone-71`), from a built-in word list. *(Designer's choice.)*
- **CLI:** `yomi-server reset-password <username>` (run in the container console) prints a new temporary password and revokes that admin's sessions. If no admins exist it says so and suggests opening `/admin` for the first start.

### Households

- New table `households(id, name, created_at)`. `profiles.household_id` and `devices.household_id` (NOT NULL, FK). The migration creates one household **"Home"** and moves all existing profiles and devices into it. The old `profiles.is_admin` loses its meaning (admins are separate now) and is dropped.
- Admin API: `GET/POST /households`, `PUT/DELETE /households/{id}` (delete only when it has no profiles and no devices: 409 `household_not_empty`); profiles and devices carry `householdId`. `POST /devices/claim {code, householdId}` (householdId optional when there is exactly one household). `PUT /devices/{id} {name, householdId}`.
- TV API: `GET /server` returns only the profiles of the device's household; selecting a profile of another household fails like an unknown profile. Moving a device to another household revokes its session tokens for profiles that are no longer in its household.
- **Prepared for version 2:** a household is the unit that friends will be invited as and that gets library visibility. Plan 2 adds nothing for remote access, but the design keeps households independent of devices and the network (no IP/LAN assumptions), so a later `household_libraries` table and invites can be added without reshaping.
- When there is only one household the UI hides the concept (no household select in dialogs, no grouping header on Profiles, no household chip on Devices).

### Age ratings

- Ratings use the Kijkwijzer scale `0 (AL), 6, 9, 12, 14, 16, 18`. Stored per item as `items.rating` (from TMDB, nullable) and `items.rating_override` (set by an admin, nullable). Effective rating = override, else rating. Episodes and seasons use their series' effective rating.
- TMDB: movies `GET /movie/{id}/release_dates` (country `NL` certification), series `GET /tv/{id}/content_ratings` (country `NL`). Fallback: the `US` certification mapped as `G→AL, PG→6, PG-13→12, R→16, NC-17→18, TV-Y→AL, TV-Y7→6, TV-G→AL, TV-PG→9, TV-14→14, TV-MA→16`. Nothing usable → `rating` NULL. Fetched during enrichment and backfilled for items that are already matched.
- Profiles get `max_age` (NULL = no limit, else 6/9/12/14/16).
- **Filtering (server-side, every TV route):** a profile with `max_age` sees an item only if its effective rating is not NULL and ≤ `max_age`. Titles without a rating are hidden for such profiles (owner's choice). This applies to home rows, overviews, search, favorites, item detail, up next, `POST /play` (403 `age_restricted` if someone tries an id directly) and subtitles.
- Admin API: `GET /items?unrated=true` (paged) for the "Without age rating" list; `PUT /items/{id}/rating {rating | null}` sets/clears the override. The override survives re-enrichment.

### Transcoding settings

- **Editable in the admin UI (owner's choice), effective immediately:**
  - `hardwareMode`: `auto` (use the detected hardware) or `cpu` (always software). Stored in `settings.hardware_mode`; the play code reads it per request, so new sessions use it at once (running sessions keep their encoder).
  - `maxTranscodes`: 1–8. Stored in `settings.max_transcodes`; the play Manager's limit becomes adjustable at runtime (lowering it never kills running sessions, it only blocks new ones until below the limit).
  - Precedence: a value set in the admin UI wins over `YOMI_MAX_TRANSCODES`; the env var is the default until the setting exists. `GET /settings` returns both the effective value and where it came from.
- **Read-only:** the temporary folder (`/transcode`). In Docker it must be a mounted folder and is emptied at every start, so the UI only shows it, with a hint that it is changed in the Unraid container settings.
- `GET/PUT /settings` gains `hardwareMode`, `maxTranscodes`, `maxTranscodesSource` (`setting`/`env`/`default`) and `transcodeDir` (read-only).

### Manual matching by title search

- "Match manually" / "Find match" searches TMDB by title, so nobody has to know TMDB ids. `GET /tmdb/search?kind=movie|series&q=&year=` → `[{tmdbId, title, year, overview, posterUrl}]` (max 20, nl-NL with en-US fallback, same key choice and rate limiting as enrichment; errors as codes such as `tmdb_unavailable`, `no_tmdb_key`). The dialog pre-fills the query from the parsed file name and shows the results as a pick list; choosing one calls the existing `POST /items/{id}/assign {tmdbId}`. *(Designer's call: the goal is a screen a non-technical household member can use.)*

### Small decisions

- The household chosen when claiming a local code is stored on the pairing code until the device is created.
- Migrated installs (an admin already exists) get `settings.onboarding_done = true`.
- A title above a profile's age limit is treated as not found (404) on detail routes, so the TV app cannot tell it exists; `POST /play` answers 403 `age_restricted`.
- The "metadata language" select on Settings maps to the existing `language` setting.
- A placeholder `internal/adminui/dist/index.html` is committed so `go build` works without Node; the real build overwrites it.

### Events ("Recent")

- New table `events(id, at, kind, item_id NULL, library_id NULL, device_id NULL, data_json)`. Kinds: `items_added` (count, series/item), `unrecognized` (file), `device_paired`, `device_removed`, `scan_failed`, `certificate_renewed`, `certificate_failed`, `hardware_tested`, `admin_added`, `admin_removed`. Written by scanner, matcher, auth, connect and the admin handlers. Kept: the newest 500.
- `GET /events?limit=` → `[{id, at, kind, data, itemId, libraryId, deviceId}]`. Events carry data, not sentences: the UI turns `kind` + `data` into translated text and actions (e.g. `unrecognized` → "Match manually").

### Status and libraries

- `GET /status` grows to: `ok` (bool) with a list of `problems` (codes), library counts (movies, series, episodes), now watching (device, profile, item title, method), hardware summary, connect state (registered, address, certificate expiry), running work: per library scan progress and TMDB enrichment progress (`done`, `total`).
- Libraries carry `lastScanAt`, `lastScanResult` (counts or error code) and `itemCount`. `POST /libraries/{id}/scan/stop` stops a running scan (the "Stop" button).
- `GET /folders?path=/media/...` → `[{name, path, videoFiles, subfolders, inUse}]`; only inside `MediaDir`, after resolving symlinks; `inUse` when the folder is a library (or inside/around one). Counting stops at 10 000 entries per folder (`videoFiles` then reported as a lower bound).

## Admin UI (plan 2b)

- **Stack:** Solid + TypeScript + Vite, `@solidjs/router`. Source in `yomi-server/web/admin/`; `vite build` writes to `internal/adminui/dist/`, embedded with `go:embed` and served at `/admin/` (static assets with long cache + hashed names; every other `/admin/*` path that is not `/admin/api/` returns `index.html`). The API stays at `/admin/api/v1`.
- **Fonts/assets:** Inter (400/500/600/700) bundled as woff2; icons inline SVG as in the canvas. Strict CSP on `/admin`: `default-src 'self'`, no inline scripts.
- **i18n:** message catalogs `en.json` (source) and `nl.json`; language from `navigator.language` (`nl*` → Dutch, else English) with a switch on My account (stored in `localStorage`). API errors are shown by `code` (`errors.<code>` keys), falling back to the English `error` text.
- **Data:** a small typed API client over `fetch` (JSON, cookie, `Content-Type: application/json` on every non-GET). 401 → sign-in screen; 403 `password_change_required` → change-password screen; 409 `already_set_up`/setup state decides between first start and sign-in.
- **Live updates:** Overview and Libraries poll `GET /status` every 2 s while something runs, every 15 s otherwise; the pairing step polls devices after "Pair". *(Designer's choice; SSE can come later.)*
- **First start flow:** `GET /setup` says whether setup is pending → step 1; after step 1 the admin is signed in and lands on step 2; "Later" skips to the next step or the Overview. Whether onboarding was finished is stored per server (`settings.onboarding_done`), so the steps are not shown again.
- **Dialogs:** add/edit as dialogs over the page (focus trap, Escape, focus returns to the opening button). Destructive actions (delete profile, household, admin, library; unpair) ask for confirmation in the same dialog style.
- **Responsive:** below ~760 px the navigation becomes a top bar with a menu button; forms stack; tables become lists.

## Testing

- Plan 2a: Go tests per endpoint and migration (including migrating a database with the old single password, profiles and devices), filtering tests for every TV route with a limited profile, household isolation tests, CLI test.
- Plan 2b: Vitest + `@solidjs/testing-library` for components and the API client; a small end-to-end smoke test (Playwright, Chromium) against a real server binary for first start → add library → pair (with a fake local code) → sign out → sign in. *(Designer's choice; the builder may trim the e2e set.)*

## Left to the builder

- Exact component structure, state management inside Solid (signals/stores), CSS approach (plain CSS modules or a small utility file; no heavy UI kit).
- Package manager (npm or pnpm) and Node version for the build stage (current LTS).
- Exact event retention and status field names, as long as the UI can render the canvas screens.
- Word list for temporary passwords.
