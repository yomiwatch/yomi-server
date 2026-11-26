# Quality matched to upload speed (part 5) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Viewers outside the home (friends in the web version and on their own TVs) get a stream that fits the owner's upload, shared fairly between several remote viewers and lowered further when their own connection is slower. Viewers inside the home get exactly what they get today.

**Architecture:** The admin may fill in the home upload speed (Mbit/s; empty = not set, no server budget, as today — owner decision 20). For a remote play request (`isRemote`, part 3) the server works out a limit in kbit/s: with an upload set, 80 % of the upload minus what other remote sessions already use; and never more than 80 % of the throughput the client measured, when the client sent one (this part works also without an upload set). No upload and no measurement → no limit, as today. `play.Decide` takes that limit. A source that fits is still copied (remux). Otherwise it is transcoded to the highest step of a fixed ladder (1080p 8 Mbit/s … 360p 0.9 Mbit/s) that fits. `BuildArgs` scales into that step's box and caps the bitrate. The shared player core measures segment download throughput, sends it with every play request (also after a stall restart, which is how a struggling stream steps down) and remembers it for 30 minutes. The decision reports `quality {height, kbps}`, and the TV's "Kwaliteit" row, the web track menu and the admin overview show it.

**Tech Stack:** Go (yomi-server: `internal/play`, `internal/httpapi`), SQLite settings table, ffmpeg; Solid + Vite + TypeScript + vitest (yomi-tv core and TV UI, `web/app`, `web/admin`); hls.js 1.7.4 events.

**Spec:** `/Users/jesse/dev/yomi/yomi-server/docs/superpowers/specs/2026-11-25-users-web-friends-design.md`. Binding parts: Goals (last line), Anti-goals (above all "A TV app that becomes slower"), Constraints, "Reachable over the internet (part 3)", "Quality matched to upload speed (part 5)", Parts item 5. The earlier plans' conventions and rulings apply: `docs/superpowers/plans/2026-11-26-{users-part1,web-part2,internet-part3,pairing-part4}{,-followups}.md`. These include the gen-codes flow, never committing the `dist/index.html` placeholders, the README sections, `isRemote`/`tvClientIP`, the TV port refusing public clients while internet access is off, and IPv4 only for the public address.

Work directly on `main` in `yomi-server` and `yomi-tv` (owner's instruction). `yomi-connect` is not touched. Commit after each task, in the repo the task names. Never commit a changed `internal/webapp/dist/index.html` or `internal/adminui/dist/index.html`. Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. The implementer deploys nothing: Task 10 lists the owner's steps.

## Already built (do not re-plan)

Checked on `main` (2026-11-26):
- `(*API).isRemote(r)` in `internal/httpapi/netclass.go` (part 3, "prepared for part 5"). It is `!localClient(a.tvClientIP(r))`: loopback, private, link-local and 100.64/10 count as local. `tvClientIP` honours `YOMI_TRUSTED_PROXIES` and the custom-URL proxy's last X-Forwarded-For. Tests live in `netclass_test.go`.
- In Connect mode with internet access off, the TV port refuses non-local clients (`internet_off`). Remote play requests therefore come only with internet access on, or through a custom URL.
- `a.cfg.Connect.Internet()` gives `PublicIP` (the address Connect saw), `Port` and `Active`.
- Playback: `POST /api/v1/play` (`tv_play.go:startPlay`) → `play.Decide(info, caps, req, failures)` → `Player.Start` → ffmpeg `BuildArgs` (fMP4 HLS, 4 s segments, `-readrate 2`). A video transcode uses `-b:v 8M` (20M when the source is wider than 1920) on vaapi/qsv/nvenc, or `libx264 -preset veryfast -crf 21` with `scale=1920:-2` above 1920 on the CPU. `playRecord` (in `a.plays`, under `a.mu`) ties a session to its device and profile. `Player.Alive(id)` does not touch a session. `MaxTranscodes` (default 2) bounds concurrent video transcodes server-wide (`play.ErrBusy` → `503 transcoder_busy`).
- **Not built, although the spec says "already":** the 2026-11-21 design says the decision takes a maximum bitrate into account, but `play.Request` has no such field. Task 1 adds it.
- `probe.Info.BitRate` (bit/s, from the container's `format.bit_rate`; 0 when unknown). There are no per-stream bitrates. `probe.Video` has `Width` and `Height`.
- Settings: `GET/PUT /admin/api/v1/settings` (`admin_manage.go`, `settingsJSON`, `putSettings`, `storeSettings(ctx, set, clearMax)`), shown in `web/admin/src/pages/Settings.tsx`. The "Video omzetten" card holds hardware mode and `maxTranscodes`, following the setting/env/default pattern.
- Admin status: `GET /status` → `watching: watchingJSON[]` (`deviceName`, `profileName`, `title`, `method`), shown on `Overview.tsx` (`watchingLine`).
- Shared player: `yomi-tv/src/core/player/session.ts` (`createPlayback`, `MediaEngine`, `open`/`restart`/stall restart via `recovery.ts`), `hlsAdapter.ts` (`createHlsEngine`, untested, needs MSE), and `KeyValueStore` in `core/storage.ts`. The TV (`src/screens/Player.tsx`) and the web app (`web/app/src/player/PlayerPage.tsx`) both use them.
- The TV player's settings panel `yomi-tv/src/player/ui/SettingsPanel.tsx` already has a read-only row **Kwaliteit · Origineel** (`player.quality`, `player.quality.original`), drawn on the v1 canvas artboard "Speler · instellingen" (`SpelerInstellingen.dc.html`: "Kwaliteit — Origineel · 4K HDR", "Verbinding [BITRATE]"). The web player has the audio/subtitle menu `TrackMenu.tsx` only.

**Designs:** part 5 has **no new design**. The only drawn screen that touches quality is the TV's "Speler · instellingen" (the Kwaliteit row). Everything else follows existing patterns: the admin "Video omzetten" card's number field (like "Tegelijk omzetten (max.)"), the overview's "Wie kijkt er nu" line, and the web track menu's head + rows.

## Calls made in this plan (the spec leaves them to the builder)

- **C1 Ladder** (`play.Ladder`), video bitrate in kbit/s inside a box: **1080p** 1920×1080 · 8000, **720p** 1280×720 · 4000, **480p** 854×480 · 1800, **360p** 640×360 · 900. The top step equals today's 1080p transcode bitrate. A remote viewer never gets a 4K *transcode* (Speed4K makes that too heavy). A 4K source that fits the limit is still copied unchanged.
- **C2 When a source "fits":** `info.BitRate > 0 && info.BitRate/1000 <= limit`. The container bitrate includes every audio track, so it overestimates, which errs on the safe side. When the bitrate is unknown (0) the source does not fit, so it is transcoded.
- **C3 Choosing a step:** a step applies when the source reaches its box in at least one dimension (`srcW >= W || srcH >= H`). 360p always applies. Take the first applicable step whose video kbit/s plus audio kbit/s (C4) is at most the limit. When none fits, take the last applicable one. This never upscales and never refuses. A 1920×800 film counts as 1080p, a 1280×720 file starts at 720p.
- **C4 Audio under a limit:** only when the video is transcoded because of the limit or for another reason. Copied audio is kept for `aac`, `ac3`, `eac3`, `opus` and `mp3`. Anything else (DTS, TrueHD, FLAC, PCM) is transcoded, with the existing rule: E-AC-3 5.1 when the device takes eac3 and the track has ≥ 6 channels, else AAC stereo. Budget estimates in kbit/s: copy `aac` 256, `ac3` 640, `eac3` 768, `opus` 256, `mp3` 320; transcoded `eac3` 640, `aac` 192; no audio 0.
- **C5 Encoder settings when limited:** on vaapi/qsv/nvenc `-b:v {k}k -maxrate {k}k -bufsize {2k}k`. On the CPU `-crf 23 -maxrate {k}k -bufsize {2k}k`, which replaces `-crf 21`. Scaling: `scale=w=W:h=H:force_original_aspect_ratio=decrease:force_divisible_by=2` in the software part of the chain, for every encoder kind (frames are in system memory before `hwupload`), and only when the source is larger than the box. It replaces the CPU's `scale=1920:-2`. HEVC output keeps the same bitrates. **Unlimited (LAN) decisions produce byte-identical arguments to today.**
- **C6 Upload setting (owner decision 20):** `upload_mbps` in the settings table, a whole number from 1 to 10000. `PUT /settings {"uploadMbps": n | 0 | null}` (0 or null clears it). `GET` returns `uploadMbps` (0 = not set). **There is no default:** while it is not set there is no server budget, as today; the viewer's own measured speed (C9) and the stall step-down still apply to remote viewers. The new error code is `invalid_upload_speed` (400). It lives in the admin settings section, so the TV's code list does not change. There is no automatic measurement: the admin runs a speed test and types the number.
- **C7 Remote budget (only when an upload is set):** budget = 80 % of the upload (`remoteShare = 0.8`). The rest is for the household's own internet use and protocol overhead. What a remote session uses (`play.EstimatedKbps`): the container bitrate for copied video, else the step's video kbit/s plus audio (C4). It is stored on `playRecord.kbps` with `remote = true` (also while no upload is set, so setting one later counts running sessions at once).
- **C8 Several remote viewers (owner decision 19):** a newcomer gets what is left: the budget minus the kbps of the other devices' *alive* remote sessions and pending reservations. Running streams keep their quality. With less than the lowest step left, the newcomer still gets 360p (900 + audio), so it is never refused for bandwidth. A paused session keeps its share until the server reaps it (60 s idle while running, 30 min once ffmpeg finished). A stopped or reaped session frees its share at once. Budget computation, `Decide` and the reservation run under one `a.remoteMu`, so two remote starts at the same moment cannot both take the same remainder. The device's own earlier session does not count, because it is replaced.
- **C9 The client's own connection:** `POST /play` gains optional `bandwidthKbps` (integer). A local request ignores it. For a remote one, `limit = min(budget left, 0.8 × bandwidthKbps)`, each term only when it exists (no upload set → only the hint; neither → limit 0 = unlimited, as today). The 360p floor applies only when there is a limit. Values ≤ 0 are ignored, values above 1 000 000 are clamped. A non-number is the existing `400 invalid_json`. This adds no new error code.
- **C10 Transcode slots (owner decision 21):** remote video transcodes together use at most `MaxTranscodes − 1` slots, so one stays free for the home. **Call for `MaxTranscodes = 1`:** remote viewers may use the single slot (`max(1, …)`): otherwise a friend could never watch anything that needs a transcode; the admin's max-transcodes hint says that 2 or more keeps one free for home. Applies with or without an upload set. A remote request that would transcode while those slots are taken gets `503 transcoder_busy` (same code as today). It never falls back to the unlimited original.
- **C11 NAT loopback with masquerade:** some routers hairpin with the server's own public IP as the source. `isRemote` treats a client address equal to `Connect.Internet().PublicIP` as local, so a home viewer at the public address keeps the original.
- **C12 Measuring throughput** (core, `throughput.ts`): one sample per loaded fragment, from hls.js `FRAG_LOADED` (`stats.loaded` bytes over `stats.loading.end − stats.loading.start` ms). The estimate is Σbits / Σms over the last 5 samples, in kbit/s, and is null until 3 samples. It is our own measurement rather than `hls.bandwidthEstimate`, which reports a made-up 500 kbit/s until hls.js has enough data. Every `restart` (seek outside the buffer, track change, **stall restart**) and `stop` stores the current estimate in the shared store under `bandwidth` = `{"kbps":n,"at":ms}`. A play request sends the engine's live estimate, or a stored one younger than 30 minutes (so the next episode starts at the right step), or nothing. The TV app sends it too. The server ignores it on the LAN.
- **C13 No automatic step up during playback.** A better step comes with the next session (seek, track change, next episode). There is no manual quality picker (owner decision 22): the player only shows which quality it is (C14).
- **C14 What viewers see:** `decision.quality` is `{height, kbps}` when the decision is limited (transcoded to a step), else `null`. A remote source that fits is copied and shows as "Origineel". TV: the existing Kwaliteit row shows "{height}p · aangepast aan de verbinding" (en "{height}p · matched to the connection"). Web: one read-only line at the bottom of the audio/subtitle menu with the same text under the head "KWALITEIT" ("QUALITY"), only when `quality` is set. The admin overview's watching line adds "buiten huis" ("away from home") and "{height}p" for remote sessions (`watchingJSON.remote`, `.quality`).
- **C15 TV bundle:** gzipped JS grows by at most **1 KB** over the measurement in Task 6 Step 1.

## Owner decisions (2026-11-26, answers to this plan's questions; recorded in the spec as decisions 19–22)

- **D1 (decision 19) Several friends at once:** a newcomer gets what is left; running streams keep their quality (C8).
- **D2 (decision 20) Upload speed not filled in:** no server budget, as today; no assumed default. The admin field stays empty with a hint that filling it in helps friends. The viewer's own measured speed and the stall step-down keep working for remote viewers (C6, C9).
- **D3 (decision 21) Transcode slots:** remote streams together use at most `MaxTranscodes − 1` slots, so one stays free for home (C10, with the call for a maximum of 1).
- **D4 (decision 22) No manual quality picker:** automatic only; the player shows which quality it is (C13, C14).

## Global Constraints

- Within the LAN nothing changes. A local request (`!isRemote`) gets the same `Decision` and the same ffmpeg arguments as before this part, whatever the upload setting and `bandwidthKbps` are.
- Anti-goal: "A TV app that becomes slower because of this work". The core stays inside its boundary (`src/core/boundary.test.ts`: only `solid-js` and `hls.js`), and the TV bundle grows by at most 1 KB gzip (C15). Nothing runs per frame. The throughput sampler runs once per fragment (every ~4 s).
- Other anti-goals stay intact: the admin API is LAN-only, and the play route keeps its device/profile/household checks.
- The ladder, the 80 % share, the 30-minute memory and the clamps are exactly as in C1–C12. No upload set means no server budget (D2), never an assumed value.
- API errors via `apierr`. The new code `invalid_upload_speed` gets its `// CodeX (400): …` comment, a README "### Error codes" row and en/nl texts in `web/admin/src/i18n`. After codes change, run `npm run gen-codes` in `yomi-tv` and commit a diff there if one appears (none is expected).
- UI text in English with a Dutch translation; Dutch copy exactly as in this plan. The word for accounts stays "Gebruikers" (not used in this part's new copy).
- Every changed route and field goes in the README: "### TV API" (`POST /api/v1/play` request and `decision.quality`), "### Admin API" (settings, status `watching`), plus a short "Kijkers buiten huis" paragraph under "## Reachable over the internet".

## Review Focus

1. **Two remote viewers start at the same moment** on different devices. Together they must not take more than the budget: the second sees the first's reservation. A stopped or reaped session gives its share back. Pinned: Task 4 `TestRemoteStartsShareTheUpload`, `TestStoppedRemoteSessionFreesBudget`.
2. **A home viewer at the public address through NAT loopback with masquerade** (source = the server's own public IP) gets the original. Pinned: Task 4 `TestOwnPublicIPCountsAsLocal`.
3. **LAN playback unchanged** even with an upload set and a `bandwidthKbps` sent: same decision and same arguments. Pinned: Task 1 `TestDecideWithoutLimitUnchanged`, Task 2 (existing `TestBuildArgs` cases untouched), Task 4 `TestLocalPlayIgnoresUploadAndBandwidth`.
4. **Awkward sources under a limit:** unknown bitrate, a source smaller than every box, a limit below the lowest step, image subtitles (burn-in), Dolby Vision without HDR10. Each is transcoded at the lowest suitable step, never upscaled, never refused. Pinned: Task 1 `TestDecideLimitEdges`.
5. **A slow viewer connection:** the player stalls → stall restart → the next play request carries the measured kbps → a lower step. The next episode starts at that step (remembered 30 min), and a stale memory is not used. Pinned: Task 6 `sends the measured bandwidth on a stall restart`, `uses a remembered bandwidth only when fresh`.

---

## File structure

| Repo | File | Responsibility |
|---|---|---|
| yomi-server | `internal/play/quality.go` (new), `decide.go` | ladder, limit in `Decide`, cost estimate |
| yomi-server | `internal/play/ffmpegargs.go` | scaling box and bitrate cap for limited decisions |
| yomi-server | `internal/httpapi/quality.go` (new), `tv_play.go`, `netclass.go` | upload setting read, remote budget and reservations, play wiring, hairpin rule |
| yomi-server | `internal/httpapi/admin_manage.go`, `internal/apierr/codes.go` | `uploadMbps` setting, `watching.remote/quality`, error code |
| yomi-server | `web/admin/src/pages/{Settings,Overview}.tsx`, `src/api/types.ts`, `src/i18n/*` | upload field, remote line |
| yomi-tv | `src/core/player/{throughput.ts (new),session.ts,hlsAdapter.ts}`, `src/core/api/types.ts` | measuring, sending and remembering throughput; `quality` type |
| yomi-tv | `src/player/ui/SettingsPanel.tsx`, `src/i18n/*` | Kwaliteit row |
| yomi-server | `web/app/src/player/{TrackMenu,PlayerPage}.tsx`, `src/i18n/*` | quality line in the menu |

---

### Task 1: `play`: ladder and limit in the decision

Repo: `yomi-server`.

**Files:**
- Create: `internal/play/quality.go`, `internal/play/quality_test.go`
- Modify: `internal/play/decide.go` (Request, Decision, Decide), `internal/play/decide_test.go`

**Interfaces:**
- Produces (`quality.go`):
  ```go
  // Rung is one step of the quality ladder for viewers outside the home.
  type Rung struct{ Width, Height, VideoKbps int }
  var Ladder = []Rung{{1920, 1080, 8000}, {1280, 720, 4000}, {854, 480, 1800}, {640, 360, 900}}
  // AudioKbps estimates a decision's audio bitrate (C4 table).
  func AudioKbps(d Decision) int
  // EstimatedKbps is what a session uses: the container bitrate for copied video
  // (info.BitRate/1000), else VideoKbps + AudioKbps (VideoKbps 0 = unlimited: 8000/20000 as BuildArgs).
  func EstimatedKbps(d Decision, info probe.Info) int
  // MinLimitedKbps is the lowest step plus transcoded AAC: 900 + 192.
  const MinLimitedKbps = 1092
  ```
- `Request` gains `MaxKbps int // 0 = no limit (home); else video + audio budget`.
- `Decision` gains `SourceHeight int`, `VideoKbps int` (0 = today's defaults), `BoxWidth, BoxHeight int` (0 = no box), `OutHeight int` (the height after scaling into the box; set only when `VideoKbps > 0`).

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestDecideWithoutLimitUnchanged(t *testing.T) // every existing TestDecide case with MaxKbps 0 has VideoKbps 0, BoxWidth 0, OutHeight 0, and fields equal to before (table reuse)
  func TestDecideRemuxWhenItFits(t *testing.T)       // h264 1080p BitRate 6_000_000, MaxKbps 7000 → Method "remux", VideoKbps 0
  func TestDecideStepsDown(t *testing.T)             // hevc 3840x2160 BitRate 40_000_000: MaxKbps 9000 → video, VideoKbps 8000, Box 1920x1080, OutHeight 1080; MaxKbps 5000 → 4000/720; MaxKbps 2500 → 1800/480 (audio aac 2ch 192 counted: 1800+192 ≤ 2500)
  func TestDecideLimitedAudio(t *testing.T)          // limited transcode with DTS 6ch, caps eac3 → AudioCodec "eac3" 6; same with caps without eac3 → "aac" 2; copied ac3 stays "copy"; video that fits with DTS stays remux (audio rule only when video is transcoded)
  func TestDecideLimitEdges(t *testing.T)            // BitRate 0 → transcoded; 1280x720 source, MaxKbps 20000 → 720p 4000 (no upscale, OutHeight 720); 1920x800 → 1080 step, OutHeight 800; MaxKbps 300 → 360p 900; burn-in subtitle under limit keeps burnIn and gets a step; "dv" without HDR10 under limit → transcoded with a step
  func TestEstimatedKbps(t *testing.T)               // remux BitRate 6_000_000 → 6000; limited 4000 + eac3 transcode → 4640; unlimited video h264 width 1920 + aac → 8192
  ```
- [ ] **Step 2:** `go test ./internal/play/ -run 'Decide|Estimated'` → FAIL (fields and functions missing).
- [ ] **Step 3:** Implement. `Decide` runs its current logic unchanged, then, only when `req.MaxKbps > 0`: (1) if `VideoCopy` and the source does not fit (C2), switch to the transcode codec choice already in `Decide`; (2) if the video is transcoded, apply C4; (3) pick the step (C3) and set `VideoKbps`, box and `OutHeight` (fit `SourceWidth×SourceHeight` into the box, keeping the aspect ratio, rounded down to even); (4) recompute `Method`. Set `SourceHeight` always.
- [ ] **Step 4:** `go test ./internal/play/` → PASS.
- [ ] **Step 5:** Commit `play: quality ladder and a bitrate limit in the playback decision`.

### Task 2: `play`: ffmpeg arguments for a limited decision

Repo: `yomi-server`.

**Files:**
- Modify: `internal/play/ffmpegargs.go` (`BuildArgs`, `videoFilter`), `internal/play/ffmpegargs_test.go`, `internal/play/session_test.go` (integration test)

**Interfaces:**
- Consumes: Task 1 `Decision.VideoKbps`, `BoxWidth`, `BoxHeight`, `SourceHeight`.
- Produces: no new exported names. `BuildArgs` behaviour per C5.

- [ ] **Step 1: Write the failing tests** (new cases in the `TestBuildArgs` table; existing cases are not edited)
  ```go
  {"limited cpu 4k → 720p", Decision{Method:"video", VideoCodec:"h264", VideoKbps:4000, BoxWidth:1280, BoxHeight:720, SourceWidth:3840, SourceHeight:2160, …aac},
     // "-vf", "scale=w=1280:h=720:force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p",
     // "-c:v","libx264","-preset","veryfast","-crf","23","-maxrate","4000k","-bufsize","8000k","-force_key_frames",…
  {"limited vaapi hevc 1080p", … VideoKbps:8000, Box 1920x1080, SourceWidth 3840 …}
     // "-vf","scale=w=1920:h=1080:…,format=nv12,hwupload" and "-c:v","hevc_vaapi","-b:v","8000k","-maxrate","8000k","-bufsize","16000k"
  {"limited nvenc hdr10 tone mapped and scaled", …}   // scale before the tonemap chain; "-b:v","4000k","-maxrate","4000k","-bufsize","8000k"
  {"limited source inside the box is not scaled", SourceWidth 1280, SourceHeight 720, Box 1280x720} // no scale= in -vf
  {"limited burn-in", …}                               // the scale is in the pre part, before the overlay
  ```
  plus `TestIntegrationLimitedTranscode` (skips without `ffmpeg`/`ffprobe` on PATH, like `TestIntegrationRemux`): source `-f lavfi testsrc2=size=1920x1080:rate=24 -t 6` → limited 720p 4000 on the CPU → ffprobe of `init.mp4`+`seg0.m4s` shows height 720.
- [ ] **Step 2:** `go test ./internal/play/ -run BuildArgs` → FAIL.
- [ ] **Step 3:** Implement C5. When `VideoKbps == 0`, every path stays as it is now.
- [ ] **Step 4:** `go test ./internal/play/` → PASS (the integration test runs where ffmpeg exists; say whether it ran).
- [ ] **Step 5:** Commit `play: scale into the quality step and cap the bitrate for limited sessions`.

### Task 3: Server: the upload speed setting

Repo: `yomi-server`.

**Files:**
- Modify: `internal/httpapi/admin_manage.go` (`settingsJSON`, `currentSettings`, `putSettings`, `storeSettings`), `internal/httpapi/transcode_settings_test.go`, `internal/apierr/codes.go` (admin settings section), `README.md` (settings fields, error code), `web/admin/src/i18n/{en,nl}.json` (`errors.invalid_upload_speed` only; the admin's i18n test requires it once the code exists)

**Interfaces:**
- Produces:
  ```go
  const settingUploadMbps = "upload_mbps"
  // uploadMbps: the setting (1–10000), 0 when not set (or unreadable).
  func (a *API) uploadMbps(ctx context.Context) int
  // storeSettings now clears a list of keys:
  func (a *API) storeSettings(ctx context.Context, set map[string]string, clear []string) error
  ```
- JSON: `settingsJSON.UploadMbps int \`json:"uploadMbps"\`` (0 = not set). PUT field `uploadMbps json.RawMessage` (absent: unchanged; null or 0: clear; else whole number 1–10000).
- `apierr.CodeInvalidUploadSpeed = "invalid_upload_speed"` — `// CodeInvalidUploadSpeed (400): uploadMbps must be a whole number from 1 to 10000 (or 0/null to clear).`
- Texts: en "Fill in a whole number of Mbit/s, from 1 to 10000." / nl "Vul een heel aantal Mbit/s in, van 1 tot 10000."

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestUploadSpeedNotSet(t *testing.T)    // fresh server: GET /settings → uploadMbps 0
  func TestUploadSpeedSetAndClear(t *testing.T) // PUT {"uploadMbps":25} → 25; PUT {"uploadMbps":null} → 0; set again, PUT {"uploadMbps":0} → 0; PUT {} leaves it
  func TestUploadSpeedInvalid(t *testing.T)   // -1, 10001, 2.5, "25" → 400 invalid_upload_speed; nothing stored (other fields in the same PUT not stored either)
  ```
  The existing `maxTranscodes` clear test keeps passing with the new `storeSettings` signature.
- [ ] **Step 2:** `go test ./internal/httpapi/ -run UploadSpeed` → FAIL.
- [ ] **Step 3:** Implement. Validate before anything is applied, as the other fields do.
- [ ] **Step 4:** `go test ./internal/httpapi/ ./internal/apierr/` and `cd web/admin && npm test` → PASS. `cd /Users/jesse/dev/yomi/yomi-tv && npm run gen-codes && git diff --exit-code` → no diff (admin section).
- [ ] **Step 5:** Commit `Settings: home upload speed for viewers outside the home`.

### Task 4: Server: remote budget in the play request

Repo: `yomi-server`.

**Files:**
- Create: `internal/httpapi/quality.go`, `internal/httpapi/quality_test.go`
- Modify: `internal/httpapi/tv_play.go` (`startPlay`, `playRecord`, `decisionJSON`), `internal/httpapi/netclass.go` (`isRemote`, C11), `internal/httpapi/netclass_test.go`, `internal/httpapi/api.go` (fields `remoteMu sync.Mutex`, `remoteReserved map[int64]int`), `internal/httpapi/admin_manage.go` (`watchingJSON.Remote`, `.Quality`), `README.md` (play request/response, status watching, the "Kijkers buiten huis" paragraph)

**Interfaces:**
- Consumes: Task 1 `play.Request.MaxKbps`, `play.EstimatedKbps`, `play.MinLimitedKbps`, `Decision.VideoKbps/OutHeight`; Task 3 `uploadMbps`.
- Produces:
  ```go
  const remoteShare = 0.8
  const maxBandwidthHint = 1_000_000 // kbit/s
  // remoteLimit: what a new remote session of deviceID may use, in kbit/s (C7–C9);
  // 0 = no limit (no upload set and no hint), else at least play.MinLimitedKbps.
  // a.remoteMu is held by the caller.
  func (a *API) remoteLimit(ctx context.Context, deviceID int64, clientKbps int) int
  // remoteVideoSlotsFull: the other devices' alive remote video transcodes ≥ max(1, MaxTranscodes−1) (C10, D3).
  func (a *API) remoteVideoSlotsFull(deviceID int64) bool
  // reserveRemote holds kbps for deviceID until release (after the record is stored, or on failure).
  func (a *API) reserveRemote(deviceID int64, kbps int) (release func())
  type qualityJSON struct{ Height int `json:"height"`; Kbps int `json:"kbps"` }
  ```
- `playRecord` gains `remote bool`, `kbps int`. `decisionJSON` gains `Quality *qualityJSON \`json:"quality"\`` (null unless `VideoKbps > 0`; `kbps` = video + audio). `watchingJSON` gains `Remote bool \`json:"remote"\``, `Quality *qualityJSON \`json:"quality"\``.
- Request body gains `BandwidthKbps *int \`json:"bandwidthKbps"\``.
- Flow in `startPlay` for a remote request: lock `a.remoteMu` → `limit := remoteLimit(...)` → `Decide` with `MaxKbps: limit` → if `Method == "video" && remoteVideoSlotsFull(dev.ID)` → unlock, `503 transcoder_busy` → `release := reserveRemote(dev.ID, play.EstimatedKbps(d, info))` → unlock → the existing start → store the record with `remote`/`kbps` → `release()` (deferred as well, for every error path). Local requests take none of these steps.

- [ ] **Step 1: Write the failing tests** (fake player, `withRemote("203.0.113.7:1")`, upload set via the settings PUT; sources with `BitRate` set in the fake catalog file)
  ```go
  func TestRemotePlayIsLimited(t *testing.T)            // upload 10 → budget 8000; 4K 40 Mbit/s source with AAC stereo → 1080p needs 8000+192 > 8000, so 720p: quality {height 720, kbps 4192} and the Start call's Decision.VideoKbps 4000
  func TestRemoteRemuxWhenItFits(t *testing.T)          // upload 50, 6 Mbit/s 1080p h264 → method "remux", quality null
  func TestRemoteStartsShareTheUpload(t *testing.T)     // upload 20 (budget 16000): device A (5 Mbit/s remux) then B 40 Mbit/s 4K → B's limit ≤ 11000 → 1080p 8000; then two concurrent starts C, D (goroutines, fake Start blocks until both are in) → sum of A..D kbps ≤ 16000 except the 360p floor
  func TestStoppedRemoteSessionFreesBudget(t *testing.T) // after DELETE /play/{A} (and after the fake reports A not Alive) B gets the full budget again
  func TestBandwidthHintLowersTheStep(t *testing.T)     // upload 100, bandwidthKbps 3000 → limit 2400 → 480p; bandwidthKbps 0 / -5 ignored; 5_000_000 clamped (no error)
  func TestNoUploadNoHintIsUnlimited(t *testing.T)     // upload not set, remote, no bandwidthKbps → Start's Decision equal to the unlimited one (4K remux stays remux), quality null; watching row still remote true
  func TestNoUploadHintStillLimits(t *testing.T)       // upload not set, remote, bandwidthKbps 3000 → limit 2400 → 480p (D2: the viewer's side stays protected)
  func TestLocalPlayIgnoresUploadAndBandwidth(t *testing.T) // 192.168.1.50 with upload 1 and bandwidthKbps 500 → Start's Decision equal to play.Decide(info, caps, req without MaxKbps, nil); quality null
  func TestRemoteKeepsATranscodeForHome(t *testing.T)   // MaxTranscodes 2: remote device A transcodes; remote device B needs a transcode → 503 transcoder_busy; a local device still starts its transcode; same without an upload set
  func TestRemoteMayUseTheOnlySlot(t *testing.T)       // MaxTranscodes 1: a remote device's transcode starts (call in C10)
  func TestWatchingShowsRemoteQuality(t *testing.T)     // GET /admin/api/v1/status → watching[i].remote true, quality.height 720 for the remote; local row remote false, quality null
  // netclass_test.go
  func TestOwnPublicIPCountsAsLocal(t *testing.T)       // fake Connect Internet().PublicIP "203.0.113.9": request from 203.0.113.9 → !isRemote; from 203.0.113.7 → isRemote
  ```
- [ ] **Step 2:** `go test ./internal/httpapi/ -run 'Remote|Bandwidth|LocalPlay|Watching|OwnPublicIP'` → FAIL.
- [ ] **Step 3:** Implement. A remote decision of the heavier-step retry (`d2`) is decided with the same `MaxKbps`. The record stores `d2`'s estimate.
- [ ] **Step 4:** `go test ./... && go vet ./...` → PASS.
- [ ] **Step 5:** Commit `TV API: viewers outside the home get a quality step that fits the shared upload`.

### Task 5: Admin screen: upload field and remote viewers

Repo: `yomi-server`.

**Files:**
- Modify: `web/admin/src/pages/Settings.tsx` (+ `Settings.test.tsx`), `web/admin/src/pages/Overview.tsx` (+ `Overview.test.tsx`), `web/admin/src/api/types.ts` (`Settings.uploadMbps`; `Watching.remote`, `quality`), `web/admin/src/settings.ts` if the form diff lives there, `web/admin/src/i18n/{en,nl}.json`

**Interfaces:**
- Consumes: Task 3 settings JSON, Task 4 `watching.remote/quality`.
- In the "Video omzetten" card, a number field after "Tegelijk omzetten (max.)" in the same `form-row`, saved with the Settings form (like `maxTranscodes`). The field shows 0 (not set) as empty, with no placeholder value. An empty field sends `uploadMbps: null`. It is sent only when changed. Server field errors map `invalid_upload_speed` → `uploadMbps`.
- Copy (key: en / nl):
  - `settings.uploadMbps`: "Upload speed at home (Mbit/s)" / "Uploadsnelheid thuis (Mbit/s)"
  - `settings.uploadMbpsHint`: "For viewers outside your home. Run a speed test at home and fill in the upload." / "Voor kijkers buiten je huis. Doe thuis een snelheidstest en vul de upload in."
  - `settings.uploadMbpsEmpty`: "Not filled in: friends outside your home get the original unless their own connection is slower. Filling it in helps them play smoothly." / "Niet ingevuld: vrienden buiten je huis krijgen het origineel, tenzij hun eigen verbinding trager is. Invullen helpt hen om zonder haperen te kijken." (the hint's second line while the saved value is 0 and the field is empty)
  - `settings.maxTranscodesRemote` (added to the max-transcodes hint): "Viewers outside your home use at most one fewer, so one stays free for home (with 1 they may use it)." / "Kijkers buiten huis gebruiken er hooguit één minder, zodat er één vrij blijft voor thuis (bij 1 mogen ze die gebruiken)."
  - `overview.remote`: "away from home" / "buiten huis"
  - `overview.quality`: "{height}p" / "{height}p"
- `watchingLine`: for a remote first row the parts are `[deviceName, title, method, t("overview.remote"), quality && t("overview.quality", {height})]`, without empty parts. With no upload set a remote row usually has no quality part ("buiten huis" only); the overview adds no warning about the empty setting (D2).

- [ ] **Step 1: Write the failing tests**
  ```ts
  it("shows an unset upload speed as empty")            // settings uploadMbps 0 → empty field, the 'Niet ingevuld' hint visible; uploadMbps 25 → field 25, no such hint
  it("saves the upload speed with the form")            // type 25, Opslaan → PUT body has uploadMbps 25 and no unchanged fields
  it("clears the upload speed")                         // saved 25, empty the field, Opslaan → uploadMbps null
  it("shows a server error on the field")               // PUT → 400 invalid_upload_speed → field error text
  it("marks a remote viewer with its quality")          // Overview: watching [{…remote:true, quality:{height:720,kbps:4192}}] → "buiten huis" and "720p" in the line (nl)
  ```
- [ ] **Step 2:** `cd web/admin && npm test -- src/pages/Settings src/pages/Overview` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` → PASS. Do not stage `internal/adminui/dist/index.html`.
- [ ] **Step 5:** Commit `Admin: upload speed in Video omzetten; overview marks viewers away from home`.

### Task 6: Core: measure, send and remember the viewer's throughput

Repo: `yomi-tv`.

**Files:**
- Create: `src/core/player/throughput.ts`, `src/core/player/throughput.test.ts`
- Modify: `src/core/player/session.ts` (+ `session.test.ts`: the fake engine gains `bandwidth`), `src/core/player/hlsAdapter.ts`, `src/core/api/types.ts`

**Interfaces:**
- Produces:
  ```ts
  // throughput.ts
  export interface Throughput { sample(bytes: number, ms: number): void; /** kbit/s, null until 3 samples */ kbps(): number | null; }
  export function createThroughput(window = 5, minSamples = 3): Throughput;
  export const BANDWIDTH_KEY = "bandwidth";
  export const BANDWIDTH_MAX_AGE_MS = 30 * 60_000;
  /** The stored estimate when younger than BANDWIDTH_MAX_AGE_MS, else null; a broken value → null. */
  export function rememberedBandwidth(store: KeyValueStore, now: number): number | null;
  export function rememberBandwidth(store: KeyValueStore, kbps: number, now: number): void;
  // session.ts — MediaEngine gains:
  /** Measured download throughput in kbit/s, null when not known yet. */
  bandwidth(): number | null;
  // types.ts
  PlayRequest.bandwidthKbps?: number;          // omitted when unknown
  Decision.quality?: { height: number; kbps: number } | null;
  ```
- `session.ts`: `open()` sends `bandwidthKbps: Math.round(engine.bandwidth() ?? rememberedBandwidth(store, now()) ?? NaN)`, leaving the field out when it is not finite. `restart()`, `mediaFailure()` and `stop()` call `rememberBandwidth` with `engine.bandwidth()` **before** the engine is paused, reloaded or destroyed, when it is not null. `store` is `deps.store ?? storage` (as tracks do).
- `hlsAdapter.ts`: on `Events.FRAG_LOADED` with `data.frag.type === "main"`, `throughput.sample(data.frag.stats.loaded, data.frag.stats.loading.end - data.frag.stats.loading.start)` (skip when ms ≤ 0). `bandwidth: () => throughput.kbps()`. A new throughput per `load()`, so a new stream starts unmeasured and the session falls back to the remembered value.

- [ ] **Step 1: Measure the TV bundle:** `npm run build && cat dist/assets/*.js | gzip -9 | wc -c`. Write the number down (used here and in Task 7).
- [ ] **Step 2: Write the failing tests**
  ```ts
  // throughput.test.ts
  it("is unknown until three fragments")        // 2 samples → null; 3rd → value
  it("averages bits over time of the last five") // samples (1_000_000 B, 1000 ms) ×5 then (1_000_000 B, 4000 ms) → window drops the oldest; kbps === Math.round(Σbytes*8/Σms)
  it("remembers for thirty minutes")            // rememberBandwidth(store, 3000, t); rememberedBandwidth(store, t + 29*60_000) === 3000; at t + 31*60_000 → null; store "x" → null
  // session.test.ts
  it("sends no bandwidth on a first start")      // fresh store, engine.bandwidth() null → play request has no bandwidthKbps
  it("sends the measured bandwidth on a stall restart") // engine.bandwidth() 2500, three stalls in 60 s → second play request bandwidthKbps 2500
  it("uses a remembered bandwidth only when fresh") // store {kbps:1800, at:now-10min} → first request 1800; at now-40min → none
  it("remembers the bandwidth when stopping")    // engine.bandwidth() 4100, stop() → store holds 4100 before engine.destroy is called (order asserted)
  ```
- [ ] **Step 3:** `npx vitest run src/core/player` → FAIL.
- [ ] **Step 4:** Implement.
- [ ] **Step 5:** `npm test && npm run typecheck && npm run build` → PASS (the boundary test included). Gzipped JS ≤ Step 1 + 1024 bytes.
- [ ] **Step 6:** Commit `Core: measure stream throughput and send it with play requests`.

### Task 7: TV: the Kwaliteit row shows a lowered quality

Repo: `yomi-tv`.

**Files:**
- Modify: `src/player/ui/SettingsPanel.tsx`, `src/screens/player.test.tsx`, `src/i18n/{en,nl}.json`

**Interfaces:**
- Consumes: Task 6 `Decision.quality`.
- Value of the row: `decision.quality ? t("player.quality.limited", { height }) : t("player.quality.original")`. Keys: `player.quality.limited` en "{height}p · matched to the connection" / nl "{height}p · aangepast aan de verbinding". The row stays read-only (no chevron), as the canvas "Speler · instellingen" draws it.

- [ ] **Step 1: Write the failing test** `it("shows a lowered quality in the settings")`: decision with `quality: {height: 720, kbps: 4192}` → the row reads "720p · aangepast aan de verbinding"; `quality: null` → "Origineel".
- [ ] **Step 2:** `npx vitest run src/screens/player.test.tsx` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` → PASS. Bundle still within Task 6's budget. `npm run gen-codes && git diff --exit-code` → no diff.
- [ ] **Step 5:** Commit `TV: the quality row says when the stream is matched to the connection`.

### Task 8: Web app: quality line in the player menu

Repo: `yomi-server`.

**Files:**
- Modify: `web/app/src/player/TrackMenu.tsx` (prop `quality`), `web/app/src/player/PlayerPage.tsx` (passes `playback.decision()?.quality ?? null`), `web/app/src/player/player.test.tsx`, `web/app/src/i18n/{en,nl}.json`, `web/app/src/player/player.css` (only when the line needs a style beyond `.pl-menu-head` and plain text)

**Interfaces:**
- Consumes: Task 6 `Decision.quality` (via `@core/api/types`).
- `TrackMenuProps.quality: { height: number; kbps: number } | null`. When it is set, a last block shows the head `player.quality` (en "QUALITY" / nl "KWALITEIT", same style as the audio/subtitle heads) and a non-button line `player.qualityLimited` (en "{height}p · matched to the connection" / nl "{height}p · aangepast aan de verbinding"). Nothing is shown when it is null.

- [ ] **Step 1: Write the failing tests**
  ```ts
  it("shows the lowered quality in the menu")   // decision.quality {height:480,…} → menu has "KWALITEIT" and "480p · aangepast aan de verbinding", not a button
  it("shows no quality line for the original")  // quality null → no "KWALITEIT"
  ```
- [ ] **Step 2:** `cd web/app && npm test -- src/player` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `npm test && npm run typecheck && npm run build` → PASS. Do not stage `internal/webapp/dist/index.html`.
- [ ] **Step 5:** Commit `web app: the player menu says when the stream is matched to the connection`.

### Task 9: Whole-part checks

**Files:** none new (fixes only, in the repo where a check fails).

- [ ] **Step 1:** `yomi-server`: `go test ./... && go vet ./...`; `cd web/app && npm test && npm run typecheck && npm run build`; `cd web/admin && npm test && npm run typecheck && npm run build`.
- [ ] **Step 2:** `yomi-tv`: `npm test && npm run typecheck && npm run build`; bundle ≤ Task 6 Step 1 + 1024 bytes gzip; `npm run gen-codes && git diff --exit-code`.
- [ ] **Step 3:** From `/Users/jesse/dev/yomi`: `docker build -f yomi-server/Dockerfile .` succeeds.
- [ ] **Step 4:** `git status` in yomi-server shows no `dist/index.html` change. If anything had to be fixed, commit it as `Part 5: whole-part check fixes`.

### Task 10: Owner steps and follow-ups

Not automated. The implementer writes these into `docs/superpowers/plans/2026-11-26-quality-part5-followups.md` (with the rulings and deferred review findings, as in part 4), commits it in yomi-server as `Part 5 follow-ups: deploy notes, checklist and deferred review findings`, and does none of the steps.

- [ ] **Deploy order:** the server image first, then the TV app. Old TVs send no `bandwidthKbps` and still get the upload-based limit. A new TV against an old server is harmless, because the extra field is ignored.
- [ ] **Before filling in the upload speed:** from outside, a big file still plays as the original (as before part 5); with a slow phone connection it steps down after stalls.
- [ ] **Fill in the upload speed** (optional, recommended): run a speed test on a computer at home (wired or near the router), then Instellingen › Video omzetten › Uploadsnelheid thuis.
- [ ] **From outside** (phone on mobile data, Wi-Fi off): play a big 4K or remux file in the web version → it starts within the usual time, and the player menu shows "KWALITEIT · 720p/1080p · aangepast aan de verbinding". The admin overview shows "buiten huis · 720p".
- [ ] **Two outside viewers at once** (two phones on mobile data): both play without stalling; the second may get a lower step.
- [ ] **A friend's TV** (paired at the friend's home): the Kwaliteit row in the player settings shows the lowered step.
- [ ] **At home:** a TV and a browser at the public address (NAT loopback) show "Origineel" / no quality line, exactly as before. The overview shows no "buiten huis".
- [ ] **Slow connection:** throttle a laptop outside the home (or use a weak mobile signal). After a few stalls the player restarts at a lower step, and the next episode starts at that step.
- [ ] **Transcode slots:** with two outside viewers transcoding, a home TV that needs a transcode still starts (C10).

---

## Self-review

- **Spec coverage:**
  - Admin setting for the home upload speed (Mbit/s): Task 3 (server), Task 5 (UI).
  - Per-session limit for viewers outside the LAN, from the upload and the number of remote streams: Task 4 (C7, C8, C10).
  - The client's measured bandwidth (an hls.js-based measurement) sent with the play request: Task 6 (C12), used in Task 4 (C9).
  - The server transcodes to a lower step when the source does not fit: Tasks 1–2 (C1–C5).
  - Within the LAN nothing changes: Global Constraints and Review Focus 3, tests in Tasks 1, 2 and 4. The hairpin case is C11 / Task 4.
  - "Exact ladder and division between streams are the builder's": C1, C3, C8 (owner decision 19).
  - Anti-goal "TV not slower": C15, budget in Tasks 6–7, boundary test.
- **Type consistency:** `MaxKbps`, `VideoKbps`, `BoxWidth/BoxHeight`, `OutHeight`, `SourceHeight`, `EstimatedKbps` and `MinLimitedKbps` (Task 1) are used in Tasks 2 and 4. `uploadMbps` (Task 3) is used in Task 4. JSON `quality {height, kbps}` (Task 4) matches `Decision.quality` (Task 6), which Tasks 7 and 8 use. `watching.remote/quality` (Task 4) is used in Task 5. `bandwidthKbps` is the same name in Task 4's body and Task 6's `PlayRequest`.
- **Review Focus:** each item has its named test (Tasks 4, 4, 1/2/4, 1, 6).
- **Proportion:** the plan holds signatures, values, copy and test assertions, and the only algorithm written out is the order of steps in `Decide` (Task 1 Step 3).
