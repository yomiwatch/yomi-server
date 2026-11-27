# Server changes for the iOS app — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the native iOS app sign in with a bearer token (`yu_`) that lives 90 days from last use, and give the invitation and password-link web pages an "Open in the app" link.

**Architecture:** The app's session is an ordinary user session (`user_sessions`, browser device row) with a new `app` flag that changes only its expiry. Sign-in routes take `client: "ios"` and then return the token in the body instead of setting the cookie. Everywhere the user cookie is accepted on the TV/web API, `Authorization: Bearer yu_…` is accepted too; the admin API keeps accepting only the cookie.

**Tech Stack:** Go, SQLite (embedded migrations in `internal/db`), Solid + Vitest for the web app.

**Spec:** `yomi-ios/docs/superpowers/specs/2026-11-27-ios-app-design.md` (sections "Decisions → Sessions" and "Server changes needed"). Server context: `docs/superpowers/specs/2026-11-25-users-web-friends-design.md`.

## Global Constraints

- The web version keeps its cookie; nothing about web sessions (`staySignedIn` 30 days fixed, otherwise 12 h idle) changes.
- An app session ends after **90 days without use**, extended by use; it can be ended like any other session (end sessions, device removal).
- A `yu_` bearer token must **never** work on the admin API (`requireAdmin`).
- The token is returned in the response body **only** for `client: "ios"`; a web sign-in never has the token in the body (existing test `TestWebLoginSetsStrictCookie` checks this).
- App sign-in sets **no** cookie.
- Bearer requests stay exempt from the cookie CSRF guards (`requireJSONForChanges` still applies to bodies; `originCheck` only looks at cookies).
- Web links: `yomi://invite?server=<origin>&token=<token>` and `yomi://password?server=<origin>&token=<token>`, shown on iPhone only. UI text English with Dutch translation.
- Checks: `go test ./...` and, for the web app, `cd web/app && npm test && npm run typecheck`.

## Review Focus

- Admin API called with `Authorization: Bearer yu_…` of an admin's app session → 401 `admin_unauthorized`, as without credentials (Task 2).
- A request with **both** a valid cookie and a bearer `yu_`: the bearer wins, like `RequireDevice` already does for `yd_` (Task 2).
- "End sessions" for a user (`DELETE /web/household/users/{id}/sessions`) also ends their app session: the next bearer request gets 401 `user_unauthorized` (Task 2).
- An app session last used 89 days ago still works and is refreshed; one last used 91 days ago is gone, also through `checkBrowser` (profile session `ys_` of that device) (Task 1).
- `client` other than `"ios"` or missing → plain web behavior (cookie), never a token in the body (Task 2).

---

### Task 1: App sessions in the store (expiry rule and flag)

**Files:**
- Create: `internal/db/schema_v17.sql`
- Modify: `internal/db/db.go` (embed and register v17 like v16)
- Modify: `internal/accounts/auth.go` (`AppIdleTTL`, `SessionExpiredSQL`, `SessionExpired`)
- Modify: `internal/users/sessions.go` (`Session.App`, `NewSession`, `sessionColumns`, `scanSession`, `expired`)
- Modify: `internal/auth/middleware.go:273` (the `checkBrowser` query passes `now` three times)
- Test: `internal/users/sessions_test.go`, `internal/accounts/auth_test.go`

**Interfaces:**
- Produces: `accounts.AppIdleTTL = 90 * 24 * time.Hour`; `accounts.SessionExpired(app, stay bool, created, lastSeen, now time.Time) bool`; `accounts.SessionExpiredSQL` now takes **three** `now.Unix()` parameters; `users.Session.App bool`; `(*users.Store).NewSession(ctx, userID, deviceID int64, userAgent string, kind users.SessionKind) (string, error)` with `type SessionKind int` and constants `users.WebSession`, `users.WebStaySignedIn`, `users.AppSession`.

- [ ] **Step 1: Write the failing tests**

In `internal/accounts/auth_test.go`:

```go
func TestSessionExpiredApp(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	created := now.Add(-200 * 24 * time.Hour)
	if SessionExpired(true, false, created, now.Add(-89*24*time.Hour), now) {
		t.Fatal("app session used 89 days ago: want alive")
	}
	if !SessionExpired(true, false, created, now.Add(-91*24*time.Hour), now) {
		t.Fatal("app session used 91 days ago: want expired")
	}
	if !SessionExpired(false, true, now.Add(-31*24*time.Hour), now, now) {
		t.Fatal("web stay-signed-in session 31 days old: want expired (unchanged rule)")
	}
}
```

In `internal/users/sessions_test.go` (use the package's existing store helper and fake clock):

```go
func TestAppSessionLivesNinetyDaysFromLastUse(t *testing.T) // NewSession(..., AppSession): Session.App true;
// advance clock 60 days, SessionUser works (touch); advance 60 more: still works (60 < 90 since last use);
// advance 91 days without use: ErrNoSession and the row is deleted.
func TestNewSessionDeletesExpiredAppSessions(t *testing.T) // an app session unused 91 days is removed when another session starts.
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/accounts/ ./internal/users/ -run 'App' -v`
Expected: FAIL (compile errors: too many arguments to `SessionExpired`, undefined `AppSession`).

- [ ] **Step 3: Implement**

`schema_v17.sql`: `ALTER TABLE user_sessions ADD COLUMN app INTEGER NOT NULL DEFAULT 0 CHECK (app IN (0, 1));` with a header comment in the style of v16.
`SessionExpiredSQL`:

```go
var SessionExpiredSQL = fmt.Sprintf(`((app = 1 AND last_seen_at <= ? - %d) OR (app = 0 AND stay_signed_in = 1 AND created_at <= ? - %d) OR (app = 0 AND stay_signed_in = 0 AND last_seen_at <= ? - %d))`,
	int64(AppIdleTTL/time.Second), int64(StaySignedInTTL/time.Second), int64(IdleTTL/time.Second))
```

Update both callers (`users.NewSession`, `auth.checkBrowser`) to pass `now` three times. `NewSession` stores `stay_signed_in = (kind == WebStaySignedIn)` and `app = (kind == AppSession)`. Update the three existing `startUserSession` call sites to pass `users.WebSession` / `users.WebStaySignedIn` (behavior unchanged; Task 2 adds the app path).

- [ ] **Step 4: Run all tests**

Run: `go test ./...`
Expected: PASS (including the migration tests in `internal/db`).

- [ ] **Step 5: Commit**

```bash
git add internal/db internal/accounts internal/users internal/auth internal/httpapi
git commit -m "App user sessions: 90 days from last use"
```

### Task 2: App sign-in returns the token; `yu_` bearer accepted

**Files:**
- Modify: `internal/httpapi/web_auth.go` (`startUserSession`, `webLogin`, `webAcceptInvitation`, `webUsePasswordLink`, `userGate`, `endUserSession`; new `requestUser`)
- Modify: `internal/httpapi/admin.go:330` (call site of `startUserSession`)
- Modify: `internal/auth/middleware.go` (`RequireDevice`: bearer with prefix `yu_` goes to `cookieLookup`)
- Test: `internal/httpapi/web_app_test.go` (new)

**Interfaces:**
- Consumes: `users.AppSession` etc. (Task 1).
- Produces (HTTP, used by the iOS app):
  - `POST /api/v1/web/login` body may add `"client": "ios", "deviceName": "<string>"`; then 200 `{"user": {...}, "token": "yu_..."}` and no `Set-Cookie`.
  - Same two fields on `POST /api/v1/web/invitations/{token}/accept` (201) and `POST /api/v1/web/password-links/{token}` (200), same answer shape.
  - Every route behind `requireUser`, `requireUserDuringChange`, `requireManager`, `RequireDevice` (`/server`, `/profiles/{id}/select`, `/capabilities`) and `POST /web/logout` accepts `Authorization: Bearer yu_…`.
- Go: `func (a *API) startUserSession(w http.ResponseWriter, r *http.Request, u users.User, kind users.SessionKind, deviceName string) (token string, err error)` — sets the cookie for web kinds, not for `AppSession`; `func (a *API) requestUser(r *http.Request) (webUser, bool, error)` — bearer `yu_` first, then cookie; `cookieUser` stays cookie-only and is what `requireAdmin` keeps using.

- [ ] **Step 1: Write the failing tests** in `web_app_test.go`, using `newEnv`, `e.household`, `e.newUser`, `e.webDo`, `wantStatus`, `decodeBody` from the existing tests:

```go
func TestAppLoginReturnsTokenWithoutCookie(t *testing.T)
// POST /login {username, password, client:"ios", deviceName:"iPhone van Sanne"}: 200, body token has prefix "yu_",
// no Set-Cookie header, one device row kind "browser" named "iPhone van Sanne", the session row has app = 1.
func TestAppLoginUnknownClientIsWebLogin(t *testing.T)
// client:"android" and client missing: cookie set, no "token" key in the body.
func TestAppBearerWorksOnUserAndDeviceRoutes(t *testing.T)
// with Authorization: Bearer <token>: GET /web/me 200; GET /api/v1/server 200; POST /api/v1/profiles/{id}/select 200
// with a ys_ token; then GET /api/v1/home with that ys_ 200 (checkBrowser accepts the app device).
func TestAppBearerWinsOverCookie(t *testing.T)
// cookie of user A + bearer of user B on GET /web/me: answers user B.
func TestAppBearerRejectedByAdminAPI(t *testing.T)
// admin user signs in with client:"ios"; GET /admin/api/v1/status with the bearer: 401 admin_unauthorized.
func TestAppLogoutAndEndSessions(t *testing.T)
// POST /web/logout with bearer: 204, then GET /web/me with it: 401 user_unauthorized.
// A second app session ended by DELETE /web/household/users/{id}/sessions (from a manager): 401 afterwards.
func TestAppAcceptInvitationAndPasswordLinkReturnToken(t *testing.T)
// both routes with client:"ios": token in body, no cookie.
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/httpapi/ -run 'TestApp' -v`
Expected: FAIL (no `token` in body; bearer 401).

- [ ] **Step 3: Implement**

The three sign-in handlers decode `Client string \`json:"client"\`` and `DeviceName string \`json:"deviceName"\``; `client == "ios"` → `users.AppSession`, device name `truncateUTF8(deviceName, maxUserAgentLen)` or `"iPhone"` when empty; answer adds `"token"`. `startUserSession` ends the request's own session through `requestUser` (bearer or cookie). `userGate` and `endUserSession` use `requestUser`. In `RequireDevice`, a bearer with prefix `users`' `yu_` (add `auth.UserTokenPrefix = "yu_"` and use it in both packages) calls `s.cookieLookup(ctx, raw)`; any other prefix keeps its current path. `requireAdmin` is unchanged.

- [ ] **Step 4: Run all tests**

Run: `go test ./...`
Expected: PASS, including `TestWebLoginSetsStrictCookie` and `TestAdminCookieIsUserCookie`.

- [ ] **Step 5: Commit**

```bash
git add internal/httpapi internal/auth internal/users
git commit -m "Sign-in for the iOS app: bearer user token"
```

### Task 3: "Open in the app" on the invitation and password-link pages

**Files:**
- Create: `web/app/src/pages/openInApp.ts`
- Modify: `web/app/src/pages/Invitation.tsx`, `web/app/src/pages/PasswordLink.tsx`
- Modify: `web/app/src/i18n/en.json`, `web/app/src/i18n/nl.json`, `web/app/src/pages/links.css`
- Test: `web/app/src/pages/links.test.tsx`

**Interfaces:**
- Produces: `export function appLink(kind: "invite" | "password", origin: string, token: string): string` and `export function showAppLink(ua: string, standalone: boolean): boolean` (true when `ua` contains `iPhone` and the page is not an installed home-screen app).

- [ ] **Step 1: Write the failing tests** in `links.test.tsx`:

```ts
it("builds the app link with the encoded origin", () => {
  expect(appLink("invite", "https://k7qm28.yomi.direct:8098", "tok_1"))
    .toBe("yomi://invite?server=https%3A%2F%2Fk7qm28.yomi.direct%3A8098&token=tok_1");
});
it("shows the app link only on iPhone outside the home-screen app", () => {
  expect(showAppLink("Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X)", false)).toBe(true);
  expect(showAppLink("Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X)", true)).toBe(false);
  expect(showAppLink("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", false)).toBe(false);
});
it("invitation page shows 'Open in the app' on iPhone", async () => { /* stub navigator.userAgent; link href = appLink("invite", location.origin, token) */ });
it("password-link page shows 'Open in the app' on iPhone", async () => { /* same, kind "password" */ });
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web/app && npx vitest run src/pages/links.test.tsx`
Expected: FAIL (module `./openInApp` not found).

- [ ] **Step 3: Implement** `openInApp.ts`; in both pages render, above the form, `<a class="button outline open-in-app" href={appLink(...)}>{t("links.openInApp")}</a>` when `showAppLink(navigator.userAgent, matchMedia("(display-mode: standalone)").matches)`. Keys: `"links.openInApp": "Open in the app"` / `"Openen in de app"`.

- [ ] **Step 4: Run checks**

Run: `cd web/app && npm test && npm run typecheck`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/app/src
git commit -m "Invitation and password links: Open in the app on iPhone"
```
