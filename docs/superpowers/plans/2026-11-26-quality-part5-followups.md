# Part 5 follow-ups (quality matched to upload speed)

Collected when part 5 finished (2026-11-26). Deploy notes, the real-device checklist, owner decisions, rulings and deferred minor review findings. Plan: `2026-11-26-quality-part5.md` (Task 10 holds the owner steps; Calls C1–C15 hold the details); spec: `../specs/2026-11-25-users-web-friends-design.md` (decisions 19–22).

## Before deploying

- **Parts 3, 4 and 5 are deployed and tested together.** Deploy order: **Yomi Connect, then the server, then the TV app.** Part 4's notes (Caddyfile, `/k/` pages, website link) apply first; see `2026-11-26-pairing-part4-followups.md`.
- Old TVs send no `bandwidthKbps` and still get the upload-based limit. A new TV against an old server is harmless: the extra field is ignored.
- **Before filling in the upload speed:** from outside, a big file still plays as the original (as before part 5); with a slow phone connection it steps down after stalls.
- **Fill in the upload speed** (optional, recommended): run a speed test on a computer at home (wired or near the router), then enter it in Instellingen › Video omzetten › Uploadsnelheid thuis. Without it there is no server budget (D2); only the viewer's own measured speed and the stall step-down protect remote viewers.
- **Back-seeks download segments again.** Segments and init segments are sent with `Cache-Control: no-store` (final review I2), so the browser no longer serves them from its cache; seeking back re-downloads them. Expected; at home it costs nothing noticeable.
- **Max transcodes should be 2 or more.** Remote streams together use at most `MaxTranscodes − 1` slots, so one slot stays free for home (C10, D3). With a maximum of 1, remote viewers may use that single slot (the admin hint says so).

## Real-device checklist

Not automated; the owner does these.

- [ ] **Friend outside the home, web, no upload set:** a big 4K or remux file still plays as the original; a weak connection steps down after stalls.
- [ ] **Friend outside the home, web, upload set** (phone on mobile data, Wi-Fi off): a big 4K or remux file starts within the usual time; the player menu shows "KWALITEIT · 720p/1080p · aangepast aan de verbinding". The admin overview shows "buiten huis · 720p".
- [ ] **Friend's TV** (paired at the friend's home), with and without upload set: the Kwaliteit row in the player settings shows the lowered step.
- [ ] **Slow connection stepping down:** throttle a laptop outside the home (or use a weak mobile signal). After a few stalls the player restarts at a lower step, and the next episode starts at that step.
- [ ] **Much slower link than the source:** a friend on 4G with no upload set plays a big 4K remux; it steps down within about 20 s (one long stall counts as a failure, final review I1).
- [ ] **Two friends at once** (two phones on mobile data): both play without stalling; the second may get a lower step; running streams keep their quality.
- [ ] **Transcode slots:** with two outside viewers transcoding, a home TV that needs a transcode still starts (C10).
- [ ] **Home playback unchanged:** a TV and a browser at the public address (NAT loopback) show "Origineel" / no quality line, exactly as before. The overview shows no "buiten huis".
- [ ] **Burned-in subtitles** are visible and in proportion at 720p (limited + burn-in scales after the overlay).
- [ ] **Hardware encoders (vaapi, qsv, nvenc) and the HDR tone-mapping chains were NOT tested by agents**: only CPU/SDR with a real ffmpeg. Test a limited transcode on each encoder the owner uses, and one HDR source.

## Owner decisions and rulings

- **D1 (decision 19) Several friends at once:** a newcomer gets what is left; running streams keep their quality (C8).
- **D2 (decision 20) Upload speed not filled in:** no server budget, as today; no assumed default. The admin field stays empty with a hint that filling it in helps friends. The viewer's own measured speed and the stall step-down keep working for remote viewers (C6, C9).
- **D3 (decision 21) Transcode slots:** remote streams together use at most `MaxTranscodes − 1` slots, so one stays free for home (C10, with the call for a maximum of 1).
- **D4 (decision 22) No manual quality picker:** automatic only; the player shows which quality it is (C13, C14).

Every ruling line from the ledger, in order:

- Ruling: run Task 1 (server/play), Task 3 (server/settings) and Task 6 (tv core) in parallel — disjoint files; explicit-path staging — cost if wrong: a commit retry.
- Ruling: for limited+burn-in, scale after the overlay (overlay on full frame, then scale before hwupload/encoder); otherwise scale first — keeps subtitle proportions without deprecated scale2ref — cost if wrong: a little more CPU for the overlay at source size.
- Ruling: controller ran Task 9's checks itself (commands only, no code) — a subagent adds nothing for pure command runs — cost if wrong: none.
- Ruling: follow-ups doc drafted in parallel with the final review; final fix wave split per repo (server / tv) instead of one fixer — owner asked for speed, repos are disjoint — cost if wrong: two fix reports to re-review.
- Ruling: fix wave takes I1–I3 plus M4, M5, M6 and the Task 5 Docker/remote hint join — all small and they touch the core mechanism — cost if wrong: small extra diff.
- Ruling: I2 fixed on both sides (server Cache-Control: no-store on segments + client skips ms<20 and init segments) — belt and braces, no bundle cost server-side — cost if wrong: back-seeks re-download segments.

## Deferred minor findings

From the ledger (verbatim), grouped per task.

### Task 1

- Task 1: minor (deferred, plan-mandated, final wave should take it): DV-without-HDR10 under a limit on CPU → heavy 4K CPU tonemap, colours likely off, warning dropped — keep WarnDolbyVisionNoHDR10 for SourceHDR==dv transcoded on CPU — **fixed** in the final fix wave (I3: the warning is kept under a limit for every encoder).
- Task 1: minor (deferred): TestDecideWithoutLimitUnchanged not full-struct; AudioKbps 1536 fallback for copied DTS/FLAC/PCM/TrueHD (not in plan; record as call); 0x0 dims → 360p untested

### Task 2

- Task 2: minor (deferred): unknown source size → no scaling but OutHeight=box height; vaapi/qsv maxrate==b:v → strict CBR padding; hw-tonemap path scales 4K 10-bit on CPU (scale_vaapi/vpp_qsv later)

### Task 3

- Task 3: minor (deferred): storeSettings param 'clear' shadows builtin; UploadMbps if/else chain; 1.0/1e2 rejection untested

### Task 4

- Task 4: minor (deferred): heavier-step retry rereserve can overshoot budget slightly (comment); retry 503 message generic; remoteMu held across settings reads; failed settings read → unlimited remote

### Task 5

- Task 5: minor (deferred): Docker hint hides the C10 remote hint (join both); upload field lenient parsing (decimals → server 400; garbage → clear) — the hint join is **fixed** in the final fix wave (the remote hint follows the Docker hint); the lenient parsing stays open.

### Task 6

- Task 6: minor (deferred, final should triage #1): near-zero-ms cache hits can inflate estimate (skip ms<20 or Cache-Control no-store on segments); future 'at' counts as fresh; stop() refreshes timestamp; stallOut helper duplicated — #1 is **fixed** in the final fix wave (I2, both sides: the server sends `Cache-Control: no-store` on segments, the TV skips samples under 20 ms and init segments); the rest stays open.

### Task 7

- Task 7: minor (deferred): long expression SettingsPanel.tsx:40; literal nl string not pinned in test

### Task 8

- Task 8: minor (deferred): no restart-update test; nl string not asserted; aria-labelledby on <p>; no RED run

## Not done by agents

- Real devices: web in a browser outside the home, a friend's TV, two phones on mobile data, a throttled/weak connection, the home TV and browser through NAT loopback.
- Hardware encoders (vaapi, qsv, nvenc) and the HDR tone-mapping chains: agents only ran CPU/SDR with a real ffmpeg.
- The deploy (Connect, server image, TV app) and filling in the upload speed.
- Everything in the real-device checklist above.

## Final review

Verdict: **with fixes.** All findings below were taken by the final fix wave (two fixers in parallel, one per repo).

Important:

- **I1 — a single long stall never stepped down on a much slower link** (source bitrate more than ~7.5× the link): **fixed in yomi-tv** — one stall longer than 15 s counts as a stall failure, and `fail()` keeps the measured bandwidth (`keepBandwidth`) so the retry is decided with it.
- **I2 — cache hits inflate the client's throughput estimate:** **fixed on both sides.** yomi-server sends `Cache-Control: no-store` on `.m4s` and `init.mp4` (the playlist keeps `no-cache`); yomi-tv skips samples under 20 ms and init segments.
- **I3 — Dolby Vision without HDR10 lost its warning under a limit:** **fixed in yomi-server** — in the limited branch a `dv` source that is transcoded gets `dolby_vision_without_hdr10`, for every encoder. Unlimited decisions are unchanged.

Minor:

- **M4 — an unneeded 503 for a second remote viewer:** the remote slot count used `Alive`, while the player counts only sessions whose ffmpeg still runs. **Fixed in yomi-server:** a new non-touching `Manager.Running(id)` decides the slot; `Alive` still decides the share of the upload.
- **M5 — the 360p floor could exceed slow links with surround audio:** **fixed in yomi-server** — under a limit, when the budget minus the audio is below the lowest step (900 kbit/s), AC-3/E-AC-3 audio (copied or made) becomes AAC stereo (192 kbit/s).
- **M6 — an unestimated remote remux counted as 0 kbit/s:** **fixed in yomi-server** — copied video without a container bitrate counts as 8000 kbit/s (the ladder top), so a later upload setting counts it.
- Task 5 minor (Docker hint hid the remote hint): **fixed in yomi-server** — the admin hint shows the Docker hint, then the remote hint.

Local requests: no change. A request from inside the home gets the same Decision and the same ffmpeg arguments as before part 5 (every change above is under a limit, remote-only, or a response header).
