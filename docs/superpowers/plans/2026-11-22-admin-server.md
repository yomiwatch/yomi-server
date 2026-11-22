# Admin server (plan 2a) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the server everything the admin web UI needs: multiple administrator accounts with persistent sessions, households, age ratings with server-side filtering, TMDB title search, editable transcoding settings, an event log, a richer status, scan stop and a folder browser.

**Architecture:** New small packages for the new domains (`internal/admins` for accounts/sessions, `internal/events` for the event log); everything else extends the existing packages (`db` migration v5, `auth` for households on the TV side, `catalog` for age filtering, `tmdb` for ratings and search, `play` for a runtime transcode limit, `connect` for status/certificate events) and the admin API in `internal/httpapi`. The admin API stays JSON under `/admin/api/v1` with the existing protections.

**Tech Stack:** Go ≥ 1.27, `modernc.org/sqlite`, existing packages only (no new dependencies).

**Spec:** `docs/superpowers/specs/2026-11-22-admin-ui-design.md` (section "Server changes (plan 2a)", plus "Transcoding settings", "Manual matching by title search", "Small decisions"); product design `docs/superpowers/specs/2026-11-21-yomi-design.md`.

## Global Constraints

- Everything in English: code, comments, tests, log lines, API messages, commit messages (ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`).
- Errors: `{"error": "<English message>", "code": "<snake_case_code>"}` via `apierr`; every new code is a constant in `internal/apierr/codes.go` with a `// CodeX (NNN): meaning` comment **and** a row in the README error-code table (the sync test checks both directions and the status).
- Admin API protections unchanged: cookie-only auth, Host check, `Content-Type: application/json` on every non-GET, no CORS, rate limits per peer IP (never X-Forwarded-For). A TV device/session token never works on the admin API.
- Passwords: ≥ 8 and ≤ 1024 characters, PBKDF2-SHA256 600 000 iterations, 16-byte salt, stored as `pbkdf2-sha256$<iter>$<salt>$<key>` (existing format). Usernames: `^[a-z0-9._-]{2,32}$` (input is lower-cased and trimmed first).
- Admin cookie `yomi_admin`, `HttpOnly; SameSite=Strict; Path=/admin`; with "stay signed in" `Max-Age` 30 days, otherwise a browser-session cookie whose server record expires after 12 h without use.
- Kijkwijzer scale: `0` (AL), `6`, `9`, `12`, `14`, `16`, `18`. Profile `maxAge`: `null`, `6`, `9`, `12`, `14`, `16`.
- Profile colours (exactly 8 keys): `amber`, `green`, `blue`, `purple`, `pink`, `coral`, `lime`, `sand`.
- Migrations: append `schema_v5.sql` to `migrations` in `internal/db/db.go`; never edit earlier ones. The runner already disables foreign keys during migration and runs `foreign_key_check` before commit.
- Times in the database: unix seconds (existing convention). JSON: camelCase, times as RFC 3339 strings.
- Secrets (passwords, tokens, temporary passwords) never logged.
- Work on branch `admin-server` (create it from `main` before Task 1).

## Review Focus

- **A limited profile reaching a restricted title through any route** (direct item id, search, favorites added before the limit was set, "Continue watching" from before, up next, play, subtitles by file id): the title must be invisible (404) or refused (403 `age_restricted`). → Task 7.
- **Locking everyone out**: deleting yourself, deleting the last admin, two admins deleting each other at the same time, or `must_change_password` set with no way through: there is always at least one admin who can sign in. → Tasks 2 and 3.
- **Upgrading a real v4 database** with the old single password, profiles, devices, sessions, favourites, progress and a pending pairing code: nothing is lost, the old password signs in as `admin`, everything lands in household "Home". → Task 1.
- **A TV moved to another household** keeps working only with that household's profiles; an open session for a profile of the old household stops working at once. → Task 5.
- **Folder browser abuse**: `..`, symlinks pointing outside `MediaDir`, a file instead of a folder, a folder with 100 000 entries: no access outside `MediaDir`, bounded work. → Task 12.

---

### Task 1: Migration v5 (schema for accounts, households, ratings, events)

**Files:**
- Create: `internal/db/schema_v5.sql`
- Modify: `internal/db/db.go` (embed + append to `migrations`)
- Test: `internal/db/db_test.go`

**Interfaces:**
- Produces (tables/columns later tasks use):
  - `admins(id INTEGER PK AUTOINCREMENT, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, must_change_password INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, last_login_at INTEGER)`
  - `admin_sessions(id INTEGER PK AUTOINCREMENT, token_hash TEXT NOT NULL UNIQUE, admin_id INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE, created_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL, user_agent TEXT NOT NULL DEFAULT '', stay_signed_in INTEGER NOT NULL DEFAULT 0)`
  - `households(id INTEGER PK AUTOINCREMENT, name TEXT NOT NULL, created_at INTEGER NOT NULL)`
  - `profiles.household_id INTEGER NOT NULL REFERENCES households(id)`, `profiles.max_age INTEGER` (CHECK in (6,9,12,14,16) or NULL); `profiles.is_admin` dropped; `profiles.color` values rewritten to the 8 colour keys (today free-form `#RRGGBB` or empty: `#F2B544`→`amber`, `#7CC8B8`→`green`, `#8FB3F0`→`blue`, `#C3A8F0`→`purple`, `#F0A8C0`→`pink`, case-insensitive; anything else, including empty, → `amber`). The TV API returns the key; the TV app maps keys to colours.
  - `devices.household_id INTEGER NOT NULL REFERENCES households(id)`
  - `pairing_codes.household_id INTEGER REFERENCES households(id)` (nullable)
  - `items.rating INTEGER` and `items.rating_override INTEGER` (both nullable, CHECK in (0,6,9,12,14,16,18))
  - `libraries.last_scan_at INTEGER`, `libraries.last_scan_result TEXT NOT NULL DEFAULT ''` (JSON)
  - `events(id INTEGER PK AUTOINCREMENT, at INTEGER NOT NULL, kind TEXT NOT NULL, item_id INTEGER REFERENCES items(id) ON DELETE SET NULL, library_id INTEGER REFERENCES libraries(id) ON DELETE SET NULL, device_id INTEGER REFERENCES devices(id) ON DELETE SET NULL, data_json TEXT NOT NULL DEFAULT '{}')` with an index on `at`.
- Data migration: insert household `(1, 'Home', <now>)`; all profiles and devices → household 1; if `settings` has key `admin_password`, insert admin `admin` with that hash and `must_change_password = 0`, delete the setting, and set `settings.onboarding_done = 'true'`.

- [ ] **Step 1: Write the failing tests** in `internal/db/db_test.go`:
  - `TestMigrationV5FromV4`: build a v4 database (open with migrations truncated to v4, as the existing v4 test does), insert the setting `admin_password` = `"pbkdf2-sha256$1$c2FsdA$a2V5"`, two profiles (one `is_admin=1`, colours `#F2B544` and `#8FB3F0`), a device, a session token, a favourite, a progress row and an unexpired pairing code; migrate to v5. Assert: `admins` has exactly one row `username='admin'` with that hash; `settings` no longer has `admin_password` and has `onboarding_done='true'`; one household `Home`; both profiles and the device have `household_id = 1`; colours are `amber` and `blue`; the session, favourite, progress and pairing code still exist; `PRAGMA table_info(profiles)` has no `is_admin`.
  - `TestMigrationV5FreshInstall`: migrate an empty database; `admins` empty, no `onboarding_done`, household `Home` exists.
  - `TestMigrationV5Checks`: inserting `items.rating = 7` fails; `profiles.max_age = 18` fails; deleting household 1 while a profile references it fails (FK).
- [ ] **Step 2: Run** `go test ./internal/db/ -run MigrationV5 -v` — Expected: FAIL (no v5).
- [ ] **Step 3: Write `schema_v5.sql`** and append it in `db.go`. Use `ALTER TABLE … ADD COLUMN` where SQLite allows it (FKs are off during migration, so `NOT NULL DEFAULT 1 REFERENCES households(id)` is allowed) and `ALTER TABLE profiles DROP COLUMN is_admin`; rebuild a table only if a CHECK must change. Keep AUTOINCREMENT counters if you rebuild (see migration v4 for the pattern).
- [ ] **Step 4: Run** `go test ./internal/db/ -v` — Expected: PASS (including the existing migration tests).
- [ ] **Step 5: Commit** `git commit -m "Add migration v5: admins, households, ratings, events"`.

### Task 2: Administrator accounts and sessions (`internal/admins`)

**Files:**
- Create: `internal/admins/admins.go`, `internal/admins/sessions.go`, `internal/admins/password.go`, `internal/admins/words.go`
- Test: `internal/admins/admins_test.go`, `internal/admins/sessions_test.go`
- Modify: `internal/httpapi/admin.go` (remove `hashPassword`/`checkPassword`; call the admins package — only the move, the handlers change in Task 3)

**Interfaces:**
- Produces:
  ```go
  type Admin struct { ID int64; Username string; MustChangePassword bool; CreatedAt time.Time; LastLoginAt *time.Time }
  type Session struct { ID int64; AdminID int64; CreatedAt, LastSeenAt time.Time; UserAgent string; StaySignedIn bool }
  type Store struct { /* db, now */ }
  func New(db *sql.DB, now func() time.Time) *Store
  func (s *Store) Count(ctx context.Context) (int, error)
  func (s *Store) Create(ctx context.Context, username, password string, mustChange bool) (Admin, error)
  func (s *Store) CreateFirst(ctx context.Context, username, password string) (Admin, error) // ErrAlreadySetUp if any admin exists; atomic
  func (s *Store) Authenticate(ctx context.Context, username, password string) (Admin, error) // ErrInvalidCredentials; sets last_login_at
  func (s *Store) Get(ctx context.Context, id int64) (Admin, error)
  func (s *Store) List(ctx context.Context) ([]Admin, error)
  func (s *Store) Delete(ctx context.Context, actorID, id int64) error // ErrCannotDeleteSelf, ErrLastAdmin, ErrNotFound
  func (s *Store) ChangePassword(ctx context.Context, id int64, current, next string) error // ErrInvalidCredentials; clears must_change
  func (s *Store) ResetPassword(ctx context.Context, id int64) (temporary string, err error) // sets must_change, revokes all its sessions
  func (s *Store) ResetPasswordByName(ctx context.Context, username string) (string, error)
  func (s *Store) NewSession(ctx context.Context, adminID int64, userAgent string, stay bool) (token string, err error)
  func (s *Store) SessionAdmin(ctx context.Context, token string) (Admin, Session, error) // ErrNoSession; touches last_seen_at at most once a minute
  func (s *Store) Sessions(ctx context.Context, adminID int64) ([]Session, error)
  func (s *Store) RevokeSession(ctx context.Context, adminID, sessionID int64) error
  func (s *Store) RevokeToken(ctx context.Context, token string) error
  func (s *Store) RevokeOthers(ctx context.Context, adminID int64, keepToken string) error
  func NormalizeUsername(raw string) (string, error) // ErrInvalidUsername
  func HashPassword(pw string) (string, error); func CheckPassword(stored, pw string) bool
  func TemporaryPassword() (string, error) // three words + two digits, see below
  var PasswordIterations = 600000 // tests lower it
  ```
- Errors (exported sentinels): `ErrInvalidCredentials`, `ErrAlreadySetUp`, `ErrUsernameTaken`, `ErrInvalidUsername`, `ErrPasswordTooShort`, `ErrPasswordTooLong`, `ErrCannotDeleteSelf`, `ErrLastAdmin`, `ErrNotFound`, `ErrNoSession`, `ErrTooManyAttempts`.
- Session expiry: `stay_signed_in` → 30 days after creation; otherwise 12 h after `last_seen_at`. Expired rows are deleted lazily on lookup and in `NewSession`.
- Per-username lockout: 10 failed `Authenticate` calls for one username within 15 min → `ErrTooManyAttempts` until the window passes (in memory, also for unknown usernames so it can't reveal which exist).
- Temporary password: three words from a built-in list of ≥ 256 short lowercase English words (`words.go`) joined with `-`, followed by `-` and two random digits, e.g. `lamp-river-stone-71`. Use `crypto/rand`.

- [ ] **Step 1: Write failing tests**: `TestCreateFirstOnlyOnce` (second call → `ErrAlreadySetUp`; 10 concurrent `CreateFirst` → exactly one succeeds); `TestAuthenticate` (right/wrong password, unknown user → same `ErrInvalidCredentials`; username case-insensitive `" Jesse "` → `jesse`); `TestUsernameRules` (`"a"`, `"Jé"`, 33 chars → `ErrInvalidUsername`; `"jesse.v-2"` ok); `TestDeleteRules` (self → `ErrCannotDeleteSelf`; last → `ErrLastAdmin`; two admins deleting each other concurrently → at least one remains); `TestResetPassword` (temporary password matches `^[a-z]+-[a-z]+-[a-z]+-[0-9]{2}$`, authenticates, `MustChangePassword` true, old sessions revoked); `TestChangePassword` (wrong current → error; success clears must-change); `TestSessionExpiry` (with a fake clock: non-stay expires 12 h after last use, use at 11 h extends it; stay expires at 30 days); `TestRevokeOthers`; `TestLockout` (10 failures → `ErrTooManyAttempts` even with the right password; after 15 min works).
- [ ] **Step 2: Run** `go test ./internal/admins/ -v` — Expected: FAIL (package missing).
- [ ] **Step 3: Implement** the package; move the PBKDF2 helpers from `httpapi/admin.go` into `password.go` unchanged in format, and make `httpapi` compile against them.
- [ ] **Step 4: Run** `go test -race ./internal/admins/ ./internal/httpapi/` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add admin accounts and persistent sessions"`.

### Task 3: Admin API for accounts (setup, login, me, admins)

**Files:**
- Modify: `internal/httpapi/admin.go` (setup/login/logout/requireAdmin on `admins.Store`; remove `adminSessions`), `internal/httpapi/api.go` (`Config.Admins *admins.Store`), `internal/apierr/codes.go`, `README.md`
- Create: `internal/httpapi/admin_accounts.go`
- Test: `internal/httpapi/admin_accounts_test.go` (update `admin_test.go`/helpers for the new setup body)

**Interfaces:**
- Consumes: Task 2 `admins.Store`.
- Produces (routes under `/admin/api/v1`):
  - `GET /setup` → `{setUp: bool}`; `POST /setup {serverName, username, password}` → `201 {admin}` + cookie (stay signed in = true); 409 `already_set_up`.
  - `POST /login {username, password, staySignedIn}` → `200 {admin, mustChangePassword}` + cookie; 401 `invalid_credentials`; 429 `rate_limited` (existing per-IP limit 5/min, plus `ErrTooManyAttempts` → 429).
  - `POST /logout` → 204 (revokes this session, clears cookie).
  - `GET /me` → `{id, username, mustChangePassword, createdAt, lastLoginAt}`; `PUT /me/password {currentPassword, newPassword}` → 204, revokes the other sessions.
  - `GET /me/sessions` → `[{id, createdAt, lastSeenAt, userAgent, staySignedIn, current}]`; `DELETE /me/sessions/{id}` → 204; `DELETE /me/sessions?others=true` → 204.
  - `GET /admins` → `[{id, username, createdAt, lastLoginAt, mustChangePassword, you}]`; `POST /admins {username}` → `201 {admin, temporaryPassword}`; `DELETE /admins/{id}`; `POST /admins/{id}/reset-password` → `{temporaryPassword}`.
  - Gate: while the signed-in admin has `must_change_password`, every route except `GET /me`, `PUT /me/password`, `POST /logout`, `GET /setup` answers 403 `password_change_required`.
  - New codes: `invalid_credentials` (401), `invalid_username` (400), `username_taken` (409), `password_too_long` (400), `password_change_required` (403), `admin_not_found` (404), `cannot_delete_self` (409), `last_admin` (409), `session_not_found` already exists for TV — use `admin_session_not_found` (404). Remove the now unused `wrong_password` only if nothing references it (update README).
  - The `serverName` from setup is stored as setting `server_name` (existing validation rules).

- [ ] **Step 1: Write failing tests**: `TestSetupCreatesAdminAndSignsIn` (then `GET /me` with the cookie works; second setup → 409); `TestLoginWithUsername` (wrong password and unknown user give identical body); `TestStaySignedInCookie` (`Max-Age` set only with `staySignedIn`); `TestMustChangePasswordGate` (new admin via `POST /admins`, sign in with the temporary password → `GET /libraries` 403 `password_change_required`; `PUT /me/password` → then 200); `TestChangePasswordRevokesOtherSessions`; `TestAdminsCRUD` (create, list marks `you`, reset, delete; self → 409 `cannot_delete_self`; last → 409 `last_admin`); `TestTVTokenStillRejected` (existing test keeps passing with the new auth); `TestSessionSurvivesRestart` (new `API` over the same DB accepts the cookie).
- [ ] **Step 2: Run** `go test ./internal/httpapi/ -run 'Setup|Login|Admin|Session|MustChange' -v` — Expected: FAIL.
- [ ] **Step 3: Implement** the routes. (Events for added/removed admins are added in Task 10.)
- [ ] **Step 4: Run** `go test -race ./internal/httpapi/ ./internal/apierr/` — Expected: PASS (README code table updated).
- [ ] **Step 5: Commit** `git commit -m "Admin API: multiple administrators, sign-in with username, own sessions"`.

### Task 4: `reset-password` command

**Files:**
- Modify: `cmd/yomi-server/main.go` (subcommand dispatch before starting servers), `README.md` (section "Forgot your password?")
- Create: `cmd/yomi-server/resetpassword.go`
- Test: `cmd/yomi-server/resetpassword_test.go`

**Interfaces:**
- Consumes: `admins.Store.ResetPasswordByName`, `config.Load`, `db.Open`.
- Produces: `yomi-server reset-password <username>` → prints `New temporary password for <username>: <password>` and `Sign in and choose your own password.` to stdout, exit 0. Unknown user → `No administrator "<username>". Administrators: a, b` on stderr, exit 1. No admins at all → `No administrator exists yet. Open http://<server>:8096/admin to set up the server.` exit 1. It opens the same database as the server (`<ConfigDir>/yomi.db`) and works while the server runs (SQLite busy timeout as in `db.Open`).
- `func runResetPassword(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int`

- [ ] **Step 1: Write failing tests** for the three outcomes with a temp `YOMI_CONFIG_DIR`, asserting the exact first line and the exit code, and that the printed password authenticates via `admins.Store`.
- [ ] **Step 2: Run** `go test ./cmd/yomi-server/ -run ResetPassword -v` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./cmd/yomi-server/` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add reset-password command"`.

### Task 5: Households

**Files:**
- Modify: `internal/auth/devices.go` (`Approve`, `RecordConnectClaim` and `Exchange` carry the household), `internal/auth/profiles.go` (`SelectProfile` checks household), `internal/auth/middleware.go` (drop `IsAdmin`), `internal/httpapi/tv.go` (`GET /server` filters; drop `isAdmin`), `internal/httpapi/admin_manage.go` (profiles/devices with `householdId`; `PUT /devices/{id}`), `internal/connect/connect.go` (`Claim` passes the household), `internal/apierr/codes.go`, `README.md`
- Create: `internal/httpapi/admin_households.go`
- Test: `internal/auth/households_test.go`, `internal/httpapi/households_test.go`

**Interfaces:**
- Changed signatures:
  ```go
  func (s *Service) Approve(ctx context.Context, code string, householdID int64) error
  func (s *Service) RecordConnectClaim(ctx context.Context, code string, expires time.Time, householdID int64) error
  func (s *Service) MoveDevice(ctx context.Context, deviceID, householdID int64) error // revokes session tokens of profiles outside the new household
  // Exchange creates the device in the code's household (NULL on the code → the household with the lowest id).
  // connect: Claim(ctx, code string, householdID int64) error — update the httpapi.Connect interface.
  ```
- Admin routes: `GET /households` → `[{id, name, profileCount, deviceCount}]`; `POST /households {name}` (1–40 chars, trimmed; code `invalid_household_name`); `PUT /households/{id} {name}`; `DELETE /households/{id}` → 409 `household_not_empty` / 404 `household_not_found`. Profiles JSON gains `householdId`, `maxAge` (null), `color` as a colour key (validate against the 8 keys, code `invalid_color`); `POST /profiles` requires `householdId` when more than one household exists, else defaults to the only one. `POST /devices/claim {code, householdId?}` (same default rule); `GET /devices` items gain `householdId`; `PUT /devices/{id} {name?, householdId?}`.
- TV: `GET /server` lists only profiles with the device's `household_id`; `SelectProfile` for a profile of another household → `ErrUnknownProfile` (same as unknown).

- [ ] **Step 1: Write failing tests**: `TestServerListsOwnHouseholdOnly`; `TestSelectProfileOtherHouseholdIsUnknown`; `TestMoveDeviceRevokesForeignSessions` (session for a profile of household A stops working right after moving the device to B; a session of a profile that is in B keeps working — create such a profile first); `TestClaimStoresHousehold` (local code approved for household 2 → exchanged device is in 2; connect claim likewise via a fake); `TestClaimDefaultsToOnlyHousehold`; `TestClaimRequiresHouseholdWhenSeveral` (400 `household_required`); `TestDeleteHouseholdOnlyWhenEmpty`; `TestProfileColourKeys` (`"coral"` ok, `"#123456"` → 400 `invalid_color`).
- [ ] **Step 2: Run** `go test ./internal/auth/ ./internal/httpapi/ -run Household -v` — Expected: FAIL.
- [ ] **Step 3: Implement.** New codes: `household_not_found` (404), `household_not_empty` (409), `household_required` (400), `invalid_household_name` (400).
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add households: profiles and TVs per household"`.

### Task 6: Age ratings from TMDB and manual ratings

**Files:**
- Create: `internal/tmdb/rating.go`
- Modify: `internal/tmdb/client.go` (two endpoints), `internal/tmdb/enrich.go` (store `items.rating` during enrichment; backfill), `internal/httpapi/admin_library.go` (unrated list, rating override), `internal/httpapi/admin_manage.go` (profile `maxAge`), `internal/apierr/codes.go`, `README.md`
- Test: `internal/tmdb/rating_test.go`, `internal/tmdb/enrich_test.go`, `internal/httpapi/ratings_test.go`

**Interfaces:**
- Produces:
  ```go
  func Kijkwijzer(country, certification string) (age int, ok bool) // NL: "AL"→0, "6","9","12","14","16","18"; US mapping below; anything else → false
  func (c *Client) MovieRating(ctx context.Context, id int64) (*int, error) // /movie/{id}/release_dates: NL first, then US
  func (c *Client) TVRating(ctx context.Context, id int64) (*int, error)    // /tv/{id}/content_ratings: NL first, then US
  func (m *Matcher) BackfillRatings(ctx context.Context, limit int) (int, error) // matched movies/series with rating NULL and not yet tried; returns how many it looked up
  ```
- US mapping (exact): `G→0, PG→6, PG-13→12, R→16, NC-17→18, TV-Y→0, TV-Y7→6, TV-G→0, TV-PG→9, TV-14→14, TV-MA→16`. For movies pick the NL certification of type 3 (theatrical) if present, else any non-empty NL certification, else the same for US.
- "Not yet tried" bookkeeping, without a new column: `BackfillRatings` only looks at items whose `rating IS NULL` and `tmdb_id IS NOT NULL`, at most `limit` per run (main calls it with 50 after each enrichment run), ordered by id, and remembers the highest id tried in memory so one run does not retry the same items.
- Enrichment (`Assign` and new matches) fetches the rating together with details; series rating lives on the series item; seasons/episodes keep NULL (they inherit).
- Admin API: `GET /items?unrated=true&offset=&limit=` → `{items: [{id, kind, title, year, libraryId, path}], total}` (movies and series whose effective rating is NULL; `path` = first file or the series folder); `PUT /items/{id}/rating {rating: 0|6|9|12|14|16|18|null}` sets/clears `rating_override` on a movie or series (seasons/episodes → 400 `not_rateable`); profiles `maxAge` in `POST/PUT /profiles` (code `invalid_max_age`). Codes: `invalid_rating` (400), `not_rateable` (400), `invalid_max_age` (400).

- [ ] **Step 1: Write failing tests**: `TestKijkwijzer` (table with every NL value and every US mapping, plus `"NR"`, `""`, `"PG-13"` with country `DE` → false); `TestMovieRatingPrefersNL` (fake server JSON with NL type 3 `"12"` and US `"R"` → 12; only US `"PG-13"` → 12; nothing → nil); `TestTVRating`; `TestEnrichStoresRating`; `TestBackfillRatings` (two matched items without rating → both filled; limit respected); `TestOverrideSurvivesReEnrich` (override 6, force re-enrichment with TMDB saying 16 → effective stays 6); `TestUnratedList`; `TestRatingOnEpisodeRejected`.
- [ ] **Step 2: Run** `go test ./internal/tmdb/ ./internal/httpapi/ -run 'Rating|Kijkwijzer|Unrated|Backfill' -v` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add age ratings from TMDB and manual ratings"`.

### Task 7: Age filtering on every TV route

**Files:**
- Modify: `internal/catalog/catalog.go` (visibility condition per profile), `internal/httpapi/tv_play.go` (play 403), `internal/httpapi/subtitles.go` / `tv_play.go` (subtitles by file id check the profile), `internal/apierr/codes.go`, `README.md`
- Test: `internal/catalog/age_test.go`, `internal/httpapi/age_test.go`

**Interfaces:**
- Effective rating of an item = `COALESCE(root.rating_override, root.rating)` where root is the item itself for movies/series and its series for seasons/episodes.
- Rule: for a profile with `max_age` NULL everything stays visible; otherwise an item is visible only if its effective rating is NOT NULL and ≤ `max_age`.
- `Catalog` methods keep their signatures (they already take `profileID`); the profile's `max_age` is read inside the query. `Detail` of a hidden item → `ErrNotFound`. Add `func (c *Catalog) Allowed(ctx context.Context, profileID, itemID int64) (bool, error)` for play and subtitles.
- `POST /play` for a hidden item → 403 `age_restricted`; subtitles for a file of a hidden item → 404 `subtitle_not_found`.

- [ ] **Step 1: Write failing tests** (catalog, one fixture: movies rated 0, 12, 16 and NULL; a series rated 12 with an episode; a series rated NULL; a limited profile `max_age=12` with a favourite and progress on the 16 movie created **before** the limit was set; an unlimited profile): `TestAgeHome` (continue watching and recently added hide 16 and NULL), `TestAgeList` (movies and series overviews), `TestAgeSearch`, `TestAgeFavorites`, `TestAgeDetailHidden` (16 movie and the NULL series → `ErrNotFound`; episode of the 12 series visible), `TestAgeUpNext` (next episode of an allowed series still shows), `TestAgeOverride` (override the NULL movie to 6 → visible), `TestUnlimitedSeesAll`. HTTP: `TestPlayAgeRestricted` (403 `age_restricted`), `TestSubtitlesAgeRestricted` (404).
- [ ] **Step 2: Run** `go test ./internal/catalog/ ./internal/httpapi/ -run Age -v` — Expected: FAIL.
- [ ] **Step 3: Implement** one shared SQL fragment for the age condition and use it in every visibility path (`visibleCond` and the detail/up-next queries).
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Hide titles above a profile's age limit on every TV route"`.

### Task 8: TMDB title search for manual matching

**Files:**
- Modify: `internal/httpapi/admin_library.go` (route), `internal/httpapi/api.go` (a `Searcher` interface in `Config`), `cmd/yomi-server/main.go` (wire the tmdb client), `internal/apierr/codes.go`, `README.md`
- Test: `internal/httpapi/search_test.go`

**Interfaces:**
- Consumes: `tmdb.Client.SearchMovie/SearchTV(ctx, title, year) ([]tmdb.Result, error)`, `Client.ImageURL(size, path)`.
- Produces: `type Searcher interface { SearchMovie(ctx context.Context, title string, year int) ([]tmdb.Result, error); SearchTV(ctx context.Context, title string, year int) ([]tmdb.Result, error); ImageURL(size, path string) string }`; `Config.Search Searcher`.
- Route: `GET /tmdb/search?kind=movie|series&q=&year=` → `[{tmdbId, title, year, overview, posterUrl}]`, at most 20, poster size `w185`; `q` 1–200 chars after trim (else 400 `invalid_query`); `kind` else 400 `invalid_query`; TMDB errors → existing codes (`tmdb_no_key` 503, `tmdb_unavailable` 502).
- `GET /unmatched` items gain `suggestedQuery` and `suggestedYear` from the parsed file name (`scan.ParseMoviePath` / series folder), so the dialog can pre-fill.

- [ ] **Step 1: Write failing tests** with a fake `Searcher`: results mapped and capped at 20; `kind=series` calls `SearchTV`; empty `q` → 400; searcher error → 502 `tmdb_unavailable`; nil searcher → 503 `tmdb_no_key`; `/unmatched` includes `suggestedQuery` `"Some Movie"` and `suggestedYear` 2019 for `Some.Movie.2019.1080p.mkv`.
- [ ] **Step 2: Run** `go test ./internal/httpapi/ -run Search -v` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Admin API: search TMDB by title for manual matching"`.

### Task 9: Editable transcoding settings

**Files:**
- Modify: `internal/play/session.go` (`SetMaxTranscodes`, `MaxTranscodes`), `internal/httpapi/admin_manage.go` (settings), `internal/httpapi/tv_play.go` (hardware mode), `internal/httpapi/api.go` (`Config.MaxTranscodesEnv int`, `Config.TranscodeDir string`), `cmd/yomi-server/main.go` (apply the stored values at startup), `internal/apierr/codes.go`, `README.md`
- Test: `internal/play/session_test.go`, `internal/httpapi/transcode_settings_test.go`

**Interfaces:**
- Produces: `func (m *Manager) SetMaxTranscodes(n int)` (1–8; lowering never stops running sessions), `func (m *Manager) MaxTranscodes() int`. `Player` interface gains `SetMaxTranscodes(int)`.
- Settings keys: `hardware_mode` (`auto`|`cpu`, default `auto`), `max_transcodes` (`1`–`8`).
- `GET /settings` gains `hardwareMode`, `maxTranscodes`, `maxTranscodesSource` (`setting` | `env` | `default`), `transcodeDir`; `PUT /settings` accepts `hardwareMode` and `maxTranscodes` (`null` clears the setting → env or default 2). Codes: `invalid_hardware_mode` (400), `invalid_max_transcodes` (400). `transcodeDir` in a PUT body is ignored.
- With `hardware_mode = cpu`, `POST /play` decides and starts with `hw.Hardware{Kind: "cpu", H264: true}` regardless of detection.

- [ ] **Step 1: Write failing tests**: `TestSetMaxTranscodesAtRuntime` (limit 2 with 2 running video sessions → set 1 → both keep running, a third gets `ErrBusy`; set 3 → third starts); `TestTranscodeSettingsPrecedence` (env 4, no setting → 4/`env`; PUT 3 → 3/`setting` and the player received 3; PUT null → 4/`env`); `TestHardwareModeCPU` (detected vaapi, mode `cpu` → the fake player receives Kind `cpu`); invalid values → 400 codes.
- [ ] **Step 2: Run** `go test ./internal/play/ ./internal/httpapi/ -run 'MaxTranscodes|TranscodeSettings|HardwareMode' -v` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Editable transcoding settings: hardware mode and max concurrent"`.

### Task 10: Event log ("Recent")

**Files:**
- Create: `internal/events/events.go`
- Modify: `internal/httpapi/admin_library.go` and `cmd/yomi-server/main.go` (after scans), `internal/httpapi/tv.go` (device paired at exchange), `internal/httpapi/admin_manage.go` (device removed, hardware tested), `internal/httpapi/admin_accounts.go` (admin added/removed), `internal/connect/acme.go` (certificate events via certmagic's `OnEvent`), `README.md`
- Test: `internal/events/events_test.go`, `internal/httpapi/events_test.go`

**Interfaces:**
- Produces:
  ```go
  type Event struct { ID int64 `json:"id"`; At time.Time `json:"at"`; Kind string `json:"kind"`; ItemID *int64 `json:"itemId"`; LibraryID *int64 `json:"libraryId"`; DeviceID *int64 `json:"deviceId"`; Data map[string]any `json:"data"` }
  type Log struct{ /* db, now */ }
  func New(db *sql.DB, now func() time.Time) *Log
  func (l *Log) Add(ctx context.Context, e Event) error // keeps the newest 500
  func (l *Log) List(ctx context.Context, limit int) ([]Event, error) // newest first, limit 1–200
  ```
- Kinds and data (exact keys): `items_added {count, title?}` (title when all new items belong to one series or it is one movie) with `libraryId`; `unrecognized {path}` with `itemId`; `scan_failed {code}` with `libraryId`; `device_paired {name}` / `device_removed {name}` with `deviceId`; `hardware_tested {kind}`; `certificate_renewed {expiresAt}` / `certificate_failed {code}`; `admin_added {username}` / `admin_removed {username}`.
- Scan results: `scan.Result` already counts added items; an `unrecognized` event per newly added item with status `unrecognized`, but at most 5 per scan plus one `unrecognized {count}` summary when there are more.
- `connect.Options` gains `Events interface{ Add(context.Context, events.Event) error }` (nil allowed).
- Route: `GET /events?limit=` (default 50) → `[Event]`.

- [ ] **Step 1: Write failing tests**: `TestLogKeepsNewest500` (add 510 → 500 remain, oldest gone); `TestListOrder`; HTTP `TestEventsAfterScan` (fake scanner result with 3 added → `items_added {count: 3}`); `TestEventOnClaimAndUnpair`; `TestEventOnAdminAddRemove`; `TestUnrecognizedEventsCapped` (8 unrecognized → 5 single + 1 summary `{count: 8}`).
- [ ] **Step 2: Run** `go test ./internal/events/ ./internal/httpapi/ -run Event -v` — Expected: FAIL.
- [ ] **Step 3: Implement**; certificate events: register certmagic's `Config.OnEvent` for `cert_obtained` → `certificate_renewed` (with the new expiry) and `cert_failed` → `certificate_failed`; test that the handler maps those two event names with a direct call.
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add an event log for the admin overview"`.

### Task 11: Status, library details and scan stop

**Files:**
- Modify: `internal/httpapi/admin_manage.go` (`status`), `internal/httpapi/admin_library.go` (libraries JSON, stop), `internal/tmdb/enrich.go` (progress), `internal/connect/connect.go` (status), `internal/httpapi/api.go` (interfaces), `cmd/yomi-server/main.go` (store last scan for loop scans too), `internal/apierr/codes.go`, `README.md`
- Test: `internal/httpapi/status_test.go`, `internal/tmdb/enrich_test.go`, `internal/connect/connect_test.go`

**Interfaces:**
- Produces:
  ```go
  func (m *Matcher) Progress() (done, total int, running bool)
  type ConnectStatus struct { Registered bool; Address string; CertificateExpiresAt *time.Time; LastError string }
  func (s *Service) Status() ConnectStatus  // httpapi.Connect gains Status() connect.ConnectStatus
  ```
- `GET /status` → `{ok, problems: [code], counts: {movies, series, episodes}, watching: [{deviceId, deviceName, profileName, itemId, title, method}], hardware: {kind, h264, hevc, speed4k, mode}, connect: {registered, address, certificateExpiresAt, lastError} | null, scans: [{libraryId, progress}], enrichment: {running, done, total}}`. Problem codes (exact): `no_libraries`, `no_tmdb_key`, `connect_not_registered`, `certificate_missing`, `certificate_expiring` (< 14 days), `transcode_dir_full` (free space below the manager's minimum). `ok` = no problems.
- `GET /libraries` items gain `itemCount`, `lastScanAt`, `lastScanResult` (`{added, updated, removed, problems}` or `{error: code}`), `scanning`, `progress`.
- `POST /libraries/{id}/scan/stop` → 204 (cancels that library's running scan; the scan records `lastScanResult {error: "scan_stopped"}`); not running → 409 `scan_not_running`.
- Loop scans in `main.go` and admin scans both write `last_scan_at`/`last_scan_result` (one shared helper in httpapi or a small function `recordScan(ctx, db, libraryID, result, err)`).

- [ ] **Step 1: Write failing tests**: `TestStatusOKWhenAllFine`; `TestStatusProblems` (no libraries + no key → both codes, `ok:false`); `TestStatusWatching` (one fake play session → listed with device, profile and title); `TestStatusEnrichment`; `TestLibraryLastScan` (after a scan the fields are set); `TestScanStop` (blocking fake scanner: stop → 204, scan ends with `scan_stopped`; stop again → 409); `TestConnectStatus` (registered + certificate expiry from the cache).
- [ ] **Step 2: Run** `go test ./internal/httpapi/ ./internal/tmdb/ ./internal/connect/ -run 'Status|LastScan|ScanStop|Progress' -v` — Expected: FAIL.
- [ ] **Step 3: Implement.** Codes: `scan_not_running` (409), `scan_stopped` (used in results; document it).
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Richer admin status, library scan details and stopping a scan"`.

### Task 12: Folder browser

**Files:**
- Create: `internal/httpapi/admin_folders.go`
- Modify: `internal/apierr/codes.go`, `README.md`
- Test: `internal/httpapi/folders_test.go`

**Interfaces:**
- Route: `GET /folders?path=` (default `MediaDir`) → `{path, parent: string|null, folders: [{name, path, videoFiles, videoFilesCapped, subfolders, inUse}]}`; sorted by name (case-insensitive); hidden folders (leading `.`) skipped; `parent` null at `MediaDir`.
- Rules: the requested path is cleaned and resolved with symlinks; it and every listed folder must be inside the resolved `MediaDir` (reuse `within`/`resolve` from `admin_library.go`); outside → 400 `path_outside_media`; missing → 404 `folder_not_found`; a file → 400 `path_not_folder`. Symlinked folders whose target is outside `MediaDir` are not listed. `videoFiles` counts files with the scanner's video extensions, recursively, stopping after 10 000 directory entries per listed folder (`videoFilesCapped: true`). `inUse` when the folder is a library path, inside one or contains one.

- [ ] **Step 1: Write failing tests**: listing with counts; `inUse` for a library folder and for its subfolder; `?path=/media/../etc` → 400; a symlink inside `/media` pointing to `/tmp` is not listed and requesting it → 400; a file → 400; missing → 404; a folder with 10 050 entries → `videoFilesCapped: true` (create the entries in `t.TempDir()`).
- [ ] **Step 2: Run** `go test ./internal/httpapi/ -run Folder -v` — Expected: FAIL.
- [ ] **Step 3: Implement.** Code `folder_not_found` (404).
- [ ] **Step 4: Run** `go test -race ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Admin API: browse folders under the media folder"`.

### Task 13: README and full verification

**Files:**
- Modify: `README.md` (admin API table: every new route; "Forgot your password?"; households and age limits explained for users), `cmd/yomi-server/main.go` only if wiring is still missing.

- [ ] **Step 1:** Update the README admin API table so every route from Tasks 3–12 is listed with its body and response, and add a short user-facing section on households and age limits.
- [ ] **Step 2: Run** `go vet ./... && gofmt -l . && go test -race ./...` — Expected: no output from gofmt, all packages PASS.
- [ ] **Step 3: Manual check:** build and run locally as in the core plan (`YOMI_CUSTOM_URL=https://example.org`, temp folders), then with `curl`: setup with username → sign in → add a household → claim needs `householdId` → `GET /status`, `GET /events`, `GET /folders`. Record the commands and outputs in the task report.
- [ ] **Step 4: Commit** `git commit -m "Document the admin API for the web UI"`.
