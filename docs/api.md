# yomi-server API

Everything is served on one port (8098 by default).

| API | Base path | Used by | Signed in with |
|-----|-----------|---------|----------------|
| [TV API](#tv-api) | `/api/v1` | TVs, the web version, the iOS app | device token, then a session token |
| [Web API](#web-api) | `/api/v1/web` | the web version, the iOS app | user cookie, or the iOS app's token |
| [Admin API](#admin-api) | `/admin/api/v1` | the admin screen | user cookie of a server administrator, home network only |

The reasons behind these choices are in [design.md](design.md). Error codes are listed under
[Error codes](#error-codes).

## Conventions

- JSON fields are camelCase, times are RFC 3339, ids are numbers.
- Errors look like `{"error": "<English message>", "code": "<snake_case>"}`. The apps translate the
  `code`, and codes are stable.
- **JSON required:** any request that is not `GET`/`HEAD` must send `Content-Type: application/json`,
  even without a body (otherwise `415 json_required`). This applies to every admin request and to
  TV/web requests that carry a cookie.
- **CORS:** the TV API allows any origin (`*`) but never credentials, and supports Private Network
  Access. Every `OPTIONS` request gets `204`.
- **Headers on every response:** `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`.
  Over TLS also `Strict-Transport-Security: max-age=31536000`. The web version's pages also send
  `X-Frame-Options: DENY`, `Cross-Origin-Opener-Policy: same-origin` and
  `Permissions-Policy: camera=(self), microphone=(), geolocation=()`.

### Request checks

| Check | Applies to | Refusal |
|-------|------------|---------|
| `Host` is known: an IP, a name without a dot, `.local`, the Connect name or its LAN name, the custom URL's host, `YOMI_ADMIN_HOSTS` | browser requests: `/web/` pages, the web API, the admin API, any request with a user cookie (bearer requests answer on any name) | `403 host_not_allowed` |
| Not on the Connect LAN name `lan.<id>.yomi.direct`, which is for TVs only | web pages, web API, admin API | `403 wrong_address` |
| https when coming from outside the home (the custom URL's host is exempt) | everything | `403 https_required` |
| Internet access is on, when coming from outside the home | everything | `403 internet_off` |
| From the home network, unless *Admin screen from outside* is on | admin API | `403 admin_lan_only` |
| `Origin` equals the request's own origin | changing requests to the admin API or web API, or with a user cookie | `403 origin_mismatch` |

- **Who counts as "at home":** loopback, private, link-local and 100.64.0.0/10 addresses (on a VPS,
  only loopback). Behind a proxy, `X-Forwarded-For` is only read from `YOMI_TRUSTED_PROXIES`.
  Requests on the custom URL's host always count as from outside.
- **The request's own origin** is `https://<Host>` over TLS, the custom URL's origin on its own
  host, and `http://<Host>` otherwise. `X-Forwarded-Proto` is never read. The comparison ignores
  case, and `:80`/`:443` count as no port. The iOS app sends `Origin` too.

## Authentication

| Credential | Looks like | Obtained from | Sent as | Ends |
|------------|------------|---------------|---------|------|
| Device token | `yd_…` | `POST /devices/exchange` | `Authorization: Bearer` | when the TV is unpaired, or after 180 days unused (then `401`: pair again) |
| Session token (one profile) | `ys_…` | `POST /profiles/{id}/select` | `Authorization: Bearer` | after 12 h unused, or when the user session behind it ends |
| User cookie | `__Host-yomi_user` (https) / `yomi_user` (http) | `POST /web/login`, accepting an invitation, a password link, `POST /setup` | cookie | 30 days with `staySignedIn`, otherwise a browser-session cookie that also expires after 12 h unused |
| App token (iOS) | `yu_…` | the same routes with `"client": "ios"` | `Authorization: Bearer` on the web API and the device routes | 90 days after its last use |

- **Cookie attributes:** `HttpOnly; SameSite=Strict; Path=/` with no `Domain`. On https, `Secure` and
  the `__Host-` prefix are added. A request only reads the cookie name that matches its scheme, and
  two cookies with that name mean signed out.
- **A browser or app sign-in creates a browser device** in the user's household. If the user has a
  profile, the device is locked to it. On "device" routes the cookie stands in for a device token,
  but a bearer token always wins. If the device no longer matches the user's household or profile,
  it is removed and the request gets `401`.
- **The `ys_…` token of a browser or app** keeps the user session alive while it is used. When the
  user session ends, the token gets `401`, the browser device is removed and its playback stops.
- **Temporary password** (after `yomi-server reset-password`): until it is changed, only
  `GET /web/me`, `PUT /web/me/password`, `POST /web/logout` and `GET /web/server` work. Everything
  else gets `403 password_change_required`.
- **Tokens only work through their own transport:** an app token never works as a cookie, and a
  cookie session never works as a bearer token. An app token never opens the admin API
  (`401 admin_unauthorized`).
- The iOS app's device is named after `deviceName` (`iPhone` when empty). An app sign-in ends any
  session that the request already had.
- HSTS on `<id>.yomi.direct` covers every port of that name, so for plain http at home use the IP
  address.

### Rate limits

All of these answer `429 rate_limited`, except PIN attempts (`429 too_many_pin_attempts`). An
IPv6 address counts per /64.

| What | Limit |
|------|-------|
| `POST /devices/request` | 5 per address per minute |
| `POST /devices/exchange` | 10 per address per minute; 60 failed exchanges per minute across all addresses |
| `GET /connect-proof` | 30 per address per minute |
| `POST /setup` (admin) | 5 per address per minute |
| Sign-in, accepting an invitation, using a password link | 5 per address per minute; a successful sign-in does not count |
| Failed sign-ins for one username | 10 within 15 min from one address locks that address out; 50 from all addresses together locks every address, even with the right password. Unknown usernames behave the same way |
| Opening an invitation or password link (`GET`) | 30 per address per minute |
| Wrong current password (`PUT /web/me/password`, `POST /web/me/confirm-password`) | 5 per user per minute. These also count toward the sign-in lockout: after 10 within 15 min the session is signed out |
| PIN (`POST /profiles/{id}/select`) | 5 per minute. Every 5 wrong PINs in a row lock the profile on that device for 1, 2, 4 … minutes, up to a day (this survives a restart). In a browser the limit is per user |
| `POST /web/devices/claim` | 5 per user per minute; 10 wrong codes per user per hour |
| `POST /internet/check` | 10 per hour (enforced by Yomi Connect) |

## TV API

Base path `/api/v1`. **Auth:** `–` none · `device` device token, user cookie or app token ·
`session` session token · `key` the key in the URL.

| Route | Auth | Returns |
|-------|------|---------|
| `POST /devices/request` `{deviceName, secretHash?}` | – | `{code, expiresAt}`: a local pairing code |
| `POST /devices/exchange` `{code, deviceName, secret}` | – | `{deviceToken}` for an approved code |
| `GET /connect-proof?nonce=` | – | `{signature}` that proves to Yomi Connect it is this server |
| `GET /server?client=tv/<version>` | device | server info and profiles ([below](#get-server)) |
| `POST /profiles/{id}/select` `{pin}` | device | `{sessionToken}` |
| `PUT /capabilities` | device | stores what the device can play |
| `GET /home` | session | `{continueWatching, newEpisodes, collections, favorites, discover, recentlyAdded}` ([Home](#home)) |
| `GET /items?kind=movie\|series&filter=all\|unwatched&sort=recent\|title&offset=&limit=` | session | `{total, items}` |
| `GET /items/{id}` | session | movie, series, season or episode ([below](#items)) |
| `GET /items/{id}/trailer` | session | where a movie's or series' trailer is: `{source: "local"}` for a trailer file (play it with `POST /play {itemId, trailer: true}`), or `{source: "youtube", playlistUrl}`: TMDB's YouTube trailer as an HLS stream the server relays under `/api/v1/trailers/relay/<id>/` (the unguessable id is the access; H.264 variants up to 1080p, no subtitles), so the app plays it in its own player and never YouTube's. The YouTube key is looked up at TMDB the first time. `404 trailer_unavailable` without a trailer file and without a YouTube trailer (none at TMDB, or YouTube does not give it), and always with `trailers` off; `404 item_not_found` for a title the profile may not see |
| `GET /items/{id}/related` | session | `{collection?: {id, name, items}, similar}`: the rows under a movie's detail page. `collection`: the other movies of its TMDB collection the profile may see, by year (unknown last) then title; left out when there are none. `similar` ("More like this"): up to 20 movies the profile may see that share at least one TMDB genre, without the movie and its collection; most shared genres first, then not watched before watched, then newest added. For any other kind `{similar: []}`. `404 item_not_found` as `GET /items/{id}` |
| `GET /search?q=` | session | `{items}`, matched by title |
| `GET /collections/{id}` | session | `{id, name, overview, images: {poster, backdrop}, items}`: a TMDB collection with the movies the profile may see, by year (unknown last) then title. `404 item_not_found` when it sees none |
| `GET /screensaver` | session | `{items}`: up to 20 movies and series with a backdrop for the screensaver, a new random mix per call (mostly titles the profile has not started, new ones more often, now and then a started one). Each item also has `genres`: the names of its TMDB genres in the metadata language, left out when it has none |
| `GET /favorites`, `PUT`/`DELETE /favorites/{id}` | session | favourites (movies and series only) |
| `PUT /items/{id}/track-choice` `{audioLanguage, subtitleLanguage}`, `DELETE /items/{id}/track-choice` | session | `204`: stores or removes the profile's track choice for the item's title ([Items](#items)) |
| `PUT /progress/{itemId}` `{positionS, durationS, sessionId?}` | session | saves progress; counts as watched from 90 %, or from the start of a certain credits segment of the played file ([Items](#items)). With `sessionId` it also works as a keepalive |
| `PUT /watched/{itemId}` `{watched: true|false}` | session | marks a movie, episode, season or series (every playable episode the profile may see, specials included) watched or not for this profile; answers 204. `true` keeps a known duration, puts the position at its end and sets watched, so the item leaves continue watching and next-episode skips it; `false` deletes the progress (not started). A hidden or unknown item is 404 `item_not_found`; a missing `watched` is 400 `invalid_json` |
| `POST /play` `{itemId, startSeconds, audioIndex?, subtitleIndex?, bandwidthKbps?, trailer?}` (`trailer: true`: the title's trailer file, with its default audio and no subtitles; `404 trailer_unavailable` without one or with `trailers` off; `/failed` on its session answers `409 no_heavier_step` and is not remembered) | session | `{sessionId, playlistUrl, startSeconds, actualStartSeconds, durationS, decision, subtitles}` ([Playback](#playback)) |
| `POST /play/{session}/failed` `{stage?: "video"\|"audio"}` | session | `204`, or `409 no_heavier_step` |
| `POST /play/{session}/keepalive` | session | `204`, or `404` once the session has stopped |
| `DELETE /play/{session}` | session | stops the session |
| `GET /stream/{key}/{session}/{file}` | key | the HLS playlist and fMP4 segments (4 s each) |
| `GET /stream/{key}/{session}/subtitles/{index}.vtt` | key | a text subtitle as WebVTT |
| `GET /images/{key}?w=` | – | poster, backdrop, logo or still ([Images](#images)) |

### Pairing

- `secretHash` is the base64url (no padding) SHA-256 of a secret that only the TV knows. It binds
  the code to that TV: an exchange with the wrong `secret` gets `invalid_pairing_code`, and the
  code stays usable for the real TV.
- `connect-proof` is an Ed25519 signature with the server's Connect key over
  `Yomi-Connect-Proof-v1\n<id>\n<nonce>`. The nonce must be 16–64 base64url characters
  (otherwise `400 invalid_query`). Before the server is registered with Yomi Connect it answers
  `404 not_found`.

### `GET /server`

| Field | Meaning |
|-------|---------|
| `name`, `version` | server name and version |
| `apiLevel` | the server's API level (1 for now). The apps keep supporting a level for at least 12 months |
| `notice` | `null`, or `{kind: "server_too_old_soon", date}` when the TV app will require a higher level from `date` |
| `profiles` | the profiles of the device's household, each `{id, name, color, hasPin, maxAge, hideSpoilers}`. `maxAge` is 0–18, or `null` for no limit. `hideSpoilers` (bool, default `true`): episodes this profile has not watched should show no image or description |
| `url` | the web address: the custom URL, or `https://<id>.yomi.direct` (with the external port while internet access is on). `""` if there is none |
| `lanUrl` | `https://lan.<id>.yomi.direct:<port>` with Yomi Connect, otherwise `""` |
| `lockedProfileId` | the profile the device is locked to (then the only one in `profiles`), or `null` |

`?client=` is optional; the server logs each distinct value once.

### Profiles

- A device locked to another profile gets `403 profile_locked`.
- After a lock, the right PIN or a newly set PIN resets the counter, and every lock writes a
  `pin_locked` event. For the limits, see [Rate limits](#rate-limits).

### Home

Every row is an array (empty when there is nothing to show; apps hide empty rows), at most 20
long. The apps show them in this order:

| Row | Holds |
|-----|-------|
| `continueWatching` | movies in progress, and per series the episode to go on with (the one in progress, else the next unwatched one), most recent activity first. A series in `newEpisodes` is left out |
| `newEpisodes` | episodes (like `continueWatching` entries): per series, the episode continue watching would offer next, when the profile has not started it and it was added after the profile's last activity in that series (the viewer was caught up); newest addition first. A series with an episode in progress, or whose viewer is behind, stays in `continueWatching` |
| `collections` | `{id, name, images: {poster, backdrop}, count}`: TMDB collections with at least two movies the profile may see (`count`), the one with the most recently added movie first. Image URLs as for items, `""` when none |
| `favorites` | favourite movies and series, newest favourite first |
| `discover` | movies and series the profile has not started, a random selection per profile that changes at midnight in the server's time zone |
| `recentlyAdded` | movies and series, newest first |

Collections come from TMDB (`belongs_to_collection` of a movie) when a movie is matched; movies
matched before this feature get theirs once, in the background after the upgrade.

### Items

- `kind` is `movie`, `series`, `season` or `episode`. Seasons and episodes the scanner could not
  name get `Season N` / `Episode N`, and episode files loose in the library folder go into the
  series `Unknown`, until TMDB matches them.
- An episode file joins the series of its folder below the library (whatever title TMDB gave that
  series). An unrecognised one there gets no episode number, in season N under a `Season N` folder,
  else season 0.
- `GET /items/{id}` also returns:
  - `segments` `[{kind, startS, endS, auto}]` for a movie or episode with a playable file (absent
    when there are none): `kind` is `intro`, `recap`, `credits` or `preview`; `endS` is `null` for
    the end of the file; `auto` is true for a recap or credits that is certain, which the client may
    skip without asking. They come from the enabled segment sources of the played file.
  - `video` `{width, height, hdr?}`, where `hdr` is `hdr10`, `hlg`, `dv` or `dv-hdr10`. For a series,
    this describes the file of the next episode.
  - `rating` (the effective age rating) and `ratingLabel` (that rating's label in the server's
    rating country).
  - `tracks` `{audioIndex, subtitleIndex, source}` for a movie or episode with a playable file
    (absent for a series or season): the audio and subtitle track (`index` of `audio` and
    `subtitles`) the server plays when the client leaves the choice to it. `subtitleIndex` is
    `null` for no subtitles. `source` is `title` (the profile's track choice for this title) or
    `profile` (the profile's `audioLanguage` and subtitle setting). `audioIndex` is `-1` only for
    a file without audio; a language the file lacks falls back to its default audio track.
  - `trailer` `{source, autoplay}` for a movie or series with a trailer (`autoplay`: the page may
    start it by itself; false with the `trailers` setting `button`): `local` (a trailer file next to it
    or in a `trailers` folder) or `youtube` (TMDB's YouTube trailer;
    until it was looked up this is a promise, so `GET /items/{id}/trailer` can still answer
    `404 trailer_unavailable`). Absent otherwise.
- Opening a movie or episode whose played file TheIntroDB was not asked about yet queues it for
  the segment worker, ahead of the rest; the answer does not wait for it.
- **Track choice:** `PUT /items/{id}/track-choice` `{audioLanguage, subtitleLanguage}` stores the
  languages a profile picked for a title: the movie, or the series for a season or episode, so a
  choice on one episode applies to every episode, matched by language whatever the track
  numbering. Both fields are expected; a missing field counts as `""` (original audio; no subtitles). A
  language is `""` or a 2- or 3-letter code in any case (`nl`, `nld`, `dut`, `NLD`), as clients read
  them from tracks; it is stored as ISO 639-1 (otherwise `400 invalid_audio_language` /
  `invalid_subtitle_language`). `DELETE` removes it (idempotent),
  so the profile's defaults apply again. A hidden or unknown item is `404 item_not_found`. When
  movie versions merge, the choice moves to the surviving movie (the newer one when both have one).
- **Age limit:** for a profile with `maxAge`, titles without a rating or above the limit are left
  out of every list. `GET /items/{id}` then answers `404 item_not_found` and `POST /play` answers
  `403 age_restricted`.
- **Titles for children:** a profile that sees only titles for children (`kidsOnly`, set in the
  admin and on the web) gets the same treatment for every title that is not for children: one set
  as not for children by hand, or, when not set by hand, one without a TMDB genre for children
  (Animation, Family, Kids). A series counts as a whole, with its seasons and episodes.

### Playback

`decision` in the `POST /play` response:

| Field | Values |
|-------|--------|
| `method` | `remux` (copy video and audio), `audio` (transcode only the audio), `video` (transcode the video) |
| `videoCodec` | `copy`, `h264`, `hevc` |
| `audioCodec` | `copy`, `eac3`, `aac` |
| `subtitle` | `""`, `vtt` (separate WebVTT track), `burnIn` |
| `audioIndex`, `audioChannels`, `subtitleIndex` | the tracks that were chosen |
| `warnings` | `[{code, message}]`. Codes: `subtitle_track_missing` (playing without subtitles), `dolby_vision_without_hdr10` (colours may be off) |
| `quality` | `{height, kbps}` when the stream is fitted to the connection of a viewer outside the home, otherwise `null` |

**Choosing tracks.** `audioIndex` and `subtitleIndex` in the request are each handled on their own:
a field left out is resolved by the server (the profile's per-title choice, else its defaults: the
same tracks as `tracks` in the title detail); `null` is the file's default audio and no subtitles
(what SDK v0.1.0 sends); `-1` for `subtitleIndex` is no subtitles; an index plays that track.
Anything else is `400 invalid_track_index`.

**Sessions**

- A device has one playback session at a time: a new `POST /play` stops the previous one. Requests
  from one device are handled one after another.
- A session is stopped after 60 s without requests. Once ffmpeg has finished (the playlist ends
  with `#EXT-X-ENDLIST`), that becomes 30 min.
- **While paused, the app sends `POST /play/{session}/keepalive` every 30 s** (or `PUT /progress`
  with `sessionId`).
- To seek outside the part that has already been made, call `POST /play` again with the new
  `startSeconds`.
- Stream and subtitle URLs carry a random key for the session, not the session token, because HLS
  players send no headers. A wrong key gets `404 session_not_found`.
- `bandwidthKbps` is the viewer's measured speed, used only outside the home (see
  [Viewers outside the home](https://yomi.watch/docs/remote-access#viewers-outside-the-home)).

**Subtitle tracks**

- The `subtitles` of a movie or episode (`GET /items/{id}`: `{index, codec, language, title,
  image, default, forced}`) list the embedded tracks of the played file, with their stream index
  as `index`, followed by the subtitle files next to it or downloaded by the server (external
  tracks). An external track has `index` = 1000 + its subtitle id, so it never collides with a
  stream index; pass that `index` as `subtitleIndex` to `POST /play`. The `subtitles` of
  `POST /play` (`{index, language, title, url}`) are the text tracks, embedded and external, each
  with its `GET /stream/{key}/{session}/subtitles/{index}.vtt` URL (WebVTT).
- There is at most one external track per language (and forced-ness): the best one the server
  has (a synced or corrected file over one it has not checked). Its `language` is the code of an
  embedded track in that language when there is one, else the ISO 639-2 code (`nld`), so a
  language the app remembers matches both.
- A track the server has not checked against the video has the `title` "Not checked" ("Niet
  gecontroleerd" when the metadata language is Dutch); one it found out of sync and could not
  correct "Not in sync" ("Niet synchroon"). An out-of-sync one is only offered while nothing else
  exists in its language. The tracks chosen from a profile's default prefer a checked or embedded
  track in the language over these.

**Start position**

- `actualStartSeconds` is the title time at which stream time 0 really starts (never negative). The
  app uses it for the timeline, the progress it reports, subtitle offsets, and to decide whether a
  seek falls inside the part already made.
- When the video is transcoded, the stream starts exactly at `startSeconds`.
- When the video is copied, ffmpeg starts at a keyframe: in MKV/MP4 the one before `startSeconds`;
  in MPEG-TS around `startSeconds`. The server measures where that keyframe is. If measuring fails
  or takes longer than 3 s, `actualStartSeconds` is set to `startSeconds`.

**Errors from `POST /play`**

| Error | When |
|-------|------|
| `503 transcoder_busy` | too many video transcodes, or more than 8 sessions in total (outside the home also when remote transcodes take all slots but one) |
| `507 transcode_dir_full` | less than 2 GiB free in the transcode folder |
| `502 ffmpeg_failed` | ffmpeg exited with an error, also after the retry |
| `502 stream_not_ready` | ffmpeg delivered no playlist within 15 s; try again |
| `409 transcoding_off` | the file needs a video transcode and video transcoding is switched off |

**Falling back to a heavier step**

- **When ffmpeg exits with an error**, the server retries once right away with the next heavier
  step, in this order:
  1. the encoder: HEVC → H.264
  2. the audio: copy → E-AC-3 or stereo AAC; E-AC-3 → stereo AAC
  3. the video: copy → transcode (not when video transcoding is off)

  If the retry works, the step is remembered for that device. A timeout does not trigger a retry.
- **Reports to `/failed`** are counted per device and per signature (e.g. `hevc-main10-hdr10`,
  `audio-dts`). A report without `stage` counts against the audio when it was sent unchanged,
  otherwise against the video. A signature stops counting 30 days after its last report; a report
  after that counts from one again. From two reports in different sessions on, the server picks a heavier step. An
  administrator clears them with `DELETE /devices/{id}/failures`, also for a browser (listed with
  `GET /browser-devices`).

### Images

| Kind | WebP widths (`w`) | Downloaded from TMDB at |
|------|-------------------|-------------------------|
| backdrop | `1920`, `960` | `original` |
| poster | `500`, `248` | `w780` |
| logo | `640`, `300` | `original` |
| still | `960` | `original` |

- **An episode without a still on TMDB** (or not on TMDB at all) gets a frame from its video:
  the most representative keyframe of the 30 seconds from 20% in, HDR tone mapped, at most
  1920 wide. It is made in the background once matching is done with the episode; a TMDB still
  that appears later replaces it.
- **The WebP versions** are made once, in the background, at quality 80. Logos keep their
  transparency, and an image is never enlarged.
- **A `w` without an exact match** gets the nearest larger version. If there is none (yet), the
  server sends the original with `Cache-Control: max-age=300` instead of a day. The same goes for
  SVG logos and for a `w` above the largest width.
- **An invalid `w`** is ignored: the original is sent, cached for a day.
- **Fallbacks:**
  - Without an ffmpeg that has `libwebp`, only originals are served.
  - If resizing fails, the original is served and resizing is tried again after a restart.
  - Images over 25 MiB are skipped when matching.

## Web API

Base path `/api/v1`. **Auth:**

- `cookie`: a signed-in user, by cookie or iOS app token.
- `manager`: the user may manage the household. For `GET /web/household`, a server administrator
  may too.
- `+pw`: needs the user's password, confirmed within the last 10 minutes through
  `POST /web/me/confirm-password`. Otherwise `403 password_confirmation_required`.

A user who may not manage gets `403 not_household_manager` on every `/web/household/...` route. An
id from another household gets a `404`.

| Route | Auth | Returns | Route-specific errors |
|-------|------|---------|-----------------------|
| `POST /web/login` `{username, password, staySignedIn, client?, deviceName?}` | – | `{user}` and the cookie. With `client: "ios"`: `{user, token}` and no cookie | `401 invalid_credentials`, `429 rate_limited` |
| `POST /web/logout` | cookie | `204`, also without a valid session | |
| `GET /web/me` | cookie | `{user, household: {id, name}, profile}` (`profile` is `null` for a whole-household user) | `401 user_unauthorized` |
| `GET /web/server` | – | `{name}`: the server's name; the apps also use it to tell a Yomi server apart | |
| `PUT /web/me/password` `{currentPassword, newPassword}` | cookie | `204`, and the user's other sessions end | `invalid_credentials`, `rate_limited`, `password_too_short`, `password_too_long`, `password_unchanged` |
| `POST /web/me/confirm-password` `{password}` | cookie | `204`: the password counts as confirmed for 10 min | `invalid_credentials`, `rate_limited` |
| `GET /web/invitations/{token}` | – | `{label, serverName, household, newHouseholdName, profile, invitedBy, expiresAt}` | `410 invitation_invalid`, `rate_limited` |
| `POST /web/invitations/{token}/accept` `{username, password, client?, deviceName?}` | – | `201`, like login: creates the account (and household) and signs in | `invitation_invalid`, `invalid_username`, `password_too_short`, `password_too_long`, `username_taken`, `rate_limited` |
| `GET /web/password-links/{token}` | – | `{username}` | `410 password_link_invalid`, `rate_limited` |
| `POST /web/password-links/{token}` `{password, client?, deviceName?}` | – | like login: sets the password, ends all of the user's sessions, signs in | `password_link_invalid`, `password_too_short`, `password_too_long`, `rate_limited` |
| `GET /web/devices` | cookie | `{devices: [{id, name, kind, lockedProfileId, lockedProfileName, lastSeen, current, username, canRemove, canLock}]}` | |
| `DELETE /web/devices/{id}` | cookie | `204`: removes the device or unpairs the TV ([below](#devices)) | `404 device_not_found`, `403 user_is_manager`, `403 user_is_admin`, `+pw` |
| `PUT /web/devices/{id}` `{lockedProfileId}` | manager +pw | `204`: locks the TV to a profile (`null` unlocks) | `device_not_found`, `profile_not_found` |
| `POST /web/devices/claim` `{code}` | cookie | `{source: "local"\|"connect"}`: pairs a TV into the user's household | `pairing_code_unknown`, `pairing_code_expired`, `pairing_code_used`, `tv_app_too_old`, `connect_not_registered`, `connect_no_address`, `connect_unreachable`, `rate_limited` |
| `GET /web/household` | manager | `{household, ages, ratingSystem, profiles, users, invitations}` | |
| `POST /web/household/profiles` `{name, color?, pin?, maxAge?, kidsOnly?, hideSpoilers?, audioLanguage?, subtitleMode?, subtitleLanguage?}` | manager +pw | `201` the profile | `profile_name_required`, `invalid_profile_name`, `invalid_color`, `invalid_max_age`, `invalid_audio_language`, `invalid_subtitle_mode`, `invalid_subtitle_language`, `invalid_pin` |
| `PUT /web/household/profiles/{id}` `{name?, color?, maxAge?, kidsOnly?, hideSpoilers?, audioLanguage?, subtitleMode?, subtitleLanguage?}` | manager +pw | `204` | `profile_not_found`, `invalid_profile_name`, `invalid_color`, `invalid_max_age`, `invalid_audio_language`, `invalid_subtitle_mode`, `invalid_subtitle_language` |
| `DELETE /web/household/profiles/{id}` | manager +pw | `204`; also removes the users tied to it and the TVs locked to it | `profile_not_found` |
| `GET /web/household/profiles/{id}/dependents` | manager | `{users, devices}` that a delete would remove too | `profile_not_found` |
| `PUT`/`DELETE /web/household/profiles/{id}/pin` `{pin}` | manager +pw | `204`: sets (4 digits) or clears the PIN | `profile_not_found`, `invalid_pin` |
| `PUT /web/household/users/{id}` `{profileId}` | manager +pw | the user, tied to a profile (`null` for the whole household); their sessions end | `not_found`, `user_is_manager`, `user_is_admin`, `profile_not_found` |
| `DELETE /web/household/users/{id}` | manager +pw | `204` | `not_found`, `user_is_manager`, `user_is_admin` |
| `POST /web/household/users/{id}/password-link` | manager +pw | `{url, expiresAt}`: single use, valid 7 days | `not_found`, `user_is_manager`, `user_is_admin`, `address_not_set` |
| `DELETE /web/household/users/{id}/sessions` | manager +pw | `204`: signs the user out everywhere | `not_found`, `user_is_manager`, `user_is_admin` |
| `POST /web/household/invitations` `{label, profileId}` | manager +pw | `201 {invitation, url}`, an invitation into this household | `profile_not_found`, `address_not_set` |
| `POST /web/household/invitations/{id}/reissue` | manager +pw | `{url}`; the old link stops working | `invitation_not_found`, `address_not_set` |
| `DELETE /web/household/invitations/{id}` | manager +pw | `204` | `invitation_not_found` |

**User object:**
`{id, username, householdId, profileId, canManage, createdAt, lastLoginAt, locked, isAdmin, mustChangePassword}`.
`locked` means sign-ins are blocked after wrong passwords. `mustChangePassword` means there is a
temporary password to replace.

### Devices

- **Who sees what in `GET /web/devices`:**
  - A manager sees every device of the household.
  - Everyone else sees their own browsers, plus the TVs they paired themselves. For a profile-only
    user, those TVs show only while they are locked to that profile.
- **Who can remove what:**
  - Without `+pw`: your own browser, or a TV you paired yourself.
  - A manager, with `+pw`: any TV, and the browsers of users who cannot manage.
- **Claiming a TV:**
  - The code may be in lower case, with spaces and one dash.
  - A TV paired by a profile-only user is locked to that profile.
  - A local code is approved directly. Any other code is claimed at Yomi Connect.
  - If the user is removed before the TV fetches its token, the code stops working.
- **Events:** pairing and unpairing write `device_paired` / `device_removed` events with `byUser`.

### Household rules

- A manager never hands out the manage right and never invites into another or a new household.
  The fields `canManage`, `householdId`, `newHouseholdName` and `libraryIds` are ignored.
- Other managers and server administrators can only be changed by the server administrator
  (`user_is_manager`, `user_is_admin`).
- `GET /web/household` returns:
  - `ages`: the age limits a profile can get in the server's rating country.
  - `ratingSystem`: that country's rating system.
  - `invitations`: the open invitations, whoever made them.

## Admin API

Base path `/admin/api/v1`.

- **Access:** only from the home network (unless *Admin screen from outside* is on), and only with
  the cookie of a server administrator. That cookie comes from `POST /setup` or `POST /api/v1/web/login`.
- **Open routes:** `GET /session`, `GET /setup`, `POST /setup` and `GET /rating-systems` work
  without signing in.
- **Password confirmation:** with the setting `adminConfirmPassword` on, every change to users,
  invitations, households, profiles, TVs, settings, subtitle providers and internet access answers
  `403 password_confirmation_required` unless the password was confirmed in the last 10 minutes
  (`POST /confirm-password`, or `POST /api/v1/web/me/confirm-password`: the same session).
- **Errors that any route can give, and that the tables leave out:**
  - from the [request checks](#request-checks)
  - `415 json_required`
  - `401 admin_unauthorized`, `403 admin_required` and `403 password_change_required`
  - `400 invalid_json`, `404 not_found` (unknown route or malformed id) and `500 internal_error`

### Setup and users

| Route | Body | Returns | Errors |
|-------|------|---------|--------|
| `GET /session` | | `{setUp, onboardingDone, user}`. `user` is `{id, username, isAdmin, mustChangePassword}`, or `null` when not signed in (never `401`) | |
| `GET /setup` | | `{setUp, onboardingDone, apiLevel}` | |
| `POST /confirm-password` | `{password}` | `204`: the password counts as confirmed for 10 min | `invalid_credentials`, `rate_limited` |
| `POST /setup` | `{serverName?, username, password, language?, metadataLanguage?, ratingCountry?}` | `201 {user}` and the cookie | `409 already_set_up`, `username_taken`, `invalid_server_name`, `invalid_metadata_language`, `invalid_rating_country`, `invalid_username`, `password_too_short`, `password_too_long`, `rate_limited` |
| `GET /users` | | `{users: [user]}`, sorted by household and name | |
| `PUT /users/{id}` | `{householdId, profileId, canManage}` | the user; their sessions end | `not_found`, `household_not_found`, `profile_not_found`, `invalid_binding` |
| `PUT /users/{id}/admin` | `{isAdmin}` | the user | `not_found`, `invalid_binding`, `cannot_change_own_admin`, `last_admin` |
| `DELETE /users/{id}` | | `204` | `not_found`, `cannot_delete_self`, `last_admin` |
| `POST /users/{id}/password-link` | | `{url, expiresAt}`: single use, valid 7 days | `not_found`, `address_not_set` |
| `DELETE /users/{id}/sessions` | | `204`: signs the user out everywhere | `not_found` |
| `GET /invitations` | | `{invitations: [{id, label, householdId, newHouseholdName, libraryIds, profileId, canManage, createdAt, expiresAt, createdBy}]}`, newest first | |
| `POST /invitations` | `{label, householdId, newHouseholdName, libraryIds, profileId, canManage}` | `201 {invitation, url}`; the link is valid 7 days | `household_not_found`, `profile_not_found`, `library_not_found`, `invalid_binding`, `invalid_household_name`, `address_not_set` |
| `POST /invitations/{id}/reissue` | | `{url}`; the old link stops working, the expiry date stays | `invitation_not_found`, `address_not_set` |
| `DELETE /invitations/{id}` | | `204` | `invitation_not_found` |

- **`POST /setup`** creates, once:
  - the first administrator, for the whole of household 1
  - a profile with the same name
  - the server name

  `language` (`nl`/`en`) names the first household ("Thuis"/"Home"). It also sets the default
  `metadataLanguage` (`nl-NL`/`en-US`) and `ratingCountry` (`NL`/`US`) when those are not given.
- **The administrator right** can only be given to a whole-household user. Nobody can change their
  own right, and the last administrator can neither lose it nor be deleted.
- **`householdId: null` on an invitation** creates a new household named `newHouseholdName`
  (1–40 characters), which sees `libraryIds`.
- Every change to a user ends that user's sessions and stops their playback.

### Households, profiles and TVs

| Route | Body | Returns | Errors |
|-------|------|---------|--------|
| `GET /households` | | `[{id, name, profileCount, deviceCount, libraryIds}]` | |
| `POST /households` | `{name, libraryIds?}` | `201`; without `libraryIds` it sees every library | `invalid_household_name`, `library_not_found` |
| `PUT /households/{id}` | `{name, libraryIds?}` | the household | `household_not_found`, `invalid_household_name`, `library_not_found` |
| `DELETE /households/{id}` | | `204`; only for a household without profiles or TVs. Its users and invitations go with it | `household_not_found`, `household_not_empty`, `last_household`, `last_admin` |
| `GET /profiles` | | `[{id, name, color, hasPin, householdId, maxAge, kidsOnly, hideSpoilers, audioLanguage, subtitleMode, subtitleLanguage}]` | |
| `POST /profiles` | `{name, color?, householdId?, maxAge?, kidsOnly?, hideSpoilers?, audioLanguage?, subtitleMode?, subtitleLanguage?, pin?}` | `201` the profile | `profile_name_required`, `invalid_profile_name`, `invalid_color`, `invalid_max_age`, `invalid_audio_language`, `invalid_subtitle_mode`, `invalid_subtitle_language`, `invalid_pin`, `household_required`, `household_not_found` |
| `PUT /profiles/{id}` | `{name?, color?, householdId?, maxAge?, kidsOnly?, hideSpoilers?, audioLanguage?, subtitleMode?, subtitleLanguage?}` | `204` | `profile_not_found`, `invalid_profile_name`, `invalid_color`, `invalid_max_age`, `invalid_audio_language`, `invalid_subtitle_mode`, `invalid_subtitle_language`, `household_not_found`, `profile_has_dependents` |
| `DELETE /profiles/{id}` | | `204`; the users tied to it and the TVs locked to it go with it | `profile_not_found` |
| `GET /profiles/{id}/dependents` | | `{users, devices}` that a delete would remove too | `profile_not_found` |
| `PUT`/`DELETE /profiles/{id}/pin` | `{pin}` | `204` | `profile_not_found`, `invalid_pin` |
| `GET /devices` | | `[{id, name, householdId, lockedProfileId, createdAt, lastSeen, capabilities, activeFailures, lastFailedAt, pairedBy}]`, TVs only | |
| `POST /devices/claim` | `{code, householdId?, lockedProfileId?}` | `{source: "local"\|"connect"}` | `household_required`, `household_not_found`, `profile_not_found`, `pairing_code_unknown`, `pairing_code_expired`, `pairing_code_used`, `tv_app_too_old`, `connect_not_registered`, `connect_no_address`, `connect_unreachable`, `rate_limited` |
| `PUT /devices/{id}` | `{name?, householdId?, lockedProfileId?}` | the device | `device_not_found`, `invalid_device_name`, `household_not_found`, `profile_not_found`, `device_locked_to_profile` |
| `DELETE /devices/{id}` | | `204` | |
| `GET /browser-devices` | | `[{id, name, username, lastSeen, activeFailures, lastFailedAt}]`, browsers with an active failure only, most recently seen first; `name` is the User-Agent | |
| `GET /devices/{id}/failures` | | `[{signature, count, lastFailedAt, active}]`; a TV or a browser | `device_not_found` |
| `DELETE /devices/{id}/failures` | | `204`; a TV or a browser | `device_not_found` |

- **`householdId`** is required as soon as there is more than one household
  (`400 household_required`).
- **Colours:** `amber` (the default), `green`, `blue`, `purple`, `pink`, `coral`, `lime`, `sand`.
- **Age limits:** `maxAge` is an age from [Age ratings](https://yomi.watch/docs/configuration#age-ratings)
  other than 0 and 18, or `null`. A PIN is 4 digits.
- **Titles for children:** `kidsOnly` (bool): the profile sees only titles for children (see
  [Items](#items)), within `maxAge`. When creating, it defaults to `true` with a `maxAge` of 9 or
  lower, else `false`; changing `maxAge` later leaves it as it is.
- **Effects on running sessions:** moving a TV or profile to another household, changing a lock, or
  changing which libraries a household sees ends the sessions and playback that are no longer
  allowed.
- **`pairedBy`** is `null` when an administrator paired the TV, otherwise `{userId, username}`.
- **`activeFailures`** counts the failures that are still active (reported often enough, the last
  time less than 30 days ago). `lastFailedAt` is the most
  recent failure of any kind.

### Libraries and items

| Route | Body | Returns | Errors |
|-------|------|---------|--------|
| `GET /libraries` | | `[{id, kind, path, itemCount, scanning, progress, lastScanAt, lastScanResult}]` | |
| `POST /libraries` | `{kind: "movies"\|"series", path, householdIds?}` | `201` the library | `invalid_library_kind`, `household_not_found`, `path_not_absolute`, `path_outside_media`, `path_not_folder`, `path_overlaps_library`, `library_exists` |
| `PUT /libraries/{id}` | `{kind?, path?}` | the library | `library_not_found`, `invalid_library_kind`, the path errors, `library_exists` |
| `DELETE /libraries/{id}` | | `204` | `library_not_found`, `library_scanning` |
| `POST /libraries/{id}/scan` | | `202 {status: "started"}`: scan, then TMDB matching | `library_not_found`, `library_scanning`, `scan_unavailable` |
| `POST /libraries/{id}/scan/stop` | | `204` | `library_not_found`, `scan_not_running` |
| `GET /folders?path=&q=` | | `{path, parent, folders: [{name, path, hasSubfolders, inUse}], videoFiles, subfolders, truncated}` | `path_outside_media`, `path_not_folder`, `folder_not_found`, `folder_not_readable` |
| `POST /items/{id}/scan` | | `{added, updated, removed, problems, gone}`: scans only this movie's or series' folders ([title scan](#title-scan)); `gone` = no files left, the title was removed | `item_not_found`, `library_scanning`, `scan_busy`, `scan_unavailable`, `title_scan_failed` |
| `PUT /episodes/{id}/number` | `{season, episode}` | `{seriesId, episodeId}`: sets the episode's number by hand ([episode numbers](#episode-numbers)); the series and episode that now hold its files | `invalid_episode_number`, `item_not_found`, `library_scanning`, `scan_busy`, `scan_unavailable` |
| `DELETE /episodes/{id}/number` | | `{seriesId, episodeId}`: clears it, the files are placed by their names again | `item_not_found`, `library_scanning`, `scan_busy`, `scan_unavailable` |
| `POST /items/{id}/assign` | `{tmdbId}` | `{itemId}`: matches the item by hand ([versions](#movie-versions)) | `invalid_tmdb_id`, `item_not_found`, `tmdb_id_not_found`, `tmdb_no_key`, `tmdb_unavailable`, `tmdb_failed` |
| `GET /tmdb/search?kind=movie\|series&q=&year=&item=` | | up to 20 `[{tmdbId, title, year, overview, posterUrl, inLibrary?}]` ([versions](#movie-versions)) | `invalid_query`, `tmdb_no_key`, `tmdb_failed` |
| `GET /tmdb/posters/{file}` | | the image: a search result's `posterUrl` points here, so the admin screen loads no image from TMDB itself | `image_not_found`, `tmdb_failed` |
| `GET /items?kind=movie\|series&q=&sort=recent\|title\|year&library=&filter=all\|unrecognized\|unrated\|nosubs&offset=&limit=` | | `{items, total, counts}`: the media browser list ([below](#media-browser)) | `invalid_query`, `invalid_paging` |
| `GET /items/{id}` | | one movie or series, with text, artwork and files or seasons ([below](#media-browser)) | `item_not_found` |
| `PUT /items/{id}/rating` | `{rating}` (`null` clears it) | the item | `item_not_found`, `not_rateable`, `invalid_rating` |
| `PUT /items/{id}/kids` | `{kidsOverride}`: `true` shows the movie or series to profiles that see only titles for children, `false` hides it from them, `null` lets its genres decide again | the item | `item_not_found`, `not_rateable`, `invalid_kids_override` |
| `POST /items/{id}/subtitles/search` | | `202`: queues the played files of a movie, episode, season or series for a subtitle search (the back-off does not apply; the limits do) | `item_not_found`, `subtitles_off` |
| `POST /items/{id}/subtitles/sync` | | `202`: queues a movie or episode for checking its subtitles again right away: every subtitle file next to the played file in a known language (any language, also one checked before; a corrected copy is replaced) and its downloads that are not checked yet; nothing is downloaded, so no provider needs to be active | `item_not_found`, `not_playable` (a series or season), `subtitles_off` (the server runs without the subtitle worker) |
| `GET /subtitles/providers` | | `[{id, name, enabled, available, configured, quota, remaining}]`: only the added providers (see `GET /providers`), in the order they are tried. `available`: the provider can work in this build; `configured`: every field that is not `optional` has a value; `quota`: the provider limits downloads per day; `remaining`: the last known quota, `null` while unknown (also once the provider's reset has passed) or without a quota. The fields are on `/providers` | |
| `PUT /subtitles/providers` | `{order?, enabled?}`: `order` is provider ids (the others follow in their order), `enabled` is `{id: bool}`. A `fields` key is ignored (use `PUT /providers/{id}`). All or nothing | like `GET` | `unknown_provider`, `provider_not_added` (an id that is not added), `provider_unavailable` (switching on a provider that is not available) |

**Providers** (every kind: metadata, subtitles, segments; the Providers page)

| Request | Body | Answer | Errors |
|---|---|---|---|
| `GET /providers` | | `[{id, kind, name, added, available, configured, removable, testable, quota, remaining, keySource?, fields: [{name, secret, optional, max, value?, set}]}]`, ordered by `kind` (`metadata`, `subtitles`, `segments`), then as registered. `added`: the provider is on the page (a provider that cannot be removed is always added); `testable`: `POST .../test` works; `keySource` only for `tmdb`: `own`, `connect`, `builtin` or `""`. `remaining` is the last known quota, `null` while unknown or without a quota; a field's `value` is only sent for a non-secret field, `set` says whether it has a value | |
| `POST /providers/{id}` | | the provider, now `added`; adding twice is fine. A subtitle provider that is available is also switched on (`enabled`, last in the order if new). | `unknown_provider` |
| `DELETE /providers/{id}` | | `204`: takes the provider off the page. A subtitle provider is also switched off and its fields are cleared | `unknown_provider`, `provider_not_removable` |
| `PUT /providers/{id}` | `{fields: {name: value}}`: `""` clears a field, a field left out stays; a value without spaces is trimmed; a TMDB key also lets stalled rating and metadata re-fetches go on | the provider | `unknown_provider`, `provider_not_added`, `invalid_provider_field` |
| `POST /providers/{id}/test` | `{fields?: {name: value}}`: the values typed in the dialog, used over the stored ones (checked like `PUT`); nothing is saved | `{remaining}`: a subtitle provider logs in and reads today's remaining downloads (`null` = unknown or no quota); `theintrodb` makes one known lookup with the key (or without one), `remaining` `null`, and a refused key or an unreachable TheIntroDB is `subtitles_failed` | `unknown_provider`, `provider_not_testable`, `invalid_provider_field`, `provider_unavailable`, `subtitles_off`, `subtitles_failed` |
| `GET /subtitles/status` | | `{enabled, downloadedToday, remaining, nextRun, running, queued, pictureTextChecked, pictureTextTotal}`: `enabled` is true when a provider is active; `downloadedToday` and `remaining` are summed over the active providers with a quota, `remaining` is `null` while any of them is unknown (also once its daily reset has passed), `nextRun` is Unix seconds (`0` = none planned), `queued` counts the movies and episodes waiting for a search or check asked for with `subtitles/search`, `subtitles/sync` or `reject`, or new ones a scan added. `pictureTextChecked` of `pictureTextTotal` played files with a subtitle in a wanted language have been checked for text in the picture (always set). Without an active provider `enabled` is false and only `running`, `queued` and the picture text counts are set | `subtitles_off` (the server runs without the subtitle worker) |
| `POST /subtitles/{id}/reject` | | `204`: rejects this subtitle (a downloaded or corrected file of the server is deleted, a sidecar is only marked rejected) and queues the next candidate. Works without an active provider too (then nothing is queued) | `subtitle_not_found` |

**Segments** (intro, recap, credits and preview of the played files; the Segments page)

| Request | Body | Answer | Errors |
|---|---|---|---|
| `GET /segments/sources` | | `[{id, name, enabled, available}]`: the sources in their order: `chapters` (the file's own chapters), the added segment providers (`theintrodb`) and `audio` (audio analysis, built in, on by default; existing installs keep their stored order, with `audio` after it). `available` is false only for `audio` when the server's ffmpeg has no Chromaprint: it is listed but cannot be switched on. Per kind of segment the first enabled source in order with a certain segment wins; only when none has a certain one, the first enabled source with an unsure segment wins | |
| `PUT /segments/sources` | `{order?, enabled?}`: `order` is source ids (the others follow in their order), `enabled` is `{id: bool}` | like `GET` | `unknown_provider` (not `chapters`, `audio` nor a segment provider), `provider_not_added`, `segment_source_unavailable` (switching on `audio` without Chromaprint) |
| `GET /segments/status` | | `{enabled, files, withSegments, queued, running, stoppedUntil, audioAvailable, audioChecked, audioTotal}`: `audioAvailable` is true when ffmpeg has Chromaprint; `audioChecked` of `audioTotal` is the number of episodes (season above 0, with a playable file) that audio analysis has looked at (both `0` with `segmentSeries` off); an episode alone in its season counts as looked at once it has its `not_found` lookup. Audio analysis runs per season: a season is analysed when one of its episode files has no audio lookup yet (or an `error` lookup older than 1 hour; when only such errors are due, only those files are fingerprinted again, and the season is analysed when one succeeds), it waits while someone watches (any playback progress in the last 60 seconds; a running fingerprint stops within about 10 seconds), gives way to items a TV opens, spends at most 5 minutes per wake (a season stopped half way is stored by a later wake) and runs one ffmpeg at a time at the lowest priority. `enabled` is true when a source is on and segments are found for movies or series (`segmentMovies`, `segmentSeries` of the settings); `files` counts the movies and episodes (only of a kind switched on) with a playable file, `withSegments` those whose file has a segment of an enabled source; `queued` counts the items a TV opened that wait for a lookup; `stoppedUntil` is when TheIntroDB's daily limit ends and its lookups go on (Unix seconds, `0` = not stopped). The worker looks files up every minute (up to 200 per source): items a TV opened first, then items added in the last 7 days, then episodes of series someone is watching, then newest added first. TheIntroDB lookups are repeated after 30 days when found, 7 days when not found, 30 days for an unknown title and 1 hour after an error | `segments_off` (the server runs without the segment worker) |

<a id="movie-versions"></a>

- **Movie versions:** movies of one library with the same TMDB match become one movie with several
  files (versions); the one with the lowest id is kept and takes over the files, watch progress,
  favorites, track choices and a manual age rating of the others.
  - After a scan (the scan loop and `POST /libraries/{id}/scan`) this happens only for movies whose
    file names all carry the same, known year, so a remake TMDB mixed up stays separate.
  - A manual match merges the item with the other movies of its library that have the same match,
    whatever the years. `POST /items/{id}/assign` answers `{itemId}`: the movie that now holds the
    item. That is `id` itself, unless the item was merged into another movie (its `id` is gone).
  - With `item` (the id of the movie being matched) a movie result that another movie of the item's
    library already has as its match carries `inLibrary: {itemId, title, year}`, so the admin UI can
    ask first. Without `item`, or for series, results have no `inLibrary`.
  - A movie is a problem (`status: "problem"`) only while none of its files plays; a broken version
    next to a good one does not keep it from being matched.

<a id="title-scan"></a>

- **Title scan** (`POST /items/{id}/scan`): the rules of a library scan, limited to one title's folders.

  | Title | Folders scanned | New files |
  |-------|-----------------|-----------|
  | Movie | the folder of each file, no subfolders | added, unless the folder is the library root |
  | Series | its folder below the library, with subfolders | added, unless the episodes sit in the library root |

  - Files of other titles are left alone. It answers when done; new titles are matched with TMDB
    afterwards, in the background.
  - A folder that is gone counts as empty, but only while the library root is readable and not
    empty; otherwise `title_scan_failed` and nothing is removed.
  - It does not wait for a library scan: `library_scanning` while its own library is being scanned,
    `scan_busy` while another one is.

<a id="episode-numbers"></a>

- **Episode numbers** (`PUT /episodes/{id}/number`): for a file whose name gives no number (a
  placeholder: `episode` is `null`) or the wrong one.
  - `season` 0–9999, `episode` 1–9999, both required; otherwise `invalid_episode_number`.
  - Stored per file path: it wins over the file name in every later scan, also when the file is
    removed and added again. `numberSet` in `GET /items/{id}` marks such episodes.
  - Applied at once: each file moves to that episode of the series of its folder below the library
    (an episode that already has a file gets another version); items left empty are removed, such
    as a duplicate series. The episode's id can change: use `episodeId` from the answer. Watch
    progress of the old episode item is lost.
  - `DELETE` places the files by their names again (a placeholder when the name gives no number);
    without a stored number it only does that.
  - New episodes are matched with TMDB afterwards, in the background. It does not wait for a scan:
    `library_scanning` while its library is being scanned, `scan_busy` while another one is.

<a id="media-browser"></a>

- **Media browser:**
  - `GET /items?kind=` lists one kind, `movie` or `series`. `q` matches part of the title (case
    insensitive), `library` limits the list to one library id. `sort` is `recent` (the default:
    newest added first), `title` (A–Z) or `year` (newest first, unknown years last).
  - `limit` defaults to 60 and is at most 200 (more is capped); `offset` defaults to 0. Anything
    that is not a non-negative number answers `400 invalid_paging`; a missing or unknown `kind`,
    an unknown `sort` or `filter`, or a `library` that is not a number answers `400 invalid_query`.
  - `filter` is `all` (the default), `unrecognized` (no TMDB match yet), `unrated` (no age
    rating) or `nosubs` (no good subtitle in the first wanted subtitle language: for a movie its
    played file, for a series any episode's; see below). Another value answers
    `400 invalid_query` ("filter must be all, unrecognized, unrated or nosubs"). `counts` is
    `{kindTotal, all, unrecognized, unrated, noSubs}`: `all`, `unrecognized`, `unrated` and `noSubs`
    are for the same `kind`, `q` and `library`, ignoring `filter`; `kindTotal` is every movie or
    series of the `kind`, ignoring `q`, `library` and `filter` (for the page header). Without an
    active subtitle provider, or without wanted languages, `noSubs` is `0` and `nosubs` matches nothing.
    A good subtitle is an embedded non-forced text track, or a subtitle file that is not forced,
    rejected or out of sync; a file whose tracks the server has not read yet (just after an
    upgrade) is not counted.
  - Each item has the fields of the other item routes (`id`, `kind`, `title`, `year`, `libraryId`,
    `path`, `tmdbId`, `rating`, `ratingSource`, `kidsOverride`, `kidsByGenre`, `status`; `kidsOverride` is whether the title is for children by hand, `null`: by its genres; `kidsByGenre` whether it has a TMDB genre for children: Animation, Family, Kids) plus `poster` (image URL, `""` for
    none), `addedAt` (for a series, when its newest episode was added), `episodeCount` (episodes
    of a series, specials (season 0) left out, `0` for a movie), `seasonCount` (seasons with
    episodes of a series, specials left out, `0` for a movie), `durationS` (runtime of the played file, `0` for a series or a movie without a usable
    file), `quality` (`{width, height, hdr?}` of the played file, `null` when there is none) and
    `subtitleLanguages` (the played file's subtitle languages in track order, deduplicated,
    unknown ones left out; `[]` for a series). `total` counts all matches of the chosen `filter`,
    not just the page.
  - With an active subtitle provider, each item also has `subtitleStatus`: per wanted subtitle language
    `ok` (an embedded text track or a synced file), `pending` (only files not checked yet),
    `none`, and for a series `partial` (some episodes have one). A series also has
    `subtitleCoverage`: per language `{ok, pending, total}`, counting its episodes with a played
    file. Without a key `subtitleStatus` is `{}`.
  - `GET /items/{id}` also returns `overview`, `poster`, `backdrop` (image URLs, `""` for none),
    `libraryName` (the folder name of the library), `addedAt` (unix seconds; for a series, its
    newest episode) and `durationS` (for a movie, the played file; `0` otherwise). For a movie,
    `files: [{id, path, size, playable, problem, durationS, videoCodec, container, video, audio,
    subtitles}]`; for a series, `seasons: [{id, season, episodes: [{id, episode, title, still,
    status, numberSet, durationS, addedAt, files}]}]` (`season` 0 holds specials; `episode` is `null` when
    unknown; `numberSet`: its number was set by hand). `playable` marks the file the server would play. `videoCodec` and `container` are
    `""` for a problem file.
  - Subtitles in `GET /items/{id}`: `subtitleLanguages` (the wanted languages; `[]` without an
    active subtitle provider), `subtitleStatus` per wanted language (a movie's played file; each episode
    has its own), and per file:
    - `subtitleFiles: [{id, language, forced, kind, status, correction, score, location, locationReason, checkNote}]`: `kind`
      is `sidecar` (found next to the video), `download` or `corrected` (a corrected copy of a
      sidecar); `status` is `unchecked`, `in_sync`, `corrected` (a sidecar replaced by its
      corrected copy), `rejected` or `out_of_sync`; `correction` is `{ratio, offsetMs, segments:
      [{fromMs, offsetMs}], dropped, score, worstWindow, method}` (`method` is `"audio"` when synced to the audio, absent when synced to an embedded subtitle) or `null`; `score` is the sync score
      (`null` when not checked); `location` is `media` (next to the video) or `data` (in the
      server's data folder); `locationReason` says why a download is in the data folder:
      `not_writable` (the media folder cannot be written) or `name_taken` (a file next to the
      video has the name), `""` otherwise; `checkNote` says why a check left it `unchecked`:
      `no_reference` (no embedded, non-forced text subtitle to compare with),
      `no_speech` (no embedded subtitle, and the audio has too little speech to compare with),
      `audio_inconclusive` (no embedded subtitle, and the audio gave no clear match),
      `reference_sparse` or `subtitle_sparse` (too few lines) or `error`; `""` when not checked
      yet or decided.
    - `subtitleJobs: [{language, lastResult, nextTry}]`: the last search per language.
      `lastResult` is `found`, `not_found` (no provider had anything), `no_match` (nothing that
      fits this video), `waiting_for_quota`, `waiting_for_login` (a provider refused the login or has none),
      `waiting_for_provider` (a provider could not be reached or its search failed), `audio_failed` (the audio could not be read; tried again in a day), `reference_failed` (the embedded track to check
      against could not be read; tried again in a day), `write_failed` (the file could not be
      saved; tried again in a day) or `rejected`. `nextTry` is Unix seconds, `0` = none planned.
  - **Subtitle limits:** a run downloads at most 3 candidates per file and language (so a title
    without a fitting subtitle cannot use up the daily quota); a file and language that got
    nothing usable is searched again after 7 days, one whose search failed after a day. A
    download the server cannot judge (too few lines, or the check failed) is kept as not checked
    unless a later candidate fits. A scheduled
    run stops after 2 hours and the next run goes on; a run time missed while the server was down
    is caught up once at start.

- **Scanning:**
  - The scan loop runs every 15 minutes, and one scan runs at a time.
  - `scanning` is true while a scan runs, including the TMDB matching after an admin scan.
  - `progress` (0–1) is set while files are being walked and probed.
- **`lastScanResult`:** `{added, updated, removed, problems}`, or `{error: "scan_stopped" | "scan_failed"}`.
  It stays `null` before the first scan, and a scan cut off by a shutdown is not recorded.
- **Library paths** must be inside the media folder (also after following symlinks). They may not
  sit inside or around another library.
- **`GET /folders`:**
  - Hidden folders are left out, and `q` filters by name.
  - `inUse` marks folders inside or around a library.
  - At most 1000 folders are returned (`truncated` when there are more).
- **A manual `rating`** overrides TMDB's. Seasons and episodes use the rating of their series.

### Settings and internet

| Route | Body | Returns | Errors |
|-------|------|---------|--------|
| `GET /settings` | | the settings ([below](#settings)) | |
| `PUT /settings` | any field you can set | like `GET` | `invalid_server_name`, `invalid_custom_url`, `invalid_address_mode`, `invalid_hardware_mode`, `invalid_max_transcodes`, `invalid_upload_speed`, `invalid_rating_country`, `invalid_metadata_language`, `invalid_subtitle_languages`, `invalid_subtitle_times` |
| `GET /internet` | | internet access ([below](#internet)) | |
| `PUT /internet` | `{enabled, port}` | like `GET` | `internet_unavailable`, `invalid_internet_port` |
| `PUT /internet/admin` | `{enabled}` | like `GET` | `internet_admin_unavailable` |
| `POST /internet/check` | `{port}` | `{publicIp, outside, loopback}` | `internet_unavailable`, `invalid_internet_port`, `rate_limited`, `connect_unreachable` |
| `GET /rating-systems` | | `[{country, name, levels: [{label, age}]}]` (open) | |
| `POST /hardware/test` | | the hardware result, within 2 min | `hardware_test_unavailable`, `hardware_test_timeout` |
| `GET /status` | | everything on the overview ([Status](#status)) | |
| `GET /events?limit=` | | `{now, events}` ([Events](#events)) | `invalid_paging` |

#### Settings

Fields marked **ro** can only be read; leave a field out of `PUT` to keep its value.

| Field | Values |
|-------|--------|
| `serverName` | 1–64 characters |
| `customUrl` | the stored own address |
| `customUrlEffective`, `customUrlSource`, `customUrlRejected` (ro) | the custom URL in use; where it comes from (`env` wins over `setting`); whether the stored one was rejected at startup |
| `addressMode` | `unset` (http only, no Connect), `connect`, `custom` (needs a valid `customUrl`). Takes effect at once, but with `YOMI_CUSTOM_URL` set it is only stored |
| `hardwareMode` | `auto`, `cpu` |
| `maxTranscodes` / `maxTranscodesSource` (ro) | 1–8 or `null`; the source is `setting`, `env` or `default` |
| `transcodeVideo` | `false` = never transcode video (default `true`) |
| `uploadMbps` | home upload speed, 1–10000. `0`/`null` clears it, and then there is no budget for viewers outside the home |
| `transcodeDir` (ro) | the transcode folder |
| `onboardingDone` | whether the first-run onboarding is finished |
| `ratingCountry` | a country from `GET /rating-systems` (default `US`). Changing it looks up all ratings again in the background |
| `metadataLanguage` | `xx-YY`, e.g. `nl-NL` (default `en-US`). Changing it fetches all titles again in the background |
| `updateCheck` | `false` = never contact the update server (default `true`) |
| `adminConfirmPassword` | `true` = changes in the admin screen need a confirmed password (see above; default `false`) |
| `trailers` | `auto` (default): the title page plays the trailer by itself and with the Trailer button; `button`: only with the Trailer button (`trailer.autoplay` false); `off`: no trailers at all, `GET /items/{id}` leaves `trailer` out. Anything else is `400 invalid_trailers` |
| `announceLan` | `false` = do not announce on the local network (Bonjour, for the iPhone app; default `true`) |
| `subtitleLanguages` | up to 6 ISO 639-1 codes like `["nl", "en"]`, lower-cased and without duplicates. Default: the language of `metadataLanguage` (`nl-NL` gives `nl`); `[]` = none |
| `subtitleAudioSync` | `false` = never check subtitles against the audio (default `true`); only videos without an embedded text subtitle are checked that way, which reads the audio once per video |
| `subtitlePictureText` | `false` = never move subtitles away from text at the bottom of the picture (default `true`); off, no video is analysed and subtitles are served as they are |
| `subtitleTimes` | 1–6 times of day `HH:MM` (24 hours, server local time) at which subtitles are searched, sorted; default `["03:00", "15:00"]`. New movies and episodes are also searched right after the scan that added them (after its TMDB enrichment), the newest 50; the rest of a bigger batch waits for these times |
| `segmentMovies`, `segmentSeries` | `false` = no segment lookups (chapters, TheIntroDB, audio) for movies or for episodes, queued ones included (default `true`); segments already found keep being served |

#### Internet

`GET /internet` returns:

| Field | Meaning |
|-------|---------|
| `available`, `reason` | whether internet access can be set up. If not, `reason` is `custom`, `unset`, `connect_unsupported` or `connect_not_ready` |
| `enabled`, `port` | on or off, and the external port (`0` = off) |
| `suggestedPort`, `internalPort`, `lanIp` | the server's port and the address the router forwards to |
| `publicIp`, `hostname`, `webUrl` | the public address, the Connect name, and the address that links start with |
| `active` | Yomi Connect points the name at `publicIp` |
| `lastError` | Connect's code for the last failed update (e.g. `no_public_ip`), `""` after a success |
| `publicCheck` | `ok`, or `refused`, `timeout`, `no_tls`, `wrong_certificate`, `no_proof`, `rate_limited` (the name then keeps pointing at the LAN address) |
| `openInvitations`, `openPasswordLinks` | links that are still valid; they must be shared again when `webUrl` changes |
| `adminAvailable`, `adminEnabled` | whether *Admin screen from outside* can be turned on, and whether it is on |

- **Switching the admin screen from outside off:** turning internet access off, or changing the
  address mode, also switches it off.
- **`POST /internet/check` results:**
  - `outside`: `ok`, `port_closed`, `timeout`, `other_device`, `no_public_ip`,
    `connect_unsupported` or `certificate_pending`.
  - `loopback` (whether the server reaches itself through its public address, which a TV at home
    needs): `ok`, `failed`, `other_device` or `skipped`.

### Status

`GET /status`:

```
{ok, problems: [code], version, install, update, compatNotice, deprecatedEnv, now,
 counts: {movies, series, episodes},
 watching: [{deviceId, deviceName, profileName, itemId, title, method, remote, quality}],
 hardware: {kind, h264, hevc, speed4K, mode} | null, hardwareTesting,
 connect: {state, registered, address, hostname, certificateExpiresAt, lastError, lastErrorDetail} | null,
 scans: [{libraryId, phase, done, total}],
 enrichment: {running, done, total},
 ratingRefetch: {running, done, total},
 metadataRefetch: {running, done, total}}
```

| Field | Meaning |
|-------|---------|
| `ok` | `true` when `problems` is empty |
| `install` | `unraid`, `docker`, `synology` or `linux` (`YOMI_INSTALL`) |
| `update` | `{version, date, notes, highlights}` of a newer release on the server's channel, or `null`. Checked daily; nothing while `updateCheck` is off |
| `compatNotice` | `{component: "tv"\|"connect", date}` when that component will require a higher API level from `date` |
| `deprecatedEnv` | `[{old, new}]` environment variables that still use an old name |
| `now` | server time, so the UI can show relative times |
| `counts` | playable titles (no age limits). Refreshed in the background once older than 5 s |
| `watching` | running sessions. `method` as in `decision`; `remote` for viewers outside the home |
| `hardware` | the last hardware test: `kind` (`vaapi`, `qsv`, `nvenc`, `cpu`) and `speed4K` × realtime (`0` = unknown). `null` while the startup test runs (`hardwareTesting`) |
| `connect` | `null` without Yomi Connect. `state` is `not_set_up`, `starting`, `registered` or `error` |
| `scans` | one entry per started scan ([phases below](#scan-phases)) |
| `enrichment`, `ratingRefetch`, `metadataRefetch` | progress of TMDB matching, of looking up ratings again, and of fetching titles again |

`connect.lastError` is cleared by the next successful call. `lastErrorDetail` is Connect's own
code for the failure, if it sent one.

| `lastError` | Meaning |
|-------------|---------|
| `register_failed` | registering with Yomi Connect failed |
| `lan_address_failed` | no LAN address found (set `YOMI_ADVERTISE_IP`) |
| `address_failed` | setting the address at Yomi Connect failed |
| `config_failed` | fetching the TMDB key from Yomi Connect failed |
| `server_too_old` | Yomi Connect refuses this server's API level; update Yomi |

#### Scan phases

| `phase` | Meaning | `done` / `total` |
|---------|---------|------------------|
| `queued` | waiting for another library's scan | `0` / `null` |
| `walking` | looking for video files | files found / `null` |
| `probing` | probing new and changed files | files handled / files found |
| `matching` | TMDB matching after an admin scan | like `enrichment` |

`total: null` means the end is not known yet, so show an indeterminate progress bar.

#### Problem codes

They are listed in this order:

| Code | Meaning |
|------|---------|
| `no_libraries` | no library has been added yet |
| `no_tmdb_key` | no TMDB key, so titles are not recognised |
| `connect_not_registered` | not registered with Yomi Connect (yet) |
| `connect_server_too_old` | Yomi Connect refuses this server's API level; update Yomi |
| `certificate_missing` | registered, but there is no certificate yet |
| `certificate_expiring` | the certificate expires within 14 days, or has expired |
| `transcode_dir_full` | not enough free space in the transcode folder (checked every 30 s at most) |

### Events

Each event is `{id, at, kind, itemId, libraryId, deviceId, data}`, newest first. The server keeps
the last 500, and the admin UI turns `kind` and `data` into text. An id is `null` when it does not
apply or the thing it points to is gone. `limit` defaults to 50, with a maximum of 200.

| `kind` | `data` | Ids |
|--------|--------|-----|
| `items_added` | `{count, title?}`; `title` only when all the files belong to one movie or one series | `libraryId` |
| `unrecognized` | `{path, reason}`: `reason` is `name` (the file name could not be understood) or `no_match` (TMDB found nothing). At most 5 per scan | `itemId`, `libraryId` |
| `unrecognized` | `{count}`: the summary when a scan found more than 5 | `libraryId` |
| `scan_failed` | `{code}` | `libraryId` |
| `device_paired` / `device_removed` | `{name, byUser?}` | `deviceId` (paired only) |
| `hardware_tested` | `{kind}` | |
| `certificate_renewed` | `{expiresAt?}` | |
| `certificate_failed` | `{code}` | |
| `admin_granted` / `admin_revoked` | `{username, byUser}` | |
| `pin_locked` | `{profile, device}` | `deviceId` |
| `versions_merged` | `{title, versions, merged}`: movies with the same TMDB match became one movie with that many versions; `merged` is `[{itemId, fileIds}]`, each merged-away movie's old id and the files that moved | `itemId`, `libraryId` |
| `subtitles_run` | `{found, notFound, checked, corrected, outOfSync, stopped?, skipped?}`: a subtitle run that did something: subtitles downloaded, file/language pairs without a usable one, sidecars (and downloads of a replaced video) checked, of which corrected or out of sync; `stopped` is `quota`, `unavailable`, `unauthorized`, `storage` or `time` (the run's time budget) when the run ended early; `skipped` is `[{provider, name, reason}]`, the providers left out for the rest of the run (`provider` the id, `name` its display name, `reason` `quota`, `unavailable` or `unauthorized`), also when the run went on | none |
| `segments_run` | `{found, notFound, stopped?}`: segment lookups (per file and source) since the last such event, written when the files due are done or TheIntroDB stopped, and only when something was found or it stopped; `notFound` includes titles TheIntroDB does not know; `stopped` is `daily_limit` (TheIntroDB's daily limit; lookups go on at `stoppedUntil` of `GET /segments/status`) or `unauthorized` (TheIntroDB refused the API key; tried again after a day or when the key changes) | none |
| `user_added` | `{username, household}` | |
| `user_removed` | `{username, byUser?}` | |
| `invitation_created` | `{label, household, byUser?}` | |

`byUser` is the user who did it in the web version. It is left out when an administrator did it.

## Error codes

These constants are in [`internal/apierr/codes.go`](../internal/apierr/codes.go). A test checks
that this table matches that file.

| Code | Status | Meaning |
|------|--------|---------|
| `address_not_set` | 409 | no address chosen yet, so there is no link to hand out |
| `admin_lan_only` | 403 | the admin API only answers from the home network ([request checks](#request-checks)) |
| `admin_required` | 403 | signed in, but not a server administrator |
| `admin_unauthorized` | 401 | admin API: not signed in |
| `age_restricted` | 403 | the title is above the profile's age limit, or has no rating |
| `already_set_up` | 409 | the first administrator already exists |
| `cannot_change_own_admin` | 409 | nobody can change their own administrator right |
| `cannot_delete_self` | 409 | you cannot delete your own account |
| `connect_no_address` | 503 | the server has no address at Yomi Connect yet |
| `connect_not_registered` | 503 | the server is not registered with Yomi Connect yet |
| `connect_unreachable` | 502 | Yomi Connect is unreachable or returned an unexpected error |
| `device_locked_to_profile` | 409 | a locked device cannot move to another household; unlock it first |
| `device_not_found` | 404 | the device does not exist, or is not yours to manage |
| `ffmpeg_failed` | 502 | ffmpeg exited with an error, also after the retry |
| `file_unreadable` | 409 | the file cannot be read (ffprobe failed, or there is no video stream) |
| `folder_not_found` | 404 | the folder to browse does not exist |
| `folder_not_readable` | 403 | the folder cannot be read (permissions or a symlink loop) |
| `hardware_test_timeout` | 504 | the hardware test took longer than 2 min; the previous result stays |
| `hardware_test_unavailable` | 503 | hardware testing is not available |
| `host_not_allowed` | 403 | unknown `Host` on a browser request; use the IP address or `YOMI_ADMIN_HOSTS` |
| `household_not_empty` | 409 | the household still has profiles or TVs |
| `household_not_found` | 404 | the household does not exist |
| `household_required` | 400 | `householdId` is required when there is more than one household |
| `https_required` | 403 | plain http from outside the home |
| `image_not_found` | 404 | unknown image key |
| `trailer_unavailable` | 404 | the movie or series has no trailer that can be played (no trailer file, and no YouTube trailer or YouTube does not give it) |
| `internal_error` | 500 | unexpected server error (details in the log) |
| `internet_admin_unavailable` | 409 | the admin screen cannot be opened to the internet: no address, or internet access is off |
| `internet_off` | 403 | a request from outside while internet access is off |
| `internet_unavailable` | 409 | internet access cannot be set up; see `reason` in the body |
| `invalid_address_mode` | 400 | `addressMode` must be `unset`, `connect` or `custom` |
| `invalid_audio_language` | 400 | `audioLanguage` must be a known 2-letter language code, or `""` for the original audio; track-choice also accepts a known 3-letter code (such as `nld`) and stores it as ISO 639-1 |
| `invalid_binding` | 400 | household, profile and `canManage` do not fit together |
| `invalid_color` | 400 | not one of the profile colours |
| `invalid_credentials` | 401 | wrong username or password |
| `invalid_custom_url` | 400 | the custom URL is not acceptable (the message says why) |
| `invalid_device_name` | 400 | a device name must have 1–60 characters |
| `invalid_episode_number` | 400 | `season` (0–9999) or `episode` (1–9999) is missing or out of range |
| `invalid_trailers` | 400 | `trailers` must be `auto`, `button` or `off` |
| `invalid_hardware_mode` | 400 | `hardwareMode` must be `auto` or `cpu` |
| `invalid_household_name` | 400 | a household name must have 1–40 characters |
| `invalid_internet_port` | 400 | the port must be 1–65535 |
| `invalid_json` | 400 | the body is not valid JSON |
| `invalid_library_kind` | 400 | `kind` must be `movies` or `series` |
| `invalid_max_age` | 400 | `maxAge` must be a rating age other than 0 and 18, or `null` |
| `invalid_max_transcodes` | 400 | `maxTranscodes` must be 1–8, or `null` |
| `invalid_metadata_language` | 400 | not a TMDB language such as `nl-NL` |
| `invalid_pairing_code` | 400 | the code is unknown, not approved yet, expired or used, or the secret is wrong |
| `invalid_paging` | 400 | `offset` or `limit` is not a non-negative number |
| `invalid_pin` | 400 | a PIN is exactly 4 digits |
| `invalid_profile_name` | 400 | a profile name must have 1–64 characters |
| `invalid_progress` | 400 | invalid position or duration |
| `invalid_provider_field` | 400 | a provider field is unknown, too long or has characters that are not allowed (or, when testing, a field of the provider is not set) |
| `invalid_query` | 400 | an invalid query parameter |
| `invalid_rating` | 400 | `rating` must be an age from `GET /rating-systems`, or `null` |
| `invalid_rating_country` | 400 | not a country from `GET /rating-systems` |
| `invalid_secret_hash` | 400 | `secretHash` is not base64url SHA-256 |
| `invalid_server_name` | 400 | a server name must have 1–64 characters |
| `invalid_stage` | 400 | `stage` must be `video` or `audio` |
| `invalid_start_position` | 400 | `startSeconds` is negative or not a number |
| `invalid_subtitle_language` | 400 | `subtitleLanguage` must be a known 2-letter language code, and is required when `subtitleMode` is not `off`; track-choice also accepts a known 3-letter code (such as `nld`) and stores it as ISO 639-1, and `""` means no subtitles there |
| `invalid_subtitle_languages` | 400 | `subtitleLanguages` must be at most 6 distinct ISO 639-1 codes like `nl` |
| `invalid_subtitle_mode` | 400 | `subtitleMode` must be `off`, `always` or `foreign` |
| `invalid_subtitle_times` | 400 | `subtitleTimes` must be 1–6 times like `03:00` |
| `invalid_tmdb_id` | 400 | `tmdbId` is not a positive number |
| `invalid_track_index` | 400 | `audioIndex` or `subtitleIndex` is not a whole number or null (`subtitleIndex` may also be -1) |
| `invalid_upload_speed` | 400 | `uploadMbps` must be 1–10000 (`0`/`null` clears it) |
| `invalid_username` | 400 | 2–32 characters: `a-z`, `0-9`, `.`, `_`, `-` |
| `invitation_invalid` | 410 | the invitation is unknown, used, withdrawn or expired |
| `invitation_not_found` | 404 | no open invitation with this id |
| `item_not_found` | 404 | the item does not exist (or has no playable file) |
| `json_required` | 415 | a changing request without `Content-Type: application/json` |
| `last_admin` | 409 | the last server administrator cannot be removed or lose the right |
| `last_household` | 409 | the last household cannot be deleted |
| `library_exists` | 409 | this folder is already a library |
| `library_not_found` | 404 | the library does not exist |
| `library_scanning` | 409 | the library is being scanned |
| `no_heavier_step` | 409 | `/failed`: there is no heavier step left |
| `not_favoritable` | 400 | only movies and series can be favourites |
| `not_found` | 404 | unknown route, or a malformed id in the path |
| `not_household_manager` | 403 | the user may not manage the household |
| `not_playable` | 400 | progress for, or syncing the subtitles of, something that is not a movie or episode |
| `not_rateable` | 400 | only movies and series have a rating, or are set as for children |
| `invalid_kids_override` | 400 | `kidsOverride` must be `true`, `false` or `null` |
| `origin_mismatch` | 403 | the `Origin` header is not the request's own origin ([request checks](#request-checks)) |
| `pairing_code_expired` | 404 | the code has expired at Yomi Connect |
| `pairing_code_unknown` | 404 | the code is not known here or at Yomi Connect |
| `pairing_code_used` | 409 | the code has already been used or approved |
| `password_change_required` | 403 | change the temporary password first (`PUT /web/me/password`) |
| `password_confirmation_required` | 403 | confirm your password first (`POST /web/me/confirm-password`; admin: `POST /confirm-password`) |
| `password_link_invalid` | 410 | the password link is unknown, used or expired |
| `password_too_long` | 400 | the password is longer than 1024 bytes |
| `password_too_short` | 400 | the password has fewer than 10 characters |
| `password_unchanged` | 400 | the new password is the same as the current one |
| `path_not_absolute` | 400 | the library path is empty or not absolute |
| `path_not_folder` | 400 | the path does not exist or is not a folder |
| `path_outside_media` | 400 | the path is not inside the media folder |
| `path_overlaps_library` | 400 | the path is inside or around another library |
| `profile_has_dependents` | 409 | a locked device or a tied user keeps the profile from moving household |
| `profile_locked` | 403 | the device is locked to another profile |
| `profile_name_required` | 400 | `name` is missing |
| `profile_not_found` | 404 | the profile does not exist |
| `provider_not_added` | 400 | the provider is not added yet; add it first |
| `provider_not_removable` | 409 | this provider is always there and cannot be removed |
| `provider_not_testable` | 400 | this provider has no test |
| `provider_unavailable` | 400 | this provider cannot be switched on or tested: it is not available in this build |
| `rate_limited` | 429 | too many attempts ([Rate limits](#rate-limits)) |
| `scan_busy` | 409 | a title scan or a hand-set episode number while a library is being scanned |
| `scan_not_running` | 409 | the library is not being scanned |
| `scan_unavailable` | 503 | scanning is not available |
| `segments_off` | 409 | the server runs without the segment worker (`GET /segments/status`) |
| `segment_source_unavailable` | 400 | this segment source cannot be switched on here: audio analysis needs an ffmpeg with Chromaprint |
| `session_not_found` | 404 | unknown playback session, or a wrong key in the URL |
| `session_stopped` | 404 | the playback session has stopped |
| `stream_file_not_found` | 404 | not a playlist or segment of this session |
| `stream_file_not_ready` | 404 | the segment does not exist (yet) |
| `stream_not_ready` | 502 | ffmpeg delivered no playlist in time; try again |
| `subtitle_conversion_failed` | 502 | converting the subtitle to WebVTT failed |
| `subtitle_is_image` | 404 | an image subtitle (PGS, VobSub) can only be burned in |
| `subtitle_not_found` | 404 | unknown file or subtitle track, or (rejecting) an unknown subtitle id |
| `subtitles_failed` | 502 | the provider (a subtitle or segment provider) refused the login or could not be reached (`POST /providers/{id}/test`); the message says why. Other failures are `500 internal` |
| `subtitles_off` | 409 | subtitle downloads are not set up: no subtitle provider is active, or the server runs without the subtitle worker |
| `title_scan_failed` | 500 | a title's folders could not be read, or the library looks unmounted; nothing was removed |
| `tmdb_failed` | 502 | matching failed; TMDB may be unreachable |
| `tmdb_id_not_found` | 404 | this id does not exist at TMDB |
| `tmdb_no_key` | 503 | no TMDB key configured |
| `tmdb_unavailable` | 503 | TMDB matching is not available |
| `too_many_pin_attempts` | 429 | too many wrong PINs, or the profile is locked on this device |
| `transcode_dir_full` | 507 | less than 2 GiB free in the transcode folder |
| `transcoder_busy` | 503 | too many transcodes or playback sessions |
| `transcoding_off` | 409 | needs a video transcode, which is switched off |
| `tv_app_too_old` | 409 | the TV app is too old to pair through Yomi Connect; update it on the TV |
| `unauthorized` | 401 | no valid device or session token |
| `unknown_provider` | 400 | no provider has this id |
| `user_is_admin` | 403 | the target user is a server administrator |
| `user_is_manager` | 403 | the target user may manage the household |
| `user_unauthorized` | 401 | web API: not signed in |
| `username_taken` | 409 | this username is already taken |
| `vps_fixed` | 409 | this setting is fixed in VPS mode |
| `wrong_address` | 403 | this address is for TVs only |
| `wrong_pin` | 403 | the PIN is missing or wrong |
