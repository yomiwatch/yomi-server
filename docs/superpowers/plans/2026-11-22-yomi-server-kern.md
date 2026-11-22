# Yomi Server — Core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **Language note (2026-11-22):** this plan was originally written in Dutch. All code, docs and user-facing text are now English. Wire values that were Dutch in the first draft are English in the code and are given here in their English form: decision methods `remux`/`audio`/`video`, subtitle `burnIn`, home rows `continueWatching`/`recentlyAdded`, item statuses `ok`/`unrecognized`/`problem`, item kinds `movie`/`series`/`season`/`episode` (library kinds `movies`/`series`), pairing source `local`, filter `all`/`unwatched`, sort `recent`/`title`. Errors are `{"error": "<English text>", "code": "<machine code>"}`.

**Goal:** Yomi's media server without the admin screen UI: scan libraries, metadata from TMDB, profiles and progress, an API for the TV app, playback via HLS (remuxing where possible), hardware detection, pairing and certificates via Yomi Connect, and an admin API on which the admin screen (plan 2) builds.

**Architecture:** One Go program in Docker. SQLite for all data. ffprobe/ffmpeg as external programs. Two listeners: **https :8443** for the TV app (certificate via CertMagic + DNS-01 via Yomi Connect, or off with "own address") and **http :8096** on the LAN for the admin screen and the admin API. Packages per responsibility under `internal/`.

**Tech Stack:** Go ≥ 1.27; `modernc.org/sqlite`; `github.com/yomiwatch/yomi-connect` (`protocol`, `client`); `github.com/caddyserver/certmagic` + `github.com/libdns/libdns`; ffmpeg/ffprobe ≥ 6 as binaries.

**Spec:** `/Users/jesse/dev/yomi/yomi-server/docs/superpowers/specs/2026-11-21-yomi-design.md` (sections "1. Server", "Public product", "TV trial results", "3. Pairing service"). Yomi Connect API: `/Users/jesse/dev/yomi/yomi-connect/README.md`.

## Global Constraints

- Module `github.com/yomiwatch/yomi-server`; Go ≥ 1.27. External dependencies only: `modernc.org/sqlite`, `github.com/yomiwatch/yomi-connect`, `github.com/caddyserver/certmagic`, `github.com/libdns/libdns` (and their transitive ones).
- Paths in the container: `/config` (database `yomi.db`, keys, certificates, images), `/media` (libraries, read-only), `/transcode` (temporary HLS sessions).
- Ports: https `8443` (TV API, `/api/v1/...`), http `8096` (admin, `/admin/api/v1/...` and later the UI).
- JSON in camelCase; errors as `{"error": "<English text>", "code": "<machine code>"}`. The text is a fallback for logs and debugging; clients translate user-facing errors via `code` (the TV app localizes, Dutch first).
- **CORS + PNA on the TV API (from the TV trial):** every `OPTIONS` → 204 with `Access-Control-Allow-Origin: *`, `Access-Control-Allow-Methods: GET, POST, PUT, DELETE, OPTIONS`, `Access-Control-Allow-Headers: authorization, content-type`, `Access-Control-Allow-Private-Network: true`, `Access-Control-Max-Age: 600`. Every other response: `Access-Control-Allow-Origin: *`. Also applies to playlists, segments, subtitles and images. Authentication via `Authorization: Bearer`, never cookies on the TV API.
- **Playback rules (TV trial, Titan OS/Chromium 112):** default capabilities if the app does not send any: video H.264 (≤ 4K), H.265 Main/Main10 (≤ 4K, HDR10), VP9; audio AAC, AC-3, E-AC-3, FLAC, Opus, DTS-core; **not**: AV1, TrueHD (and treat DTS-HD MA/DTS:X as unsupported). Order: remux → transcode audio only → transcode video.
- HLS: fMP4 segments of 4 s, `hls_playlist_type event`; one session per playback request; seeking outside the part already produced = new session with `startSeconds`. A session without requests for 60 s is stopped and cleaned up. Max. 2 concurrent video transcodes (configurable).
- Subtitles: text (SRT, ASS/SSA, mov_text) → WebVTT; image (PGS, VobSub) → burn-in only (requires video transcoding).
- TMDB language `nl-NL`, fallback `en-US`. TMDB key: own key from settings, otherwise the one from Yomi Connect (`GET /v1/config`), otherwise the built-in fallback from `YOMI_TMDB_KEY` at build time. (Metadata language stays configurable; the default `nl-NL` is a metadata setting, not a UI language.)
- Never log secrets (tokens, keys, PINs, password). Device and session tokens stored as sha256. PINs (4 digits) and the admin password with PBKDF2-SHA256 (`crypto/pbkdf2`, 600,000 iterations, 16-byte salt). PIN: max 5 attempts per minute per device.

## Review Focus

- **File names that are not tidy** (`Film.2019.1080p.BluRay.x265-GROUP.mkv`, `Series - S01E02 - Title.mkv`, `series/Season 1/02.mkv`, a year in the title such as `2001 A Space Odyssey (1968)`): the parser extracts title/year/season/episode; if that fails → item visible as "unrecognized", the scanner does not stop. → Task 3.
- **ffprobe fails or hangs** (broken file, slow network disk): time-out 30 s per file, file marked as a problem, scan continues. → Task 4 and 5.
- **Playback decision edge cases:** HEVC Main10 HDR10 + TrueHD → remux video, audio to E-AC-3; AV1 → transcode video; PGS chosen → burn in; Dolby Vision without HDR10 base → transcode only with hardware, otherwise remux with a warning; no suitable audio track → transcode the first track. → Task 8.
- **Sessions leak** (TV closes the app, network drops): ffmpeg processes and folders in `/transcode` are cleaned up after 60 s without requests, also on server restart (folder emptied at startup). → Task 9.
- **Abusing device pairing:** a code that was not claimed by this server, an expired code or too many attempts → no token. A stolen TV token gives no access to the admin API. → Task 7 and 11.

---

### Task 0: Module and basics

- [ ] **Step 1:** `go mod init github.com/yomiwatch/yomi-server`; `.gitignore` (`/yomi-server`, `*.db`, `.superpowers/`).
- [ ] **Step 2:** `go get modernc.org/sqlite github.com/yomiwatch/yomi-connect@main github.com/caddyserver/certmagic github.com/libdns/libdns`.
- [ ] **Step 3:** Commit `Go module`.

### Task 1: Configuration

**Files:** Create `internal/config/config.go`; Test `internal/config/config_test.go`

**Interfaces — Produces:** `type Config struct { ConfigDir, MediaDir, TranscodeDir string; HTTPSPort, HTTPPort int; AdvertiseIP string; CustomURL string; ConnectURL string; FFmpeg, FFprobe string; MaxTranscodes int; BuiltinTMDBKey string }` and `func Load(getenv func(string) string) (Config, error)`.

Environment variables and defaults: `YOMI_CONFIG_DIR=/config`, `YOMI_MEDIA_DIR=/media`, `YOMI_TRANSCODE_DIR=/transcode`, `YOMI_HTTPS_PORT=8443`, `YOMI_HTTP_PORT=8096`, `YOMI_ADVERTISE_IP` (empty = automatic, Task 11), `YOMI_CUSTOM_URL` (empty = automatic address via Connect; otherwise `protocol.ValidCustomURL` with zone `s.yomi.watch`), `YOMI_CONNECT_URL=https://connect.yomi.watch`, `YOMI_FFMPEG=ffmpeg`, `YOMI_FFPROBE=ffprobe`, `YOMI_MAX_TRANSCODES=2`, `YOMI_TMDB_KEY` (built-in fallback).

- [ ] Tests: defaults; invalid port → error; `YOMI_ADVERTISE_IP` must be `protocol.ValidPrivateIPv4`; invalid custom URL → error. RED → implement → GREEN → commit `configuration`.

### Task 2: Database and schema

**Files:** Create `internal/db/db.go`, `internal/db/schema.sql`; Test `internal/db/db_test.go`

**Interfaces — Produces:** `func Open(path string) (*sql.DB, error)` (pragmas via DSN: `_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)`; `:memory:` without WAL; `SetMaxOpenConns(1)`), migrations via a `schema_version` table and an embedded `schema.sql` (`embed`).

Tables (columns at your discretion, these relations fixed): `settings(key, value)`, `libraries(id, kind['movies'|'series'], path)`, `items(id, kind['movie'|'series'|'season'|'episode'], parent_id, library_id, title, sort_title, year, season, episode, overview, tmdb_id, status['ok'|'unrecognized'|'problem'], added_at, poster, backdrop, logo, still)`, `files(id, item_id, path UNIQUE, size, mtime, probe_json, problem)`, `profiles(id, name, color, pin_hash, pin_salt, is_admin)`, `devices(id, name, token_hash UNIQUE, capabilities_json, created_at, last_seen)`, `progress(profile_id, item_id, position_s, duration_s, watched, updated_at, PK(profile_id,item_id))`, `favorites(profile_id, item_id, added_at, PK)`, `play_failures(device_id, signature, count, PK)`, `pairing_codes(code, source['connect'|'local'], device_name, expires_at, device_id)`.

- [ ] Tests: `Open(":memory:")` creates all tables; a second `Open` on the same file does not migrate twice; foreign keys on. RED → GREEN → commit `database and schema`.

### Task 3: Parsing file names

**Files:** Create `internal/scan/parse.go`; Test `internal/scan/parse_test.go`

**Interfaces — Produces:** `type Parsed struct { Title string; Year int; Season, Episode int; IsEpisode bool }`, `func ParseMoviePath(rel string) Parsed`, `func ParseEpisodePath(rel string) Parsed` (`rel` relative to the library folder).

- [ ] Table test (minimum): `Dune (2021)/Dune.2021.2160p.UHD.BluRay.x265-GROUP.mkv` → Dune/2021; `The.Odyssey.2026.1080p.WEB-DL.mkv` → The Odyssey/2026; `2001 A Space Odyssey (1968).mkv` → 2001 A Space Odyssey/1968; `Amélie (2001).mkv` keeps the accent; `MobLand/Season 01/MobLand - S01E04 - Title.mkv` → MobLand/1/4; `MobLand/MobLand.S01E04.1080p.mkv`; `The Rings of Power/Seizoen 2/03.mkv` → title from the folder, 2/3 (the parser accepts both "Season" and the Dutch "Seizoen" folder names); `Series/s2e10.mkv` → 2/10; `losbestand.mkv` ("loose file", no year) → title "losbestand", year 0. RED → GREEN → commit `parse file names`.

### Task 4: ffprobe

**Files:** Create `internal/probe/probe.go`; Test `internal/probe/probe_test.go`, `internal/probe/testdata/*.json`

**Interfaces — Produces:**
```go
type Video struct { Codec, Profile string; Level, Width, Height, BitDepth int; FPS float64; HDR string /* "", "hdr10", "hlg", "dv", "dv-hdr10" */ }
type Audio struct { Index int; Codec, Profile, Language, Title string; Channels int; Default bool }
type Subtitle struct { Index int; Codec, Language, Title string; Image, Default, Forced bool }
type Info struct { Container string; DurationS float64; BitRate int; Video Video; Audio []Audio; Subtitles []Subtitle }
func Parse(ffprobeJSON []byte) (Info, error)
func Run(ctx context.Context, ffprobe, path string) (Info, []byte, error) // time-out 30 s; also returns the raw JSON
```
HDR: `color_transfer=smpte2084` → hdr10; `arib-std-b67` → hlg; side data "DOVI configuration record" → dv, with `dv_bl_signal_compatibility_id` 1 → dv-hdr10. DTS profile ("DTS-HD MA", "DTS:X") in `Profile`.

- [ ] Tests with fixed ffprobe JSON in `testdata/`: H.264+AAC+SRT; HEVC Main10 HDR10 + TrueHD + PGS; Dolby Vision profile 8.1; AV1. Plus one integration test that runs `ffprobe` on a 1 s file generated with ffmpeg (skip if `ffprobe` is missing). RED → GREEN → commit `ffprobe`.

### Task 5: Scanner

**Files:** Create `internal/scan/scanner.go`; Test `internal/scan/scanner_test.go`

**Interfaces — Consumes:** Task 2, 3, 4. **Produces:** `type Scanner struct{...}`, `func New(db *sql.DB, prober func(ctx, path string) (probe.Info, []byte, error), now func() time.Time) *Scanner`, `func (s *Scanner) ScanLibrary(ctx, libraryID int64) (Result, error)` with `Result{Added, Updated, Removed, Problems int}`, `func (s *Scanner) Progress() map[int64]float64`.

Behavior: walks `.mkv .mp4 .m4v .avi .ts .webm`; new or `size/mtime` changed → parse + probe + upsert; disappeared → remove the file and empty items; series: item `series` → `season` → `episode` (created by title within the library); probe error/time-out → `files.problem` filled, item `status=problem`, scan continues. No file watching (inotify does not work reliably on Unraid shares): periodically every 15 min + manually via the admin API (Task 12). *Designer's choice.*

- [ ] Tests with a temporary folder and a fake prober: new movie and episode appear with the right hierarchy; a second scan without changes → 0 updates; file gone → removed; prober returns an error → `Problems=1`, other files are still added. RED → GREEN → commit `scanner`.

### Task 6: TMDB

**Files:** Create `internal/tmdb/client.go`, `internal/tmdb/match.go`, `internal/images/store.go`; Test `internal/tmdb/*_test.go` (httptest fake TMDB)

**Interfaces — Produces:** `tmdb.New(key func() string, baseURL, imageBaseURL string)`; `SearchMovie(ctx, title, year) ([]Result, error)`, `SearchTV(ctx, title, year)`, `Movie(ctx, id)`, `TV(ctx, id)`, `Season(ctx, tvID, n)`, `Images(ctx, kind, id)` (logos, preferring language nl, then en, then no language); `match.Pick(results, title, year) (Result, bool)` (exact title+year > title with year ±1 > most popular; no result → unrecognized); `images.Store{Dir}` with `Fetch(ctx, url, key) (path, error)` and `Path(key, size)`.
Behavior: after a scan, items without `tmdb_id` are matched and enriched (title, overview, year, poster `w780`, backdrop `original`, logo `w500`, still `w780`); max 20 TMDB requests per second; language `nl-NL` with fallback `en-US` for empty overviews. Manual matching: `func (m *Matcher) Assign(ctx, itemID, tmdbID int64) error`.

- [ ] Tests against a fake TMDB: movie matched and enriched; Dutch empty → English overview; no result → `unrecognized`; logo preference nl > en > null; 429 from TMDB → clean retry after `Retry-After`. RED → GREEN → commit `tmdb and images`.

### Task 7: Devices, profiles and tokens

**Files:** Create `internal/auth/devices.go`, `internal/auth/profiles.go`, `internal/auth/middleware.go`; Test `internal/auth/*_test.go`

**Interfaces — Produces:**
- `func RequestLocalCode(ctx, deviceName string) (code string, expires time.Time, err error)` — for "enter address manually": the TV asks the server for a code (6 characters, Connect alphabet, 10 min) that the admin enters.
- `func Approve(ctx, code string) error` — the admin approves a **local** code (Task 12 calls this before it tries Connect).
- `func RecordConnectClaim(ctx, code string, expires time.Time) error` — the server claimed this code at Connect.
- `func Exchange(ctx, code, deviceName string) (deviceToken string, err error)` — the TV exchanges an approved/claimed code (within validity, single use) for a device token; max 10 attempts/min per IP.
- `func SelectProfile(ctx, deviceID, profileID int64, pin string) (sessionToken string, err error)` — PIN required if set; 5 wrong attempts/min per device.
- Middleware `RequireDevice`, `RequireSession` (puts device/profile in the context); tokens 32 random bytes base64url, stored as sha256.
- [ ] Tests: local code → approve → exchange gives a token; non-approved code → error; Connect claim → exchange works once; expired → error; wrong PIN 6× → refused; a session token of profile A gives no access to profile B's progress. RED → GREEN → commit `devices and profiles`.

### Task 8: Playback decision (pure)

**Files:** Create `internal/play/decide.go`; Test `internal/play/decide_test.go`

**Interfaces — Produces:**
```go
type Capabilities struct { Video []string /* "h264","hevc","hevc-main10","vp9","av1" */; Audio []string; HDR10, HLG, DolbyVision bool; MaxWidth int }
func DefaultCapabilities() Capabilities // values from Global Constraints
type Request struct { AudioIndex, SubtitleIndex int /* -1 = automatic / none */; HWVideo bool /* hardware available */ }
type Decision struct { Method string /* "remux","audio","video" */; VideoCopy bool; AudioIndex int; AudioCodec string /* "copy","eac3","aac" */; AudioChannels int; Subtitle string /* "","vtt","burnIn" */; SubtitleIndex int; Warnings []string }
func Decide(info probe.Info, caps Capabilities, req Request, failures []string) Decision
```
Rules: audio — the requested track, otherwise the default, otherwise the first; codec not in caps → `eac3` (≥6 channels, if caps has E-AC-3) or `aac` (stereo); video — codec/profile/HDR in caps → copy, otherwise transcode to H.264 (or HEVC if caps and hardware allow); Dolby Vision: `dv-hdr10` → copy if HDR10 in caps; `dv` without base → transcode with hardware, otherwise copy + warning (colors may deviate); image subtitle chosen → `burnIn` (forces video); `failures` (signatures that previously went wrong on this device, e.g. `"hevc-main10-hdr10"`) → skip that step and pick a heavier one.
- [ ] Table test with at least the Review Focus cases + H.264/AAC → remux; HEVC/E-AC-3 → remux; DTS-HD MA → audio; failure `"hevc-main10-hdr10"` → video. RED → GREEN → commit `playback decision`.

### Task 9: HLS sessions

**Files:** Create `internal/play/session.go`, `internal/play/ffmpegargs.go`; Test `internal/play/session_test.go`, `internal/play/ffmpegargs_test.go`

**Interfaces — Consumes:** Task 8, 10 (hardware). **Produces:** `type Manager struct{...}`; `func NewManager(cfg ManagerConfig) *Manager` (`Dir`, `FFmpeg`, `MaxTranscodes`, `IdleTimeout=60s`, `Now`); `func (m *Manager) Start(ctx, filePath string, d Decision, startS float64, hw Hardware) (*Session, error)`; `func (m *Manager) Get(id string) (*Session, bool)` (touches "last used"); `func (m *Manager) Stop(id string)`; `func (m *Manager) Reap()` (stops idle sessions, also periodically); `func BuildArgs(path string, d Decision, startS float64, hw Hardware, outDir string) []string`.
`BuildArgs`: `-ss <start>` before `-i`; remux `-c:v copy`; audio `-c:a eac3 -b:a 640k` / `-c:a aac -b:a 192k -ac 2`; video H.264 via hardware encoder or `libx264 -preset veryfast -crf 21`, keyframes every 4 s (`-force_key_frames expr:gte(t,n_forced*4)`); burn-in via `-filter_complex [0:v][0:s:N]overlay`; HEVC copy with `-tag:v hvc1`; output `-f hls -hls_time 4 -hls_segment_type fmp4 -hls_playlist_type event -hls_fmp4_init_filename init.mp4 -hls_segment_filename seg%d.m4s index.m3u8`. Too many concurrent video transcodes → `ErrBusy`. `Dir` is emptied at startup.
- [ ] Tests: `BuildArgs` per decision (exact argument lists); an integration test (skip without ffmpeg) that remuxes an 8-second test file and sees `index.m3u8` + `seg0.m4s` within 10 s; `Reap` after 61 s on a fake clock stops the process and removes the folder; a 3rd video session at max 2 → `ErrBusy`. RED → GREEN → commit `hls sessions`.

### Task 10: Hardware detection

**Files:** Create `internal/hw/detect.go`; Test `internal/hw/detect_test.go`

**Interfaces — Produces:** `type Hardware struct { Kind string /* "vaapi","qsv","nvenc","cpu" */; Device string; H264, HEVC, Tonemap bool; Speed4K float64 /* x realtime, 0 = unknown */ }`; `func Detect(ctx, ffmpeg string, run Runner) Hardware` with `Runner func(ctx, name string, args ...string) ([]byte, error)`.
Order: `/dev/dri/renderD128` + trial encode `h264_vaapi` (and `hevc_vaapi`) of 2 s `testsrc2` 3840×2160 → vaapi; otherwise `h264_qsv`; otherwise `h264_nvenc`; otherwise cpu. Speed from ffmpeg's `speed=` output. Result in `settings` (`hardware`), retestable via the admin API.
- [ ] Tests with a fake `Runner` (encoder list and trial encode succeed/fail per type; `speed=2.3x` parsed). RED → GREEN → commit `hardware detection`.

### Task 11: Yomi Connect and certificates

**Files:** Create `internal/connect/identity.go`, `internal/connect/connect.go`, `internal/connect/acme.go`, `internal/connect/lanip.go`; Test `internal/connect/*_test.go`

**Interfaces — Consumes:** `github.com/yomiwatch/yomi-connect/client` and `protocol`. **Produces:**
- `func LoadOrCreateIdentity(dir string) (ed25519.PrivateKey, string /*id*/, error)` — key in `/config/identity.key` (0600), id in `/config/identity.json`.
- `type Service struct{...}`; `func (s *Service) Start(ctx) error` — registers if needed, sets the address (`AdvertiseIP` or `DetectLANIP()`) with `HTTPSPort` or `CustomURL`, fetches the TMDB key (every 24 h), and repeats address updates only on change.
- `func (s *Service) Claim(ctx, code string) error` — `client.ClaimPairing` + `auth.RecordConnectClaim`.
- `func DetectLANIP() (string, error)` — first private IPv4 of the interface with the default route; `172.17.0.0/16` (Docker bridge) → error "set YOMI_ADVERTISE_IP".
- ACME: CertMagic with DNS-01 via an own `libdns` provider (`AppendRecords` → `client.SetChallenge`, `DeleteRecords` → `client.ClearChallenge`), storage in `/config/certs`, name `<id>.s.yomi.watch`, Let's Encrypt production (staging via `YOMI_ACME_STAGING=1`). With `CustomURL` no ACME and the TV API also on http (behind the own proxy).
- [ ] Tests: identity is created once and then reused; `Start` against an in-test Yomi Connect (`yomi-connect/internal/api` is internal — use a fake `httptest` server that mimics the routes used) registers and sets the address; `DetectLANIP` with fake interfaces; the libdns provider calls the right client methods. RED → GREEN → commit `yomi connect and certificates`.

### Task 12: HTTP API (TV and admin)

**Files:** Create `internal/httpapi/tv.go`, `internal/httpapi/admin.go`, `internal/httpapi/cors.go`, `internal/catalog/catalog.go`; Test `internal/httpapi/*_test.go`

**Interfaces — Consumes:** Task 2–11. **Produces (routes):**

TV API (https, CORS/PNA from Global Constraints):
| Route | Auth | Purpose |
|---|---|---|
| `POST /api/v1/devices/request` | – | request a local code `{deviceName}` → `{code, expiresAt}` |
| `POST /api/v1/devices/exchange` | – | `{code, deviceName}` → `{deviceToken}` |
| `GET /api/v1/server` | device | name, version, profiles (`id, name, color, hasPin`) |
| `POST /api/v1/profiles/{id}/select` | device | `{pin}` → `{sessionToken}` |
| `PUT /api/v1/capabilities` | device | store the TV's capabilities |
| `GET /api/v1/home` | session | rows: `continueWatching`, `recentlyAdded` (items with image URLs and progress) |
| `GET /api/v1/items?kind=movie|series&filter=all|unwatched&genre=&sort=recent|title&offset=&limit=` | session | overview |
| `GET /api/v1/items/{id}` | session | detail (movie; series with seasons; season with episodes; next episode) |
| `GET /api/v1/search?q=` | session | search by title |
| `PUT/DELETE /api/v1/favorites/{id}`, `GET /api/v1/favorites` | session | favorites |
| `POST /api/v1/play` | session | `{itemId, startSeconds, audioIndex, subtitleIndex}` → `{sessionId, playlistUrl, decision, subtitles:[{index,language,url}]}` |
| `POST /api/v1/play/{session}/failed` | session | report a playback error → signature in `play_failures` |
| `DELETE /api/v1/play/{session}` | session | stop |
| `PUT /api/v1/progress/{itemId}` | session | `{positionS, durationS}`; ≥ 90 % → watched |
| `GET /api/v1/stream/{session}/{file}` | token in path segment or query `t=` (HLS players send no headers) | playlist/segments |
| `GET /api/v1/subtitles/{fileId}/{index}.vtt?t=` | same | WebVTT |
| `GET /api/v1/images/{key}?size=` | – (keys are unguessable) | images, `Cache-Control: max-age=86400` |

Admin API (http :8096): first start → `POST /admin/api/v1/setup {password}` creates the admin (once); `POST /admin/api/v1/login` → session cookie (`HttpOnly`, `SameSite=Strict`); routes for libraries (CRUD + `scan`), unrecognized items + `assign`, profiles (CRUD, PIN), devices (list, `claim {code}` → first `auth.Approve` for local codes, otherwise `connect.Claim`; `DELETE`), settings (server name, language, own TMDB key, retest hardware, own address), status (scan progress, sessions, hardware, connect/certificate).
- [ ] Tests (httptest, fake dependencies): PNA preflight on a stream URL gives the headers from Global Constraints; without a token 401 (body `{"error": "...", "code": "unauthorized"}`); a device token gives no access to `/admin/api`; full flow local code → admin `claim` → `exchange` → choose profile → `home`; `play` gives a playlist URL and, with a fake manager, the decision; progress ≥ 90 % marks watched and no longer appears in continue watching; `setup` works only once. RED → GREEN → commit `http api`.

### Task 13: Program, Docker and Unraid

**Files:** Create `cmd/yomi-server/main.go`, `Dockerfile`, `unraid/yomi-server.xml`, Modify `README.md`

- [ ] **Step 1:** `main.go`: load config, open the database, empty `/transcode`, detect hardware, scanner (periodic 15 min), TMDB enrichment after every scan, Connect service, session reaper, two servers (https with CertMagic `TLSConfig` or http with CustomURL; http :8096 admin), graceful shutdown (stop all ffmpeg processes), `log/slog` JSON without secrets.
- [ ] **Step 2:** `Dockerfile`: build `golang:1.27-bookworm` → runtime `debian:bookworm-slim` with `ffmpeg`, `intel-media-va-driver-non-free` (non-free), `mesa-va-drivers`, `ca-certificates`; user `99:100` (Unraid nobody:users); volumes `/config /transcode`; `EXPOSE 8443 8096`.
- [ ] **Step 3:** Unraid Community Applications template (`unraid/yomi-server.xml`) with ports, paths (`/mnt/user/appdata/yomi-server` → `/config`, media → `/media` read-only, `/tmp/yomi` → `/transcode`), `/dev/dri` as an extra parameter, variable `YOMI_ADVERTISE_IP`.
- [ ] **Step 4: Verify** `go build ./...`; run locally with `YOMI_CUSTOM_URL=https://example.org` (no ACME) and a folder with the trial test videos; `curl` setup/login → add library → scan → items visible.
- [ ] **Step 5:** README (English): installation on Unraid, first start, pairing, own address, hardware acceleration, ports and paths, API overview for the TV app.
- [ ] **Step 6:** Commit `yomi-server: program, Docker and Unraid`.
