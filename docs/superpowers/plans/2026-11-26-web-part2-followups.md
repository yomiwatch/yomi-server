# Part 2 follow-ups (web version)

Collected when part 2 finished (2026-11-26). Rulings, owner decisions and deferred minor review findings.

## For part 3 (internet access) and later

- password confirmation is covered by the 5/min limiter but not the account lockout — review in internet-exposure hardening.
- Task 9: ⚠️ manual checks (fullscreen, orientation lock, iPhone ManagedMediaSource, next episode on a real series, production CSP) → carry to Task 14 e2e and to the owner's own test list.
- Task 13: ⚠️ icons byte-identical to yomi-tv outputs — confirmed with cmp; status-bar/safe-area look → owner's phone test list.
- Task 14: ⚠️ manual phone check (Step 4) needs a real device → owner's test list.

## Rulings and owner decisions

- Ruling: yomi-tv gen-codes output changes after part 1 (moved shared codes, new TV codes) — regenerate and add TV texts in a separate commit after the behaviour-identical move — plan expected "unchanged", which predates part 1 — cost if wrong: none.
- Ruling: 'Ingelogd blijven' defaults to checked, as the canvas design shows (brief's test expected false) — owner's design is binding — cost if wrong: one click.
- Owner ruling C1: ask the user password before every change in Huishouden beheren and before locking TVs; valid 10 minutes.

## Deferred minor findings

- Task 1: minor (deferred): src/i18n/en.json (errors.profile_locked): ends with a full stop ("This TV is locked to another profile."), and nl.json likewise; every other error t
- Task 1: minor (deferred): src/i18n/en.json / nl.json (errors.invalid_secret_hash): not in the ruling's list; reuses the "didn't understand the request" text. Reasonable and d
- Task 1: minor (deferred): src/core/api/http.ts:23: `method !== "GET" && method !== "HEAD"` is case-sensitive; a lowercase "get" would get a Content-Type. Callers use uppercas
- Task 1: minor (deferred): src/core/boundary.test.ts:23: the import regex also matches the words `from`/`import` followed by a quote inside comments or strings (false positive
- Task 1: minor (deferred): src/core/i18n/translate.ts:44: `import.meta.env.DEV` ties core to Vite; fine for both builds today, but note it if core is ever consumed by somethin
- Task 2: minor (deferred): TestUnknownAPIPathStaysJSON404 uses substring match instead of decoding code
- Task 2: minor (deferred): spa path rules (top-level file, no dotfiles/dot segments) untested with "/" prefix
- Task 3: minor (deferred): N+1 browserOwnerManages query in GET /web/devices
- Task 3: minor (deferred): stopDisallowedPlays heavier than needed after password change
- Task 3: minor (deferred): RevokeOthers session+device delete not in one transaction
- Task 3: minor (deferred): test edge gaps (task-3-review.md #4); users_test ignores errors
- Task 3: minor (deferred): missing/invalid lockedProfileId answers 400 invalid_json
- Task 4: minor (deferred): **The household check and the store call are separate steps (web_household.go:546-616, then e.g. 740, 817, 837, 941).** This is the imple
- Task 4: minor (deferred): **No test covers the web route stopping plays (web_household.go:727).** `PUT /web/household/profiles/{id}` with `maxAge` is supposed to s
- Task 4: minor (deferred): **`withByUser` is in the wrong file (web_household.go:536-543).** It is defined in web_household.go but also used by admin_manage.go:406.
- Task 4: minor (deferred): **`invitationCreators` loads every household's invitations (web_household.go:664).** `webHousehold` uses it to fill `createdBy`, but only
- Task 4: minor (deferred): **`webUpdateProfile` accepts `pin` and ignores it (web_household.go:715).** It decodes `profileBody`, so a `pin` in the body is accepted 
- Task 5: minor (deferred): vite.config.ts:23 and README "Developing the web version": the default `YOMI_DEV_API` is `http://localhost:8098`, but the README Ports se
- Task 5: minor (deferred): tsconfig.json:21 `@core/*` is hard-wired to `../../../yomi-tv/...` while vite honours `YOMI_TV_DIR`. With a relocated yomi-tv, `npm run t
- Task 5: minor (deferred): package.json:15 `e2e` runs `playwright test`, but there is no playwright config or specs, so it fails or finds nothing. The implementer n
- Task 5: minor (deferred): web.test.ts:55-58 covers the 204 path only for `logout`. Fine for now, since `request()` is shared and tested in the TV.
- Task 5: minor (deferred): Process: the implementer's report admits the RED run was never captured cleanly (TDD evidence weak). Nothing to fix in the code.
- Task 5: minor (deferred): check-css.mjs lists only `theme.css`; each new stylesheet must be added by hand. Consider globbing `src/**/*.css` so later tasks cannot f
- Task 6: minor (deferred): **router.tsx:163, 172, 195: the Guard bypasses the injected `tabStore`.** It uses its own module-level `createStorage(() => sessionStorag
- Task 6: minor (deferred): **session.ts:812 + router.tsx:177: clearing `afterLogin` in `signOut()` has no effect.** Right after `signedOut()` sets the status, the G
- Task 6: minor (deferred): **session.ts:745-751: a stale `unauthorized` can drop a fresh profile session.** A ys_ request sent with the old token can fail after a r
- Task 6: minor (deferred): **session.ts:745-751 + 722-728: a possible endless restart loop.** With a single profile without a PIN, a server that keeps rejecting fre
- Task 6: minor (deferred): **session.ts:756-781: `choose`/`enterPin` do not check `run`.** A selection that resolves after `signOut()`/`start()` still calls `activa
- Task 6: minor (deferred): **session.ts:709-712: capabilities are re-sent on every `start()`.** This includes each ys_ re-check. It is harmless but wasted traffic. 
- Task 6: minor (deferred): **No component test for `Guard`/`AppRouter`.** The memo-plus-navigate behavior is checked only by typecheck/build. The brief did not ask 
- Task 6: minor (deferred): remembered page stays in sessionStorage if no profile is ever chosen
- Task 8: minor (deferred): Banner markup is duplicated almost verbatim between `Banner.tsx:92-110` and `Detail.tsx:339-357`: the logo-or-title `Show`, the meta row 
- Task 8: minor (deferred): `Grid.tsx:654-657`: IntersectionObserver only fires when intersection changes. If the sentinel is still inside the 600px margin after a p
- Task 8: minor (deferred): `createLoad` passes an `AbortSignal`, but only Search uses it. Home, Grid, Favorites, Detail and the episode load call `tv.*` without the
- Task 8: minor (deferred): A11y details. `ProfileMenu` uses `aria-haspopup="true"` but the list has no `role="menu"`, so it announces as a menu without menu semanti
- Task 8: minor (deferred): Small additions beyond the brief: an "Account" item in the desktop menu, a "Vanaf begin" secondary button, a "Play {S·E}" label for an un
- Task 8: minor (deferred): Hard-coded colours: `#fff` outlines and `rgba(11,13,16,…)` in `shell.css` and `browse.css` could use theme tokens. `Detail.tsx` (377 line
- Task 9: minor (deferred): unsupported-browser Back links to /title/<episodeId> for an episode
- Task 9: minor (deferred): **PlayerPage.tsx:564 and :702: the phone check in JS does not match the CSS.** The auto-fullscreen and landscape lock run on any `(pointe
- Task 9: minor (deferred): **PlayerPage.tsx:580-581: `pending` can stick.** It is cleared only when `playback.decision` changes. If `changeTracks` fails, or the dec
- Task 9: minor (deferred): **PlayerPage.tsx:480 (pagehide) vs bfcache.** `pagehide` stops the playback for good. If the page is restored from the back/forward cache
- Task 9: minor (deferred): **Controls.tsx:284: the mute toggle's label.** It is labelled "Volume" with `aria-pressed`. A screen reader announces "Volume, pressed" f
- Task 9: minor (deferred): **caps.ts:980-982: `canPlayHere(g)` only half uses its seam.** It checks MSE on `g`, but `Hls.isSupported()` always reads the real global
- Task 9: minor (deferred): **Tests: some of the brief's behaviour has no test.** Not covered: the 3 s auto-hide (and its holds for menu and scrub), Esc (exit fullsc
- Task 9: minor (deferred): **Subtitle cues sit under the bottom controls on desktop.** The implementer saw this in the manual check (report concern 4). It is a visi
- Task 9: minor (deferred): **PlayerPage.tsx size (431 lines).** `Player` holds the clock, visibility, fullscreen, tracks, keyboard and end/failure handling in one f
- Task 10: minor (deferred): household error repeated per lockable TV row
- Task 11: minor (deferred): en.json/nl.json: dead keys `hh.loadFailed`, `hh.invite.whole`, `hh.invite.one` are never used. ProfileChoice uses `hh.wholeHousehold` and
- Task 11: minor (deferred): ShareLink.tsx:959 and `share.mobileNote` ("intrekken kan bij Gebruikers" / "you can revoke it under Users"): for a Wachtwoordlink (UserDi
- Task 11: minor (deferred): ProfileDialog.tsx:630-633, :710. If a PIN was typed and then "Pincode verwijderen" is ticked, the disabled field still holds the text. Wh
- Task 11: minor (deferred): ProfileDialog.tsx:688-703. If a profile's maxAge is not in `ages`, no option is selected, the select shows "Geen leeftijdsgrens", and a s
- Task 11: minor (deferred): Test gaps: changing or removing a PIN on an existing profile, deleting a user, "Uitloggen op alle apparaten", and the copy button and its
- Task 11: minor (deferred): The brief did not ask for a confirmation when revoking an invitation (Household.tsx:392). It is harmless, and the report already mentions
- Task 12: minor (deferred): Invitation.tsx:76 and PasswordLink.tsx:44. Inconsistent error handling: Invitation clears the password after any failure, including `user
- Task 12: minor (deferred): Invitation.tsx:28-52. `LinkShell`, `InvalidLink`, `clearTabProfile` and `MIN_PASSWORD` are shared helpers living in a page file that Pass
- Task 12: minor (deferred): links.test.tsx. Missing coverage for `rate_limited` (429), `invalid_username`, a server-side `password_too_short`, and the password-link 
- Task 12: minor (deferred): Invitation.tsx:69 and PasswordLink.tsx:32. The GET failure for a non-410 error (network or 429) shows only an error with a sign-in link a
- Task 12: minor (deferred): links.css. The hardcoded fallback colors (`#f2b544`, `#0b0d10`) duplicate theme tokens. Use the tokens only.
- Task 13: minor (deferred): InstallSheet.tsx:396 and :434/:439. The sheet declares `aria-modal="true"` but has no focus trap, no initial focus and no Escape handling
- Task 13: minor (deferred): InstallSheet.tsx:27 and install.ts:76. The fresh login is consumed when status becomes ready. If Chrome fires `beforeinstallprompt` after
- Task 13: minor (deferred): index.html:10-11. `mobile-web-app-capable` and `apple-mobile-web-app-status-bar-style=black-translucent` were not in the brief. black-tra
- Task 13: minor (deferred): install.ts:595-606. readInstallEnv has no direct test: the matchMedia and navigator.standalone wiring is only exercised through the injec
- Task 14: minor (deferred): shell shows old name after editing the active profile until reload
- Task 14: minor (deferred): Docker container logs 'Yomi Connect not reached' with YOMI_CUSTOM_URL set (not investigated)
- Task 14: minor (deferred): `web/admin/e2e/console.ts:96`: the "API 4xx is contract" exemption now covers `/api/` for the admin specs too, which have no reason to hi
- Task 14: minor (deferred): `web/app/e2e/a11y.spec.ts:299-304`: the install-sheet check is conditional (`if (await sheet.isVisible())`). Whether the sheet is axe-che
- Task 14: minor (deferred): `web/app/src/pages/Profiles.tsx:1013` and the `pin.clearLabel` and `account.brand` changes have no unit assertion. The label-in-name beha
- Task 14: minor (deferred): `session.ts:1117`: `refreshProfiles` refreshes only the list. Editing or deleting the active profile (name or colour) leaves the shell st
- Task 14: minor (deferred): `web/app/e2e/smoke.spec.ts:553`: "Start is visible" is only checked as a link named "Home" in the nav. This is acceptable under en-US, bu
- Final: minor (deferred): router.tsx has its own error-text copy without the cancelled case
- Final: minor (deferred): password prompt can appear twice if the 10 min expire between two requests of one save
