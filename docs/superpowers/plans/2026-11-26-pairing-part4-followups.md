# Part 4 follow-ups (self-pairing and QR)

Collected when part 4 finished (2026-11-26). Deploy notes, the real-device checklist, owner decisions, rulings and deferred minor review findings. Plan: `2026-11-26-pairing-part4.md` (Task 12 holds the owner steps); spec: `../specs/2026-11-25-users-web-friends-design.md`.

## Before deploying

- **Deploy order: Yomi Connect, then the server, then the TV app.** The QR's `/k/` pages must exist before any TV shows the QR.
  - Connect: deploy the binary (`deploy/deploy.sh`), then re-run `deploy/setup-vps.sh` for the Caddyfile (`log_skip` for `/k/*` and `/onthoud*`).
  - **Website menu (yomi.watch, outside this project): Inloggen → `https://connect.yomi.watch/naar-je-server`** (D1).
  - Check: `curl -sI https://connect.yomi.watch/k/K7MQ2F` → 200 with the CSP; `curl -sI https://connect.yomi.watch/` → 302 to `/naar-je-server`; `journalctl -u caddy` shows no `/k/` lines.
- Connect's `GET /` is now a 302 to `/naar-je-server` (it used to be a JSON 404). Check that no uptime monitor or script expects the old answer.
- Owners with a custom URL: their reverse proxy must pass `/api/v1/connect-proof` through to Yomi for requests from Connect, or Connect never verifies the custom URL.
- **Upgrade servers before TVs.** A new TV's QR opens `<server>/koppelen`; against a friend's server that has not upgraded to part 4 that page does not exist (dead page). The deploy order covers the owner's own server; tell friends to upgrade their server first.
- Custom URLs are not remembered by the remember pass yet: `GET /web/server` gives a `rememberUrl` only in Connect mode (fix wave, I1). A custom-URL server is not added to the Connect list after sign-in; its users type the address once on the `/k/` page or use the in-app scanner.

## Real-device checklist

Not automated; the owner does these.

- [ ] **TV:** the pairing screen shows the QR; the phone camera (iPhone and Android) opens `connect.yomi.watch/k/<code>`; **from 2–3 m** the QR scans.
- [ ] **Camera-app route:** on a phone that signed in once before (Safari/Chrome, not the installed app), the `/k/` page lists the server with its name and "{address} · laatst gebruikt" on the first row; choosing it signs in if needed and lands on the card with the code; Koppelen (no password) pairs the TV within seconds. On a fresh phone the address field works. On iPhone the home-screen hint shows.
- [ ] **In-app scanner:** in Chrome on Android (native detector) and in Safari and the installed app on iPhone (**the qr-scanner fallback, under the server's real CSP**: the automated tests did not cover this), Apparaten › QR-code scannen reads the TV's code; denying the camera shows the message.
- [ ] **Pairing card:** the line "Koppel alleen een tv die nu voor je staat." shows near Koppelen, both with a typed code and with a code from the QR.
- [ ] **Locked TV:** pair as a profile-only user with a PIN profile → the TV starts on the PIN screen, Back asks to exit, the menu's profile circle cannot be chosen; restart the TV → PIN again. Without a PIN it starts at home.
- [ ] **Household user:** pairs a TV → it shows all profiles; the user sees it in Apparaten with Ontkoppelen (no password) and no lock select, and does not see TVs others paired; the manager sees it with Ontkoppelen (password) and the lock select; the admin's Devices shows "gekoppeld door {user}" and Events shows `device_paired` by that user.
- [ ] **Local-code flow:** on a TV choose "Adres zelf invoeren", type the server address, enter the shown code in the web version → paired.
- [ ] **Entry page:** `connect.yomi.watch/naar-je-server` (the website's Inloggen link) lists the servers used in that browser and forwards to `/inloggen`.

## Owner decisions and rulings

- **D1 (decision 16) yomi.watch** is the marketing website, built outside this project; its menu gets **Inloggen** → `https://connect.yomi.watch/naar-je-server`. No `yomi.watch` block in Connect's Caddy, no DNS step.
- **D2 (decision 17) No password before pairing a TV**, also when the pairing locks it to a profile-only user's profile (C6).
- **D3 (decision 18) A user may see and unpair the TVs they paired themselves**, within their household, without a password; no lock/unlock for non-managers (C15).
- Owner (2026-11-26): plan approved; declined the extra "unpair your TVs on password change" task.

Every ruling line from the ledger, in order:

- 3↔8 — web/app api/types.ts serverName type — both list it — Ruling: Task 3 owns the type change ({name, rememberUrl}); Task 8 only uses it — avoids double edit — cost: none
- 4↔5 — bundle budget measured in Task 4 Step 1 — Ruling: measure before Task 4 (Task 1 adds no TV import, tree-shaken) — cost if wrong: budget baseline slightly high
- 7 — mark.svg source path yomi-tv/assets/brand/yomi-mark.svg — path may differ — Ruling: implementer copies the actual yomi-mark.svg wherever it lives
- Ruling: run tasks in different repos in parallel (Connect 6–7 alongside 1–5; server and TV tasks alongside each other once Task 1 is in) — no shared files or working trees, owner asked for more agents — cost if wrong: one rebase of a commit order, no conflicts possible across repos.
- Ruling: custom URL counts as known only after the part 3 Ed25519 proof against the custom URL (verified-at column, cleared on change, daily re-verify) — spec anti-goal of no open redirect / phishing via trusted origin outweighs plan text — cost if wrong: custom-URL servers aren't remembered until verified (refusal page has a Terug button).
- Task 3: implementer done 920d1f7. Ruling (implementer concern 1): profile-only user's own TV counts only while locked to their profile — anti-goal profile isolation — cost if wrong: user loses sight of a TV the admin re-locked (admin can still manage it). Sent to implementer before review.
- Task 9: complete (server 9286eb1..39d85c2, review clean). Ruling: brief's literal grep matches entry only via glue method name; library body only in lazy chunks — intent of the constraint met — cost if wrong: none.
- Ruling: I3 — add one warning line on the pairing card ("Koppel alleen een tv die nu voor je staat.") — keeps D2, costs one sentence — cost if wrong: owner removes a line.
- Ruling: fix wave also takes cheap items: M2 "· laatst gebruikt" first row only (canvas), Task 8 badge snapshot waits for ready, Task 7 loadServers filters stored urls, Task 2 delete user's unused claimed codes on household/profile change — cheap and close real edges — cost if wrong: small extra diff.

## Deferred minor findings

From the ledger (verbatim), then the final review's minors. The final review's triage: **none of the deferred minors must be fixed before deploy; all can wait.** The fix wave fixed the ones marked below.

- Task 4: minor (deferred): onProfile ternary repeated in 4 screens, no screen test for locked; MenuRail ProfileItem useFocused without node / onOk wiring awkward
- Task 1: minor (deferred): qr.ts header comment mentions share-link dialog; code.test lacks leading-dash / javascript: cases
- Task 5: minor (deferred): fail-after-waiting QR hide untested; svg border-radius clipping cosmetic; import order Pairing.tsx:210
- Task 4: minor (deferred): stale-recheck guard has no regression test; profile_not_found error text on TV may be generic
- Task 6: minor (deferred): plan 2026-11-22-yomi-connect.md:66 NormalizeCode doc lacks dash rule; 429/error page titles are implementer wording (owner copy check)
- Task 2: minor (deferred, final review should triage): user moved to another household before exchange — pending claim still lands TV in old household (delete user's unused claimed codes on household change); TestDevicePairedEventByUser can panic on empty; Connect variant of TestClaimedCodeDiesWithUser **Fixed in the fix wave (first item):** `users.SetBinding` deletes the user's unused claimed codes when the household or profile changes (`TestBindingChangeDeletesPendingClaims`); the other two items still wait.
- Task 3: minor (deferred): stale comment tv.go:68-69 (password for removing a TV → "for a manager"); no test household user keeps own TV once locked; unpair test doesn't assert playback stop; Connect==nil rememberUrl branch untested **Fixed in the fix wave (last item):** `TestWebServerRememberURL` now covers `Connect == nil` (with the I1 fix); the other items still wait.
- Task 6: deferred: yomi-server sends custom URL only on change/startup → verification may wait up to 1 h if proxy not up (server could re-send after listener up); IPv6-only custom URL hosts can't verify (documented); rate_limited check stored with empty checked-at → immediate recheck (harmless)
- Task 7: minor (deferred): loadServers doesn't filter stored url by normalizeAddress (defense in depth); remember page stores server unnormalised; DOM glue untested; real-browser CSP console check pending (controller to do in final) **Fixed in the fix wave (first item):** `loadServers` drops entries whose url is not exactly `normalizeAddress(url)`; the other items still wait.
- Task 10: minor (deferred): no separate RED run; session↔router circular import (move noProfilePath to own module); no tests for standalone / throwing serverName(); profile-requiring afterLogin returns to "/" after pass (brief rule)
- Task 8: minor (deferred, final should triage #1): "Gekoppeld" badge can land on an old TV when claim finishes before the list loaded (snapshot only when ready) — likely in QR flow; polling lacks fake-timer tests; dead try/catch around refetch; empty household name while me() null; loose paste filter; profile name not bold (canvas); test-server /web/server only when signedOut **Fixed in the fix wave (first item):** the snapshot comes from the last loaded list; with none loaded no row is marked; the other items still wait.
- Task 9: minor (deferred): same code scanned twice doesn't refill; pagehide leaves dead overlay after bfcache restore; absolute px offsets in scanner.css on short phones; scan.failed state untested; foreign-QR throttle tested only in loop
- Task 11: minor (deferred): qr.spec copies QrCode markup constants; connect.spec afterAll lacks SIGKILL fallback; no-password-dialog check after success only; node --test dir form fails on Node 24 (plan text) — README uses glob
- Final review M1: **the custom-URL check runs inside the request.** yomi-connect `internal/api/api.go:429-435`: `setCustomURL` runs the check (up to 8 s) inside the address PUT, under the server lock, followed by DNS deletes; the client timeout is 10 s, so a slow host can push the PUT past it. It heals itself because the result is kept; running the check after responding would be cleaner.
- Final review M2: "laatst gebruikt" copy differed from the canvas. **Fixed in the fix wave:** the first row shows "{address} · laatst gebruikt" (en "· last used"), the others "{address}" (`serverRow` in `servers.js`).
- Final review M3: **the remembered list can be planted with any name.** yomi-connect `servers.js` / `/onthoud`: any registered, verified server can add an entry with an arbitrary `#naam` (e.g. "Thuis") to a visitor's list. The host is shown next to the name, and this is inherent to the spec's "servers Connect knows". Possible change: show the host first when the entry is not the one used last.
- Final review M4: a new TV against an old server lands on a dead page; covered in "Before deploying".

## Later improvements

- **Remember custom URLs again (after I1).** Connect could report the custom-URL check result in the address PUT response (verified or not); the server stores it and sets `rememberUrl` for a custom URL once Connect has verified it, so verified custom-URL servers opt back in to the remember pass.

## Not done by agents

- Phone scans of the TV QR (camera app and in-app scanner, iPhone and Android, from 2–3 m), and the in-app scanner fallback under the real CSP.
- The real Connect deploy (`deploy/deploy.sh`, `deploy/setup-vps.sh`), the curl/journalctl checks, and the yomi.watch website's Inloggen link.
- Everything in the real-device checklist above.

