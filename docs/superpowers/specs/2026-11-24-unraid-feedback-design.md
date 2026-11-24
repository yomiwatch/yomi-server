# Unraid test feedback — design

Date: 2026-11-24. Source: the owner's first install on a real Unraid server
(image `yomi-server:unraid-check`), plus a diagnosis run that reproduced each
finding. Branch: `unraid-check` (already has: cross-compiling Dockerfile,
template fixes, database 0600, default ports 8097 admin / 8098 TV with a clear
"port in use" error).

## Why

Yomi is meant to be the media server people install next to (or instead of)
Jellyfin on a home server. The first real install showed that the first ten
minutes feel unfinished: a server that phones home before you asked, a
folder picker that drowns you in folders, progress that doesn't move, pages
that feel slow, and small visual bugs. Goal: a first start that is calm,
explicit and fast.

Non-goals: new features beyond the findings; TV app changes (another agent
owns yomi-app; the TV app gets full URLs from Connect, so nothing changes
there).

## Decisions (owner)

1. **Address/pairing off by default.** No Yomi Connect registration and no
   certificate request until the admin chooses. First start becomes
   Account → Library → **Address** → TV. The address step offers
   *Automatic via Yomi Connect* (pre-selected), *Own address* (https URL),
   or *Set up later*. Later skips the TV step; Overview's pairing card then
   says "Not set up" with a link to Settings.
2. **Age ratings by country.** A server-wide *rating country* (setting) picks
   whose certifications are used and which labels the UI shows. Default at
   first start follows the chosen language (nl → NL, en → US). Ratings come
   from TMDB per country.
3. **Autocomplete off** on every input except the sign-in form (username /
   current-password stay, for password managers). New-password fields use
   `autocomplete="new-password"`.
4. **Households:** always show the default household (also when it is the
   only one); its default name follows the setup language ("Thuis"/"Home")
   and it can be renamed. (Reverses the earlier "hide when single" ruling.)
5. **Settings:** the Save button only appears when something changed, in a
   fixed bar at the bottom ("You have unsaved changes" · Discard · Save).
   The separate "Save address" button goes; the address saves with Save.
6. Remove the tip "give profiles without a limit a PIN…".
7. The "Following the Kijkwijzer…" sentence becomes country-neutral (see 2).

## Findings and fixes

| # | Finding | Cause (diagnosis) | Fix |
|---|---|---|---|
| F1 | Two borders on focused inputs | global `:focus-visible` outline + `.input:focus-visible` border colour | one indicator for inputs: accent border + 1px inset ring, no outline; other controls keep the outline |
| F2 | Folder browser lists everything, endless scroll, vague | row click = choose + open; `.folder-list` has no height limit; server walks every subtree for counts | new flow below (Folder picker) |
| F3 | "Use this folder" does nothing | sets the value that opening already set; no feedback | part of the new flow |
| F4/F7 | Scanning but no progress (Overview, Libraries "Scan now") | 0 % during the walk; queued scans missing from `/status.scans`; progress cleared during enrichment | scan phases in `/status` (contract below); UI shows phase + determinate or indeterminate bar everywhere a scan shows |
| F5 | Recent says "1 hour ago" | server is correct (UTC); the Unraid clock is most likely an hour off | UI computes relative times against server time (`now` in `/status` and `/events`); future times clamp to "just now" |
| F6 | Danger button text invisible on hover | `.btn-danger:hover` colour beats `.btn-solid` text colour | solid danger keeps `--on-accent` text on hover; disabled rule scoped to non-solid |
| F8 | Fields jump when an error appears (everywhere) | error line only rendered with an error; `.form-row` aligns bottoms | reserve the error line (fixed min-height slot, `aria-live` kept); `.form-row` aligns tops |
| F9 | Pages slow | admin port opens only after the hardware test + Connect sync (up to 15 s); serial `/setup` → `/me`; duplicate `/status` + `/settings`; 8 font files; no compression | listeners first, hardware test and Connect in the background; one `GET /session`; shared status/settings; Latin font subset only (drop latin-ext, keep 400/600/700 unless 500 is used); gzip for text assets (precompressed at build or cached) |

### Folder picker (F2/F3)

- The field shows the chosen path with a **Browse** button; browsing opens
  the picker below the field (inline in setup step 2 and the library dialog).
- In the picker a row click **opens** the folder (never chooses it). The
  header shows the breadcrumb, the current folder's own contents
  ("12 folders · 3 video files here") and **Use this folder**.
- *Use this folder* sets the field, closes the picker, shows "Chosen:
  /media/movies" next to the field and moves focus to the next action
  (Add and scan / Save). Disabled with the existing "In use" hint on overlap.
- The list has a fixed height (about 360 px, scrolls inside) and a **filter**
  box (server-side `q`, case-insensitive substring) so huge folders stay
  usable. Up to 1000 rows; beyond that a note says to filter.
- No recursive counting. Per row only the name and whether it has
  subfolders; the current folder's direct counts come with the listing.

### Address step and Connect off by default (decision 1)

- New setting `addressMode`: `"unset" | "connect" | "custom"`.
  - Fresh install: `unset`. Upgrade: `connect` if the server is already
    registered with Connect (identity stored), `custom` if a custom URL is
    stored; otherwise `unset`. `YOMI_CUSTOM_URL` in the environment forces
    `custom` (read-only, as today).
- While `unset`: no Connect calls, no ACME, the TV port is not opened, and
  `/status` reports no Connect problem (a new neutral state "not set up").
- Choosing `connect` or `custom` (setup step 3 or Settings) takes effect
  **without a restart**: Connect registration and the TV listener start in
  the background; status shows the progress ("Requesting certificate…").
- Settings → Address and pairing offers the same three choices plus the
  URL field; switching back to *Not set up* asks for confirmation (paired
  TVs can't connect until it is set up again).
- Setup step 4 (TV) only appears when step 3 chose an address.

### Ratings by country (decision 2)

- Setting `ratingCountry` (ISO 3166-1 alpha-2). Supported at first: NL
  (Kijkwijzer), US (MPA + TV Parental Guidelines), GB (BBFC), DE (FSK),
  FR (CNC/CSA), BE (Kijkwijzer-based). Each system maps its labels to an
  age 0–18; profiles keep storing a maximum age and items an age, so
  existing data stays valid (migration widens the CHECK constraints to the
  union of the systems' ages).
- `GET /rating-systems` is the single source for labels: `[{country, name,
  levels: [{label, age}]}]`. The UI shows the selected country's labels for
  profile limits, the Edit title rating and the unrated list; a stored age
  that has no exact label shows the nearest lower label.
- Changing the country re-fetches ratings in the background (an
  enrichment pass over matched items); manual ratings stay (they are ages).
- Copy becomes neutral: "Uses the age ratings of {country}. This profile
  doesn't see titles above this age, nor titles without a rating."

## API contract (so server and UI work can run in parallel)

- `GET /session` → `{setUp, onboardingDone, admin: {…} | null,
  mustChangePassword}` (replaces the startup `GET /setup` + `GET /me`
  sequence; those stay for compatibility).
- `GET /status` adds `now` (RFC 3339 UTC), `hardware: null` while the first
  test runs (plus `hardwareTesting: true`), `connect.state`:
  `"not_set_up" | "starting" | "registered" | "error"`, and
  `scans: [{libraryId, phase: "queued"|"walking"|"probing"|"matching",
  done, total|null}]` for **every** started scan (walking: `done` = files
  found so far, `total` null).
- `GET /events` adds `now`.
- `GET /settings` / `PUT /settings` add `addressMode` and `ratingCountry`;
  `PUT` with `addressMode` + `customUrl` applies immediately.
- `GET /rating-systems` as above.
- `GET /folders?path=&q=` returns `{path, parent, folders: [{name, path,
  hasSubfolders, inUse}], videoFiles, subfolders, truncated}`.
- New error codes go through codes.go + README as usual.

## Work split (parallel, like before)

- **S1 server — startup & address:** listeners first, background hardware
  test and Connect, `addressMode` incl. migration/upgrade rules and live
  apply, `connect.state`, `/session`, `now`, gzip.
- **S2 server — scans, folders, ratings, households:** scan phases in
  `/status`, `/folders` with `q` and no recursion, `ratingCountry` +
  `/rating-systems` + mapping + migration + background re-fetch, default
  household name from setup language.
- **U1 UI — first start & settings:** address step (step 3) and conditional
  TV step, Settings address section (3 choices) and the sticky save bar,
  Overview pairing card "not set up", rating country select in Settings.
- **U2 UI — libraries & profiles:** folder picker, scan phase display
  (Overview, Libraries, Setup), households always visible, rating labels
  from `/rating-systems`, profile copy, remove PIN tip.
- **U3 UI — polish & speed:** F1, F6, F8 (all forms), autocomplete rule,
  server-time relative times, `/session` at startup, shared status/settings,
  fonts.

UI groups code against the contract with mocked responses; after the
server groups merge, an end-to-end pass (Playwright, real server) checks
the whole first start. Owner re-tests on Unraid with a new image.

## Left to the builder

Exact copy (en + nl, natural Dutch), the indeterminate bar's look (match
existing tokens), gzip strategy, which TMDB fields hold each country's
certification, and the nearest-label rule details.
