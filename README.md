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
   - `/tmp/yomi` → `/transcode` (in het geheugen). Deze map wordt bij elke start
     leeggemaakt, dus gebruik een map die alleen voor Yomi is.
4. Hardwareversnelling: laat het apparaat *GPU (/dev/dri)* staan voor Intel of AMD (zonder
   GPU kun je het verwijderen); zie [Hardwareversnelling](#hardwareversnelling).
5. Start de container. De container start als root, zet de eigenaar van `/config` en
   `/transcode` op `PUID:PGID` (standaard `99:100`, nobody:users, zoals gebruikelijk op
   Unraid) en start de server daarna als die gebruiker. Dat is nodig omdat Docker een
   ontbrekende hostmap als root aanmaakt, en `/tmp/yomi` verdwijnt bij elke herstart van
   Unraid. `/config` krijgt alleen de eerste keer (of na een andere `PUID`) recursief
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
ffmpeg en ffprobe moeten dan in het `PATH` staan.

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
`POST /admin/api/v1/hardware/test`.

- **Intel / AMD:** geef `/dev/dri` door (het apparaat *GPU (/dev/dri)* in de template, of
  `--device=/dev/dri`). Het image bevat `mesa-va-drivers` (AMD) en, op amd64,
  `intel-media-va-driver-non-free` (Intel, nieuwere chips). Het opstartscript voegt de
  groepen van `/dev/dri/renderD*` en `/dev/dri/card*` automatisch toe aan de server.
  Is zo'n apparaat van groep `root`, dan wordt die groep bewust niet toegevoegd; zet dan
  op Unraid de rechten van het apparaat ruimer (bijv. met de plugin *Intel GPU TOP*).
- **NVIDIA:** installeer de plugin *Nvidia-Driver*, zet `--runtime=nvidia` bij
  *Extra Parameters* en voeg de variabelen `NVIDIA_VISIBLE_DEVICES=all` en
  `NVIDIA_DRIVER_CAPABILITIES=all` toe.
- HDR naar SDR (tonemapping) gebruikt het ffmpeg-filter `zscale`. ffmpeg komt uit Debian
  bookworm en heeft zscale, VAAPI, QSV en NVENC. Controleren:

  ```sh
  docker exec yomi-server ffmpeg -hide_banner -filters | grep zscale
  docker exec yomi-server ffmpeg -hide_banner -encoders | grep -E 'vaapi|qsv|nvenc'
  ```

Er lopen maximaal 2 video-omzettingen tegelijk (`YOMI_MAX_TRANSCODES`). Ompakken en alleen
audio omzetten tellen niet mee.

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
| `PUT /progress/{itemId}` `{positionS, durationS}` | sessie | voortgang (vanaf 90 % gezien) |
| `POST /play` `{itemId, startSeconds, audioIndex, subtitleIndex}` | sessie | start een HLS-sessie → `playlistUrl`, beslissing, ondertitels |
| `POST /play/{session}/failed` | sessie | afspelen mislukt: de volgende keer omzetten |
| `DELETE /play/{session}` | sessie | sessie stoppen |
| `GET /stream/{token}/{session}/{file}` | in het pad | playlist en fMP4-segmenten (4 s) |
| `GET /subtitles/{fileId}/{name}` | in het pad | ondertitel als WebVTT |
| `GET /images/{key}` | – | poster, achtergrond, logo, still |

Een sessie zonder verzoeken wordt na 60 s gestopt. Spoelen buiten het al gemaakte stuk gaat
met een nieuwe `POST /play` met `startSeconds`.

### Beheer-API (`/admin/api/v1`, poort 8096)

Alleen toegankelijk met de sessiecookie die je krijgt na `login`. Wijzigende verzoeken moeten
`Content-Type: application/json` hebben.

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
| `GET/PUT /settings` | servernaam, taal, eigen TMDB-sleutel, eigen adres |
| `POST /hardware/test` | hardware opnieuw testen |
| `GET /status` | lopende scans en afspeelsessies |
