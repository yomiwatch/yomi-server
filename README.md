# yomi-server

De mediaserver van Yomi (Go, draait als Docker-container, bijvoorbeeld op Unraid).
De tv-app ([yomi-app](https://github.com/flowan/yomi-app)) speelt er films en series mee af;
de koppeldienst ([yomi-connect](https://github.com/flowan/yomi-connect)) geeft de server een
eigen https-adres met certificaat en koppelt tv en server met een code.

- Ontwerp: [docs/superpowers/specs/2026-11-21-yomi-design.md](docs/superpowers/specs/2026-11-21-yomi-design.md)

## Installatie op Unraid

1. Zet `unraid/yomi-server.xml` in `/boot/config/plugins/dockerMan/templates-user/` op je
   Unraid-server (of voeg de template-URL toe in Community Applications) en kies
   *Docker → Add Container → yomi-server*.
2. **Netwerktype: Host** (standaard in de template). In een bridge-netwerk ziet de server
   alleen een intern Docker-adres (172.x) en geeft dat door aan de koppeldienst, en dat
   adres kan de tv niet bereiken. Wil je toch bridge gebruiken, zet dan `YOMI_ADVERTISE_IP`
   op het IP-adres van je Unraid-server (bijv. `192.168.1.10`). De server waarschuwt in het
   logboek als hij een bridge-adres zou doorgeven of geen bruikbaar adres vindt.
3. Paden:
   - `/mnt/user/appdata/yomi-server` → `/config`
   - je mediamap (bijv. `/mnt/user/media`) → `/media`, **alleen-lezen**
   - `/mnt/user/appdata/yomi-server/transcode` → `/transcode` (op de cache of de array).
     **Niet `/tmp`:** dat staat op Unraid in het geheugen, en een HLS-sessie bewaart alle
     segmenten tot ze stopt: bij ompakken groeit de map tot de grootte van de hele film
     (tientallen GB bij een 4K-remux). ffmpeg leest hooguit 2× realtime, en bij minder dan
     2 GiB vrij start er geen nieuwe sessie (`507`). Deze map wordt bij elke start
     leeggemaakt, dus gebruik een map die alleen voor Yomi is.
4. Hardwareversnelling: laat het apparaat *GPU (/dev/dri)* staan voor Intel of AMD (zonder
   GPU kun je het verwijderen); zie [Hardwareversnelling](#hardwareversnelling).
5. Start de container. De container start als root, zet de eigenaar van `/config` en
   `/transcode` op `PUID:PGID` (standaard `99:100`, nobody:users, zoals gebruikelijk op
   Unraid) en start de server daarna als die gebruiker. Dat is nodig omdat Docker een
   ontbrekende hostmap als root aanmaakt. `/config` krijgt alleen de eerste keer (of na een andere `PUID`) recursief
   een nieuwe eigenaar.

### Zelf bouwen

`go.mod` gebruikt `replace github.com/flowan/yomi-connect => ../yomi-connect`. Bouw daarom
vanuit de map waarin `yomi-server` en `yomi-connect` naast elkaar staan:

```sh
cd ..   # de map met yomi-server/ en yomi-connect/
docker build -f yomi-server/Dockerfile -t yomi-server \
  --build-arg VERSION=0.1.0 --build-arg YOMI_TMDB_KEY=<ingebouwde sleutel> .
```

`YOMI_TMDB_KEY` is optioneel: dat is de ingebouwde reservesleutel (zie [TMDB](#tmdb)).
In `Dockerfile.dockerignore` staat welke bestanden niet in de bouwcontext komen (BuildKit
leest dat bestand naast de Dockerfile).

Zonder Docker: `go build ./cmd/yomi-server` en draaien met de omgevingsvariabelen hieronder.
ffmpeg en ffprobe (versie ≥ 6.1) moeten dan in het `PATH` staan of met `YOMI_FFMPEG` en
`YOMI_FFPROBE` worden aangewezen.

## Eerste start

1. De server test de hardware (enkele seconden), maakt `/transcode` leeg en meldt zich aan
   bij Yomi Connect.
2. **Certificaat:** zonder eigen adres vraagt de server via Yomi Connect een certificaat
   aan voor `<id>.s.yomi.watch`. In het logboek staat dan *"certificaat wordt aangevraagd…"*.
   De tv kan pas verbinden als het certificaat er is, en bij de eerste start kan dat enkele
   minuten duren. Daarna wordt het certificaat in `/config` bewaard en automatisch verlengd.
   De certificaatbibliotheek (CertMagic) schrijft ook eigen regels naar het logboek.
3. Het beheer draait op `http://<server-ip>:8096`. Er is nog geen beheerscherm in de
   browser. Tot dat er is, gebruik je de beheer-API (zie [API-overzicht](#api-overzicht)).
   Stel eerst eenmalig een wachtwoord in:

   ```sh
   S=http://192.168.1.10:8096/admin/api/v1
   J='Content-Type: application/json'
   curl -c jar -H "$J" -d '{"password":"een-lang-wachtwoord"}' $S/setup
   curl -c jar -b jar -H "$J" -d '{"password":"een-lang-wachtwoord"}' $S/login
   curl -b jar -H "$J" -d '{"kind":"films","path":"/media/Films"}' $S/libraries
   curl -b jar -H "$J" -d '{"kind":"series","path":"/media/Series"}' $S/libraries
   curl -b jar -H "$J" -X POST $S/libraries/1/scan
   curl -b jar -H "$J" -d '{"name":"Jesse","color":"#ffb020"}' $S/profiles
   ```

   Het eerste profiel is de beheerder.
4. De server scant bij het opstarten, daarna elke 15 minuten, en wanneer je in het beheer
   een scan start. Na elke scan worden nieuwe films en series bij TMDB opgezocht.

Bestandsnamen, binnen de bibliotheekmap: films als `Titel (2020).mkv` of
`Titel (2020)/Titel (2020).mkv`, series als `Serie/Seizoen 1/Serie S01E01.mkv`.

## Koppelen

1. De tv-app toont een code van 6 tekens.
2. Vul die code in bij het beheer: `POST /admin/api/v1/devices/claim` met `{"code":"ABC123"}`.
   De server kijkt eerst of het een lokale code is (dan sprak de tv de server rechtstreeks
   aan). Anders claimt de server de code bij Yomi Connect.
3. De tv krijgt het serveradres, haalt een apparaattoken op en toont de profielen.

Een gekoppeld apparaat verwijder je met `DELETE /admin/api/v1/devices/{id}`.

## Eigen adres

Heb je zelf een domein met reverse proxy en certificaat (Nginx Proxy Manager, SWAG, Caddy)?
Dan kan de koppeldienst dat eigen adres doorgeven in plaats van een `s.yomi.watch`-adres:

- Zet `YOMI_CUSTOM_URL=https://yomi.example.com`, of stel `customUrl` in via
  `PUT /admin/api/v1/settings`. Als beide zijn ingesteld, wint de omgevingsvariabele.
  **Een wijziging in de instellingen werkt pas na een herstart van de container.**
- De tv-API draait dan op gewone **http** op poort 8443. Je proxy verzorgt https en stuurt
  door naar `http://<server-ip>:8443`. Laat de proxy `X-Forwarded-For` meesturen: de server
  vertrouwt het laatste element alleen als het verzoek uit het lokale netwerk (je proxy) komt.
- Er wordt dan geen certificaat aangevraagd. Koppelen met een code blijft werken.

Wil je het beheer onder een eigen naam bereiken, zet die naam dan in `YOMI_ADMIN_HOSTS`
(namen gescheiden door komma's). IP-adressen, namen zonder punt (`tower`) en `.local`-namen
werken altijd.

## Hardwareversnelling

Bij elke start test de server welke encoder werkt (VAAPI, QSV, NVENC of de processor).
Het resultaat staat in het logboek (`"msg":"hardware"`). Opnieuw testen kan met
`POST /admin/api/v1/hardware/test` (met `Content-Type: application/json`, zoals elk
wijzigend beheerverzoek):

```sh
curl -b jar -H 'Content-Type: application/json' -X POST $S/hardware/test
```

- **Intel / AMD:** geef `/dev/dri` door (het apparaat *GPU (/dev/dri)* in de template, of
  `--device=/dev/dri`). Het image bevat `mesa-va-drivers` (AMD) en, op amd64,
  `intel-media-va-driver-non-free` (Intel, nieuwere chips). Het opstartscript voegt de
  groepen van `/dev/dri/renderD*` en `/dev/dri/card*` automatisch toe aan de server.
  Is zo'n apparaat van groep `root`, dan wordt die groep bewust niet toegevoegd; zet dan
  op Unraid de rechten van het apparaat ruimer (bijv. met de plugin *Intel GPU TOP*).
- **NVIDIA:** installeer de plugin *Nvidia-Driver*, zet `--runtime=nvidia` bij
  *Extra Parameters* en voeg de variabelen `NVIDIA_VISIBLE_DEVICES=all` en
  `NVIDIA_DRIVER_CAPABILITIES=all` toe.
- ffmpeg is **jellyfin-ffmpeg 7** uit de officiële Jellyfin-repository
  (`/usr/lib/jellyfin-ffmpeg/ffmpeg`, ook als `ffmpeg` in het `PATH`; `YOMI_FFMPEG` en
  `YOMI_FFPROBE` wijzen ernaar). Het ffmpeg van Debian bookworm (5.1) is te oud: Yomi
  gebruikt `-readrate_initial_burst` (≥ 6.1), tonemapping in `vpp_qsv` (≥ 6) en FLAC/DTS in
  fMP4. jellyfin-ffmpeg heeft zscale, VAAPI, QSV (oneVPL), NVENC en een eigen
  Intel-mediadriver.
- HDR naar SDR (tonemapping): op de processor met `zscale` + `tonemap`, op VAAPI met
  `tonemap_vaapi`, op QSV met `vpp_qsv`. Controleren:

  ```sh
  docker exec yomi-server ffmpeg -hide_banner -version | head -n 1   # 7.x-Jellyfin
  docker exec yomi-server ffmpeg -hide_banner -filters | grep -E 'zscale|tonemap_vaapi|vpp_qsv'
  docker exec yomi-server ffmpeg -hide_banner -encoders | grep -E 'vaapi|qsv|nvenc'
  docker exec yomi-server ls /usr/lib/jellyfin-ffmpeg/lib/dri    # meegeleverde VA-drivers (iHD)
  ```

Er lopen maximaal 2 video-omzettingen tegelijk (`YOMI_MAX_TRANSCODES`). Ompakken en alleen
audio omzetten tellen niet mee. HEVC wordt alleen als doel gekozen als de hardwaretest een
werkende HEVC-encoder vond; anders H.264.

### Te controleren op de Unraid-server

Deze punten zijn niet op de ontwikkelmachine te testen (geen Docker, geen GPU) en moeten op
de echte server worden nagelopen:

- [ ] Het image bouwt; `ffmpeg -version` in de container toont jellyfin-ffmpeg 7.
- [ ] De hardwaretest (`"msg":"hardware"` in het logboek) vindt VAAPI of QSV met
      `h264: true`, en `hevc`/`tonemap` kloppen met de GPU.
- [ ] AMD: VAAPI werkt met de drivers in het image (mesa of de meegeleverde drivers van
      jellyfin-ffmpeg). Intel: QSV en VAAPI werken; `intel-media-va-driver-non-free` is
      eventueel overbodig naast de meegeleverde iHD-driver.
- [ ] 4K HEVC Main10 HDR10 → H.264 en → HEVC op de hardware haalt minstens realtime
      (`speed=` ≥ 1x). Let op: decoderen gebeurt nu in software; alleen encoderen en
      tonemappen op de GPU.
- [ ] Tonemapping op de hardware (VAAPI `tonemap_vaapi`, QSV `vpp_qsv`) geeft correcte
      kleuren en haalt realtime.
- [ ] PGS-ondertitels inbranden op 4K haalt realtime.
- [ ] Ompakken met FLAC- en DTS-audio in fMP4 werkt en speelt af op de tv.
- [ ] Een lange remux in de transcodemap groeit niet sneller dan ~2× realtime.

## Poorten en paden

| Poort | Protocol | Gebruik |
|-------|----------|---------|
| 8443  | https (http bij een eigen adres) | tv-API `/api/v1/...` |
| 8096  | http | beheer-API `/admin/api/v1/...` (alleen in het thuisnetwerk gebruiken) |

| Pad in de container | Inhoud |
|---------------------|--------|
| `/config`    | database `yomi.db`, serversleutel, certificaten, afbeeldingen |
| `/media`     | bibliotheken (alleen-lezen); bibliotheekmappen moeten hierbinnen liggen |
| `/transcode` | tijdelijke HLS-sessies en ondertitels; wordt bij elke start leeggemaakt |

### Omgevingsvariabelen

| Variabele | Standaard | Betekenis |
|-----------|-----------|-----------|
| `PUID` / `PGID` | `99` / `100` | gebruiker en groep waarmee de server draait |
| `YOMI_ADVERTISE_IP` | automatisch | LAN-adres dat aan Yomi Connect wordt doorgegeven (nodig bij bridge) |
| `YOMI_CUSTOM_URL` | leeg | eigen https-adres achter je eigen proxy |
| `YOMI_ADMIN_HOSTS` | leeg | extra hostnamen voor het beheer, gescheiden door komma's |
| `YOMI_HTTPS_PORT` / `YOMI_HTTP_PORT` | `8443` / `8096` | poorten |
| `YOMI_MAX_TRANSCODES` | `2` | gelijktijdige video-omzettingen |
| `YOMI_TMDB_KEY` | leeg | reserve-TMDB-sleutel (normaal ingebouwd bij het bouwen) |
| `YOMI_CONFIG_DIR` / `YOMI_MEDIA_DIR` / `YOMI_TRANSCODE_DIR` | `/config` / `/media` / `/transcode` | paden |
| `YOMI_FFMPEG` / `YOMI_FFPROBE` | `ffmpeg` / `ffprobe` | programma's |
| `YOMI_CONNECT_URL` | `https://connect.yomi.watch` | adres van de koppeldienst |
| `YOMI_ACME_STAGING` | leeg | `1` = testcertificaten van Let's Encrypt (staging) |

### TMDB

De server gebruikt de eigen sleutel uit de instellingen (`tmdbKey` via
`PUT /admin/api/v1/settings`). Is die er niet, dan de sleutel van Yomi Connect, en anders de
ingebouwde. Zonder sleutel worden bestanden wel gescand en zijn ze te bekijken, maar zonder
titels, beschrijvingen en afbeeldingen van TMDB.
Deze dienst gebruikt de TMDB API maar wordt niet door TMDB onderschreven of gecertificeerd.

### Logboek

Het logboek bestaat uit JSON-regels (`log/slog`) op stderr: `docker logs yomi-server`.
Tokens, sleutels, pincodes en wachtwoorden worden nooit gelogd. Paden onder
`/api/v1/stream/` en `/api/v1/subtitles/` bevatten een token en worden verborgen.
De container heeft een healthcheck (`yomi-server -healthcheck`) op de beheerpoort.

## API-overzicht

Alle JSON is in camelCase; fouten zien eruit als `{"fout": "<Nederlandse tekst>"}`.

### Tv-API (`/api/v1`, poort 8443)

CORS staat open (`Access-Control-Allow-Origin: *`), met Private Network Access. Elk
`OPTIONS`-verzoek krijgt 204. Authenticatie gaat met `Authorization: Bearer <token>`,
nooit met cookies.

| Verzoek | Token | Doel |
|---------|-------|------|
| `POST /devices/request` `{deviceName}` | – | lokale koppelcode `{code, expiresAt}` |
| `POST /devices/exchange` `{code, deviceName}` | – | goedgekeurde code → `{deviceToken}` (`yd_…`) |
| `GET /server` | apparaat | servernaam, versie, profielen |
| `POST /profiles/{id}/select` `{pin}` | apparaat | → `{sessionToken}` (`ys_…`); max. 5 pincodepogingen per minuut |
| `PUT /capabilities` | apparaat | wat de tv kan afspelen |
| `GET /home` | sessie | rijen *Verder kijken* en *Recent toegevoegd* |
| `GET /items?kind=film\|serie&filter=alle\|nietGezien&sort=recent\|titel&offset=&limit=` | sessie | overzicht |
| `GET /items/{id}` | sessie | detail (film, serie, seizoen, aflevering) |
| `GET /search?q=` | sessie | zoeken op titel |
| `GET /favorites`, `PUT/DELETE /favorites/{id}` | sessie | favorieten |
| `PUT /progress/{itemId}` `{positionS, durationS, sessionId?}` | sessie | voortgang (vanaf 90 % gezien); met `sessionId` ook keepalive voor die sessie |
| `POST /play` `{itemId, startSeconds, audioIndex, subtitleIndex}` | sessie | start een HLS-sessie → `playlistUrl`, beslissing, ondertitels |
| `POST /play/{session}/failed` `{stage: "video"\|"audio"}` | sessie | afspelen mislukt (`stage` weglaten = beide); 204, of 409 als er geen zwaardere stap is |
| `POST /play/{session}/keepalive` | sessie | sessie in leven houden (204, 404 als ze al gestopt is) |
| `DELETE /play/{session}` | sessie | sessie stoppen |
| `GET /stream/{token}/{session}/{file}` | in het pad | playlist en fMP4-segmenten (4 s) |
| `GET /subtitles/{fileId}/{name}` | in het pad | ondertitel als WebVTT |
| `GET /images/{key}` | – | poster, achtergrond, logo, still |

Een sessie zonder verzoeken wordt na 60 s gestopt, of na 30 minuten als ffmpeg al klaar is
(de playlist heeft dan `#EXT-X-ENDLIST` en de speler haalt niets meer op). **De app stuurt
elke 30 s `POST /play/{session}/keepalive` zolang de speler pauzeert** (of
`PUT /progress` met `sessionId`). Spoelen buiten het al gemaakte stuk gaat met een nieuwe
`POST /play` met `startSeconds`.

`POST /play` geeft `503` bij te veel video-omzettingen, `507` als de transcodemap minder
dan 2 GiB vrij heeft en `502` als ffmpeg niet kon starten. Faalt ffmpeg op de server, dan
probeert de server het meteen één keer met de volgende zwaardere stap (ompakken → audio
omzetten → video omzetten); werkt dat, dan onthoudt hij die stap voor dit apparaat.

Meldingen via `/failed` tellen per apparaat en per signatuur (bijv. `hevc-main10-hdr10`,
`audio-dts`, `video-hevc`); pas vanaf **twee** meldingen (uit verschillende sessies) kiest
de server een zwaardere stap. Wissen kan in het beheer (`DELETE /devices/{id}/failures`).

### Beheer-API (`/admin/api/v1`, poort 8096)

Alleen toegankelijk met de sessiecookie die je krijgt na `login`. **Elk** verzoek behalve
`GET` (dus ook `POST /hardware/test`, `POST /logout` en `DELETE`) moet
`Content-Type: application/json` hebben, ook zonder body; anders `415`.

| Verzoek | Doel |
|---------|------|
| `GET /setup`, `POST /setup` `{password}` | eenmalig wachtwoord instellen |
| `POST /login` `{password}`, `POST /logout` | aanmelden / afmelden |
| `GET/POST /libraries`, `PUT/DELETE /libraries/{id}` | bibliotheken `{kind: films\|series, path}` |
| `POST /libraries/{id}/scan` | scan en TMDB-verrijking op de achtergrond |
| `GET /unmatched`, `POST /items/{id}/assign` `{tmdbId}` | niet herkende items zelf koppelen |
| `GET/POST /profiles`, `PUT/DELETE /profiles/{id}` | profielen |
| `PUT/DELETE /profiles/{id}/pin` | pincode instellen / wissen |
| `GET /devices`, `POST /devices/claim` `{code}`, `DELETE /devices/{id}` | apparaten |
| `GET /devices/{id}/failures` | afspeelstoringen `[{signature, count, lastFailedAt, active}]` |
| `DELETE /devices/{id}/failures` | storingen van een apparaat wissen |
| `GET/PUT /settings` | servernaam, taal, eigen TMDB-sleutel, eigen adres |
| `POST /hardware/test` | hardware opnieuw testen (max. 2 min; bij time-out `504` en blijft de vorige) |
| `GET /status` | lopende scans en afspeelsessies |
