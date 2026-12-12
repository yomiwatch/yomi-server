# Changelog

What changed in each release of yomi-server, for the people who run and use Yomi. New entries go
under [Unreleased]; a release moves them under its version (`docs/releasing.md`).

## [Unreleased]

### New Features

- **Yomi finds intros, recaps and credits in the audio.** For episodes, Yomi now compares the audio of the episodes of a season to find intros, recaps and credits that the chapters and TheIntroDB don't have, and to confirm times TheIntroDB isn't sure about; see Admin → Settings → Segments (Audio analysis). The first run takes a while and pauses while someone watches. A time Yomi is sure about now also wins over an unsure one from a source higher in the list.

### Changes & Improvements

- **The web app's sign-in page no longer shows the server's name.** Only the Yomi logo sits above the sign-in form.
- **Calmer detail lines in the web app and the admin screen.** Facts such as year, runtime and language now stand side by side with space instead of dots, flags such as New, Forced, 4K and HDR10 are labels, and notes read as sentences ("Link created. It works once, until …"); the season and episode code stays as it was (S4 · E7).
- **Subtitles that shift a little further at every ad break are synced.** A subtitle made for a version with (or without) short pauses at the ad breaks now gets corrected, with up to 7 jumps, instead of being marked out of sync. Subtitle files marked out of sync before are checked again after updating.

### Bug Fixes

- **Fixed the admin screen after changing the address on a VPS.** Saving another address in Admin → Settings → Network left you on a page that no longer worked; the admin screen now opens at the new address, where you sign in again.
- **Fixed the setup link command of the Linux install script.** On a VPS it now shows only the newest setup link; the log also keeps the links of earlier starts, which no longer work.

## [0.9.0] - 2026-12-11

### New Features

- **Skip intros and recaps in the browser.** The web player skips a recap Yomi is sure about, has a button for intros and other recaps, and shows "Next episode" when the credits start.
- **Segments.** Yomi now finds intros, recaps and credits, from the chapters in your files and from TheIntroDB, so viewers can skip them; see Admin → Settings → Segments. By default Yomi looks up segment times for your titles at theintrodb.org (sending the TMDB id, season, episode and duration); to stop that, remove TheIntroDB under Admin → Settings → Providers or switch it off under Admin → Settings → Segments.

### Changes & Improvements

- **First start in three steps: account, languages, network.** Setting up a new server now asks for your account first, then the languages, then how TVs reach the server. The server is called Yomi (rename it in Admin → Settings → General); add your libraries afterwards under Libraries, the Overview points you there.
- **Providers in one place.** TMDB, OpenSubtitles and other sources are now added, set up and removed under Admin → Settings → Providers; the Metadata and Subtitles pages use the providers you added.

### Bug Fixes

- **Fixed switching a VPS to an own address.** On a VPS, choosing Own address in Admin → Settings → Network failed with "Something went wrong on the server"; it now saves.
- **Fixed the address shown with an own address.** Admin → Overview and Admin → Settings → Network showed the yomi.direct address and "Waiting for the certificate" while TVs use your own address; they now show your address and no certificate.
- **Fixed advice for VPS hosting.** The Linux install script now says on a VPS to use the setup link instead of opening the admin screen over http, which is refused there; the first-start screen no longer says to use the admin pages on your home network only; and the hint for an address set with YOMI_CUSTOM_URL also names the Linux binary's settings file.

## [0.8.0] - 2026-12-11

### New Features

- **Ask for the password before changes in the admin screen.** A new switch in Admin → Settings → General makes changes to users, households, TVs, settings and internet access first ask for your password, then not again for 10 minutes, so a browser that stays signed in is not enough to change them. Off by default.

### Changes & Improvements

- **Unrecognized titles and titles without an age rating are only in Movies and Series.** Admin → Libraries no longer lists them; use the Not recognized and Without age rating filters in Movies and Series instead. Match manually in Overview's recent activity now opens the title itself, or the unrecognized titles of that library.
- **Subtitle conversions stop when no one needs them.** Converting a subtitle for playback now stops within half a minute once the TV stopped playing and no one waits for it, instead of running on for up to 15 minutes and keeping other subtitles waiting.

### Bug Fixes

- **Fixed an empty "Who's watching?" for a new household.** After accepting an invitation to a new household, the web app showed the profile choice with nothing to choose and no way on; it now says how profiles work and has an Add profile button to the household page (or, for someone who cannot manage the household, says to ask whoever does).
- **Fixed the PIN switch's label in the profile dialog.** The switches in Add or Edit profile now have a real label, so screen readers always announce their name and clicking the title flips the switch too.
- **Fixed the page jumping up after marking a title watched.** In the web app's Movies and Series (and on Home, Favorites and Search), marking a title (un)watched with its "⋯" menu no longer scrolls the page up; the cards stay where they are and only their check changes.
- **Fixed slow posters in the web app's Movies and Series.** The web app loaded every poster at full size and kept it for only 5 minutes; it now loads a small version, a sharper one on high-density screens, kept for a day. After updating, Yomi makes the new poster size for your library once in the background; until then a poster may still load at full size.

### Security

- **Pairing a TV through Yomi Connect only works with a current TV app.** A pairing code from Yomi Connect is now accepted only when the TV bound it to itself, so no one else who learns the code (Yomi Connect included) can use it to pair a device. **Upgrading:** a TV with an older Yomi app shows an error when you pair it; update the app on that TV first.
- **Resetting a password from the console no longer follows a linked database.** `reset-password`, run as root in the container console, now refuses a database file that is a link, and no longer keeps root rights when the database file is root's but its folder is not, so it cannot be made to write somewhere else as root.
- **The Linux install script checks the release's signature.** `install.sh` now also checks that the release's checksum list is signed with Yomi's release key, as `yomi-server update` already did, so a tampered download is refused.
- **Subtitle files are handled more strictly.** A subtitle file next to a video that is over 16 MB is no longer read (it is not a real subtitle and could fill the server's memory), and a subtitle file is always read as the format its extension says, so a downloaded file cannot make the converter read anything else.
- **The admin screen loads no images from other sites.** Posters in the title search (Edit title) now come through your server instead of straight from TMDB, so the admin screen only loads images from your own server and your browser no longer contacts TMDB.
- **A TV unused for 6 months has to be paired again.** A TV's sign-in now stops working after 180 days without use, so it does not stay valid for ever on an old, sold or lost TV. Such a TV asks to be paired again; it still shows in Admin → Devices until you remove it.

## [0.7.0] - 2026-12-10

### New Features

- **Episodes without a still get one from the video.** When TMDB has no image for an episode, or the episode is not on TMDB, Yomi takes a frame from the video itself (about a fifth of the way in, skipping fades and black frames) and shows it on the TV and in the web app; a still that appears on TMDB later replaces it. This happens in the background after a scan.

### Changes & Improvements

- **Watched titles and episodes are no longer dimmed.** In the web app a watched movie, series or episode keeps its full picture; the amber check at the top right shows it is watched.
- **Episodes are marked watched like movies and series.** On a series page in the web app, an episode now has the same "⋯" menu at the top left to mark it (un)watched and the same round check at the top right, instead of its own check button and a "Watched" label.
- **No "0 min left" for the next episode.** In Continue watching on Home in the web app, an episode you have not started yet shows only its season and episode.
- **Lighter blur on hidden spoilers.** With Hide spoilers on, the stills of episodes you have not seen are blurred less, so you can still make out roughly what they show.
- **Long device names stay on one line.** In the list of paired devices (Admin → Devices, and Devices on the web), a long name such as a browser with all its versions is cut off with … ; hover it to see the whole name.

### Bug Fixes

- **Fixed the seek bar's dot landing beside the pointer.** In the web app's player, clicking or dragging on the seek bar now puts the dot exactly under the pointer; before, it landed up to a dot's width to the side, most near the ends.

## [0.6.0] - 2026-12-10

### New Features

- **Screensaver for the TV app.** The server now picks the titles for the TV app's screensaver: mostly titles the profile has not started, new ones more often, now and then a known one, each with its genres (from TMDB) for the TV to show.

- **Only titles for children.** A profile can now be set to see only movies and series for children: titles with the genre Animation, Family or Kids at TMDB, within its age limit; switch it under Admin → Profiles (or Household on the web), and set a single title as for children or not under Edit title → For children. **Upgrading:** profiles with an age limit of 9 or lower get it switched on, and Yomi fetches the details of your movies and series from TMDB once more to learn their genres; until that is done, such profiles see fewer titles.

- **Sync subtitles for a movie or episode.** On a movie's page (⋯ menu) and in an episode's menu, Sync subtitles checks the subtitle files next to the video again right away and corrects them where needed, in every language and also ones that were checked before; afterwards a line says what it found per language. It downloads nothing, so it also works without a subtitle source switched on.

### Changes & Improvements

- **Original audio is the language the title was made in.** With the audio set to Original, Yomi now plays the track in the movie's or series' original language (from TMDB), not the track the file marks as default, which in some releases is a dubbed one; a chosen language the file does not have now also falls back to the original language first, then to the file's default track. After updating, Yomi fetches the details of your movies and series from TMDB once more to learn their original language.

- **Missing subtitles are clearer in the admin lists.** In the movie and series lists, a subtitle language that a title does not have is now struck through in a dashed outline instead of only dimmed, and hovering a language says what it means, for example "No Dutch subtitle" or "Dutch subtitle, not checked yet".

- **At most two subtitle languages per row in the admin lists.** In the movie, series and episode lists, a row now shows at most two subtitle languages and folds the rest behind a +N button; your own subtitle languages (Admin → Settings → Subtitles) are always shown.

- **The profile window looks the same in the admin screen and on the web.** Editing a profile under Household on the web now has the same order, switches and PIN handling as Admin → Profiles; a PIN is typed once instead of twice, and on an existing profile it is set, changed or removed right away.

- **Subtitle work on an episode shows on its row.** On a series page, an episode you search or sync subtitles for shows a spinner with Searching… or Syncing… in its own row (for a season, every episode of it), and the result appears right under that episode instead of above the list.

- **Downloaded subtitles are easier to read on a title page.** Where a downloaded subtitle is stored (for example in the data folder because the media folder is read-only) is now on its own line under the status instead of next to the language, and the Try another button stays on one line.

### Bug Fixes

- **Fixed movies stuttering every few seconds.** When a video is played without converting it (remux), the picture no longer skips a frame every few seconds; this showed in some files more than others, for example as a steady stutter about every 4 seconds.

## [0.5.0] - 2026-12-09

### New Features

- **Subtitles synced to the audio.** For videos without a built-in subtitle, Yomi now checks and corrects subtitles against the audio, and the admin title page labels them "synced to audio" or says "the audio gave no clear match"; switch it off under Admin → Settings → Subtitles → Check against the audio. **Upgrading:** the first subtitle runs after updating read the audio of each video without a built-in subtitle once, which can take a while on a NAS; switch it off under Admin → Settings → Subtitles.

### Changes & Improvements

- **Why a subtitle is not checked.** On the admin title page a subtitle that stays Not checked now says why, for example "no embedded text subtitle to compare it with" (common for releases with only a forced subtitle), "no language in the file name (e.g. .nl.srt)" or "not one of your subtitle languages". After updating, subtitles that are not checked are checked once more to find out.

- **"Not in sync" instead of "Not checked".** In the apps, a subtitle that Yomi checked and found out of sync is now labelled Not in sync; Not checked is only for one it has not checked yet. When a profile's default subtitle language has several tracks, a checked or embedded one is chosen over these.

- **Scan title is now called Refresh files.** The menu item of a movie or series reads the files of that title on disk again (new, changed and removed files); the new name says so.

- **Subtitle search shows what it did.** On a title page, Search subtitles shows Searching… while it runs and then says right below what happened: which languages were found, that every wanted subtitle is there already, or why nothing was found (nothing found, waiting for the daily limit, …). This also works for a season, an episode and Try another.

- **Hide spoilers leaves Home alone.** With Hide spoilers on, the web app's Home now shows the still and description of the episode in the banner and in Continue watching and New episodes, as the TV app does: it is the episode you are watching or the next one to watch. The episode list of a series still hides them.

- **Movies and Series on the admin Overview.** The Overview now shows separate cards for the number of movies and of series (with their episodes); the Transcoding card is gone, the hardware stays under Admin → Settings → Transcoding.

- **Simpler profile choice.** The web app's Who's watching? page no longer shows the Manage profiles button or the household and server name below it; profiles are still managed under Household in the profile menu.

### Bug Fixes

- **Fixed posters in another language.** Posters of movies, series and collections are now chosen in your metadata language, then English, then without text; before, a collection without a Dutch poster could get a German one. After updating, Yomi fetches the posters and the collection pictures once more in the background.

- **Fixed Switch profile on the account pages.** In the web app, the profile menu item (formerly Other profile, now Switch profile as on the TV) did nothing on the account pages (Account, Devices, Household); it now opens the profile choice there too.

## [0.4.0] - 2026-12-09

### New Features

- **Scan a single title.** A movie's or series' options menu has Scan title (in the grid, the list and on the title page): it rescans only that title's folders and says what changed, e.g. "Dune scanned: 1 new, 2 updated". New files elsewhere in the library still wait for a library scan.
- **Set an episode's number by hand.** When a file name gives the wrong season or episode, an episode's options menu on the admin title page has Set episode number; Use number from file name undoes it. The number survives rescans and the row is tagged as set by hand. Watch progress of the old episode is not carried over.
- **More button for long overviews.** The title page in the admin screen (4 lines) and in the web app (3 lines) shows More / Less when the overview is cut off.

### Changes & Improvements

#### Subtitles

- **Subtitle providers, OpenSubtitles works out of the box.** Admin → Settings → Subtitles now lists subtitle providers with a Set up dialog. OpenSubtitles no longer needs your own API key, and an account is optional: without one you get a few downloads a day, with one more. **Upgrading:** OpenSubtitles is switched on, also on servers where subtitles were off; switch it off on that page if you don't want downloads.
- **Better OpenSubtitles matches.** A search by TMDB id is only used when the file's hash finds nothing, and the Test button signs in fresh.

#### Admin screen

- **Settings split into pages.** Settings has a submenu with General, Metadata, Transcoding, Network and Subtitles pages.
- **Edit title opens with the current match.** A matched title shows its match with a View on TMDB link; Search for another match opens the search, filled in with title and year. Until you pick a result the dialog shows the title's current poster, and changing only the age rating no longer contacts TMDB. The button and menu item are now called Edit.
- **Long subtitle lists folded.** Movie rows in the media list and episode rows on the title page show at most 3 subtitle languages (wanted ones are always shown); a +N button shows the rest.
- **Scan library left the title menu.** The options menu of a movie or series has Scan title instead; a library scan stays on the Libraries page.

#### Web app

- **Loading placeholders.** Pages show grey shapes of the cards, rows and banners that are coming instead of a spinner.
- **Watched check like on the TV.** A watched poster is dimmed with an amber check at the top right instead of a Watched pill; the ⋯ menu button moved to the top left.
- **Simpler household and devices pages.** The household page and its menu item are called Household, and explanatory lines were removed from both pages and from the account panel.

### Bug Fixes

- **Fixed an episode file creating a second series.** An unrecognised file in a series folder (such as "Hawkeye (2021)") now joins the series its other episodes belong to, and a placeholder in a "Season N" folder goes into that season.
- **Fixed switch labels in the admin settings.** The label of a switch row now sits centred next to the switch.

## [0.3.0] - 2026-12-08

### New Features

#### Subtitles

- **External subtitles.** Subtitle files next to a video (SRT, WebVTT, ASS) are offered as extra tracks in the apps, also with 3-letter language codes or non-UTF-8 text.
- **Automatic subtitle downloads from OpenSubtitles.** For the languages you want, Yomi downloads missing subtitles for played titles at set times of day, stores them next to the video (or in its data folder when that is not possible) and never touches files it did not write. Set it up under Admin → Settings → Subtitles, with a Test button and the remaining downloads.
- **Subtitles synced to the video.** Yomi checks downloaded and existing subtitle files against an embedded track and fixes offsets, drift and cut scenes in a corrected copy; a subtitle that doesn't fit the video is rejected.
- **Subtitles in the media browser.** The admin media list and title pages show subtitle languages per title and file, a filter for titles without subtitles, where a download is stored, and actions to search now or try another subtitle.

#### Playback

- **Default audio and subtitle language per profile.** Set them in the profile dialog of the admin screen or the web app's household page; the server picks the tracks to play from them.
- **Track choice per title.** A pick in the web app's audio & subtitles panel or in the player is remembered for that title; Use profile default clears it.

#### Network

- **Announce on the local network.** Yomi announces itself over Bonjour so the phone app can find it; switch it under Admin → Settings. Docker needs host networking for this; the switch is hidden on a VPS.

### Changes & Improvements

- **Back returns to where you were.** In the web app, Back and Forward restore the page's scroll position and how far each row was scrolled.

## [0.2.0] - 2026-12-06

### New Features

#### Admin screen

- **Media browser.** Movies and Series in the admin navigation show your library as a poster grid or a table, with search, sort, filter chips and counts. A title page shows files, tracks, codecs, seasons and episodes, and unrecognised items get a suggested TMDB search.
- **Movie versions.** Files of the same movie (in one folder, or matched to the same TMDB title) become versions of one movie; a broken version no longer marks the movie as a problem. Edit title asks before a match makes a movie a version of another.

#### Web app

- **Mark as watched.** Cards have a ⋯ menu to mark a title watched or not watched, the title page has a watched toggle, Mark season as watched and a check per episode, and watched posters are marked.
- **Hide spoilers.** A per-profile setting (on by default) blurs the still and hides the description of episodes you have not started. Change it in the profile dialog.
- **New home rows and collections.** Home shows continue watching, new episodes, collections, favourites, discover and recently added. A collection opens a page with all its movies.
- **Audio & subtitles panel on the title page.** It always fits the screen and becomes a bottom sheet on phones.

#### Installing

- **Linux install in one command.** `curl -fsSL https://yomi.watch/install.sh | sudo sh` installs the latest release as a systemd service, with ffmpeg, a yomi user and the media folder.

### Changes & Improvements

- **Better title search.** Edit title lists the exact title and year first, like the automatic match.
- **Faster home screen.** With large libraries the home screen loads in a fraction of the time (3.2 s to 50 ms in a test with 2000 movies).
- **Web app polish.** A Back button on the title page, hover states on buttons and cards, a clearer search field and better backdrop crops. Password left the profile menu; the account page keeps it.
- **New logo.** The Yomi mark has a new fold.

### Bug Fixes

- **Fixed audio running ahead after resuming.** When resuming a video that is copied rather than converted, the audio could run seconds ahead for the whole session.
- **Fixed menus being cut off in the admin screen.** Menus on the title page and in the media table now always open fully visible.

## [0.1.0] - 2026-12-03

### New Features

- **Media server for the Yomi apps.** Yomi scans your movie and series folders, matches them with TMDB in your metadata language and plays them on the TV app, the web app and the iOS app, converting video on the fly (with hardware acceleration) only when a device needs it.
- **Households, profiles and users.** Profiles with age limits by country rating, users with invitations and password links, household libraries and TVs paired with a code or QR code.
- **Admin screen.** A first-start setup, libraries with a folder picker, scan status, transcoding and metadata settings, users, devices and an event log.
- **Reachable over the internet.** Through Yomi Connect the server gets its own https address and certificate on one port, with a live reachability check, an optional custom URL and a quality limit for viewers outside the home so they share your upload.
- **Install anywhere.** Docker image for amd64 and arm64 with templates for Unraid, plus Docker Compose, Synology, a Linux binary with systemd, a VPS or seedbox and Raspberry Pi.
- **Signed updates.** The admin screen shows when a new version is out, and `yomi-server update` installs a signed release with rollback.
