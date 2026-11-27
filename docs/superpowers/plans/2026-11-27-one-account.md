# One Account Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Administrators become users with a **server admin** right: one account type, one sign-in page (`/web/login`), one session cookie for `/web` and `/admin`.

**Architecture:** The `users` table gets `is_admin` and `must_change_password`; the `admins` and `admin_sessions` tables and package `internal/admins` go. The admin API authenticates with the existing user session (cookie per scheme from part 1, `userCookieName`) and requires `is_admin`. The admin UI keeps only first-start setup and sends everything else about signing in to the web app. Granting the right is a switch on the *Gebruikers* page.

**Tech Stack:** Go 1.27, SQLite migrations (`internal/db`), Solid + Vite + TypeScript (web/admin, web/app), Vitest, Playwright e2e.

**Spec:** `docs/superpowers/specs/2026-11-27-one-port-one-account-design.md` (part 2 = decisions 1–12; part 1 is built).

## Global Constraints

- No data migration: existing admin accounts are dropped (the app is not deployed). Existing users stay. Schema changes go in **new** migrations (`schema_v15.sql`, `schema_v16.sql`); existing migration files are never edited (`internal/db/db.go`: "Append new migrations at the end; never change existing ones").
- Only a **whole-household** user (`profile_id IS NULL`) can be server admin (table CHECK). Server admin is independent of `can_manage`.
- Password minimum **10** characters for everyone (`users.MinPasswordLen`).
- Nobody can revoke their own server-admin right; the **last** server admin can be neither revoked, nor deleted, nor bound to a profile, nor removed by deleting its household.
- Sign-in page: `/web/login`, with `?next=` accepted only for same-origin paths starting with `/admin/` or `/web/`, without `//`, backslashes or control characters.
- UI names: **Serverbeheer** / *Server admin* (the new right); the household right "Mag beheren" becomes **Huishouden beheren** / *Manage household*.
- New API error codes in `internal/apierr/codes.go` with a comment, plus `errors.<code>` in `web/admin/src/i18n/{en,nl}.json` and, for codes the web API can return, `web/app/src/i18n/{en,nl}.json`. Removed codes are removed from code, translations and README alike.
- Tracked placeholders `internal/adminui/dist/index.html` and `internal/webapp/dist/index.html` are never committed as built files (`git checkout --` both after any npm build or e2e run).
- Commit directly on `main`, one commit per task (more only for review fixes), each ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Do not push.
- Every task ends with `gofmt -l` empty, `go vet ./... && go test ./...` green, and `npm run typecheck && npm test` green in each app it touches. The **e2e suites** are required green from Task 5 on (Tasks 2–4 change the sign-in flow step by step; between them the admin UI's e2e may fail).

## Review Focus

1. A signed-in user **without** the admin right opening `/admin/` or calling any `/admin/api/v1/...` route other than `GET /session` and `GET/POST /setup` gets `403 admin_required`, never data (Task 2 `TestAdminAPIRequiresAdmin`).
2. `?next=//evil.example/x`, `?next=https://evil.example/`, `?next=/admin/..//x` and `?next=/\evil` are ignored after sign-in, never followed (Task 4 `safeNext` tests).
3. Two browsers race the first setup: exactly one `POST /setup` gets 201, the other `409 already_set_up` (Task 2 `TestSetupOnlyOnce`).
4. A user with `must_change_password` cannot use the catalog, playback, household or admin API until they change it; sign-out and `GET me` still work (Task 2 `TestMustChangeGates`).
5. Deleting the household that contains the last server admin, or binding that user to a profile, is refused (Task 3 `TestLastAdminProtected`).

---

### Task 1: Users store: admin right, forced password change, first admin

**Files:**
- Create: `internal/db/schema_v15.sql`
- Modify: `internal/db/db.go` (register v15), `internal/users/users.go`, `internal/users/sessions.go` (session lookup returns the new fields), `internal/users/passwordlinks.go` (column list), `internal/accounts/password.go` + move `internal/admins/words.go` → `internal/accounts/words.go` (`TemporaryPassword`)
- Test: `internal/users/users_test.go`, `internal/db/db_test.go`

**Interfaces:**
- Produces (package `users`):
  - `User` gains `IsAdmin bool`, `MustChangePassword bool`; `userColumns` and every SELECT that fills a `User` include them.
  - `ErrLastAdmin`, `ErrCannotChangeOwnAdmin`, `ErrAlreadySetUp`.
  - `func (s *Store) CountAdmins(ctx) (int, error)`.
  - `func (s *Store) CreateFirstAdmin(ctx, username, password string, householdID int64) (User, error)`: one atomic `INSERT … WHERE NOT EXISTS (SELECT 1 FROM users WHERE is_admin = 1)`; `ErrAlreadySetUp` when one exists; normal username/password validation (`ErrUsernameTaken`, length errors).
  - `func (s *Store) SetAdmin(ctx, actorID, id int64, on bool) error`: `ErrNotFound`; `ErrInvalidBinding` when turning on for a profile-bound user; `ErrCannotChangeOwnAdmin` when `actorID == id`; `ErrLastAdmin` when turning off the last one.
  - `func (s *Store) ResetPassword(ctx, id int64) (string, error)` and `ResetPasswordByName(ctx, username string) (User, string, error)`: temporary password (`accounts.TemporaryPassword`), `must_change_password = 1`, all sessions and browser devices revoked (`revokeAll`), lockouts cleared.
  - `ChangePassword` clears `must_change_password`.
  - `Delete` returns `ErrLastAdmin` for the last server admin; `SetBinding` returns `ErrInvalidBinding` when an admin would get a profile.
- `schema_v15.sql`: `ALTER TABLE users ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0,1))`, `ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0,1))`, and a trigger (or checks in the store, plus a test) that keeps `is_admin = 0` whenever `profile_id IS NOT NULL`. The `admins` tables stay until Task 2.

- [ ] **Step 1: Write the failing tests** in `users_test.go`: `TestCreateFirstAdmin` (first call ok with `IsAdmin`, second `ErrAlreadySetUp`; concurrent calls from 5 goroutines → exactly one success), `TestSetAdmin` (on/off; profile user → `ErrInvalidBinding`; self → `ErrCannotChangeOwnAdmin`; last → `ErrLastAdmin`), `TestDeleteLastAdmin`, `TestBindAdminToProfile`, `TestResetPassword` (old password fails, temporary works, `MustChangePassword` true, sessions gone; `ChangePassword` clears it), `TestTemporaryPasswordShape` (in accounts: matches `^[a-z]+-[a-z]+-[a-z]+-\d{2}$`). `db_test.go`: a fresh database has both columns.
- [ ] **Step 2: Run** `go test ./internal/users/ ./internal/accounts/ ./internal/db/` — expected: FAIL (undefined).
- [ ] **Step 3: Implement** as specified (keep `internal/admins` compiling: it can call `accounts.TemporaryPassword` until Task 2 deletes it).
- [ ] **Step 4: Run** `go vet ./... && go test ./...` — expected: PASS.
- [ ] **Step 5: Commit** — "One account: users can be server admin and be made to change their password".

### Task 2: The admin API on the user session; admins removed

**Files:**
- Create: `internal/db/schema_v16.sql`
- Delete: `internal/admins/` (whole package), `internal/httpapi/admin_accounts.go` (+ its test)
- Modify: `internal/httpapi/admin.go` (routes, `requireAdmin`, `session`, `setupStatus`, `setup`; remove `login`, `logout`, `/me*`, `/admins*`, admin cookie code), `internal/httpapi/api.go` (no `Admins`, no `loginLimit`/`passwordLimit` for admins), `internal/httpapi/origin.go` (`hasSessionCookie` without `yomi_admin`), `internal/httpapi/web_auth.go` and `web_account.go` (must-change gating; `me` fields), `internal/httpapi/admin_users.go` (`invitationCreators` without the admins join; `CreatedByUser: <admin user id>`), `internal/users/invitations.go` (no `CreatedByAdmin`), `internal/httpapi/slowlog.go`, `internal/apierr/codes.go`, `cmd/yomi-server/resetpassword.go` (+ test), the e2e helpers `web/admin/e2e/server.ts` and `web/app/e2e/setup.ts` (the setup cookie is now the user cookie `yomi_user`), README (First start, Upgrading, Forgot your password, Admin API, Origin check, error codes).

**Interfaces:**
- Consumes: Task 1's store API; part 1's `a.userCookieName(r)`, `cookieUser`/`requireUser` (web_auth.go), `startUserSession`, `requestOrigin`.
- Produces:
  - `requireAdmin(next)`: the request's user session (same lookup as `cookieUser`); none → `401 admin_unauthorized`; `MustChangePassword` → `403 password_change_required`; not `IsAdmin` → `403 admin_required` (new code `CodeAdminRequired`). Puts the `webUser` in the context; `adminFromContext` is replaced by `currentUser(r) users.User`.
  - Admin routes left open: `GET /session`, `GET /setup`, `POST /setup`, `GET /rating-systems`. Everything else uses `requireAdmin`. Removed: `POST /login`, `POST /logout`, `GET /me`, `PUT /me/password`, `/me/sessions*`, `/admins*`.
  - `GET /admin/api/v1/session` → `{setUp, onboardingDone, user: {id, username, isAdmin, mustChangePassword} | null}`; `setUp` = `CountAdmins > 0`.
  - `POST /admin/api/v1/setup` → `users.CreateFirstAdmin(…, household 1)`, then `startUserSession(stay=true)` (browser device in household 1), `201 {user}`; `409 already_set_up` via `ErrAlreadySetUp`; rate limit as today.
  - Web API: while `MustChangePassword`, every cookie request except `POST /web/logout`, `GET /web/me`, `PUT /web/me/password` and `GET /web/server` gets `403 password_change_required` (also the TV API reached with the cookie). `GET /web/me` user JSON gains `isAdmin` and `mustChangePassword` (`userJSON` everywhere).
  - `schema_v16.sql`: rebuild `users` and `invitations` without `created_by_admin`; `DROP TABLE admin_sessions; DROP TABLE admins;`.
  - `yomi-server reset-password <username>` works on users (`ResetPasswordByName`); no users with the admin right → "No administrator exists yet. Open http://<host>:<port>/admin/ to set up the server."; unknown name → `No user "<name>".`; success prints "New temporary password for <name>: <pw>", "Sign in at http://<host>:<port>/web/login and choose your own password.".
  - Removed codes (code, translations, README): `admin_not_found`, `cannot_delete_self` (unless reused by Task 3), `admin_session_not_found`, `cannot_reset_self`, `not_set_up`, and anything only `admin_accounts.go` used; keep `admin_unauthorized`, `password_change_required`, `already_set_up`, `last_admin`.

- [ ] **Step 1: Write the failing tests** (httpapi, using the shared helpers; update the helpers so "admin" requests sign in as a user with `is_admin`): `TestSetupCreatesAdminUser` (201, cookie `yomi_user` on plain http, `GET /session` shows `isAdmin: true`; the user is in household 1 and can sign in at `POST /api/v1/web/login`), `TestSetupOnlyOnce` (two concurrent setups → one 201, one 409), `TestAdminAPIRequiresAdmin` (no cookie → 401 `admin_unauthorized`; user without the right → 403 `admin_required` on `GET /admin/api/v1/status`, `PUT /settings`, `GET /users`; `GET /session` → 200 with `isAdmin:false`), `TestMustChangeGates` (after `ResetPassword`: `GET /api/v1/web/me` 200 with `mustChangePassword: true`; `GET /api/v1/web/household` and `GET /admin/api/v1/status` → 403 `password_change_required`; `PUT /api/v1/web/me/password` → 204, then both work), `TestOldAdminRoutesGone` (`POST /admin/api/v1/login` → 404 JSON). `cmd/yomi-server/resetpassword_test.go`: rewritten for users. `db_test.go`: after migration the `admins` tables are gone.
- [ ] **Step 2: Run** `go test ./internal/... ./cmd/...` — expected: FAIL.
- [ ] **Step 3: Implement** as specified; delete `internal/admins`.
- [ ] **Step 4: Run** `go vet ./... && go test ./...`, `cd web/admin && npm run typecheck && npm test`, `cd web/app && npm run typecheck && npm test` (types for the new session/me JSON may need updating) — expected: PASS.
- [ ] **Step 5: Commit** — "One account: the admin API uses the user session; administrator accounts are gone".

### Task 3: Granting and revoking server admin

**Files:**
- Modify: `internal/httpapi/admin_users.go` (+ test), `internal/httpapi/admin_households.go` (household delete guard), `internal/httpapi/web_household.go` (household managers cannot touch a server admin), `internal/events/events.go` (`KindAdminGranted = "admin_granted"`, `KindAdminRevoked = "admin_revoked"` replace `admin_added`/`admin_removed`), `internal/apierr/codes.go` (`CodeCannotChangeOwnAdmin = "cannot_change_own_admin"`, `CodeUserIsAdmin = "user_is_admin"`), translations, README (Admin API users rows, events table, error codes).

**Interfaces:**
- Consumes: `users.SetAdmin`, `ErrLastAdmin`, `ErrCannotChangeOwnAdmin`, `ErrInvalidBinding` (Task 1); `requireAdmin`, `currentUser` (Task 2).
- Produces: `PUT /admin/api/v1/users/{id}/admin {isAdmin: bool}` → `200 {user}`; errors `404 user_not_found`, `400 invalid_binding` (profile user), `409 cannot_change_own_admin`, `409 last_admin`. Event `admin_granted` / `admin_revoked` with `{username, byUser}`. `DELETE /users/{id}` of the last admin → `409 last_admin`; of yourself → `409 cannot_delete_self`. `PUT /users/{id}` binding an admin to a profile → `400 invalid_binding`. `DELETE /households/{id}` while it holds the last server admin → `409 last_admin`. Household managers (web API `pathUser`) get `403 user_is_admin` for a server admin.

- [ ] **Step 1: Write the failing tests:** `TestGrantAdmin` (grant → the user's `GET /session` shows `isAdmin:true` and admin routes answer; event `admin_granted` with `byUser`), `TestRevokeAdmin` (revoke another → 200, event; self → 409 `cannot_change_own_admin`), `TestLastAdminProtected` (only admin: delete → 409 `last_admin`; bind to a profile → 400 `invalid_binding`; delete its household → 409 `last_admin`), `TestManagerCannotTouchAdmin` (web `PUT /api/v1/web/household/users/{id}` on an admin → 403 `user_is_admin`).
- [ ] **Step 2: Run** `go test ./internal/httpapi/ -run 'Admin|LastAdmin|Manager'` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go vet ./... && go test ./...`; `npm test` in web/admin (translations) — expected: PASS.
- [ ] **Step 5: Commit** — "One account: grant and revoke server admin on the users page API".

### Task 4: Web app: sign-in with next, forced new password, Beheer link

**Files:**
- Create: `web/app/src/state/next.ts` (+ `next.test.ts`), `web/app/src/pages/NewPassword.tsx` (+ test)
- Modify: `web/app/src/router.tsx` (route `/new-password`; guard: `mustChangePassword` → `/new-password`), `web/app/src/state/session.ts` (after sign-in: `next` wins), `web/app/src/pages/SignIn.tsx` (reads `next`), `web/app/src/api/types.ts` (`WebUser.isAdmin`, `mustChangePassword`), the account menu and `AccountLayout` (a **Beheer** / *Admin* link to `/admin/` for `isAdmin`), `web/app/src/i18n/{en,nl}.json`, `web/app/e2e/*` as needed.

**Interfaces:**
- Consumes: `GET /api/v1/web/me` fields (Task 2).
- Produces: `safeNext(raw: string | null): string | null` returns the path when it starts with `/admin/` or `/web/`, has no `//`, no `\`, no control characters, and does not climb with `..` (normalise with `new URL(raw, location.origin)` and require the same origin and the same pathname prefix); else null. After a successful sign-in (and after `/new-password`), a `next` under `/admin/` is opened with `location.assign`, one under `/web/` with the router (base stripped). Visiting `/web/login?next=…` while already signed in goes there directly.
- `/web/new-password`: current (temporary) password, new, repeat; `PUT /api/v1/web/me/password`; then continues to `next` or the normal flow. Copy: heading "Choose a new password" / "Kies een nieuw wachtwoord"; intro "Your password was reset. Choose your own to continue." / "Je wachtwoord is opnieuw ingesteld. Kies een eigen wachtwoord om verder te gaan."

- [ ] **Step 1: Write the failing tests:** `next.test.ts` — accepted: `/admin/`, `/admin/users`, `/web/account`; refused: `//evil.example/x`, `https://evil.example/`, `/admin/..//x`, `/\evil`, `/admin%2f..%2f`, `javascript:alert(1)`, `/other`, empty. Router guard test: a signed-in user with `mustChangePassword` on `/` → `/new-password`; `NewPassword` test: submits and then follows `next=/admin/` via `location.assign` (stubbed). SignIn test: after sign-in with `?next=/admin/` → `location.assign("/admin/")`. Account menu test: the *Admin* link shows only for `isAdmin`.
- [ ] **Step 2: Run** `cd web/app && npm test` — expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm run typecheck && npm test` in web/app — expected: PASS.
- [ ] **Step 5: Commit** — "One account: the web app signs administrators in and sends them on".

### Task 5: Admin UI: one sign-in, Serverbeheer switch, no Administrators page

**Files:**
- Delete: `web/admin/src/pages/SignIn.tsx`, `ForcePassword.tsx`, `Administrators.tsx` (+ dialogs and tests), `components/PasswordChangeForm.tsx` if unused, `pages/Account.tsx`
- Modify: `web/admin/src/auth.ts`, `router.tsx`, `api/types.ts`, `api/client.ts` (`isAuthError` also for `403 admin_required`), `components/Nav.tsx` (no *Beheerders*; *Mijn account* → `/web/account`, a full page link), `pages/Users.tsx` (+ test) and `UserDialog.tsx`, `pages/SetupAccount.tsx` (minimum 10, matching the server), `i18n/{en,nl}.json`, `web/admin/e2e/*.spec.ts` and `server.ts`, `web/app/e2e/*` if they still sign in through the admin UI, README (*Developing the admin web UI*, First start, the admin screen's sign-in).

**Interfaces:**
- Consumes: `GET /admin/api/v1/session` (Task 2), `PUT /admin/api/v1/users/{id}/admin` (Task 3), `/web/login?next=` and `/web/new-password` (Task 4), `POST /api/v1/web/logout`.
- Produces: `AuthState` = `loading | setup | signedIn{user, onboardingDone} | notAdmin{user}`. Not signed in → `location.assign("/web/login?next=" + encodeURIComponent("/admin" + path))`; `mustChangePassword` → `location.assign("/web/new-password?next=…")`; signed in without the right → a *No access* page ("You're signed in as {name}, who has no server admin right." / "Je bent ingelogd als {name}, zonder serverbeheer.") with links to the web app and *Uitloggen*. Sign-out calls `POST /api/v1/web/logout` and goes to `/web/login`. Setup stays at `/admin/setup` and, after `201`, continues to `/admin/setup/library` as today.
- *Gebruikers* page: per whole-household user a **Serverbeheer** switch (label "{name} heeft serverbeheer" / "{name} is a server admin"), disabled for profile users and for yourself; errors via their codes. The household switch label "Mag beheren" → "Huishouden beheren" (en "Can manage" → "Manage household"), also in `userDialog.manage` / `invite.manage` ("Dit huishouden beheren" / "Manage this household"). `users.intro` no longer points to an Administrators page.

- [ ] **Step 1: Write the failing tests:** `auth` tests — `GET /session` with `user:null` → `location.assign("/web/login?next=%2Fadmin%2Fusers")` from `/users`; `isAdmin:false` → `notAdmin`; `mustChangePassword` → `/web/new-password?next=…`. `Users.test.tsx` — the switch sends `PUT /users/7/admin {isAdmin:true}`; disabled for a profile user and for yourself; `409 last_admin` shows its translated error. Nav test — no Administrators item; *My account* links to `/web/account`.
- [ ] **Step 2: Run** `cd web/admin && npm test` — expected: FAIL.
- [ ] **Step 3: Implement**, and rewrite the e2e specs: setup through the UI as today; signing in goes through `/web/login` (labels from the web app's sign-in page); the "second administrator" part becomes: invite a user, accept, grant *Serverbeheer* on the Users page, sign in as that user and reach `/admin/`.
- [ ] **Step 4: Run** `npm run typecheck && npm test && npm run e2e` in web/admin and web/app, `go vet ./... && go test ./...` — expected: PASS.
- [ ] **Step 5: Commit** — "One account: the admin screen signs in through the web app and grants server admin".
