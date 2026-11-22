# Yomi Server — Kern Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** De mediaserver van Yomi zonder beheerscherm-UI: bibliotheken scannen, metadata van TMDB, profielen en voortgang, een API voor de tv-app, afspelen via HLS (ompakken waar het kan), hardware-detectie, koppelen en certificaten via Yomi Connect, en een admin-API waar het beheerscherm (plan 2) op bouwt.

**Architecture:** Eén Go-programma in Docker. SQLite voor alle gegevens. ffprobe/ffmpeg als externe programma's. Twee luisteraars: **https :8443** voor de tv-app (certificaat via CertMagic + DNS-01 via Yomi Connect, of uit bij "eigen adres") en **http :8096** op het LAN voor het beheerscherm en de admin-API. Pakketten per verantwoordelijkheid onder `internal/`.

**Tech Stack:** Go ≥ 1.27; `modernc.org/sqlite`; `github.com/flowan/yomi-connect` (`protocol`, `client`); `github.com/caddyserver/certmagic` + `github.com/libdns/libdns`; ffmpeg/ffprobe ≥ 6 als binaries.

**Spec:** `/Users/jesse/dev/yomi/yomi-server/docs/superpowers/specs/2026-11-21-yomi-design.md` (secties "1. Server", "Publiek product", "Resultaten tv-proef", "3. Koppeldienst"). Yomi Connect-API: `/Users/jesse/dev/yomi/yomi-connect/README.md`.

## Global Constraints

- Module `github.com/flowan/yomi-server`; Go ≥ 1.27. Externe afhankelijkheden alleen: `modernc.org/sqlite`, `github.com/flowan/yomi-connect`, `github.com/caddyserver/certmagic`, `github.com/libdns/libdns` (en hun transitieve).
- Paden in de container: `/config` (database `yomi.db`, sleutels, certificaten, afbeeldingen), `/media` (bibliotheken, alleen-lezen), `/transcode` (tijdelijke HLS-sessies).
- Poorten: https `8443` (tv-API, `/api/v1/...`), http `8096` (beheer, `/admin/api/v1/...` en later de UI).
- JSON in camelCase; fouten als `{"fout": "<Nederlandse tekst>"}`.
- **CORS + PNA op de tv-API (uit de tv-proef):** elk `OPTIONS` → 204 met `Access-Control-Allow-Origin: *`, `Access-Control-Allow-Methods: GET, POST, PUT, DELETE, OPTIONS`, `Access-Control-Allow-Headers: authorization, content-type`, `Access-Control-Allow-Private-Network: true`, `Access-Control-Max-Age: 600`. Elk ander antwoord: `Access-Control-Allow-Origin: *`. Geldt ook voor playlists, segmenten, ondertitels en afbeeldingen. Authenticatie via `Authorization: Bearer`, nooit cookies op de tv-API.
- **Afspeelregels (tv-proef, Titan OS/Chromium 112):** standaard-capabilities als de app er geen meestuurt: video H.264 (≤ 4K), H.265 Main/Main10 (≤ 4K, HDR10), VP9; audio AAC, AC-3, E-AC-3, FLAC, Opus, DTS-core; **niet**: AV1, TrueHD (en DTS-HD MA/DTS:X behandelen als niet ondersteund). Volgorde: ompakken → alleen audio omzetten → video omzetten.
- HLS: fMP4-segmenten van 4 s, `hls_playlist_type event`; een sessie per afspeelverzoek; spoelen buiten het al gemaakte stuk = nieuwe sessie met `startSeconds`. Sessie zonder verzoeken gedurende 60 s wordt gestopt en opgeruimd. Max. 2 gelijktijdige video-omzettingen (instelbaar).
- Ondertitels: tekst (SRT, ASS/SSA, mov_text) → WebVTT; beeld (PGS, VobSub) → alleen inbranden (vereist video omzetten).
- TMDB-taal `nl-NL`, terugval `en-US`. TMDB-sleutel: eigen sleutel uit instellingen, anders die van Yomi Connect (`GET /v1/config`), anders ingebouwde fallback uit `YOMI_TMDB_KEY` bij het bouwen.
- Geheimen (tokens, sleutels, pincodes, wachtwoord) nooit loggen. Apparaat- en sessietokens opgeslagen als sha256. Pincodes (4 cijfers) en het beheerderswachtwoord met PBKDF2-SHA256 (`crypto/pbkdf2`, 600 000 iteraties, 16-byte salt). Pincode: max 5 pogingen per minuut per apparaat.

## Review Focus

- **Bestandsnamen die niet netjes zijn** (`Film.2019.1080p.BluRay.x265-GROEP.mkv`, `Serie - S01E02 - Titel.mkv`, `serie/Season 1/02.mkv`, jaartal in titel als `2001 A Space Odyssey (1968)`): parser haalt titel/jaar/seizoen/aflevering eruit; mislukt → item als "niet herkend" zichtbaar, scanner stopt niet. → Task 3.
- **ffprobe faalt of hangt** (kapot bestand, netwerkschijf traag): time-out 30 s per bestand, bestand gemarkeerd als probleem, scan gaat door. → Task 4 en 5.
- **Afspeelbeslissing bij randgevallen:** HEVC Main10 HDR10 + TrueHD → ompakken video, audio naar E-AC-3; AV1 → video omzetten; PGS gekozen → inbranden; Dolby Vision zonder HDR10-basis → omzetten alleen met hardware, anders ompakken met waarschuwing; geen geschikte audiotrack → eerste track omzetten. → Task 8.
- **Sessies lekken** (tv sluit app, netwerk valt weg): ffmpeg-processen en mappen in `/transcode` worden na 60 s zonder verzoeken opgeruimd, ook bij herstart van de server (map leegmaken bij opstart). → Task 9.
- **Apparaatkoppeling misbruiken:** een code die niet door deze server geclaimd is, een verlopen code of te veel pogingen → geen token. Een gestolen tv-token geeft geen toegang tot de admin-API. → Task 7 en 11.

---

### Task 0: Module en basis

- [ ] **Step 1:** `go mod init github.com/flowan/yomi-server`; `.gitignore` (`/yomi-server`, `*.db`, `.superpowers/`).
- [ ] **Step 2:** `go get modernc.org/sqlite github.com/flowan/yomi-connect@main github.com/caddyserver/certmagic github.com/libdns/libdns`.
- [ ] **Step 3:** Commit `Go-module`.

### Task 1: Configuratie

**Files:** Create `internal/config/config.go`; Test `internal/config/config_test.go`

**Interfaces — Produces:** `type Config struct { ConfigDir, MediaDir, TranscodeDir string; HTTPSPort, HTTPPort int; AdvertiseIP string; CustomURL string; ConnectURL string; FFmpeg, FFprobe string; MaxTranscodes int; BuiltinTMDBKey string }` en `func Load(getenv func(string) string) (Config, error)`.

Omgevingsvariabelen en standaarden: `YOMI_CONFIG_DIR=/config`, `YOMI_MEDIA_DIR=/media`, `YOMI_TRANSCODE_DIR=/transcode`, `YOMI_HTTPS_PORT=8443`, `YOMI_HTTP_PORT=8096`, `YOMI_ADVERTISE_IP` (leeg = automatisch, Task 11), `YOMI_CUSTOM_URL` (leeg = automatisch adres via Connect; anders `protocol.ValidCustomURL` met zone `s.yomi.watch`), `YOMI_CONNECT_URL=https://connect.yomi.watch`, `YOMI_FFMPEG=ffmpeg`, `YOMI_FFPROBE=ffprobe`, `YOMI_MAX_TRANSCODES=2`, `YOMI_TMDB_KEY` (ingebouwde terugval).

- [ ] Tests: standaarden; ongeldige poort → fout; `YOMI_ADVERTISE_IP` moet `protocol.ValidPrivateIPv4` zijn; ongeldige custom URL → fout. RED → implementeren → GREEN → commit `configuratie`.

### Task 2: Database en schema

**Files:** Create `internal/db/db.go`, `internal/db/schema.sql`; Test `internal/db/db_test.go`

**Interfaces — Produces:** `func Open(path string) (*sql.DB, error)` (pragma's via DSN: `_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)`; `:memory:` zonder WAL; `SetMaxOpenConns(1)`), migraties via `schema_version`-tabel en ingesloten `schema.sql` (`embed`).

Tabellen (kolommen naar eigen inzicht, deze relaties vast): `settings(key, value)`, `libraries(id, kind['films'|'series'], path)`, `items(id, kind['film'|'serie'|'seizoen'|'aflevering'], parent_id, library_id, title, sort_title, year, season, episode, overview, tmdb_id, status['ok'|'niet_herkend'|'probleem'], added_at, poster, backdrop, logo, still)`, `files(id, item_id, path UNIQUE, size, mtime, probe_json, problem)`, `profiles(id, name, color, pin_hash, pin_salt, is_admin)`, `devices(id, name, token_hash UNIQUE, capabilities_json, created_at, last_seen)`, `progress(profile_id, item_id, position_s, duration_s, watched, updated_at, PK(profile_id,item_id))`, `favorites(profile_id, item_id, added_at, PK)`, `play_failures(device_id, signature, count, PK)`, `pairing_codes(code, source['connect'|'lokaal'], device_name, expires_at, device_id)`.

- [ ] Tests: `Open(":memory:")` maakt alle tabellen; tweede `Open` op hetzelfde bestand migreert niet dubbel; foreign keys aan. RED → GREEN → commit `database en schema`.

### Task 3: Bestandsnamen ontleden

**Files:** Create `internal/scan/parse.go`; Test `internal/scan/parse_test.go`

**Interfaces — Produces:** `type Parsed struct { Title string; Year int; Season, Episode int; IsEpisode bool }`, `func ParseMoviePath(rel string) Parsed`, `func ParseEpisodePath(rel string) Parsed` (`rel` relatief aan de bibliotheekmap).

- [ ] Tabeltest (minimaal): `Dune (2021)/Dune.2021.2160p.UHD.BluRay.x265-GROEP.mkv` → Dune/2021; `The.Odyssey.2026.1080p.WEB-DL.mkv` → The Odyssey/2026; `2001 A Space Odyssey (1968).mkv` → 2001 A Space Odyssey/1968; `Amélie (2001).mkv` behoudt accent; `MobLand/Season 01/MobLand - S01E04 - Titel.mkv` → MobLand/1/4; `MobLand/MobLand.S01E04.1080p.mkv`; `The Rings of Power/Seizoen 2/03.mkv` → titel uit map, 2/3; `Serie/s2e10.mkv` → 2/10; `losbestand.mkv` zonder jaar → titel "losbestand", jaar 0. RED → GREEN → commit `bestandsnamen ontleden`.

### Task 4: ffprobe

**Files:** Create `internal/probe/probe.go`; Test `internal/probe/probe_test.go`, `internal/probe/testdata/*.json`

**Interfaces — Produces:**
```go
type Video struct { Codec, Profile string; Level, Width, Height, BitDepth int; FPS float64; HDR string /* "", "hdr10", "hlg", "dv", "dv-hdr10" */ }
type Audio struct { Index int; Codec, Profile, Language, Title string; Channels int; Default bool }
type Subtitle struct { Index int; Codec, Language, Title string; Image, Default, Forced bool }
type Info struct { Container string; DurationS float64; BitRate int; Video Video; Audio []Audio; Subtitles []Subtitle }
func Parse(ffprobeJSON []byte) (Info, error)
func Run(ctx context.Context, ffprobe, path string) (Info, []byte, error) // time-out 30 s; geeft ook de ruwe JSON terug
```
HDR: `color_transfer=smpte2084` → hdr10; `arib-std-b67` → hlg; side data "DOVI configuration record" → dv, met `dv_bl_signal_compatibility_id` 1 → dv-hdr10. DTS-profiel ("DTS-HD MA", "DTS:X") in `Profile`.

- [ ] Tests met vaste ffprobe-JSON in `testdata/`: H.264+AAC+SRT; HEVC Main10 HDR10 + TrueHD + PGS; Dolby Vision profiel 8.1; AV1. Plus één integratietest die `ffprobe` draait op een met ffmpeg gegenereerd bestand van 1 s (overslaan als `ffprobe` ontbreekt). RED → GREEN → commit `ffprobe`.

### Task 5: Scanner

**Files:** Create `internal/scan/scanner.go`; Test `internal/scan/scanner_test.go`

**Interfaces — Consumes:** Task 2, 3, 4. **Produces:** `type Scanner struct{...}`, `func New(db *sql.DB, prober func(ctx, path string) (probe.Info, []byte, error), now func() time.Time) *Scanner`, `func (s *Scanner) ScanLibrary(ctx, libraryID int64) (Result, error)` met `Result{Added, Updated, Removed, Problems int}`, `func (s *Scanner) Progress() map[int64]float64`.

Gedrag: loopt `.mkv .mp4 .m4v .avi .ts .webm` af; nieuw of `size/mtime` gewijzigd → ontleden + proben + upsert; verdwenen → bestand en lege items verwijderen; series: item `serie` → `seizoen` → `aflevering` (aanmaken op titel binnen bibliotheek); probe-fout/time-out → `files.problem` gevuld, item `status=probleem`, scan gaat door. Geen bestandsbewaking (inotify werkt niet betrouwbaar op Unraid-shares): periodiek elke 15 min + handmatig via admin-API (Task 12). *Keuze ontwerper.*

- [ ] Tests met tijdelijke map en nep-prober: nieuwe film en aflevering verschijnen met de juiste hiërarchie; tweede scan zonder wijzigingen → 0 updates; bestand weg → verwijderd; prober geeft fout → `Problems=1`, andere bestanden wel toegevoegd. RED → GREEN → commit `scanner`.

### Task 6: TMDB

**Files:** Create `internal/tmdb/client.go`, `internal/tmdb/match.go`, `internal/images/store.go`; Test `internal/tmdb/*_test.go` (httptest nep-TMDB)

**Interfaces — Produces:** `tmdb.New(key func() string, baseURL, imageBaseURL string)`; `SearchMovie(ctx, title, year) ([]Result, error)`, `SearchTV(ctx, title, year)`, `Movie(ctx, id)`, `TV(ctx, id)`, `Season(ctx, tvID, n)`, `Images(ctx, kind, id)` (logo's, voorkeur taal nl, dan en, dan zonder taal); `match.Pick(results, title, year) (Result, bool)` (exacte titel+jaar > titel met jaar ±1 > populairste; geen resultaat → niet herkend); `images.Store{Dir}` met `Fetch(ctx, url, key) (path, error)` en `Path(key, size)`.
Gedrag: na scan worden items zonder `tmdb_id` gematcht en verrijkt (titel, overzicht, jaar, poster `w780`, backdrop `original`, logo `w500`, still `w780`); max 20 TMDB-verzoeken per seconde; taal `nl-NL` met terugval `en-US` voor lege overzichten. Handmatig koppelen: `func (m *Matcher) Assign(ctx, itemID, tmdbID int64) error`.

- [ ] Tests tegen nep-TMDB: film gematcht en verrijkt; Nederlands leeg → Engels overzicht; geen resultaat → `niet_herkend`; logo-voorkeur nl > en > null; 429 van TMDB → nette retry na `Retry-After`. RED → GREEN → commit `tmdb en afbeeldingen`.

### Task 7: Apparaten, profielen en tokens

**Files:** Create `internal/auth/devices.go`, `internal/auth/profiles.go`, `internal/auth/middleware.go`; Test `internal/auth/*_test.go`

**Interfaces — Produces:**
- `func RequestLocalCode(ctx, deviceName string) (code string, expires time.Time, err error)` — voor "adres zelf invoeren": de tv vraagt bij de server een code (6 tekens, Connect-alfabet, 10 min) die de beheerder invult.
- `func Approve(ctx, code string) error` — beheerder keurt een **lokale** code goed (Task 12 roept dit aan voordat hij Connect probeert).
- `func RecordConnectClaim(ctx, code string, expires time.Time) error` — server heeft deze code bij Connect geclaimd.
- `func Exchange(ctx, code, deviceName string) (deviceToken string, err error)` — tv ruilt een goedgekeurde/geclaimde code (binnen geldigheid, eenmalig) in voor een apparaattoken; max 10 pogingen/min per IP.
- `func SelectProfile(ctx, deviceID, profileID int64, pin string) (sessionToken string, err error)` — pincode verplicht als ingesteld; 5 foute pogingen/min per apparaat.
- Middleware `RequireDevice`, `RequireSession` (zet apparaat/profiel in de context); tokens 32 random bytes base64url, opgeslagen als sha256.
- [ ] Tests: lokale code → goedkeuren → ruilen geeft token; niet-goedgekeurde code → fout; Connect-claim → ruilen werkt één keer; verlopen → fout; foute pincode 6× → geweigerd; sessietoken van profiel A geeft geen toegang tot voortgang van profiel B. RED → GREEN → commit `apparaten en profielen`.

### Task 8: Afspeelbeslissing (puur)

**Files:** Create `internal/play/decide.go`; Test `internal/play/decide_test.go`

**Interfaces — Produces:**
```go
type Capabilities struct { Video []string /* "h264","hevc","hevc-main10","vp9","av1" */; Audio []string; HDR10, HLG, DolbyVision bool; MaxWidth int }
func DefaultCapabilities() Capabilities // waarden uit Global Constraints
type Request struct { AudioIndex, SubtitleIndex int /* -1 = automatisch / geen */; HWVideo bool /* hardware beschikbaar */ }
type Decision struct { Method string /* "ompakken","audio","video" */; VideoCopy bool; AudioIndex int; AudioCodec string /* "copy","eac3","aac" */; AudioChannels int; Subtitle string /* "","vtt","inbranden" */; SubtitleIndex int; Warnings []string }
func Decide(info probe.Info, caps Capabilities, req Request, failures []string) Decision
```
Regels: audio — gevraagde track, anders de standaard, anders de eerste; codec niet in caps → `eac3` (≥6 kanalen, als caps E-AC-3) of `aac` (stereo); video — codec/profiel/HDR in caps → copy, anders omzetten naar H.264 (of HEVC als caps én hardware); Dolby Vision: `dv-hdr10` → copy als HDR10 in caps; `dv` zonder basis → omzetten met hardware, anders copy + waarschuwing "kleuren kunnen afwijken"; beeldondertitel gekozen → `inbranden` (forceert video); `failures` (signaturen die eerder misgingen op dit apparaat, bv. `"hevc-main10-hdr10"`) → die stap overslaan en zwaarder kiezen.
- [ ] Tabeltest met minstens de Review Focus-gevallen + H.264/AAC → ompakken; HEVC/E-AC-3 → ompakken; DTS-HD MA → audio; failure `"hevc-main10-hdr10"` → video. RED → GREEN → commit `afspeelbeslissing`.

### Task 9: HLS-sessies

**Files:** Create `internal/play/session.go`, `internal/play/ffmpegargs.go`; Test `internal/play/session_test.go`, `internal/play/ffmpegargs_test.go`

**Interfaces — Consumes:** Task 8, 10 (hardware). **Produces:** `type Manager struct{...}`; `func NewManager(cfg ManagerConfig) *Manager` (`Dir`, `FFmpeg`, `MaxTranscodes`, `IdleTimeout=60s`, `Now`); `func (m *Manager) Start(ctx, filePath string, d Decision, startS float64, hw Hardware) (*Session, error)`; `func (m *Manager) Get(id string) (*Session, bool)` (raakt "laatst gebruikt" aan); `func (m *Manager) Stop(id string)`; `func (m *Manager) Reap()` (stopt idle sessies, ook periodiek); `func BuildArgs(path string, d Decision, startS float64, hw Hardware, outDir string) []string`.
`BuildArgs`: `-ss <start>` vóór `-i`; ompakken `-c:v copy`; audio `-c:a eac3 -b:a 640k` / `-c:a aac -b:a 192k -ac 2`; video H.264 via hardware-encoder of `libx264 -preset veryfast -crf 21`, keyframes elke 4 s (`-force_key_frames expr:gte(t,n_forced*4)`); inbranden via `-filter_complex [0:v][0:s:N]overlay`; HEVC copy met `-tag:v hvc1`; uitvoer `-f hls -hls_time 4 -hls_segment_type fmp4 -hls_playlist_type event -hls_fmp4_init_filename init.mp4 -hls_segment_filename seg%d.m4s index.m3u8`. Te veel gelijktijdige video-omzettingen → `ErrBusy`. Bij opstart wordt `Dir` leeggemaakt.
- [ ] Tests: `BuildArgs` per beslissing (exacte argumentenlijsten); integratietest (overslaan zonder ffmpeg) die een 8-seconden testbestand ompakt en binnen 10 s `index.m3u8` + `seg0.m4s` ziet; `Reap` na 61 s nepklok stopt het proces en verwijdert de map; 3e video-sessie bij max 2 → `ErrBusy`. RED → GREEN → commit `hls-sessies`.

### Task 10: Hardware-detectie

**Files:** Create `internal/hw/detect.go`; Test `internal/hw/detect_test.go`

**Interfaces — Produces:** `type Hardware struct { Kind string /* "vaapi","qsv","nvenc","cpu" */; Device string; H264, HEVC, Tonemap bool; Speed4K float64 /* x realtime, 0 = onbekend */ }`; `func Detect(ctx, ffmpeg string, run Runner) Hardware` met `Runner func(ctx, name string, args ...string) ([]byte, error)`.
Volgorde: `/dev/dri/renderD128` + proefcodering `h264_vaapi` (en `hevc_vaapi`) van 2 s `testsrc2` 3840×2160 → vaapi; anders `h264_qsv`; anders `h264_nvenc`; anders cpu. Snelheid uit ffmpeg's `speed=`-uitvoer. Resultaat in `settings` (`hardware`), opnieuw te testen via admin-API.
- [ ] Tests met nep-`Runner` (encoders-lijst en proefcodering slagen/falen per type; `speed=2.3x` geparsed). RED → GREEN → commit `hardware-detectie`.

### Task 11: Yomi Connect en certificaten

**Files:** Create `internal/connect/identity.go`, `internal/connect/connect.go`, `internal/connect/acme.go`, `internal/connect/lanip.go`; Test `internal/connect/*_test.go`

**Interfaces — Consumes:** `github.com/flowan/yomi-connect/client` en `protocol`. **Produces:**
- `func LoadOrCreateIdentity(dir string) (ed25519.PrivateKey, string /*id*/, error)` — sleutel in `/config/identity.key` (0600), id in `/config/identity.json`.
- `type Service struct{...}`; `func (s *Service) Start(ctx) error` — registreert indien nodig, zet adres (`AdvertiseIP` of `DetectLANIP()`) met `HTTPSPort` of `CustomURL`, haalt TMDB-sleutel op (elke 24 u), en herhaalt adres-updates alleen bij wijziging.
- `func (s *Service) Claim(ctx, code string) error` — `client.ClaimPairing` + `auth.RecordConnectClaim`.
- `func DetectLANIP() (string, error)` — eerste privé-IPv4 van de interface met de standaardroute; `172.17.0.0/16` (Docker-bridge) → fout "stel YOMI_ADVERTISE_IP in".
- ACME: CertMagic met DNS-01 via een eigen `libdns`-provider (`AppendRecords` → `client.SetChallenge`, `DeleteRecords` → `client.ClearChallenge`), opslag in `/config/certs`, naam `<id>.s.yomi.watch`, Let's Encrypt productie (staging via `YOMI_ACME_STAGING=1`). Bij `CustomURL` geen ACME en de tv-API ook op http (achter de eigen proxy).
- [ ] Tests: identiteit wordt eenmalig aangemaakt en daarna hergebruikt; `Start` tegen een in-test Yomi Connect (`yomi-connect/internal/api` is intern — gebruik een nep-`httptest`-server die de gebruikte routes nabootst) registreert en zet het adres; `DetectLANIP` met nep-interfaces; libdns-provider roept de juiste client-methoden aan. RED → GREEN → commit `yomi connect en certificaten`.

### Task 12: HTTP-API (tv en admin)

**Files:** Create `internal/httpapi/tv.go`, `internal/httpapi/admin.go`, `internal/httpapi/cors.go`, `internal/catalog/catalog.go`; Test `internal/httpapi/*_test.go`

**Interfaces — Consumes:** Task 2–11. **Produces (routes):**

Tv-API (https, CORS/PNA uit Global Constraints):
| Route | Auth | Doel |
|---|---|---|
| `POST /api/v1/devices/request` | – | lokale code aanvragen `{deviceName}` → `{code, expiresAt}` |
| `POST /api/v1/devices/exchange` | – | `{code, deviceName}` → `{deviceToken}` |
| `GET /api/v1/server` | apparaat | naam, versie, profielen (`id, name, color, hasPin`) |
| `POST /api/v1/profiles/{id}/select` | apparaat | `{pin}` → `{sessionToken}` |
| `PUT /api/v1/capabilities` | apparaat | capabilities van de tv opslaan |
| `GET /api/v1/home` | sessie | rijen: `verderKijken`, `recentToegevoegd` (items met afbeeldingen-URL's en voortgang) |
| `GET /api/v1/items?kind=film|serie&filter=alle|nietGezien&genre=&sort=recent|titel&offset=&limit=` | sessie | overzicht |
| `GET /api/v1/items/{id}` | sessie | detail (film; serie met seizoenen; seizoen met afleveringen; volgende aflevering) |
| `GET /api/v1/search?q=` | sessie | zoeken op titel |
| `PUT/DELETE /api/v1/favorites/{id}`, `GET /api/v1/favorites` | sessie | favorieten |
| `POST /api/v1/play` | sessie | `{itemId, startSeconds, audioIndex, subtitleIndex}` → `{sessionId, playlistUrl, decision, subtitles:[{index,language,url}]}` |
| `POST /api/v1/play/{session}/failed` | sessie | afspeelfout melden → signatuur in `play_failures` |
| `DELETE /api/v1/play/{session}` | sessie | stoppen |
| `PUT /api/v1/progress/{itemId}` | sessie | `{positionS, durationS}`; ≥ 90 % → gezien |
| `GET /api/v1/stream/{session}/{file}` | token in pad-segment of query `t=` (HLS-spelers sturen geen headers mee) | playlist/segmenten |
| `GET /api/v1/subtitles/{fileId}/{index}.vtt?t=` | idem | WebVTT |
| `GET /api/v1/images/{key}?size=` | – (sleutels zijn onraadbaar) | afbeeldingen, `Cache-Control: max-age=86400` |

Admin-API (http :8096): eerste start → `POST /admin/api/v1/setup {password}` maakt beheerder (eenmalig); `POST /admin/api/v1/login` → sessiecookie (`HttpOnly`, `SameSite=Strict`); routes voor bibliotheken (CRUD + `scan`), niet-herkende items + `assign`, profielen (CRUD, pincode), apparaten (lijst, `claim {code}` → eerst `auth.Approve` voor lokale codes, anders `connect.Claim`; `DELETE`), instellingen (servernaam, taal, eigen TMDB-sleutel, hardware opnieuw testen, eigen adres), status (scan-voortgang, sessies, hardware, connect/certificaat).
- [ ] Tests (httptest, nep-afhankelijkheden): PNA-preflight op een stream-URL geeft de headers uit Global Constraints; zonder token 401; apparaattoken geeft geen toegang tot `/admin/api`; volledige flow lokale code → admin `claim` → `exchange` → profiel kiezen → `home`; `play` geeft playlist-URL en bij een nep-manager de beslissing; voortgang ≥ 90 % markeert gezien en verschijnt niet meer in verder kijken; `setup` werkt maar één keer. RED → GREEN → commit `http-api`.

### Task 13: Programma, Docker en Unraid

**Files:** Create `cmd/yomi-server/main.go`, `Dockerfile`, `unraid/yomi-server.xml`, Modify `README.md`

- [ ] **Step 1:** `main.go`: config laden, database openen, `/transcode` leegmaken, hardware detecteren, scanner (periodiek 15 min), TMDB-verrijking na elke scan, Connect-service, sessie-reaper, twee servers (https met CertMagic `TLSConfig` of http bij CustomURL; http :8096 admin), graceful shutdown (stop alle ffmpeg-processen), `log/slog` JSON zonder geheimen.
- [ ] **Step 2:** `Dockerfile`: build `golang:1.27-bookworm` → runtime `debian:bookworm-slim` met `ffmpeg`, `intel-media-va-driver-non-free` (non-free), `mesa-va-drivers`, `ca-certificates`; gebruiker `99:100` (Unraid nobody:users); volumes `/config /transcode`; `EXPOSE 8443 8096`.
- [ ] **Step 3:** Unraid Community Applications-template (`unraid/yomi-server.xml`) met poorten, paden (`/mnt/user/appdata/yomi-server` → `/config`, media → `/media` alleen-lezen, `/tmp/yomi` → `/transcode`), `/dev/dri` als extra parameter, variabele `YOMI_ADVERTISE_IP`.
- [ ] **Step 4: Verify** `go build ./...`; lokaal draaien met `YOMI_CUSTOM_URL=https://example.org` (geen ACME) en een map met de proef-testvideo's; `curl` setup/login → bibliotheek toevoegen → scan → items zichtbaar.
- [ ] **Step 5:** README (Nederlands): installatie op Unraid, eerste start, koppelen, eigen adres, hardwareversnelling, poorten en paden, API-overzicht voor de tv-app.
- [ ] **Step 6:** Commit `yomi-server: programma, Docker en Unraid`.
