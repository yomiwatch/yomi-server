# Ontwerp: Yomi — eigen mediaserver + tv-app (Titan OS eerst)

Datum: 2026-11-21

## Waarom

De eigenaar heeft een tv met Titan OS. Jellyfin is daar niet beschikbaar en komt er ook niet. Doel: een eigen mediaserver plus tv-app waarmee je eigen films en series kijkt, met hoesjes en "verder kijken". De app wordt aangemeld bij de Titan OS-store en moet later ook naar andere tv's/platformen kunnen. De eigenaar wil uitdrukkelijk een **eigen server** bouwen (geen Jellyfin-server hergebruiken).

## Doelen (versie 1)

- Films en series uit lokale mappen tonen met hoesjes, beschrijvingen, seizoenen/afleveringen.
- "Verder kijken": voortgang per profiel, per film/aflevering; volgende aflevering voorstellen.
- Meerdere profielen binnen één huishouden, elk met eigen voortgang.
- Soepel afspelen van MKV met H.264 en H.265, in 1080p en 4K, op de Titan OS-tv.
- Gebruik **binnen het thuisnetwerk**.
- Tv-app geschikt voor goedkeuring in de Titan OS-store.
- Eenvoudig koppelen: tv toont een code, gebruiker voert die in bij de server, klaar.

## Niet-doelen (versie 1)

- Kijken buiten het thuisnetwerk / delen met vrienden (dat is versie 2, zie onder).
- Video doorsturen via de online dienst (relay) — ook niet in versie 2.
- Muziek, foto's, live-tv, opnemen, downloaden/offline.
- Apps voor telefoon of andere tv-platformen (wel: code zo schrijven dat dat later kan).

## Anti-doelen (zou mislukt zijn, ook als het technisch werkt)

- Een tv-app die traag of schokkerig navigeert op de afstandsbediening.
- Onnodig video omzetten (kwaliteitsverlies, hoge belasting) terwijl ompakken had volstaan.
- Een koppeldienst die video ziet of doorgeeft, of die duur wordt naarmate er meer gebruikers zijn.
- Een ontwerp dat voor versie 2 (vrienden) omgebouwd moet worden.

## Voorbereid op versie 2 (vrienden)

Versie 2 voegt toe: vrienden uitnodigen, per vriend bepalen welke bibliotheken zichtbaar zijn, directe verbinding via internet (poort open in router), omzetten naar lagere kwaliteit afhankelijk van uploadsnelheid. Geen relay. Daarom in versie 1 al:

- Accounts/profielen als echte gebruikers met eigen tokens (niet "één gedeelde sleutel").
- Bibliotheek-toegang per gebruiker in het datamodel (in v1 standaard: alles).
- De afspeelbeslissing houdt rekening met een maximale bitrate (in v1 onbegrensd).
- De koppeldienst kent per server een adres-record dat later ook een publiek adres kan bevatten.

## Randvoorwaarden

- **Server-hardware:** pc met Unraid. Server draait als Docker-container; Unraid Community Applications-template gewenst. GPU/iGPU kan aanwezig zijn (onbekend) — server detecteert dit zelf.
- **Bestanden:** vooral MKV, H.264 en H.265, 1080p en 4K.
- **Titan OS:** apps zijn gehoste HTML5-apps (één URL voor iedereen), draaien in Chromium. Aanmelden via het Titan OS Partner Portal met test- en productie-URL, icoon en beschrijving; QA-keuring 2–4 weken, focus op afspelen, navigatie, deeplinks. Geen emulator — testen op de echte tv. Aandachtspunten: toetscodes afstandsbediening, user-agent, als er een CSP is moet `*.titanos.tv` toegestaan zijn. Bron: docs.titanos.tv.
- **Mixed content:** de tv-app draait op https; een https-pagina mag niet met een http-server op het thuisnetwerk praten. De server moet dus bereikbaar zijn via https met een geldig certificaat → koppeldienst (hieronder).

## Gekozen aanpak

### Overwogen

- **A. Eigen server in TypeScript** — één taal voor alles, gedeelde types; iets zwaarder.
- **B. Eigen server in Go** — klein, zuinig, sterk in het beheren van veel ffmpeg-processen; twee talen.
- **C. Jellyfin-server hergebruiken, alleen eigen tv-app + koppeldienst** — snelst, beproefd; maar geen eigen server.

**Gekozen: B** (door de eigenaar). C viel af omdat een eigen server het doel is.

### Onderdelen

1. **Server** (Go, Docker op Unraid) — repo `yomi-server` (github.com/flowan/yomi-server)
2. **Tv-app** (TypeScript-webapp, gehost door de eigenaar) — repo `yomi-app` (github.com/flowan/yomi-app)
3. **Koppeldienst "Yomi Connect"** (kleine online dienst in Go, door de eigenaar gehost) — repo `yomi-connect` (github.com/flowan/yomi-connect). Bevat ook een klein Go-clientpakket met de API-afspraken, dat `yomi-server` als bibliotheek gebruikt, zodat de afspraken op één plek staan.

## 1. Server

- **Taal/opslag:** Go; SQLite als database (pure-Go driver, zodat de container geen C-toolchain nodig heeft — *keuze ontwerper*).
- **Bibliotheek:** gebruiker kiest mappen voor films en series (in het beheerscherm). Server scant bij start en daarna periodiek + bij bestandswijzigingen. Bestandsnamen worden geparsed (titel, jaar, SxxEyy). ffprobe leest per bestand codecs, resolutie, HDR, audio- en ondertitelsporen.
- **Metadata:** TMDB (titels, beschrijvingen, hoesjes, achtergronden). Afbeeldingen worden lokaal opgeslagen en in passende formaten geleverd. Handmatig corrigeren van een verkeerde match in het beheerscherm.
- **Gebruikers/profielen:** één beheerder + profielen in het huishouden; optionele pincode per profiel (*keuze ontwerper*). Voortgang per profiel per item.
- **Beheerscherm (ontwerp):** zelfde stijl als de tv-app (donker, amber, Inter), responsive voor computer en telefoon. Links een menu: Overzicht, Bibliotheken, Profielen, Apparaten, Instellingen; onderin servernaam en versie. *Overzicht*: status ("Alles werkt"), kaarten voor bibliotheek, nu aan het kijken, video omzetten (gedetecteerde hardware), koppeldienst (certificaat); lijst "Bezig" (scannen, TMDB) met voortgang; lijst "Recent" met gebeurtenissen en acties (bv. "zelf koppelen" bij een onbekend bestand). *Apparaten*: koppelcode invullen in 6 vakjes (2×3) + "Koppelen"; lijst gekoppelde apparaten met wat ze kunnen afspelen, status en "Ontkoppelen". *Bibliotheken*: per bibliotheek type, map (in de container, bv. `/media/films`), aantal, laatste scan of scanvoortgang, "Nu scannen"/"Bewerken"; lijst "Niet herkend" met "Zelf koppelen"; uitleg over de Unraid-mapkoppeling. *Profielen*: lijst (kleur, naam, rol, slotje bij pincode) naast een bewerkpaneel (naam, kleur, pincode-schakelaar, opslaan/wijzigen/verwijderen); eerste profiel = beheerder. *Instellingen*: Algemeen (servernaam, taal metadata), TMDB (ingebouwde of eigen sleutel + verplichte TMDB-vermelding), Video omzetten (hardwareversnelling automatisch/alleen processor, max. tegelijk, tijdelijke map, "Hardware opnieuw testen"), Koppeldienst (status, adres, certificaat). Ontwerpen op de pagina "Server · beheerscherm" van het canvas.
- **Beheerscherm:** webinterface die de server zelf serveert (mappen, profielen, koppelcode invoeren, status). Bereikbaar via het lokale adres.
- **Hardware-detectie bij opstart:** kijken welke ffmpeg-versnellers beschikbaar zijn (Intel QuickSync/VAAPI via `/dev/dri`, Nvidia NVENC, anders CPU), met een korte proefcodering om te bevestigen wat echt werkt en hoe snel. Uitkomst bewaard en zichtbaar in het beheerscherm.
- **Afspelen via HLS**, gegenereerd door ffmpeg, met fMP4-segmenten (nodig voor H.265 in HLS). Per afspeelverzoek kiest de server de lichtste werkende stap:
  1. **Ompakken** (video en audio ongewijzigd, alleen ander containerformaat)
  2. **Alleen audio omzetten** (bijv. DTS/TrueHD → AAC of AC3, afhankelijk van wat de tv kan)
  3. **Video omzetten** (alleen als de tv de video niet aankan; via hardware indien aanwezig)
- Zoeken (spoelen) naar een willekeurig punt moet snel werken, ook bij omzetten.
- **Ondertitels (v1):** tekstondertitels (SRT, en ASS/SSA zonder opmaak) worden geleverd als WebVTT. Beeld-ondertitels (PGS/VobSub) in v1 alleen door ze in te branden, wat video omzetten vereist (*keuze ontwerper*).
- **Https:** server vraagt via de koppeldienst een eigen adres en certificaat aan en serveert de API daarop.

## 2. Tv-app

- **Techniek:** TypeScript, lichte UI-bibliotheek (Solid of Preact — builder kiest), hls.js voor afspelen via Media Source Extensions, eigen ruimtelijke navigatie voor pijltjestoetsen/OK/terug. Geen zwaar framework; tv-browsers zijn traag.
- **Platformlaag:** platform-specifieke zaken (toetscodes, user-agent, afsluiten van de app, deeplinks) achter één kleine laag, zodat LG/Samsung/Vidaa later alleen een nieuwe laag nodig hebben.
- **Visuele richting (gekozen door eigenaar): A, banner met rijen.** Bovenaan een grote banner (achtergrond, logo, beschrijving, knoppen), daaronder rijen. Geen bovenmenu, maar een smalle icoonbalk links (bovenaan profiel wisselen; verticaal gecentreerd Zoeken, Start, Films, Series, Favorieten; linksonder het app-icoon). Als de focus naar het menu gaat, schuift het uit met labels en wordt de rest van het scherm gedimd. Startscherm in twee stappen: (1) bij binnenkomst alleen de laatst gekeken titel schermvullend (achtergrond, logo, beschrijving, focus op de witte knop "Verder kijken", zonder focusrand), met onderin alvast een gedimd stukje van de rij "Verder kijken" zodat je ziet waar omlaag naartoe gaat; (2) na één keer omlaag verdwijnt de hero en staat "Verder kijken" bovenaan; de achtergrond van de titel blijft sterk gedimd zichtbaar. Het actieve blok is 50% van de schermbreedte (960×540), de niet-actieve blokken zijn even hoog in posterformaat (360×540). Alle rijen (Verder kijken, Recent toegevoegd, …) werken zo: de rij met focus staat bovenaan (48px van de rand), alleen het blok met focus is breed, rijen zonder focus zijn gedimd (40%). Het blok met focus staat altijd vooraan in de rij; de andere blokken schuiven naar links of rechts. Het blok met focus staat altijd op dezelfde plek (inhoud begint op 162px van de linkerrand, zodat de buitenkant van de focusrand — 5px dik, 5px afstand — op 152px valt: 48px rechts van profiel/app-icoon, die 48px van de schermrand staan). Vorige blokken schuiven naar links onder het halfdoorzichtige menu door en blijven daar sterk gedimd (35%) zichtbaar. Logo's hebben in brede en smalle blokken dezelfde grootte. Tussen rijen zit 96px. Rij "Verder kijken": achtergrondafbeeldingen bijgesneden op posterformaat (2:3); de kaart met focus klapt uit tot een breed blok (16:9, zelfde hoogte). Elk blok toont onderin het logo van de titel (terugval: titel als tekst). Onder elk blok: regel 1 de afleveringstitel (serie) of filmtitel, regel 2 "S1 · E4 · nog 24 min" of "Film · nog X min". Donker thema (achtergrond en uitschuifmenu `#0B0D10`), amber accent `#F2B544` (donkere tekst/iconen op amber in de achtergrondkleur), Inter, witte focusrand buiten het blok (5px, 5px afstand). Tekst op knoppen nooit over twee regels. Ontwerpen: https://claude.ai/artifact/JYdAfNcap5QPYPNZjdmyoV
- **Detailpagina's (serie/film)** volgen hetzelfde patroon als het startscherm: menubalk links (actief item amber), schermvullende achtergrond met hero (logo, info, knoppen incl. favoriet-hartje) en onderin een gedimde vooruitblik; één keer omlaag toont de rijen. Serie: rij "Seizoen N" met afleveringen (groot afleveringsnummer i.p.v. logo, vinkje bij gezien, voortgang); de rij start op de eerstvolgende aflevering, eerdere schuiven links onder het menu. Film: rijen "Meer uit je bibliotheek" en "Recent toegevoegd". Speler: geen menubalk, logo linksonder boven de tijdlijn, naam rechtsboven (serie: naam + S·E + afleveringstitel), terug als rond icoon linksboven, technische afspeelinfo alleen achter Instellingen, alleen een witte afspeel/pauzeknop (geen focusrand, geen 10-seconden-knoppen; spoelen via links/rechts op de tijdlijn), rechts "Audio & ondertitels" en "Instellingen".
- **Koppelscherm:** app-icoon + naam linksboven, kop "Koppel je server", korte uitleg (beheerscherm → Apparaten koppelen), code van 6 tekens in losse amber vakken (groepjes van 3, zonder verwarrende tekens zoals 0/O en 1/I), status "Wachten op je server…" met geldigheidsduur, knop "Nieuwe code" en klein "Adres zelf invoeren", rechtsonder verwijzing naar installatie-uitleg.
- **Adres zelf invoeren:** kop "Adres van je server" + uitleg; groot invoerveld (monospace) met amber cursor; statusregel (uitleg / "Verbinden met …" / rode foutmelding bij ongeldig adres); schermtoetsenbord van 10 kolommen met a–z, 0–9, `. / : -` en snelknoppen `https://`, `.nl`, `.com`, wis-laatste; rechts een uitlegblok (https + geldig certificaat, NPM/SWAG op Unraid, of terug naar koppelen met code); knoppen "Verbinden" (wit) en "Terug".
- **Profielkeuze:** "Wie kijkt er?" met ronde profielen (letter in donker op een eigen pastelkleur, slotje bij pincode), "Toevoegen" als gestippelde cirkel, onderin met welke server je verbonden bent. Focus = witte ring om het profiel.
- **Overzicht Films / Series:** menubalk (actief item amber), kop + aantal, filterknoppen (Alle, Niet gezien, Genre ▾, Sorteer ▾), raster van 6 kolommen dat tot de rechtermarge (~96px) loopt, met echte posters 248×372 (35px horizontaal, 44px verticaal tussenruimte) (na één keer omlaag: rij met focus bovenaan, volgende rij volledig, ~60px van een derde rij zichtbaar). Alleen de rij met focus is helder; alle andere rijen zijn gedimd tot 40%, net als op het startscherm. (TMDB-poster, geen logo erover; voortgang, vinkje bij gezien, amber label "Nieuw"/"2 nieuw"), titel en jaar (series: aantal seizoenen + volgende aflevering) eronder (geen A–Z-snelkiezer). Effen achtergrond (`#0B0D10`), geen backdrop. Bij scrollen wordt alles boven de rij met focus afgesneden, zodat er geen restjes (bijv. jaartallen) van de vorige rij bovenin blijven staan. Raster vergroot niet bij focus (alleen witte rand), zodat het raster rustig blijft. Omlaag: focus naar de poster eronder; vanaf de tweede rij schuiven kop en filters uit beeld en staat de rij met focus bovenaan (zoals op het startscherm). Omhoog vanuit de bovenste rij: naar de filters.
- **Favorieten:** zelfde opbouw als het overzicht (Favorieten amber in het menu), films en series door elkaar, filters Alles / Films / Series / Sorteer ▾. Toevoegen/verwijderen via het hartje op de detailpagina.
- **Zoeken:** menubalk (Zoeken amber), zoekveld over de volle breedte bovenaan, links een schermtoetsenbord (6 kolommen: a–z, 0–9, spatie, wis-laatste, alles-wissen; toets met focus wit), rechts de resultaten als posters (4 kolommen, 248×372) die direct meefilteren tijdens het typen. Zonder zoekterm: "Recent toegevoegd". Geen resultaat: korte uitleg. V1 zoekt op titel; zoeken op acteur/genre en spraakzoeken later.
- **Speler · Audio & ondertitels:** paneel rechts (640px, app-kleur) over het gedimde beeld; secties AUDIO en ONDERTITELS, gekozen optie met amber vinkje, focus = witte regel. Beeld-ondertitels (PGS) krijgen de waarschuwing "video wordt omgezet".
- **Speler · Instellingen:** zelfde paneel; Kwaliteit, Ondertitelgrootte, Afspeelsnelheid, Automatisch doorspelen (schakelaar), en een blok AFSPEELINFO met wat de server doet (methode, video, audio, bestand, verbinding) — handig bij testen.
- **Schermen:** koppelen (code tonen) → profiel kiezen → startscherm (rijen: Verder kijken, Films, Series) → detailpagina (film / serie met seizoenen en afleveringen) → speler (afspelen/pauze, spoelen, audio- en ondertitelkeuze, volgende aflevering).


- **Mogelijkheden-detectie (idee van de eigenaar):** bij elke opstart vraagt de app de browser wat die kan (`MediaSource.isTypeSupported`, `MediaCapabilities.decodingInfo`): H.264, H.265 (profielen/levels), 4K, HDR, AAC/AC3/EAC3, enz. Dit profiel gaat mee met elk afspeelverzoek.
- **Vangnet:** tv-browsers geven soms verkeerde antwoorden. Als afspelen faalt of blijft haperen, vraagt de app automatisch de volgende, zwaardere stap aan. De server onthoudt per apparaat welke combinaties echt niet werken en past het profiel daarop aan.
- **Voortgang** wordt regelmatig tijdens het kijken naar de server gestuurd en bij stoppen.
- **Store-eisen:** werkt volledig met de afstandsbediening, nette fout- en laadschermen, deeplinks volgens Titan-richtlijnen.

## 3. Koppeldienst

- **Doel:** (a) tv en server aan elkaar koppelen; (b) elke server een eigen adres en geldig certificaat geven. **Geen video.**
- **Adres:** elke server krijgt een vaste ID en een adres als `<id>.s.yomi.watch` (aparte subzone, zodat die los op de Public Suffix List kan en de hoofdsite op `yomi.watch` er niet onder lijdt — *keuze ontwerper*), met een DNS-record dat naar het lokale IP van de server wijst.
- **Certificaat:** de server draait zelf een ACME-client (Let's Encrypt) en vraagt via de koppeldienst om het DNS-01-TXT-record te zetten. De privésleutel blijft thuis.
- **Koppelen:** tv-app vraagt de dienst om een korte code en toont die; gebruiker voert de code in het beheerscherm van de server in; server meldt bij de dienst "deze code is van mij"; tv-app (die de dienst bevraagt) krijgt het serveradres terug en maakt daarna rechtstreeks verbinding met de server, waar een profiel/token wordt verkregen.
- **Eigen adres (gevorderden):** wie zelf een domein met reverse proxy en eigen certificaat heeft (bv. Nginx Proxy Manager, SWAG, Caddy), kiest in het beheerscherm *Instellingen → Koppeldienst → Eigen adres gebruiken* en vult het https-adres in. De server vraagt dan geen eigen subdomein/certificaat aan. Koppelen met de code blijft werken: de koppeldienst geeft dan dat eigen adres door. Bijkomend voordeel: zo'n adres werkt vaak ook buiten het thuisnetwerk (basis voor versie 2).
- **Zonder koppeldienst:** op het koppelscherm van de tv staat klein onderaan "Adres zelf invoeren". De gebruiker typt dan een https-adres van de server in (schermtoetsenbord); daarna gaat het verder op de server met een profielkeuze. Vangnet als de koppeldienst niet bereikbaar is, en voor wie geen externe dienst wil gebruiken.
- **Bekend risico:** sommige routers (o.a. FRITZ!Box, populair in NL) blokkeren DNS-antwoorden die naar lokale IP-adressen wijzen (DNS-rebinding-bescherming). Dit moet gedetecteerd worden met een duidelijke uitleg voor de gebruiker (bijv. domein toestaan in routerinstellingen).
- **Techniek:** Go (zelfde taal als de server), klein, met DNS bij een provider met API (bijv. Cloudflare) — *keuze ontwerper*. Domein: `yomi.watch` (geregistreerd door de eigenaar).

## Publiek product

Omdat de app in de Titan OS-store komt, installeren ook anderen dan de eigenaar de server. Gevolgen:

- **Certificaten:** Let's Encrypt staat ongeveer 50 certificaten per geregistreerd domein per week toe. Zo vroeg mogelijk een vermelding op de Public Suffix List aanvragen voor het koppeldomein, zodat elke server-subdomein apart telt (*keuze ontwerper*).
- **Misbruik:** de koppeldienst geeft alleen subdomeinen uit aan servers die zich met een eigen sleutelpaar registreren. Per server en per IP gelden limieten. Een DNS-record mag alleen naar privé-IP-adressen wijzen (in v1), zodat het domein niet bruikbaar is voor phishing (*keuze ontwerper*).
- **TMDB:** de server levert één applicatiesleutel mee en haalt periodiek de actuele sleutel op bij de koppeldienst, zodat een ingetrokken sleutel zonder update vervangen kan worden. Gebruikers kunnen een eigen sleutel invullen in het beheerscherm. De app is **gratis** (besluit eigenaar), dus de gratis niet-commerciële TMDB-voorwaarden volstaan. TMDB-naamsvermelding verplicht in app en beheerscherm.
- **Geen demo-server in de app** (besluit eigenaar). Heeft Titan OS voor de keuring een server nodig, dan krijgen de testers toegang tot een testserver van de eigenaar (bijv. via "Eigen adres" met een publiek https-adres, of een koppelcode).
- **HDR/Dolby Vision:** HDR10 gewoon afspelen. Dolby Vision zonder HDR10-terugvaloptie alleen omzetten als er hardwareversnelling is; anders afspelen met een melding dat kleuren kunnen afwijken. Geen HDR→SDR-omzetting op de processor (akkoord eigenaar).
- **Naam:** de app heet **Yomi**, domein `yomi.watch` (besluit eigenaar).
- **Nog open:** tv-model en browserversie (Philips, eigenaar zoekt dit uit).

## Eerste stap: test op de echte tv

Voordat er echt gebouwd wordt, eerst een korte test op de Titan OS-tv:
- Speelt H.265 en 4K af via Media Source Extensions?
- Mag een https-pagina een server op een lokaal IP-adres aanroepen? Nieuwere Chromium-versies hebben controles op het lokale netwerk (Private/Local Network Access).
- Toetscodes en user-agent.

Als een van deze tests faalt, verandert het plan wezenlijk, dus deze test komt voor alles.

## Resultaten tv-proef (2026-11-22, ronde 1: tv-browser, pagina via GitHub Pages)

Rapport: `yomi-app/proef/resultaten/2026-11-22-1415-61b1db5f.json`.

- **Browser:** Chromium 112 (Opera TV/OMI-basis, `armv7l`), user-agent bevat `TitanOS/3.0`, `Philips, OLED760`. Viewport 1920×1080, pixelratio 1 — het ontwerp op 1920×1080 klopt 1-op-1.
- **Publiek https → LAN https werkt.** Vanaf `https://flowan.github.io` haalde de tv `https://192-168-2-6.local-ip.sh:8443/ping` op (HTTP 200) en speelde video's van de Mac af. De router (gateway `192.168.2.254`) blokkeerde de DNS naar een privé-IP niet. **De koppelaanpak van Yomi Connect (eigen subdomein dat naar het LAN-IP wijst + geldig certificaat) is daarmee bevestigd.**
- **PNA-preflight:** de tv stuurt vóór *elk* verzoek naar het LAN (ook elk HLS-segment) een `OPTIONS` met `Access-Control-Request-Private-Network: true`. Gevolg voor de server: op alle routes (API, playlists, segmenten, afbeeldingen) een preflight beantwoorden met `Access-Control-Allow-Private-Network: true` en een ruime `Access-Control-Max-Age` (bijv. 600 s), anders kost elk segment een extra round-trip.
- **Http naar het LAN is geblokkeerd** (mixed content), zoals verwacht — https is verplicht.
- **Codecs via MSE:** H.264 (tot 4K), H.265 Main en Main10 tot 4K (hvc1 én hev1), VP9 profiel 2, AAC, AC-3, E-AC-3, Opus, FLAC en DTS (core) ✓. **Niet:** AV1, TrueHD. `decodingInfo` meldt H.265 4K60 SDR en 4K24 HDR10 als supported/smooth/zuinig, en leest de HDR-velden echt (controle "gerespecteerd").
- **Afspelen (HLS, fMP4):** alle zes testvideo's spelen, zowel via **hls.js/MSE** als native: H.264 1080p (AAC, AC-3), H.265 1080p, H.265 4K SDR, H.265 4K HDR10 (AAC en E-AC-3). Ondanks `muted` was de testtoon hoorbaar: de videospeler van de tv negeert `muted` en het geluid wordt echt gedecodeerd (welke variant precies is niet vastgesteld).
- **HDR:** de media-queries `dynamic-range: high` en `video-dynamic-range: high` geven `false` (de browser-UI draait in SDR). Of de video-laag HDR10 echt in HDR toont, moet nog visueel bevestigd worden.
- **Toetsen (gemeten):** Rood `ColorF0Red`/403, Groen `ColorF1Green`/404, Geel `ColorF2Yellow`/405, Blauw `ColorF3Blue`/406, Terug = `Backspace`/8 (dus **niet** 461). Pijltjes, OK, Play/Pauze en Info zijn wél ingedrukt maar kwamen **niet** bij de pagina aan: de tv-browser vangt ze zelf af (vermoedelijk eigen ruimtelijke navigatie). **Grootste open risico:** de app heeft deze toetsen nodig. Verwachting is dat de app-omgeving (DevView/store) ze wel doorgeeft — de DevView-ronde moet dit bevestigen vóórdat de tv-app gebouwd wordt.
- **`navigator.permissions` kent `local-network-access` niet** (Chromium 112) — geen toestemmingsprompt nodig.

### Gevolgen voor het ontwerp

- **Ompakken volstaat voor vrijwel alle bestanden:** H.264/H.265 (ook 4K, 10-bit, HDR10) gaan ongewijzigd door; AAC, AC-3, E-AC-3, FLAC, Opus en DTS-core ook. **Geluid omzetten alleen voor TrueHD** (en vermoedelijk DTS-HD MA/DTS:X, nog niet gemeten). **Video omzetten alleen voor AV1** en voor ingebrande beeld-ondertitels.
- **Tv-app speelt af via hls.js (MSE)** — werkt voor alle varianten en geeft de app controle over audio- en ondertitelsporen.
- **Doelplatform voor de tv-app:** Chromium 112 op armv7l. Build-target ES2020; geen API's nieuwer dan Chromium 112; prestaties op een trage ARM-cpu bewaken (anti-doel "traag navigeren").
- **Toetsenlaag (Titan):** Terug = keyCode 8, kleurtoetsen 403–406; pijltjes/OK/mediatoetsen nog bevestigen.
- **Server:** PNA-preflight op alle routes met caching (`Access-Control-Max-Age`).
- **Nog open uit de proef:** (1) **DevView-ronde — blokkerend voor de tv-app:** komen pijltjes, OK, Play/Pauze en Info in de app-omgeving wél door? (2) HDR visueel, (3) welke audiocodecs hoorbaar zijn — beide later met echte bestanden in de app.

## Hosting

- Tv-app: statische hosting (test- en productie-URL, zoals Titan vraagt).
- Koppeldienst: kleine VPS of vergelijkbaar; kosten een paar euro per maand.

## Aan de builder overgelaten

- Keuze Solid of Preact; projectstructuur; API-vorm (REST/JSON aanbevolen).
- Precieze HLS-segmentlengte, bitrates, ffmpeg-parameters.
- Interne opzet van scanner en metadata-matching.
- Teststrategie, met de kanttekening dat afspelen uiteindelijk op de echte tv getest moet worden.
