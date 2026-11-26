# Self-pairing and QR (part 4) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A signed-in user pairs a TV into their own household (locked to their profile when they are a profile-only user) by typing the TV's code or scanning its QR code, in Yomi or with the phone's camera app through Yomi Connect; locked TVs go straight to their profile and never switch; Yomi Connect gets the "Naar je server" entry page and the remembered-servers list.

**Architecture:** The server already stores a pairing target with household, profile lock and claiming user (`auth.PairingTarget`, schema v12) and the admin claim route uses it; part 4 adds the same claim for users on the web API (`POST /api/v1/web/devices/claim`) with per-user limits. The TV shows a QR code with `https://connect.yomi.watch/k/<code>` next to its code and, on a locked device, skips "Wie kijkt er?". Yomi Connect serves three small server-rendered pages on its own origin (`/k/<code>`, `/naar-je-server`, `/onthoud`) that keep the remembered servers in that origin's `localStorage`; the web app passes through `/onthoud` once after a fresh sign-in. The web app gets the "Tv koppelen" card, the `/koppelen?code=` landing and an in-app scanner (`getUserMedia` + `BarcodeDetector`, lazy `qr-scanner` fallback).

**Tech Stack:** Go (yomi-server, yomi-connect: `net/http`, `html/template`, `embed`), SQLite; Solid + Vite + TypeScript + vitest (yomi-tv, `web/app`, `web/admin`); vanilla ES modules + `node --test` for Connect's page scripts; `qr-scanner 1.4.2` (new, `web/app`, lazy chunk).

**Spec:** `/Users/jesse/dev/yomi/yomi-server/docs/superpowers/specs/2026-11-25-users-web-friends-design.md`. Binding: Goals (self-pairing, QR, yomi.watch), Decisions 3, 4, 9, 12, 16–18 (owner answers to this plan's questions, 2026-11-26), Anti-goals, "Data model" (devices/pairing_codes), "When a profile, household or locked TV changes", "Self-pairing and the TV QR code", "yomi.watch 'Naar je server' and installing", Parts item 4, Screens. Conventions and rulings from `docs/superpowers/plans/2026-11-26-{users-part1,web-part2,internet-part3}{,-followups}.md` apply (cookie `__Host-yomi_user`, password confirmation, code sections, `byUser` in events, `webLimitedN`, `clientKey`).

Work directly on `main` in `yomi-server`, `yomi-tv` and `yomi-connect` (owner's instruction). Commit after each task, in the repo the task names. Never commit a changed `internal/webapp/dist/index.html` or `internal/adminui/dist/index.html` (build placeholders). Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Nothing is deployed by the implementer: Task 12 lists the owner's steps.

## Already built (do not re-plan)

Verified on `main` (2026-11-26):
- Schema v12: `pairing_codes.profile_id` (→ profiles, CASCADE), `pairing_codes.claimed_by_user_id` (→ users, CASCADE), `devices.paired_by_user_id` (no FK). `devices.locked_profile_id` (v11, CASCADE). Schema v13: `user_sessions.confirmed_until`.
- `auth.PairingTarget{HouseholdID, ProfileID, UserID}`; `(*auth.Service).Approve(ctx, code, t)` (local codes), `RecordConnectClaim(ctx, code, expires, t, secretHash)`, `Exchange` copies profile → `locked_profile_id` and user → `paired_by_user_id`, and refuses a code whose profile has left the household. `LockDevice`, `UpdateDevice`, `MoveDevice` (refuses locked: `ErrDeviceLocked`).
- `httpapi.Connect.Claim(ctx, code, auth.PairingTarget)`; admin `POST /admin/api/v1/devices/claim {code, householdId?, lockedProfileId?}` (local first, then Connect, error mapping in `admin_manage.go:claimDevice`).
- Admin UI: devices list shows lock and "who paired" (`Devices.tsx` `lockText`/`pairedByText`), `DeviceDialog` lock select, `PairForm` profile lock.
- Web API: `GET/DELETE /api/v1/web/devices[/{id}]`, `PUT /api/v1/web/devices/{id}` (manager + confirmed: lock/unlock), `requireUser`, `requireManager`, `requireConfirmed`, `webLimitedN`, `newWindowLimiter`.
- Web app: account pages (`src/account/Devices.tsx`), `askPassword`/`PasswordPrompt` (retries a `change` call after 403 `password_confirmation_required`), install sheet (`src/pwa`), guard `guardTarget` in `src/router.tsx`.
- Part 3 headers: web pages carry `Permissions-Policy: camera=(self), …`; web CSP has `worker-src 'self' blob:`.
- QR generator `web/shared/qr.ts` (`qrMatrix`, `qrPath`, `maxBytes = 213`), imported as `@shared/qr` by `web/admin` and `web/app`.

## Calls made in this plan (the spec leaves them to the builder)

- **C1 Origin of the entry pages:** everything lives on the Connect origin `https://connect.yomi.watch`: `/k/<code>` (QR route), `/naar-je-server` (entry page), `/onthoud?server=&terug=` (remember pass), `/` redirects to `/naar-je-server`. One origin, so the camera-app route and the entry page share one remembered list. **Owner decision 16:** yomi.watch is the marketing website (not built here); its menu's "Inloggen" links to `https://connect.yomi.watch/naar-je-server`, so that path is a stable, documented URL (Connect README "Pages"). Connect does not answer `yomi.watch`.
- **C2 URLs:** web claim `POST /api/v1/web/devices/claim {code}`; landing `/koppelen?code=K7MQ2F` (stable, public in the sense that it survives sign-in) which replaces itself with `/account/apparaten?code=K7MQ2F`.
- **C3 Scanner fallback library:** `qr-scanner 1.4.2` (MIT), imported lazily only when `BarcodeDetector` lacks `qr_code` (iOS Safari, Firefox). Measured: `qr-scanner.min.js` 5.7 KB gzip + `qr-scanner-worker.min.js` 10.2 KB gzip = **~16 KB**, decoding in a Web Worker made from a Blob (allowed by `worker-src blob:`), so the camera preview stays smooth. Rejected: `jsqr 1.4.0` (only an unminified 257 KB / 57 KB gzip UMD build, decodes on the main thread), `@zxing/library` (12 MB unpacked), `barcode-detector`/`zxing-wasm` polyfills (~1 MB wasm).
- **C4 One QR generator:** `web/shared/qr.ts` moves to `yomi-tv/src/core/qr.ts` (it imports nothing, so it passes the core boundary test); the TV, `web/app` and `web/admin` import `@core/qr`; `web/shared` is removed.
- **C5 Pairing limits (per user):** 5 claim attempts per minute and 10 failed claims (unknown/expired/used code) per hour, keyed by user id, answer `429 rate_limited`. Below Connect's own 20 failed claims per hour per server, so one user cannot use up the server's budget alone. Codes stay valid 10 minutes (unchanged).
- **C6 No password confirmation for claiming (owner decision 17):** the claim route needs a signed-in user only (`requireUser`), also when the claim locks the TV to a profile-only user's profile. The per-user limits (C5) are the only brake. Locking/unlocking afterwards and a manager's unpair keep `requireConfirmed`.
- **C7 User claims only fresh local codes:** a user's claim of a local code uses a new `ApprovePending`, which refuses a code that is already approved (`409 pairing_code_used`), so a user cannot redirect a TV the admin or another user just approved. The admin keeps `Approve` (may re-approve).
- **C8 No lock choice when a manager pairs in the web:** the TV joins the household; the manager locks it afterwards in the devices list (existing). Profile-only users always lock to their profile.
- **C9 Locked TV:** `GET /api/v1/server` gains `lockedProfileId` (null or the id). The TV then never shows "Wie kijkt er?": no PIN → selects the profile; PIN → the PIN screen as the bottom screen. The menu's profile circle stays visible but is not focusable. A 401 re-check routes the same way.
- **C10 Remember pass:** after `signIn` and `afterAccountCreated` the web app navigates once to `<connect>/onthoud?server=<origin>&terug=<origin><back>#naam=<server name>`. The server name travels in the URL **fragment**, which the browser never sends, so Connect receives only the address (spec: "No data beyond the address is sent"). Skipped when the server is not registered at Connect (`rememberUrl` empty), when running as an installed app (its storage is separate from Safari's anyway, spec "Installed app on iPhone"), and in dev. `/onthoud` uses `location.replace`, so Back never bounces. No reachability pre-check: if Connect is down the user sees the browser's error and goes Back.
- **C11 Connect pages:** Go `html/template`, Dutch or English by `Accept-Language` (`nl*` → Dutch, else English; `Vary: Accept-Language`); one stylesheet and two small ES modules, no build step, strict CSP, no third-party requests, no fetches to servers (a fetch from a public page to a LAN name would trigger Chrome's local-network permission prompt). Remembered list: `localStorage["yomi.servers"]` = `[{url, name, lastUsed}]`, newest first, at most 10; no remove button (YAGNI).
- **C12 iPhone hint** ("Heb je Yomi op je beginscherm? …") is shown on the `/k/` page only for iPhone/iPad user agents.
- **C13 Caddy** skips access logs for `/k/*` and `/onthoud*` (code and viewer IP ↔ server pairs are not kept; anti-goal "Connect learning who watches").
- **C14 Local-code flow:** no QR on the TV's "Adres zelf invoeren" screen (no design); its code text now also points to Yomi's *Apparaten › Tv koppelen*. The web claim tries the local code first, then Connect, exactly like the admin route.
- **C15 TVs a user paired (owner decision 18):** a non-manager sees, besides their own browsers, the TVs they paired themselves (`paired_by_user_id` = them, in their own household) with `canRemove: true`, `canLock: false`, and may unpair them without a password. Any other TV → `404 device_not_found` for them. Managers are unchanged (all household devices; unpairing a TV needs the confirmed password, even one they paired). Every device row gains `lockedProfileName` so the info line needs no household call.
- **C16 Event:** `device_paired` gets `byUser` (the claiming user's name) when a user paired it; the admin Events page shows it like other `byUser` events.
- **C17 Scan button** only in the mobile layout (CSS `max-width: 767px`) and only when `navigator.mediaDevices?.getUserMedia` exists.
- **C18 Error codes** `pairing_code_unknown`, `pairing_code_expired`, `pairing_code_used`, `connect_not_registered`, `connect_no_address`, `connect_unreachable` move (same names, values, statuses) from the admin section to `// --- web API: account and household ---`, so `web/app`'s gen-codes picks them up; the TV's list does not change.
- **C19 Confirm-screen copy without the TV's name:** before the exchange the server does not know the TV's name, so the card says "Nieuwe tv" instead of the canvas's "Philips tv"; after pairing, the list shows the real name.
- **C20 Profile-only copy without PIN:** "Deze tv wordt vastgezet op je profiel {name}." (the PIN sentence only when the profile has a PIN).

## Owner decisions (2026-11-26, answers to this plan's questions; recorded in the spec as decisions 16–18)

- **D1 (decision 16) yomi.watch** is the marketing website, built outside this project; its menu gets **Inloggen** → `https://connect.yomi.watch/naar-je-server`. No `yomi.watch` block in Connect's Caddy, no DNS step.
- **D2 (decision 17) No password before pairing a TV**, also when the pairing locks it to a profile-only user's profile (C6).
- **D3 (decision 18) A user may see and unpair the TVs they paired themselves**, within their household, without a password; no lock/unlock for non-managers (C15).

## Global Constraints

- Anti-goals, verbatim intent: a profile-only user never reaches another profile (also through a TV they paired); a PIN is never skipped; a household user sees nothing of another household; one server address in the browser; the admin screen never exposed; **Yomi Connect never learns usernames, passwords or email addresses** (nothing in a Connect request or URL carries them; the server name goes only in a fragment); the TV app does not get slower.
- TV bundle: gzipped JS grows by at most **4 KB** over the measurement in Task 4 Step 1 (QR generator + code helpers + lock routing).
- `web/app` main bundle must not contain the scanner fallback: `qr-scanner` only in a lazily imported chunk.
- Pairing codes: alphabet `ABCDEFGHJKMNPQRSTUVWXYZ23456789`, 6 characters, valid 10 minutes; input accepts lower case, spaces and one dash (`k7m-q2f`).
- QR content: `https://connect.yomi.watch/k/<CODE>` (base = the TV's `VITE_CONNECT_URL`, default `https://connect.yomi.watch`), upper-case code, no trailing slash.
- Web API errors via `apierr`; every new code has its `// CodeX (NNN): …` comment, a README "### Error codes" row and en/nl texts in `web/app/src/i18n` (its i18n test requires `errors.<code>` for every generated code). After codes change, run `npm run gen-codes` in `yomi-tv` and commit a diff there if one appears (none is expected, C18).
- UI text: English source with Dutch translation, Dutch verbatim from the canvas where it exists; the word is "Gebruikers". Errors shown through `code`.
- Every new route goes in the README of its repo (server: "### TV API" → "Web version"; Connect: routes table).
- Connect page CSP: `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`; plus `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-store` on the three pages.

## Review Focus

1. **The claiming user changes between claim and exchange** (deleted, moved to another household, rebound to another profile). The TV must never join as "whole household" for a profile-only claim: a deleted user's code is gone (FK cascade), a profile that left the household makes the code invalid, a profile change keeps the claimed profile. Pinned: Task 2 `TestClaimedCodeDiesWithUser`, `TestClaimKeepsClaimedProfile` (a profile that left the household is already refused by `Exchange`).
2. **A local code that is already approved** (by the admin or another user) claimed by a user → `409 pairing_code_used`, the target unchanged. Pinned: Task 2 `TestUserCannotReapproveLocalCode`.
3. **A TV locked while another profile is watching** (manager or admin locks it) → the TV's session dies (401), and the TV goes to the locked profile's PIN (or selects it), never to "Wie kijkt er?" with other profiles. Pinned: Task 4 `a 401 on a locked TV goes to the locked profile, not the list`.
4. **`/onthoud` as an open redirect** → an unknown server, a `lan.` name, a non-https address, or `terug` on another origin gets a 400 page and no redirect. Pinned: Task 6 `TestRememberRefuses`.
5. **The camera cannot be used or reads something else** (permission denied, no camera, a non-Yomi QR, closing the scanner, leaving the page) → a plain message, the code field stays usable, every camera track is stopped. Pinned: Task 9 `scanner.test.tsx`.

---

## File structure

| Repo | File | Responsibility |
|---|---|---|
| yomi-tv | `src/core/pairing/code.ts` (new) | `normalizeCode`, `codeFromScan`, `pairUrl` |
| yomi-tv | `src/core/qr.ts` (moved from `yomi-server/web/shared`) | QR generator shared by TV, web app, admin |
| yomi-tv | `src/state/app.ts`, `src/core/api/types.ts`, `src/ui/MenuRail.tsx`, screens using `onProfile` | locked-device routing, no profile switch |
| yomi-tv | `src/screens/Pairing.tsx`, `src/ui/QrCode.tsx` (new), `src/i18n/{en,nl}.json` | QR on the pairing screen, texts |
| yomi-server | `internal/httpapi/web_pairing.go` (new), `internal/auth/devices.go` | user claim, limits, `ApprovePending` |
| yomi-server | `internal/httpapi/web_account.go`, `tv.go` | `lockedProfileId`, `rememberUrl`, devices list |
| yomi-server | `internal/apierr/codes.go`, `README.md` | code moves, routes |
| yomi-connect | `internal/web/` (new: `web.go`, `templates/*.html`, `static/*`) | entry, QR and remember pages |
| yomi-connect | `internal/store/store.go`, `internal/api/api.go` | `ServerByCustomURL`, known-origin check, routes |
| yomi-connect | `deploy/files/Caddyfile.tmpl`, `README.md` | log skips, stable page URLs |
| yomi-server | `web/app/src/account/{PairCard,Scanner}.tsx`, `src/scan/{detect,loop}.ts`, `src/pwa/remember.ts` (new) | pairing card, scanner, remember pass |
| yomi-server | `web/app/src/{router.tsx,state/session.ts,api/*}` | `/koppelen`, guard, claim client |

---

### Task 1: Shared pairing-code helpers and QR generator in the TV core

Repos: `yomi-tv` (first commit), then `yomi-server` (second commit).

**Files:**
- Create (yomi-tv): `src/core/pairing/code.ts`, `src/core/pairing/code.test.ts`
- Move: `yomi-server/web/shared/qr.ts` → `yomi-tv/src/core/qr.ts`, `yomi-server/web/shared/qr.test.ts` → `yomi-tv/src/core/qr.test.ts` (content unchanged; `git rm` in yomi-server, add in yomi-tv)
- Modify (yomi-server): every `@shared/qr` import in `web/admin/src` and `web/app/src` → `@core/qr`; `web/admin/vite.config.ts` (alias `@core` → `resolve(process.env.YOMI_TV_DIR ?? "../../../yomi-tv", "src/core")`, `server.fs.allow` gains it; drop `@shared`), `web/admin/tsconfig.json` (`paths`: `"@core/*": ["../../../yomi-tv/src/core/*"]`, drop `@shared`), `web/app/vite.config.ts` and `web/app/tsconfig.json` (drop `@shared`), `Dockerfile` (admin `ui` stage: `COPY yomi-tv/src/core/qr.ts /src/yomi-tv/src/core/qr.ts` instead of `web/shared`; webapp stage: drop the `web/shared` copy), README "Developing" lines that mention `web/shared`

**Interfaces:**
- Produces (yomi-tv `src/core/pairing/code.ts`):
  ```ts
  export const CODE_ALPHABET = "ABCDEFGHJKMNPQRSTUVWXYZ23456789";
  /** Upper-cases, drops spaces and one dash; null unless 6 characters of CODE_ALPHABET. */
  export function normalizeCode(input: string): string | null;
  /** A code from scanned text: a URL whose path is /k/<code> (any host), or a bare code; else null. */
  export function codeFromScan(text: string): string | null;
  /** `${connectBase}/k/${code}` without a double slash. */
  export function pairUrl(connectBase: string, code: string): string;
  ```
- `src/core/qr.ts`: `qrMatrix(text)`, `qrPath(...)`, `maxBytes` exactly as today in `web/shared/qr.ts`.

- [ ] **Step 1: Write the failing tests** (`code.test.ts`)
  ```ts
  it("normalizes typed codes")        // normalizeCode("k7m-q2f") === "K7MQ2F"; " K7M Q2F " → "K7MQ2F"; "K7MQ2" → null; "K7MQ2I" → null (I not in alphabet); "K7--MQ2F" → null
  it("reads the code from a Connect URL") // codeFromScan("https://connect.yomi.watch/k/K7MQ2F") === "K7MQ2F"; ".../k/k7mq2f/" → "K7MQ2F"; "https://x.example/k/K7MQ2F?a=1" → "K7MQ2F"
  it("reads a bare code")             // codeFromScan("K7MQ2F") === "K7MQ2F"
  it("refuses other content")         // codeFromScan("https://example.com/") === null; "WIFI:S:x;;" → null; "https://connect.yomi.watch/k/" → null
  it("builds the QR URL")             // pairUrl("https://connect.yomi.watch/", "K7MQ2F") === "https://connect.yomi.watch/k/K7MQ2F"
  ```
- [ ] **Step 2:** `cd /Users/jesse/dev/yomi/yomi-tv && npx vitest run src/core/pairing/code.test.ts` — FAIL (module missing).
- [ ] **Step 3:** Implement `code.ts`; add `qr.ts` and `qr.test.ts` from yomi-server unchanged.
- [ ] **Step 4:** `npm test && npm run typecheck` — PASS (the boundary test accepts `qr.ts`: it imports nothing).
- [ ] **Step 5:** Commit in yomi-tv: `Core: pairing-code helpers; QR generator moves here from yomi-server`.
- [ ] **Step 6:** In yomi-server: switch imports and aliases, `git rm -r web/shared`, then `cd web/admin && npm test && npm run typecheck && npm run build` and `cd ../app && npm test && npm run typecheck && npm run build` — PASS; from `/Users/jesse/dev/yomi`: `docker build -f yomi-server/Dockerfile .` — succeeds. Do not stage `internal/*/dist/index.html`.
- [ ] **Step 7:** Commit in yomi-server: `Web: use the QR generator from yomi-tv's core`.

### Task 2: Server: users claim a pairing code

Repo: `yomi-server`.

**Files:**
- Create: `internal/httpapi/web_pairing.go`, `internal/httpapi/web_pairing_test.go`
- Modify: `internal/auth/devices.go` (`ApprovePending`, `ErrCodeAlreadyApproved`), `internal/auth/devices_test.go`, `internal/httpapi/tv.go` (route; `deviceExchange` event `byUser`), `internal/httpapi/api.go` (`claimLimit`, `claimFailLimit`), `internal/httpapi/admin_manage.go` (extract the Connect error mapping of `claimDevice` into `func (a *API) writeClaimError(w http.ResponseWriter, err error)`, used by both routes), `internal/apierr/codes.go` (C18 moves), `README.md` (route, codes, limits, event), `web/admin/src/events.ts` (`device_paired` with `byUser`), `web/app/src/i18n/{en,nl}.json` (texts for the six moved codes)

**Interfaces:**
- Consumes: `auth.PairingTarget`, `a.cfg.Connect.Claim`, `requireUser`, `currentUser(r)`, `newLimiter`, `newWindowLimiter`.
- Produces:
  ```go
  // auth
  var ErrCodeAlreadyApproved = errors.New("pairing code is already approved")
  // ApprovePending approves a local code that is valid, unused and not yet approved; an approved one
  // gives ErrCodeAlreadyApproved and stays as it is; unknown/expired/used gives ErrCodeNotApprovable.
  func (s *Service) ApprovePending(ctx context.Context, code string, t PairingTarget) error
  // httpapi
  const claimPerMinute, claimFailedPerHour = 5, 10 // per user
  func (a *API) webClaimDevice(w http.ResponseWriter, r *http.Request)
  ```
- Route: `POST /api/v1/web/devices/claim` registered as `user(a.webClaimDevice)` = `web(a.requireUser(...))` (any signed-in user, no password confirmation: D2). Body `{code}` → `200 {source: "local"|"connect"}`. Target: `PairingTarget{HouseholdID: u.HouseholdID, ProfileID: u.ProfileID, UserID: u.ID}`.
- Order in the handler: `claimLimit.hit(userID, 5)` else 429 → `claimFailLimit.hit(userID, 10)` else 429 → `normalize` (invalid → `404 pairing_code_unknown`, counted) → `ApprovePending` (ok → refund the failure count, 200 local; `ErrCodeAlreadyApproved` → `409 pairing_code_used`, counted) → Connect claim (nil Connect → `404 pairing_code_unknown`) → `writeClaimError`. Refund the failure count on success and on Connect-side errors that are not about the code (`connect_*`, `rate_limited`).
- `deviceExchange`: the `device_paired` event data gains `"byUser": <username>` when `paired_by_user_id` is set and the user still exists.

- [ ] **Step 1: Write the failing tests**
  ```go
  // auth
  func TestApprovePendingRefusesApproved(t *testing.T) // Approve(code, A) then ApprovePending(code, B) → ErrCodeAlreadyApproved; Exchange → device in A's household
  // httpapi (fixture: household A with profiles Tom (PIN) and Sanne; household user u, profile-only user p (Tom), manager m; household B)
  func TestUserClaimLocalCodeJoinsHousehold(t *testing.T)   // TV requests a local code; u claims (confirmed) → 200 {source:"local"}; exchange → device household A, locked_profile_id NULL, paired_by_user_id u
  func TestProfileUserClaimLocksTV(t *testing.T)            // p claims → exchange → locked_profile_id Tom; GET /api/v1/server with the TV token lists only Tom
  func TestUserClaimViaConnect(t *testing.T)                // unknown local, fake Connect accepts → 200 {source:"connect"}; fake got PairingTarget{A, Tom, p}
  func TestClaimNeedsNoPasswordConfirmation(t *testing.T)   // a session never confirmed (confirmed_until 0): u and p claim → 200; p's TV is locked to Tom after the exchange
  func TestClaimSignedOut401(t *testing.T)                  // no cookie → 401 user_unauthorized
  func TestUserCannotReapproveLocalCode(t *testing.T)       // admin approves for household B; u claims → 409 pairing_code_used; exchange → household B
  func TestClaimUnknownCode404(t *testing.T)                // fake Connect ErrCodeUnknown → 404 pairing_code_unknown; "K7MQ2" → 404 pairing_code_unknown without calling Connect
  func TestClaimRateLimitPerUser(t *testing.T)              // 5 claims in a minute OK (any outcome), 6th → 429 rate_limited; another user still 200
  func TestClaimFailedLimitPerHour(t *testing.T)            // 10 unknown codes (clock +1 min after each 5) → 11th with a valid code → 429; clock +1 h → 200
  func TestClaimedCodeDiesWithUser(t *testing.T)            // p claims a local code, admin deletes p → exchange → 400 invalid_pairing_code
  func TestClaimKeepsClaimedProfile(t *testing.T)           // p claims; the admin rebinds p to Sanne before the exchange → the TV is locked to Tom (the claim's profile), never unlocked
  func TestDevicePairedEventByUser(t *testing.T)            // after u's claim + exchange, the last event is device_paired with data byUser "u"
  ```
- [ ] **Step 2:** `go test ./internal/auth/ ./internal/httpapi/ -run 'ApprovePending|Claim|DevicePairedEvent'` — FAIL.
- [ ] **Step 3:** Implement as in Interfaces; move the six codes (C18) without changing names, values or statuses; add their `errors.<code>` texts to `web/app` (nl e.g. `pairing_code_unknown`: "Deze code kennen we niet. Controleer de code op je tv.", `pairing_code_expired`: "Deze code is verlopen. Vraag op je tv een nieuwe code.", `pairing_code_used`: "Deze code is al gebruikt. Vraag op je tv een nieuwe code.", `connect_*`: "Yomi Connect is nu niet bereikbaar. Probeer het zo opnieuw." / "… is nog niet ingesteld op je server." — en alongside).
- [ ] **Step 4:** `go test ./... && go vet ./...` (incl. `TestCodesMatchREADME`), `cd web/app && npm test`, `cd ../admin && npm test`; in yomi-tv `npm run gen-codes && git diff --exit-code src/core/i18n/codes.generated.ts` — PASS, no TV diff.
- [ ] **Step 5:** Commit `web API: users claim a TV's pairing code into their household`.

### Task 3: Server: lock in `/server`, the remember URL, and users unpair the TVs they paired

Repo: `yomi-server`.

**Files:**
- Modify: `internal/httpapi/tv.go` (`serverInfo`), `internal/httpapi/web_account.go` (`webServer`, `webDevices`, `webDeviceJSON`, `webRemoveDevice`), `internal/httpapi/api.go` (`Config.ConnectURL string`, wired from `cfg.ConnectURL` in `cmd/yomi-server/main.go`), `internal/httpapi/web_account_test.go`, `internal/httpapi/tv_test.go`, `README.md`, `web/app/src/api/types.ts` (`WebDevice.lockedProfileName`, `serverName()` type)

**Interfaces:**
- `GET /api/v1/server` adds `"lockedProfileId": <id>|null` (the device's lock; browsers of profile-only users report it too).
- `GET /api/v1/web/server` → `{name, rememberUrl}`; `rememberUrl = strings.TrimRight(ConnectURL, "/") + "/onthoud"` when `a.cfg.Connect != nil && a.cfg.Connect.Hostname() != ""` (registered at Connect: Connect mode, or custom URL registered there), else `""`.
- `webDeviceJSON` gains `LockedProfileName *string \`json:"lockedProfileName"\``. `webDevices` for a non-manager: own browsers **plus** `kind = 'tv' AND paired_by_user_id = <self> AND household_id = <own>`, those TVs with `canRemove: true`, `canLock: false`. Managers unchanged.
- `DELETE /api/v1/web/devices/{id}` for a non-manager also accepts a TV with `paired_by_user_id = <self>` and `household_id = <own>`, **without** password confirmation (D3); it removes it like a manager's unpair (`RemoveDevice`, `stopDevicePlays`, `device_removed` event with `byUser`). Every other TV stays `404 device_not_found` for them. A manager's unpair of any TV keeps the confirmed-password check (unchanged). `PUT /api/v1/web/devices/{id}` (lock) stays manager-only.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestServerInfoReportsLock(t *testing.T)            // locked TV → lockedProfileId == Tom; unlocked → null (JSON null, key present)
  func TestWebServerRememberURL(t *testing.T)             // fake Connect Hostname "abc.s.yomi.watch", ConnectURL "https://connect.yomi.watch/" → rememberUrl "https://connect.yomi.watch/onthoud"; Hostname "" → rememberUrl ""
  func TestDevicesNonManagerSeesTVsTheyPaired(t *testing.T) // u paired TV1, admin paired TV2 → u's list: own browser + TV1 (canRemove true, canLock false), not TV2
  func TestUserUnpairsOwnTVWithoutPassword(t *testing.T)   // unconfirmed session: DELETE TV1 by u → 204; TV1's token → 401; event device_removed byUser "u"
  func TestUserCannotUnpairOthersTV(t *testing.T)          // TV paired by another user of the household → 404 device_not_found; TV paired by manager m → 404; admin-paired TV → 404; nothing removed
  func TestUserOwnTVInOtherHousehold404(t *testing.T)     // u paired TV1, then the admin moves TV1 to household B (unlocked) → DELETE by u → 404
  func TestNonManagerCannotLockOwnTV(t *testing.T)        // PUT /web/devices/TV1 by u → 403 not_household_manager
  func TestManagerUnpairStillNeedsPassword(t *testing.T)  // m, unconfirmed, DELETE a TV m paired → 403 password_confirmation_required
  func TestDevicesLockedProfileName(t *testing.T)         // TV locked to Tom → lockedProfileName "Tom"; unlocked → null
  ```
- [ ] **Step 2:** `go test ./internal/httpapi/ -run 'ServerInfoReportsLock|RememberURL|TVsTheyPaired|LockedProfileName|Unpair|OwnTV'` — FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test ./... && go vet ./...`; `cd web/app && npm test && npm run typecheck` — PASS.
- [ ] **Step 5:** README (TV API `/server` field, web `/web/server`, devices list and unpair rules); commit `web API: lock in /server, remember URL; users unpair the TVs they paired`.

### Task 4: TV app: a locked TV goes straight to its profile and never switches

Repo: `yomi-tv`.

**Files:**
- Modify: `src/core/api/types.ts` (`ServerInfo.lockedProfileId?: number | null`), `src/state/app.ts`, `src/ui/MenuRail.tsx` (`onProfile?: () => void`), `src/screens/{Home,GridScreen,Search,Detail}.tsx` (pass `onProfile` only when not locked), `src/screens/Pin.tsx` (no change of behaviour; its Back on the bottom screen asks to exit)
- Test: `src/state/app.test.ts`, `src/ui/rows.test.tsx`

**Interfaces:**
- Produces in `app.ts`:
  ```ts
  /** True when the server reports a lock for this TV. */
  locked(): boolean;   // on AppState
  /** After server(): one profile without PIN → select it and go home; a locked TV with a PIN → reset to {name:"pin", profile}; else {name:"profiles"}. */
  function enterProfiles(tv: TvApi, info: ServerInfo): Promise<void>; // internal; start() and recheckDevice() both use it
  ```
- A locked TV whose single listed profile has a PIN shows the PIN screen as the **bottom** screen; Back there asks to exit (no "Wie kijkt er?" underneath).

- [ ] **Step 1: Measure the bundle:** `npm run build && cat dist/assets/*.js | gzip -9 | wc -c` — write the number down (used here and in Task 5).
- [ ] **Step 2: Write the failing tests** (`app.test.ts`, fake API as the existing tests)
  ```ts
  it("a locked TV with a PIN starts on the PIN screen")   // server {profiles:[Tom hasPin], lockedProfileId: Tom.id} → stack() == [{name:"pin", profile: Tom}]
  it("a locked TV without a PIN starts at home")          // → selectProfile(Tom.id) called, screen home
  it("an unlocked single profile with a PIN still shows the list") // lockedProfileId null → screen profiles (unchanged behaviour)
  it("a 401 on a locked TV goes to the locked profile, not the list") // ready on Sanne, then the server reports lockedProfileId Tom and home answers 401 → screen pin(Tom); "profiles" never on the stack
  it("locked() follows the server")
  ```
  `rows.test.tsx`: `it("the profile circle is not focusable without onProfile")` (no `menu/profile` node registered; sections still navigable).
- [ ] **Step 3:** `npx vitest run src/state/app.test.ts src/ui/rows.test.tsx` — FAIL.
- [ ] **Step 4:** Implement (`recheckDevice` calls `enterProfiles` instead of `reset({name:"profiles"})`).
- [ ] **Step 5:** `npm test && npm run typecheck && npm run build` — PASS; bundle ≤ Step 1 + 4096 bytes (shared with Task 5).
- [ ] **Step 6:** Commit `TV: a TV locked to a profile goes straight to it and cannot switch`.

### Task 5: TV app: QR code on the pairing screen

Repo: `yomi-tv`. Design: `Koppelen.dc.html` ("Koppelen · eerste keer openen (code en QR-code)").

**Files:**
- Create: `src/ui/QrCode.tsx`, `src/ui/QrCode.test.tsx`
- Modify: `src/screens/Pairing.tsx`, `src/screens/Pairing.test.tsx`, `src/i18n/en.json`, `src/i18n/nl.json`

**Interfaces:**
- Consumes: `@/core/qr` `qrMatrix`, `qrPath`; `core/pairing/code` `pairUrl`; `CONNECT_URL` in `Pairing.tsx`.
- Produces: `QrCode(props: { text: string; size: number; label: string })` — an SVG (`role="img"`, `aria-label` = label) with dark modules `#0B0D10` on white and a 4-module quiet zone; renders nothing for an empty `text`.
- Layout (canvas): the QR card on the right of the code column (about 300 × 300 px at 1920 × 1080), under it "Scan met je telefoon" (bold) and "Met de camera of in Yomi". Shown only while the state is `waiting`; a new code redraws it.
- Copy (nl / en):
  - `pairing.explain`: "Scan de QR-code met je telefoon. Of open Yomi op je telefoon of computer, ga naar **Apparaten › Tv koppelen** en vul deze code in." / "Scan the QR code with your phone. Or open Yomi on your phone or computer, go to **Devices › Pair a TV** and enter this code." (bold as in the canvas: split the key into `pairing.explainBefore`, `pairing.explainPath`, `pairing.explainAfter`)
  - `pairing.scanTitle`: "Scan met je telefoon" / "Scan with your phone"; `pairing.scanSub`: "Met de camera of in Yomi" / "With the camera or in Yomi"; `pairing.qrLabel`: "QR-code om deze tv te koppelen" / "QR code to pair this TV"
  - `manual.enterCode` (C14): "Vul deze code in Yomi in onder Apparaten › Tv koppelen, of op het beheerscherm onder Apparaten koppelen" / "Enter this code in Yomi under Devices › Pair a TV, or in the admin screen under Pair devices"

- [ ] **Step 1: Write the failing tests**
  ```ts
  // QrCode.test.tsx
  it("draws the modules of the text")      // text "https://connect.yomi.watch/k/K7MQ2F" → svg path d === qrPath(qrMatrix(text)...) as qr.ts defines; aria-label set
  it("draws nothing without text")
  // Pairing.test.tsx
  it("shows a QR code with the Connect URL while waiting") // fake startPairing code "K7MQ2F" → the QR's data-text === "https://connect.yomi.watch/k/K7MQ2F"; "Scan met je telefoon" text present (nl)
  it("redraws the QR for a new code")
  it("hides the QR when pairing fails")    // state error → no QR
  ```
- [ ] **Step 2:** `npx vitest run src/ui/QrCode.test.tsx src/screens/Pairing.test.tsx` — FAIL.
- [ ] **Step 3:** Implement (`QrCode` exposes `data-text` for tests).
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` — PASS; bundle ≤ Task 4 Step 1 + 4096 bytes. Manual: `npm run dev`, scan the screen with a phone camera from ~2 m; note the result.
- [ ] **Step 5:** Commit `TV: QR code on the pairing screen`.

### Task 6: Connect: page routes, known-server check and remember pass (Go)

Repo: `yomi-connect`. Designs: `MobielQrConnect.dc.html`, `MobielYomiWatch.dc.html`.

**Files:**
- Create: `internal/web/web.go`, `internal/web/web_test.go`, `internal/web/templates/{layout,pair,entry,remember,error}.html`, `internal/web/messages.go` (nl/en strings)
- Modify: `internal/store/store.go` (`ServerByCustomURL`), `internal/store/store_test.go`, `internal/api/api.go` (`routes()` mounts `web.Handler(web.Config{Known: s.KnownOrigin, Limit: …})`), `cmd/yomi-connect/main.go` (if wiring needs it), `README.md`

**Interfaces:**
- Produces:
  ```go
  // store
  // ServerByCustomURL returns the server whose custom URL is origin (normalized https://host[:port]); ErrNotFound if none.
  func (s *Store) ServerByCustomURL(ctx context.Context, origin string) (Server, error)
  // api
  // KnownOrigin reports whether origin is the web address of a registered, unblocked server:
  // srv.URL(zone), or https://<id>.<zone>:<Port> (internet off), or its custom URL. Never lan.<id>.
  func (s *Service) KnownOrigin(ctx context.Context, origin string) bool
  // web
  type Config struct {
      Known func(ctx context.Context, origin string) bool
      Limit func(r *http.Request) bool // false: 429 page (60 /onthoud per IP-/64 per minute, via the api's ratelimit + limitKey)
  }
  func Handler(cfg Config) http.Handler
  ```
- Routes (mounted in `api.routes()` before the JSON 404 fallback):

| Method path | Answer |
|---|---|
| `GET /{$}` | 302 → `/naar-je-server` |
| `GET /naar-je-server` | 200 entry page |
| `GET /k/{code}` | 200 pair page with the normalized code (`protocol.NormalizeCode`); invalid → 404 page "Deze code klopt niet. Scan de QR-code op je tv opnieuw." |
| `GET /onthoud?server=<origin>&terug=<url>` | `server` normalized (https, lower-case host, no path/query/fragment, `:443` dropped) and `Known`; `terug` absolute https URL with the same origin and a path starting with `/` → 200 page carrying both in `<meta name="yomi-server">` / `<meta name="yomi-back">`; anything else → 400 page "Dit adres kent Yomi Connect niet." with no link to it |
| `GET /static/{file}` | embedded `yomi.css`, `servers.js`, `pages.js`, `mark.svg`; `Cache-Control: public, max-age=3600` |

- Headers: the CSP and others from Global Constraints on the three pages; `Content-Language` and `Vary: Accept-Language`.
- Copy (nl; en alongside in `messages.go`), from the canvas:
  - Pair page: header "Yomi Connect" + "connect.yomi.watch"; "Tv koppelen"; "Je tv vraagt om te koppelen met code" + the code in two groups of three; "Naar welke server?" (only when the list is not empty) with rows name + "{address} · laatst gebruikt" (first row) / "{address}"; "Of vul het adres van een andere server in" + field + "Verder"; iPhone hint (C12, hidden by default, shown by script) "Heb je Yomi op je beginscherm? Open Yomi en kies **QR-code scannen**."; footer "Yomi Connect onthoudt alleen in deze browser welke servers je gebruikt. Daarna log je in op je eigen server en kies je daar Koppelen."
  - Entry page: "Naar je server"; "Yomi draait op een eigen server, thuis of bij iemand die je heeft uitgenodigd. Kies waar je wilt inloggen."; "Eerder gebruikt op dit apparaat"; rows; "Adres van een server" + hint "Staat in je uitnodiging, of vraag het aan de beheerder." + "Verder"; footer "Yomi onthoudt alleen in deze browser welke servers je gebruikt. Je wachtwoord vul je in op je eigen server, niet hier."
  - Remember page: "Even geduld…" with a `<noscript>` link "Verder" to `terug`.

- [ ] **Step 1: Write the failing tests** (`web_test.go` with a fake `Known`; store and api tests in their packages)
  ```go
  func TestRootRedirectsToEntry(t *testing.T)     // GET / → 302 Location /naar-je-server
  func TestPairPageShowsCode(t *testing.T)        // GET /k/k7mq2f → 200, body contains "K7M" and "Q2F"; CSP header == the Global Constraints value; Cache-Control no-store
  func TestPairPageBadCode(t *testing.T)          // GET /k/K7MQ2 → 404, the Dutch message with Accept-Language nl
  func TestLanguageFromHeader(t *testing.T)       // Accept-Language "en-GB" → "Pair a TV"; "nl-NL,nl;q=0.9" → "Tv koppelen"; Vary contains Accept-Language
  func TestRememberAccepts(t *testing.T)          // Known("https://abc.s.yomi.watch:8098") true; server=https://ABC.s.yomi.watch:8098&terug=https://abc.s.yomi.watch:8098/profielen → 200, meta yomi-server "https://abc.s.yomi.watch:8098", meta yomi-back the terug URL; server "https://media.example:443" normalizes to "https://media.example"
  func TestRememberRefuses(t *testing.T)          // each → 400 and no Location header and terug not in the body: unknown server; "http://abc.s.yomi.watch:8098"; server with a path; terug "https://evil.example/x"; terug "//evil.example"; terug "javascript:alert(1)"; missing params
  func TestRememberLimited(t *testing.T)          // Limit false → 429 page
  func TestNoViewerDataInRemember(t *testing.T)   // the handler reads only "server" and "terug"; an extra "naam" query parameter is ignored and not echoed
  // store
  func TestServerByCustomURL(t *testing.T)        // SetAddress with CustomURL "https://media.example" → found; "https://other.example" → ErrNotFound
  // api
  func TestKnownOrigin(t *testing.T)              // registered id with LAN IP, Port 8098: "https://<id>.<zone>:8098" true; "https://lan.<id>.<zone>:8098" false; verified public port 443: "https://<id>.<zone>" true; custom URL server: its URL true; blocked server false; unknown id false
  ```
- [ ] **Step 2:** `cd /Users/jesse/dev/yomi/yomi-connect && go test ./...` — FAIL.
- [ ] **Step 3:** Implement (templates embedded with `//go:embed templates static`; `html/template` escapes the meta values; `KnownOrigin` parses the host: `<id>.<zone>` → `GetServer(id)`, otherwise `ServerByCustomURL`).
- [ ] **Step 4:** `go test ./... && go vet ./...` — PASS.
- [ ] **Step 5:** README: routes table (the four page routes), a "Pages" section stating that `https://connect.yomi.watch/naar-je-server` is a **stable URL** linked from the yomi.watch website's Inloggen (D1) and `/k/<code>` is encoded in TV QR codes (neither may ever move), that pages store nothing server-side and log nothing (Task 7), limits; commit `Pages: pair a TV from its QR code, go to your server, remember servers in this browser`.

### Task 7: Connect: page scripts, styles and Caddy

Repo: `yomi-connect`.

**Files:**
- Create: `internal/web/static/servers.js` (pure ES module), `internal/web/static/servers.test.mjs` (`node --test`), `internal/web/static/pages.js` (DOM glue), `internal/web/static/yomi.css` (tokens from the canvas: background `#0B0D10`, card `#15181E`, accent `#F2B544`, text `#F3F4F6`/`#A3A8B3`), `internal/web/static/mark.svg` (copy of `yomi-tv/assets/brand/yomi-mark.svg`)
- Modify: `deploy/files/Caddyfile.tmpl` (C13 `log_skip` for `/k/*` and `/onthoud*`; no `yomi.watch` block, D1), `README.md` ("Pages" section: what the list holds, where; `node --test internal/web/static` in "Tests")

**Interfaces:**
- Produces (`servers.js`):
  ```js
  export const KEY = "yomi.servers", MAX = 10;
  /** [{url, name, lastUsed}] from storage; [] on missing/invalid JSON or a throwing storage. */
  export function loadServers(storage)
  /** Adds or moves url to the front with lastUsed = now; name kept when the new one is empty; at most MAX. */
  export function addServer(list, { url, name }, now)
  /** "abc.s.yomi.watch:8098" → "https://abc.s.yomi.watch:8098"; https only (an http:// input → null); path/query dropped; :443 dropped; empty/garbage → null. */
  export function normalizeAddress(input)
  /** `${server}/koppelen?code=${code}` */
  export function pairTarget(server, code)
  /** `${server}/inloggen` */
  export function signInTarget(server)
  /** The name from a fragment "#naam=…" (decoded, trimmed, at most 64 characters), else "". */
  export function nameFromHash(hash)
  ```
- `pages.js` (loaded with `type="module"` on all three pages): pair page renders the list as links to `pairTarget`, the field submits to `pairTarget(normalizeAddress(v), code)` (invalid → inline "Dit is geen geldig adres." / "That is not a valid address."), shows the iPhone hint for `/iPhone|iPad/` user agents or a Mac with touch; entry page the same with `signInTarget`; remember page: `addServer(loadServers(localStorage), {url: meta yomi-server, name: nameFromHash(location.hash)}, Date.now())`, save (errors ignored), then `location.replace(meta yomi-back)`. Every `localStorage` access in try/catch.

- [ ] **Step 1: Write the failing tests** (`servers.test.mjs`, `node:test` + `node:assert`, an in-memory storage object)
  ```js
  test("adds a new server first")               // addServer([a], {url:b}, 2)[0].url === b
  test("moves a known server to the front and keeps its name") // name "" keeps "Thuis"
  test("keeps at most ten")
  test("survives broken storage")               // getItem returns "{" or throws → []
  test("normalizes typed addresses")            // "abc.s.yomi.watch:8098" → "https://abc.s.yomi.watch:8098"; "HTTPS://Media.Example/x?y" → "https://media.example"; "https://media.example:443" → "https://media.example"; "http://x.example" → null; "" → null; "javascript:alert(1)" → null
  test("builds the targets")                    // pairTarget("https://a.example", "K7MQ2F") === "https://a.example/koppelen?code=K7MQ2F"; signInTarget → "/inloggen"
  test("reads the name from the fragment")      // "#naam=Thuis%20bij%20Jansen" → "Thuis bij Jansen"; "#x=1" → ""; 100 chars → 64
  ```
- [ ] **Step 2:** `node --test internal/web/static/` — FAIL.
- [ ] **Step 3:** Implement `servers.js`, `pages.js`, styles (mobile first, readable on desktop; no inline styles: the CSP has no `'unsafe-inline'`), the Caddy log skips.
- [ ] **Step 4:** `node --test internal/web/static/ && go test ./...` — PASS; `caddy adapt --config <rendered Caddyfile>` if Caddy is installed locally (else say so). Manual: `go run ./cmd/yomi-connect` locally, open `/k/K7MQ2F` and `/naar-je-server` in a browser, check the console for CSP errors.
- [ ] **Step 5:** Commit `Pages: remembered servers in this browser, address field, iPhone hint; no access logs for them`.

### Task 8: Web app: "Tv koppelen" card, claim client and the `/koppelen` landing

Repo: `yomi-server`. Designs: `WebApparaten.dc.html` ("Web desktop · apparaat koppelen en mijn apparaten"), `MobielKoppelen.dc.html` ("Mobiel · tv koppelen (na QR-code)").

**Files:**
- Create: `web/app/src/account/PairCard.tsx`, `web/app/src/account/pair.test.tsx`
- Modify: `web/app/src/api/web.ts` (`claimDevice`, `serverName` type), `web/app/src/api/web.test.ts`, `web/app/src/account/Devices.tsx` (card on top; info line uses `lockedProfileName`), `web/app/src/router.tsx` (`/koppelen` route; guard rule), `web/app/src/router.test.ts`, `web/app/src/account/account.css`, `web/app/scripts/check-css.mjs` list if needed, `web/app/src/i18n/{en,nl}.json`

**Interfaces:**
- Consumes: Task 2 route, Task 3 JSON, `@core/pairing/code` (`normalizeCode`, `codeFromScan`), `useSession().me()`.
- Produces:
  ```ts
  // api/web.ts (claimDevice is a plain request, not `change`: no password, D2)
  claimDevice(code: string): Promise<{ source: "local" | "connect" }>;
  serverName(): Promise<{ name: string; rememberUrl: string }>;
  // account/PairCard.tsx
  export function PairCard(props: { initialCode?: string; fromQr?: boolean; onPaired(): void; onScan?: () => void }): JSX.Element;
  // router.tsx
  /** Paths that need a signed-in user but no chosen profile: /account/* and /koppelen. */
  export const noProfilePath: (pathname: string) => boolean;
  ```
- Guard change: on `/inloggen` with a signed-in status other than `ready`, `guardTarget` returns the remembered path when `noProfilePath` holds for it (and clears it), instead of `/profielen`; `/koppelen` itself is a `noProfilePath`. `/koppelen?code=X` renders `<Navigate href={"/account/apparaten?code=" + X + "&qr=1"} />`; without a valid code it goes to `/account/apparaten`.
- `Devices`: a non-manager's own TV rows (`kind: "tv"`, `canRemove: true`) get "Ontkoppelen" with the existing ConfirmDialog ("{name} ontkoppelen? De tv toont daarna weer een code." / "Unpair {name}? The TV then shows a code again."); the server asks no password for it; no lock select (`canLock` false). `removeDevice` stays on `change`, so a manager still gets the prompt from the server's 403.
- `Devices` reads `code`/`qr` from the query, passes them to `PairCard`, then removes them from the URL (replace). After `onPaired` it refetches `devices()` every 3 s up to 30 s, stopping when a TV id appears that was not in the list before the claim; that row gets "Gekoppeld" for 10 s.
- Card copy (nl / en):
  - Title "Tv koppelen" / "Pair a TV"; text "Open Yomi op je tv en vul de code in die je daar ziet. Of scan de QR-code op de tv met je telefoon." / "Open Yomi on your TV and enter the code you see there. Or scan the QR code on the TV with your phone."
  - From a QR (C19): icon + "Nieuwe tv" / "New TV" + "Code uit de QR-code overgenomen" / "Code taken from the QR code".
  - Code: six boxes in two groups of three (canvas), typing/pasting `k7m-q2f` or a whole `/k/` URL fills all six (`codeFromScan` then `normalizeCode`); "Koppelen" / "Pair" disabled until valid.
  - Target line: household user "De tv komt in het huishouden {household} en toont alle profielen daarvan." / "The TV joins the household {household} and shows all its profiles."; profile-only user (avatar + text) "Deze tv wordt vastgezet op je profiel {name}." / "This TV will be locked to your profile {name}." plus, with a PIN, " Bij het starten vraagt hij je pincode." / " It asks for your PIN when it starts." (C20)
  - Success "De tv is gekoppeld. Hij start zo met Yomi." / "The TV is paired. It will start Yomi in a moment."
  - "QR-code scannen" / "Scan QR code" button (C17) calls `onScan` (Task 9 provides it).
  - Errors via `errorText(code)`; a 429 stays on the card.

- [ ] **Step 1: Write the failing tests**
  ```ts
  // web.test.ts: claimDevice("K7MQ2F") → POST /api/v1/web/devices/claim {"code":"K7MQ2F"}, Content-Type application/json; never calls confirm-password
  // router.test.ts
  it("after sign-in a remembered /koppelen comes back without a profile") // store afterLogin "/koppelen?code=K7MQ2F"; guardTarget("chooseProfile", "/inloggen") === "/koppelen?code=K7MQ2F"
  it("/koppelen needs sign-in")              // guardTarget("signedOut", "/koppelen?code=K7MQ2F") === "/inloggen" and remembers it
  it("/koppelen needs no profile")           // guardTarget("pin", "/koppelen?code=X") === undefined
  // pair.test.tsx (full <App/>, stubbed fetch)
  it("prefills the code from /koppelen and says it came from the QR")
  it("pastes a dashed code or a Connect URL into the six boxes")
  it("a household user sees where the TV goes")        // text with "Familie Jansen" and "alle profielen"
  it("a profile-only user sees the lock and the PIN sentence") // profile Tom hasPin → both sentences; without PIN only the first
  it("pairs and shows the new TV")                     // POST claim → 200 without any password dialog; next devices() has a new TV → its row shows "Gekoppeld"
  it("a user unpairs a TV they paired")                // non-manager, row canRemove true → Ontkoppelen → confirm → DELETE /api/v1/web/devices/{id}; no password dialog; row gone; no lock select
  it("shows the code errors in place")                 // 404 pairing_code_unknown → errors.pairing_code_unknown text; still on the card, code kept
  it("signed out, /koppelen?code= returns to the card after sign-in") // open /koppelen?code=K7MQ2F signed out → /inloggen → sign in (two profiles, no profile chosen) → /account/apparaten with the code filled
  ```
- [ ] **Step 2:** `cd web/app && npm test -- src/account src/router src/api` — FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` — PASS.
- [ ] **Step 5:** Commit `web app: pair a TV from Apparaten and from /koppelen`.

### Task 9: Web app: in-app QR scanner

Repo: `yomi-server`. Design: `MobielQrScannen.dc.html` ("Mobiel · QR-code scannen in Yomi").

**Files:**
- Create: `web/app/src/scan/detect.ts`, `web/app/src/scan/loop.ts`, `web/app/src/scan/scan.test.ts`, `web/app/src/account/Scanner.tsx`, `web/app/src/account/scanner.test.tsx`, `web/app/src/account/scanner.css`
- Modify: `web/app/package.json` + `package-lock.json` (`"qr-scanner": "1.4.2"`, exact), `web/app/src/account/Devices.tsx` (opens `Scanner`, hands the code to `PairCard` with `fromQr`), i18n

**Interfaces:**
- Produces:
  ```ts
  // scan/detect.ts
  export type Detect = (source: HTMLVideoElement) => Promise<string[]>;
  /** Native BarcodeDetector when getSupportedFormats() includes "qr_code"; otherwise import("qr-scanner") (lazy chunk) and
   *  QrScanner.scanImage(source, { qrEngine: await QrScanner.createQrEngine(), returnDetailedScanResult: true }) → [data]; "no QR code found" → []. */
  export function createDetector(g?: typeof globalThis, load?: () => Promise<typeof import("qr-scanner")>): Promise<Detect>;
  // scan/loop.ts
  /** Calls detect every intervalMs (default 200) while running; the first text that codeFromScan accepts → onCode(code) and stops;
   *  other QR content → onForeign() (at most once per 2 s). Returns stop(). */
  export function scanLoop(opts: { source: HTMLVideoElement; detect: Detect; onCode(code: string): void; onForeign(): void;
    setTimer(fn: () => void, ms: number): () => void; intervalMs?: number }): () => void;
  // account/Scanner.tsx
  export function Scanner(props: { onCode(code: string): void; onClose(): void;
    getUserMedia?: (c: MediaStreamConstraints) => Promise<MediaStream>; detector?: () => Promise<Detect> }): JSX.Element;
  ```
- Camera: `getUserMedia({ video: { facingMode: { ideal: "environment" } }, audio: false })`; `<video autoplay muted playsinline>` with `srcObject`. Every track is stopped on code found, close, unmount and `pagehide`.
- Full-screen overlay copy (nl / en): "Scan de QR-code" / "Scan the QR code"; "Richt je camera op de QR-code op het scherm van je tv." / "Point your camera at the QR code on your TV screen."; status "Zoeken naar een code…" / "Looking for a code…"; foreign QR "Dit is geen code van Yomi." / "That is not a Yomi code."; "Code zelf invullen" / "Enter the code yourself" (closes, focuses the first code box); footer "Yomi gebruikt je camera alleen om de code te lezen." / "Yomi only uses your camera to read the code."; `NotAllowedError` → "Yomi mag je camera niet gebruiken. Sta de camera toe in je browserinstellingen, of vul de code zelf in." / "Yomi may not use your camera. Allow the camera in your browser settings, or enter the code yourself."; `NotFoundError`/no `mediaDevices` → "Geen camera gevonden. Vul de code zelf in." / "No camera found. Enter the code yourself."

- [ ] **Step 1: Write the failing tests**
  ```ts
  // scan.test.ts
  it("uses BarcodeDetector when it reads QR codes")    // fake g.BarcodeDetector {getSupportedFormats: ["qr_code"], detect → [{rawValue:"https://connect.yomi.watch/k/K7MQ2F"}]}; load never called
  it("falls back to qr-scanner without qr_code support") // getSupportedFormats ["ean_13"] (and: no BarcodeDetector) → load called once; scanImage result {data} → [data]; a "No QR code found" rejection → []
  it("stops at the first Yomi code")                   // detect yields [], ["WIFI:x"], ["…/k/K7MQ2F"] → onForeign once, onCode("K7MQ2F") once, no further detect calls
  // scanner.test.tsx (fake getUserMedia returning a stream of fake tracks with stop spies)
  it("fills the code and stops the camera")            // detector yields the URL → onCode("K7MQ2F"); every track.stop called
  it("explains a denied camera and keeps manual entry") // getUserMedia rejects DOMException NotAllowedError → the message; "Enter the code yourself" calls onClose
  it("explains a missing camera")                       // NotFoundError → message
  it("stops the camera when closed or the page hides")  // close → stop; dispatch pagehide → stop
  it("says when a QR code is not from Yomi")
  ```
  Bundle check (Step 4): `grep -l "createQrEngine" ../../internal/webapp/dist/assets/*.js` lists only a separate chunk, not the entry `index-*.js`.
- [ ] **Step 2:** `npm install && npm test -- src/scan src/account/scanner` — FAIL.
- [ ] **Step 3:** Implement (only `scan/detect.ts` imports `qr-scanner`, and only through `import()`).
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` — PASS; bundle check above. Manual (phone on the LAN, `npm run dev` with https or a built server): scan a TV's QR in Chrome on Android and in Safari on iPhone; note what was checked.
- [ ] **Step 5:** Commit `web app: scan the TV's QR code in Yomi (BarcodeDetector, qr-scanner fallback)`.

### Task 10: Web app: remember this server at Yomi Connect after a fresh sign-in

Repo: `yomi-server`.

**Files:**
- Create: `web/app/src/pwa/remember.ts`, `web/app/src/pwa/remember.test.ts`
- Modify: `web/app/src/state/session.ts` (+ `session.test.ts`), `web/app/src/main.tsx` (wire `navigate: (url) => location.assign(url)`)

**Interfaces:**
- Consumes: Task 3 `serverName()` → `rememberUrl`; Task 8 `noProfilePath`; existing `readInstallEnv`/standalone detection in `src/pwa/install.ts`.
- Produces:
  ```ts
  // pwa/remember.ts
  /** The /onthoud URL, or null when rememberUrl is empty, the app runs standalone, or dev. */
  export function rememberTarget(env: { rememberUrl: string; origin: string; serverName: string; back: string;
    standalone: boolean; dev: boolean }): string | null;
  // `${rememberUrl}?server=${enc(origin)}&terug=${enc(origin + back)}#naam=${enc(serverName)}`
  // session.ts: SessionDeps gains
  navigate?: (url: string) => void;  // absent (tests): no pass
  standalone?: () => boolean;
  ```
- In `signIn` and `afterAccountCreated`, after success: `back` = the tab's remembered `afterLogin` when `noProfilePath(afterLogin)` holds, else `"/"`; if `rememberTarget(...)` is not null, set tab-store key `freshLoginPending = "1"` and call `navigate(target)`. `start()` consumes `freshLoginPending` (removes it, sets `freshLogin` true), so the install sheet still appears once after the round trip.

- [ ] **Step 1: Write the failing tests**
  ```ts
  // remember.test.ts
  it("builds the Connect URL with the name only in the fragment") // → "https://connect.yomi.watch/onthoud?server=https%3A%2F%2Fabc.s.yomi.watch%3A8098&terug=https%3A%2F%2Fabc.s.yomi.watch%3A8098%2F#naam=Thuis"; the part before "#" does not contain "Thuis"
  it("skips when the server is not at Connect, when installed, and in dev")
  // session.test.ts
  it("passes through Connect once after signing in")          // navigate called once with the target; tab store freshLoginPending "1"
  it("keeps the fresh login across the round trip")           // new session with freshLoginPending in the tab store → start() → consumeFreshLogin() true, key removed
  it("returns to /koppelen after the pass")                   // afterLogin "/koppelen?code=K7MQ2F" → terug ends with "%2Fkoppelen%3Fcode%3DK7MQ2F"
  it("does not pass through on a reload")                     // start() alone never calls navigate
  ```
- [ ] **Step 2:** `npm test -- src/pwa/remember src/state` — FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` — PASS.
- [ ] **Step 5:** Commit `web app: remember the server at Yomi Connect after a fresh sign-in`.

### Task 11: End-to-end check and whole-part checks

**Files:**
- Modify: `web/app/e2e/smoke.spec.ts` (new test), `README.md` (part 4 notes: self-pairing, QR, Connect pages)

- [ ] **Step 1: Smoke spec** (skipped with the harness's `skipReason()`): through the admin API make household "Familie Jansen" with PIN profile "Tom" (1234) and profile "Sanne", and a profile-only user for Tom via an invitation; the TV side is a plain `fetch` client: `POST /api/v1/devices/request` (local code); in the browser sign in as the profile-only user, open `/koppelen?code=<code>`, see the lock sentence with the PIN sentence, press Koppelen (no password asked), see success; the fetch client exchanges the code and `GET /api/v1/server` lists only Tom with `lockedProfileId` set; the devices list shows the TV with Ontkoppelen and no lock select; Ontkoppelen removes it and the fetch client's device token then gets 401. The test server has no Connect, so the remember pass is skipped (`rememberUrl` empty) — assert no navigation away.
- [ ] **Step 2:** `cd web/app && npm run e2e` — PASS (or skipped with the reason printed; say so).
- [ ] **Step 3: Whole-part checks**
  - `yomi-server`: `go test ./... && go vet ./...`; `cd web/app && npm test && npm run typecheck && npm run build`; `cd web/admin && npm test && npm run typecheck && npm run build`
  - `yomi-tv`: `npm test && npm run typecheck && npm run build`; bundle within Task 4's budget; `npm run gen-codes && git diff --exit-code`
  - `yomi-connect`: `go test ./... && go vet ./... && node --test internal/web/static/`
  - from `/Users/jesse/dev/yomi`: `docker build -f yomi-server/Dockerfile .` — succeeds
  - `git status` in yomi-server shows no `dist/index.html` change
- [ ] **Step 4:** Commit `Part 4: end-to-end check of self-pairing`.

### Task 12: Owner steps (deploy and real-device checklist)

Not automated; the implementer writes these into `docs/superpowers/plans/2026-11-26-pairing-part4-followups.md` at the end and does none of them.

- [ ] **Deploy order:** Yomi Connect first (the QR's `/k/` pages must exist before any TV shows the QR), then the server image, then the TV app.
  - Connect: deploy the binary (`deploy/deploy.sh`), then re-run `deploy/setup-vps.sh` for the Caddyfile (`log_skip` for `/k/*` and `/onthoud*`).
  - **Website menu (yomi.watch, outside this project): Inloggen → `https://connect.yomi.watch/naar-je-server`** (D1).
  - Check: `curl -sI https://connect.yomi.watch/k/K7MQ2F` → 200 with the CSP; `curl -sI https://connect.yomi.watch/` → 302 to `/naar-je-server`; `journalctl -u caddy` shows no `/k/` lines.
- [ ] **TV:** the pairing screen shows the QR; the phone camera (iPhone and Android) opens `connect.yomi.watch/k/<code>`; from 2–3 m the QR scans.
- [ ] **Camera-app route:** on a phone that signed in once before (Safari/Chrome, not the installed app), the `/k/` page lists the server with its name, "laatst gebruikt"; choosing it signs in if needed and lands on the card with the code; Koppelen (no password) pairs the TV within seconds. On a fresh phone the address field works. On iPhone the home-screen hint shows.
- [ ] **In-app scanner:** in Chrome on Android (native detector) and in Safari and the installed app on iPhone (fallback), Apparaten › QR-code scannen reads the TV's code; denying the camera shows the message.
- [ ] **Locked TV:** pair as a profile-only user with a PIN profile → the TV starts on the PIN screen, Back asks to exit, the menu's profile circle cannot be chosen; restart the TV → PIN again. Without a PIN it starts at home.
- [ ] **Household user:** pairs a TV → it shows all profiles; the user sees it in Apparaten with Ontkoppelen (no password) and no lock select, and does not see TVs others paired; the manager sees it with Ontkoppelen (password) and the lock select; the admin's Devices shows "gekoppeld door {user}" and Events shows `device_paired` by that user.
- [ ] **Local-code flow:** on a TV choose "Adres zelf invoeren", type the server address, enter the shown code in the web version → paired.
- [ ] **Entry page:** `connect.yomi.watch/naar-je-server` (the website's Inloggen link) lists the servers used in that browser and forwards to `/inloggen`.

---

## Self-review

- **Spec coverage:**
  - Claim with the user's household / profile lock, local-code flow included: Task 2 (C7, C14), confirm copy Task 8.
  - Locked devices on the TV (skip "Wie kijkt er?", never switch, PIN at every start): Task 3 (`lockedProfileId`), Task 4; PIN at every start already holds (the TV keeps the session in memory only).
  - QR on the TV pairing screen with the Connect URL: Tasks 1, 5.
  - In-app scanner with BarcodeDetector and a small fallback (C3): Task 9.
  - Connect `/k/<code>` with remembered servers, address field, iPhone hint: Tasks 6–7.
  - yomi.watch "Naar je server", same origin as the list (C1, D1: stable URL linked from the website): Tasks 6–7; filling the list (spec's own call, C10): Task 10.
  - "Apparaten › Tv koppelen" and `/koppelen?code=` with sign-in in between: Task 8.
  - Managing users lock/unlock household TVs in the web, admin list shows lock and who paired: already built (see top); Task 3 adds the names to the web list and the user's own unpair (D3), Task 2 the `byUser` event. No password for pairing (D2): Task 2 `TestClaimNeedsNoPasswordConfirmation`.
  - Rate limits per user (C5): Task 2. Connect never learns usernames: claim sends only the code (unchanged protocol), `/onthoud` only the address (Task 6 `TestNoViewerDataInRemember`, Task 10 fragment test), no access logs (Task 7).
  - Anti-goal "TV not slower": bundle budget in Tasks 4–5, scanner lazy chunk in Task 9.
- **Type consistency:** `normalizeCode`/`codeFromScan`/`pairUrl` (Task 1) used in Tasks 5, 8, 9; `ApprovePending`/`ErrCodeAlreadyApproved` (Task 2) only in Task 2; `lockedProfileId` (server JSON, Task 3) = `ServerInfo.lockedProfileId` (Task 4); `rememberUrl` (Task 3) consumed in Task 10; `noProfilePath` (Task 8) consumed in Task 10; `Detect`/`createDetector`/`scanLoop` defined and used in Task 9; Connect `KnownOrigin` (Task 6) feeds `web.Config.Known`; `servers.js` names (Task 7) match the `/onthoud` metas of Task 6 (`yomi-server`, `yomi-back`).
- **Review Focus:** each item has its named test (Tasks 2, 2, 4, 6, 9).
- **Proportion:** signatures, routes, copy and test assertions only; no function bodies. The length comes from three repos and the fixed copy the canvas pins.
