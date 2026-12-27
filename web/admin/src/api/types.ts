// Response types of the admin API, field names exactly as the server sends
// them (docs/api.md "Admin API"; json tags in internal/httpapi/admin*.go).
// Times are RFC 3339 strings in UTC.

/** RFC 3339 timestamp. */
export type Time = string;

// --- setup and the session ---

/** GET /setup */
export interface SetupState {
  setUp: boolean;
  onboardingDone: boolean;
}

/**
 * GET /session: everything the start of the app needs in one call. `user`
 * is null when not signed in; a signed-in user without the server
 * administrator right has `isAdmin: false`.
 */
export interface SessionState {
  setUp: boolean;
  onboardingDone: boolean;
  user: SessionUser | null;
}

/** The signed-in user of GET /session and POST /setup. */
export interface SessionUser {
  id: number;
  username: string;
  isAdmin: boolean;
  mustChangePassword: boolean;
}

/** POST /setup (201) */
export interface SetupResponse {
  user: SessionUser;
}

// --- libraries, folders, items ---

export type LibraryKind = "movies" | "series";

/** `lastScanResult` of a library: counts, or an error code. */
export type ScanResult =
  | { added: number; updated: number; removed: number; problems: number }
  | { error: "scan_stopped" | "scan_failed" | (string & {}) };

/** GET /libraries entry; also POST/PUT /libraries responses. */
export interface Library {
  id: number;
  kind: LibraryKind;
  path: string;
  itemCount: number;
  scanning: boolean;
  /** 0..1 while the files are walked, else null. */
  progress: number | null;
  lastScanAt: Time | null;
  lastScanResult: ScanResult | null;
}

/** POST /libraries/{id}/scan (202) */
export interface ScanStarted {
  status: "started";
}

/** A folder in GET /folders. */
export interface Folder {
  name: string;
  path: string;
  hasSubfolders: boolean;
  /** Is, contains or is inside a library. */
  inUse: boolean;
}

/** GET /folders?path=&q= */
export interface FolderListing {
  path: string;
  /** null at the media folder. */
  parent: string | null;
  /** The folders matching `q` (case-insensitive substring), at most 1000. */
  folders: Folder[];
  /** Video files directly in `path`. */
  videoFiles: number;
  /** Folders directly in `path` (all of them, whatever `q`). */
  subfolders: number;
  /** More folders match than were sent. */
  truncated: boolean;
}

export type ItemKind = "movie" | "series";

/** An age rating as an age 0..18 (0: all ages); labels come from GET /rating-systems. */
export type Rating = number;

/** A movie or series: GET /items/{id}, PUT /items/{id}/rating, GET /items?unrated=true items. */
export interface Item {
  id: number;
  kind: ItemKind;
  title: string;
  year: number | null;
  libraryId: number;
  /** First file of a movie, folder of a series. */
  path: string;
  tmdbId: number | null;
  rating: Rating | null;
  ratingSource: "manual" | "tmdb" | null;
  /** For children by hand (shown to profiles that see only titles for children); null: by its genres. */
  kidsOverride?: boolean | null;
  /** It has a TMDB genre for children (Animation, Family, Kids). */
  kidsByGenre?: boolean;
  /** "ok", "unrecognized" or "problem". */
  status: string;
}

/** GET /unmatched entry: an item with a pre-filled TMDB search. */
export interface UnmatchedItem extends Item {
  suggestedQuery: string;
  suggestedYear: number | null;
}

/** GET /items?unrated=true */
export interface ItemPage {
  items: Item[];
  total: number;
}

/** GET /tmdb/search entry. */
export interface TmdbResult {
  tmdbId: number;
  title: string;
  year: number | null;
  overview: string;
  posterUrl: string | null;
  /** Movies, with ?item=: the movie of the item's library already matched with this result (the item would become a version of it). */
  inLibrary?: { itemId: number; title: string; year: number | null };
}

/** POST /items/{id}/assign answer: the movie or series that now holds the item (another id when it became a version of a movie). */
export interface AssignResult {
  itemId: number;
}

// --- households, profiles, devices ---

/** GET /households entry; PUT /households/{id}. */
export interface Household {
  id: number;
  name: string;
  profileCount: number;
  deviceCount: number;
  /** The libraries its TVs, profiles and users can see. */
  libraryIds: number[];
}

/** POST /households (201) */
export interface HouseholdCreated {
  id: number;
  name: string;
  libraryIds: number[];
}

/** A profile colour key; hex values and order in colors.ts. */
export type ProfileColor = "amber" | "green" | "blue" | "purple" | "pink" | "coral" | "lime" | "sand";

/** A profile age limit (an age of the rating systems). */
export type MaxAge = number;

/** GET /profiles entry; POST /profiles (201). */
export interface Profile {
  id: number;
  name: string;
  color: ProfileColor;
  hasPin: boolean;
  householdId: number;
  /** null: no limit. */
  maxAge: MaxAge | null;
  /** Sees only titles for children (a genre for children, or set by hand), within maxAge. */
  kidsOnly: boolean;
  /** Episodes not watched yet show no image or description. */
  hideSpoilers: boolean;
  /** ISO 639-1 code; "" = the original audio. */
  audioLanguage: string;
  subtitleMode: SubtitleMode;
  /** ISO 639-1 code; "" when subtitleMode is "off". */
  subtitleLanguage: string;
}

export type SubtitleMode = "off" | "always" | "foreign";

/** GET /profiles/{id}/dependents: what deleting the profile deletes too. */
export interface ProfileDependents {
  users: { id: number; username: string }[];
  devices: { id: number; name: string }[];
}

/** GET /users entry (a watcher account); PUT /users/{id}. */
export interface User {
  id: number;
  username: string;
  householdId: number;
  /** null: the whole household. */
  profileId: number | null;
  canManage: boolean;
  /** Server admin (Serverbeheer): may use the admin screen. Only a whole-household user. */
  isAdmin: boolean;
  createdAt: Time;
  lastLoginAt: Time | null;
  /** Sign-ins are blocked for a while after too many wrong passwords. */
  locked: boolean;
}

/** GET /invitations entry (an open invitation). */
export interface Invitation {
  id: number;
  label: string;
  /** null: accepting makes a new household called `newHouseholdName`. */
  householdId: number | null;
  newHouseholdName: string;
  libraryIds: number[];
  profileId: number | null;
  canManage: boolean;
  createdAt: Time;
  expiresAt: Time;
  /** Who made it; null when that account is gone. */
  createdBy: string | null;
}

/** POST /invitations (201). */
export interface InvitationCreated {
  invitation: Invitation;
  url: string;
}

/** POST /users/{id}/password-link. */
export interface ShareLink {
  url: string;
  expiresAt: Time;
}

/** POST /invitations/{id}/reissue: the invitation keeps its expiry. */
export interface ReissuedLink {
  url: string;
}

/** What a TV reported it can play. */
export interface DeviceCapabilities {
  video: string[];
  audio: string[];
  hdr10: boolean;
  hlg: boolean;
  dolbyVision: boolean;
  maxWidth: number;
}

/** GET /devices entry; PUT /devices/{id}. */
/** GET /browser-devices: a browser with active playback problems (browsers are not in GET /devices). */
export interface BrowserDevice {
  id: number;
  /** The User-Agent it signed in with. */
  name: string;
  /** Its user; null once removed. */
  username: string | null;
  lastSeen: string;
  activeFailures: number;
  lastFailedAt: string | null;
}

export interface Device {
  id: number;
  name: string;
  householdId: number;
  /** The only profile this TV may use; null: none. */
  lockedProfileId: number | null;
  createdAt: Time;
  lastSeen: Time;
  /** null until the TV reports them. */
  capabilities: DeviceCapabilities | null;
  /** Playback failures that count (the active ones of GET /devices/{id}/failures). */
  activeFailures: number;
  /** The latest failure of any kind; null without one (or only from before it was recorded). */
  lastFailedAt: Time | null;
  /** Who paired the TV: null for an administrator; username null once that user is removed. */
  pairedBy: { userId: number; username: string | null } | null;
}

/** POST /devices/claim */
export interface ClaimResult {
  source: "local" | "connect";
}

/** GET /devices/{id}/failures entry. */
export interface Failure {
  signature: string;
  count: number;
  /** null: from before this was recorded. */
  lastFailedAt: Time | null;
  /** Counts in the playback decision. */
  active: boolean;
}

// --- settings, hardware, status, events ---

export type HardwareMode = "auto" | "cpu";
export type HardwareKind = "vaapi" | "qsv" | "nvenc" | "cpu";

/**
 * How TVs reach the server: not set up yet (no Yomi Connect, no TV port),
 * automatic through Yomi Connect, or an own https address (customUrl).
 */
export type AddressMode = "unset" | "connect" | "custom";

/** The trailers setting: by itself on the title page ("auto"), only with the Trailer button, or none. */
export type TrailersMode = "auto" | "button" | "off";

/** GET /settings; PUT /settings. */
export interface Settings {
  serverName: string;
  /** Whether the server looks up the newest version once a day. Optional only for older servers (on). */
  updateCheck?: boolean;
  /** Whether the server announces itself on the local network (Bonjour). Optional only for older servers (on). */
  announceLan?: boolean;
  /** Whether admin changes need a confirmed password. Optional only for older servers (off). */
  adminConfirmPassword?: boolean;
  /** The stored setting; with addressMode "custom" it is applied right away. */
  customUrl: string;
  /** The custom URL in use now ("" if none): YOMI_CUSTOM_URL, or the setting in "custom" mode. */
  customUrlEffective: string;
  /** Where customUrlEffective came from: YOMI_CUSTOM_URL ("env") or the setting. */
  customUrlSource: "env" | "setting" | "";
  /**
   * The stored customUrl was rejected as invalid at startup (and not changed
   * since): a restart will not apply it. Optional only for older servers.
   */
  customUrlRejected?: boolean;
  /** Takes effect without a restart; YOMI_CUSTOM_URL forces "custom". */
  addressMode: AddressMode;
  /** ISO 3166-1 alpha-2 country whose age ratings are used (GET /rating-systems). */
  ratingCountry: string;
  /**
   * TMDB language of titles, descriptions and logos ("nl-NL", "en-US", …);
   * English fills in what is missing. (The admin screen's language is
   * kept per browser, not on the server.)
   */
  metadataLanguage: string;
  /**
   * Whether video may be converted (default true; optional only for older
   * servers, where a missing field means true). Off: video is only copied.
   */
  transcodeVideo?: boolean;
  hardwareMode: HardwareMode;
  /** Effective limit. */
  maxTranscodes: number;
  maxTranscodesSource: "setting" | "env" | "default";
  /** Upload speed at home in Mbit/s; 0 = not set. */
  uploadMbps: number;
  /** Read-only. */
  transcodeDir: string;
  onboardingDone: boolean;
  /** Wanted subtitle languages, ISO 639-1 ("nl", "en"). */
  subtitleLanguages?: string[];
  /** Times of day ("03:00") the server searches for subtitles. */
  subtitleTimes?: string[];
  /** Check subtitles of videos without a built-in subtitle against the audio; absent means on. */
  subtitleAudioSync?: boolean;
  /** Whether subtitles move to the top over text at the bottom of the picture. Optional only for older servers (on). */
  subtitlePictureText?: boolean;
  /** Whether segments are looked up for movies; absent means on. */
  segmentMovies?: boolean;
  /** Whether segments are looked up for series; absent means on. */
  segmentSeries?: boolean;
  /** Whether titles play trailers (a trailer file or TMDB's YouTube trailer): by themselves on the title page and with the Trailer button, only with the button, or not at all. Absent means auto. */
  trailers?: TrailersMode;
}

/** A field of a provider's settings (GET /providers). */
export interface ProviderField {
  name: string;
  /** Write-only (a password): its value is never sent. */
  secret: boolean;
  /** The longest value allowed; 0: no limit. */
  max: number;
  /** The provider also works without it. */
  optional?: boolean;
  /** The stored value; only for a field that is not secret. */
  value?: string;
  /** The field has a value. */
  set: boolean;
}

export type ProviderKind = "metadata" | "subtitles" | "segments";

/** GET /providers entry: every provider of every kind, added or not. */
export interface Provider {
  id: string;
  kind: ProviderKind;
  name: string;
  /** The provider is added (used by the server). */
  added: boolean;
  /** The provider can work in this build. */
  available: boolean;
  /** Every field has a value. */
  configured: boolean;
  /** The provider can be removed (not for TMDB). */
  removable: boolean;
  /** The provider has a Test (POST /providers/{id}/test). */
  testable: boolean;
  /** The provider limits downloads per day. */
  quota: boolean;
  /** The last known downloads left today; null: unknown or no quota. */
  remaining: number | null;
  /** TMDB only: where the key in use comes from. */
  keySource?: "own" | "connect" | "builtin" | "";
  fields: ProviderField[];
}

/** POST /providers/{id}/test: the downloads left today (null: unknown or no quota). */
export interface ProviderTest {
  remaining: number | null;
}

/** GET /subtitles/providers entry (only the added providers, in the order they are tried). */
export interface SubtitleProvider {
  id: string;
  name: string;
  enabled: boolean;
  available: boolean;
  configured: boolean;
  quota: boolean;
  remaining: number | null;
}

/** GET /subtitles/status; without an active provider `enabled` is false and only `running`, `queued` and the picture text counts are set. */
export interface SubtitleStatus {
  enabled: boolean;
  downloadedToday: number;
  remaining: number | null;
  /** Unix seconds; 0 = none planned. */
  nextRun: number;
  running: boolean;
  /** Items still waiting for the worker; absent on servers that do not say. */
  queued?: number;
  /** Played files checked for text in the picture, of `pictureTextTotal`; absent on older servers. */
  pictureTextChecked?: number;
  pictureTextTotal?: number;
}

/** GET /segments/sources entry: `chapters`, the added segment providers and `audio`, in the order they are used. */
export interface SegmentSource {
  id: string;
  name: string;
  enabled: boolean;
  /** False for `audio` when the server's ffmpeg has no Chromaprint: it cannot be switched on. */
  available: boolean;
}

/** GET /segments/status. */
export interface SegmentStatus {
  /** A source is on. */
  enabled: boolean;
  /** Movies and episodes with a playable file. */
  files: number;
  /** Of those, the files with a segment of an enabled source. */
  withSegments: number;
  /** Items a TV opened that wait for a lookup. */
  queued: number;
  running: boolean;
  /** Unix seconds: TheIntroDB's daily limit ends and its lookups go on; 0 = not stopped. */
  stoppedUntil: number;
  /** The server's ffmpeg has Chromaprint (audio analysis can run). */
  audioAvailable: boolean;
  /** Episodes (season above 0, with a playable file) audio analysis has looked at, of `audioTotal`; one alone in its season counts once marked not found. */
  audioChecked: number;
  audioTotal: number;
}

/** A label of an age rating system and the age (0–18) it stands for. */
export interface RatingLevel {
  label: string;
  age: number;
}

/** GET /rating-systems entry: one country's age ratings. */
export interface RatingSystem {
  /** ISO 3166-1 alpha-2, as in Settings.ratingCountry. */
  country: string;
  /** E.g. "Kijkwijzer". */
  name: string;
  levels: RatingLevel[];
}

/** POST /hardware/test: the hardware test result. */
export interface HardwareResult {
  kind: HardwareKind;
  device: string;
  h264: boolean;
  hevc: boolean;
  tonemap: boolean;
  /** × realtime; 0 = unknown. */
  speed4K: number;
}

export type StatusProblem =
  | "no_libraries"
  | "no_tmdb_key"
  | "connect_not_registered"
  | "connect_server_too_old"
  | "certificate_missing"
  | "certificate_expiring"
  | "transcode_dir_full";

export interface Watching {
  deviceId: number;
  deviceName: string;
  profileName: string;
  itemId: number;
  title: string;
  method: "remux" | "audio" | "video";
  /** Outside the home network. */
  remote: boolean;
  /** The quality step it is converted to; null when not limited. */
  quality: { height: number; kbps: number } | null;
}

export interface StatusHardware {
  /** "" until the hardware has been detected. */
  kind: HardwareKind | "";
  h264: boolean;
  hevc: boolean;
  speed4K: number;
  mode: HardwareMode;
}

/**
 * The pairing service: no address chosen yet, registering / requesting the
 * certificate, registered, or failing.
 */
export type ConnectState = "not_set_up" | "starting" | "registered" | "error";

export interface StatusConnect {
  /** Optional only for older servers (they report registered/lastError only). */
  state?: ConnectState;
  registered: boolean;
  address: string;
  /** "" while not registered. */
  hostname: string;
  certificateExpiresAt: Time | null;
  /** "register_failed", "lan_address_failed", "address_failed", "config_failed", "clock_wrong", "server_too_old" or "". */
  lastError: string;
  lastErrorDetail: string | null;
  /**
   * With "clock_wrong": seconds the server's clock is ahead of Yomi
   * Connect's (negative: behind). Null otherwise; absent on older servers.
   */
  clockOffsetSeconds?: number | null;
}

export type ScanPhase = "queued" | "walking" | "probing" | "matching";

/** A scan in GET /status. */
export interface ScanStatus {
  libraryId: number;
  phase: ScanPhase;
  /** Walking: files found so far; probing / matching: files done. */
  done: number;
  /** null while unknown (queued, walking). */
  total: number | null;
}

/** GET /status */
export interface Status {
  /** The server's clock (relative times are computed against it; clock.ts). */
  now?: Time;
  ok: boolean;
  problems: StatusProblem[];
  version: string;
  counts: { movies: number; series: number; episodes: number };
  watching: Watching[];
  /** null while the first hardware test at startup runs (see hardwareTesting). */
  hardware: StatusHardware | null;
  /** The hardware test at startup still runs. Optional only for older servers. */
  hardwareTesting?: boolean;
  /** null without Yomi Connect. */
  connect: StatusConnect | null;
  /** Every started scan, also the queued ones. */
  scans: ScanStatus[];
  enrichment: { running: boolean; done: number; total: number };
  /**
   * The current or last round of looking up all age ratings again (after
   * the rating country changed): done of total movies and series. Optional
   * only for older servers.
   */
  ratingRefetch?: { running: boolean; done: number; total: number };
  /**
   * The current or last round of fetching all titles and descriptions
   * again (after the metadata language changed): done of total movies and
   * series. Optional only for older servers.
   */
  metadataRefetch?: { running: boolean; done: number; total: number };
  /** How this server was installed. Optional only for older servers. */
  install?: InstallKind;
  /** A newer release than this server; null or absent when none. */
  update?: UpdateInfo | null;
  /** A planned minimum that this server falls under; null or absent when none. */
  compatNotice?: { component: "tv" | "connect"; date: string } | null;
  /** Environment variables in use under their old names. */
  deprecatedEnv?: { old: string; new: string }[];
}

export type InstallKind = "unraid" | "docker" | "synology" | "linux";

export interface UpdateInfo {
  version: string;
  date: string;
  notes: string;
  highlights: string[];
}

export type EventKind =
  | "items_added"
  | "unrecognized"
  | "scan_failed"
  | "device_paired"
  | "device_removed"
  | "hardware_tested"
  | "certificate_renewed"
  | "certificate_failed"
  | "admin_granted"
  | "admin_revoked"
  | "pin_locked"
  | "versions_merged"
  | "user_added"
  | "user_removed"
  | "invitation_created"
  | "subtitles_run";

/**
 * GET /events: the list, or (servers that send their clock along) the list
 * with `now`. Read it with eventsOf (events.ts).
 */
export type EventsResponse = Event[] | { now: Time; events: Event[] };

/** GET /events entry. `data` depends on `kind` (docs/api.md "Events"). */
export interface Event {
  id: number;
  at: Time;
  kind: EventKind | (string & {});
  itemId: number | null;
  libraryId: number | null;
  deviceId: number | null;
  data: Record<string, unknown> | null;
}

/** GET /internet (docs/api.md "Admin API"): reachability from the internet. */
export interface Internet {
  available: boolean;
  /** Why not available: custom, unset, connect_unsupported, connect_not_ready; "" when it is. */
  reason: string;
  enabled: boolean;
  /** The external port; 0 while off. */
  port: number;
  /** The TV port, so the router passes it on unchanged. */
  suggestedPort: number;
  /** The TV port the router forwards to. */
  internalPort: number;
  lanIp: string;
  publicIp: string;
  hostname: string;
  webUrl: string;
  active: boolean;
  lastError: string;
  /** Yomi Connect's check that this server answers on the public address:
   * "ok", or why the name still points at the LAN IP (refused, timeout,
   * no_tls, wrong_certificate, no_proof, rate_limited); "" from an older
   * Connect or while off. */
  publicCheck: string;
  /** The links already given out; they start with webUrl. */
  openInvitations: number;
  openPasswordLinks: number;
  /** The admin screen may be turned on for outside: an own address, or Connect with internet access on. */
  adminAvailable: boolean;
  /** The admin screen answers from outside (PUT /internet/admin). */
  adminEnabled: boolean;
  /** The switch can be changed from here: only from the home network. */
  adminChangeable: boolean;
  /** The server runs on a VPS: internet access and the admin screen from outside are fixed on. */
  vps: boolean;
}

/** POST /internet/check. */
export interface InternetCheck {
  publicIp: string;
  /** ok, port_closed, timeout, other_device, no_public_ip, connect_unsupported, certificate_pending. */
  outside: string;
  /** ok, failed, other_device, skipped. */
  loopback: string;
}

// --- media browser ---

/** GET /items entry: an Item plus what a poster grid needs. */
export interface BrowseItem extends Item {
  /** Poster URL, "" when none. */
  poster: string;
  addedAt: number;
  episodeCount: number;
  /** Runtime in seconds (0 when unknown). */
  durationS: number;
  /** Best video of the title; null when unknown. */
  quality: VideoInfo | null;
  /** Per wanted language the state of the played file (a series folds its episodes); absent on older servers. */
  subtitleStatus?: Record<string, SubtitleState>;
  /** Series only: per wanted language how many episodes have a subtitle. */
  subtitleCoverage?: Record<string, SubtitleCoverage>;
  seasonCount: number;
  /** Pre-filled TMDB search; only for items with status "unrecognized". */
  suggestedQuery?: string;
  suggestedYear?: number | null;
}

/** GET /items?kind=… */
export interface BrowsePage {
  items: BrowseItem[];
  total: number;
  /** Totals of the whole kind/library, whatever the filter. */
  counts: { all: number; unrecognized: number; unrated: number; kindTotal: number; noSubs?: number };
  /** The wanted subtitle languages (ISO 639-1); the first one drives the "without subtitles" filter. */
  subtitleLanguages?: string[];
}

/** ok: an embedded track or a synced file (a series: every episode); pending: files still to be checked; partial: some episodes have one; none. */
export type SubtitleState = "ok" | "pending" | "partial" | "none";

/** Episodes of a series with a synced subtitle (`ok`) or only an unchecked one (`pending`), of `total` with a playable file. */
export interface SubtitleCoverage {
  ok: number;
  pending: number;
  total: number;
}

/** A subtitle file next to a media file (not an embedded track). */
export interface SubtitleFile {
  id: number;
  /** ISO 639-1; "" when unknown. */
  language: string;
  forced: boolean;
  kind: "sidecar" | "download" | "corrected";
  status: "unchecked" | "in_sync" | "corrected" | "rejected" | "out_of_sync";
  /** {ratio, offsetMs, segments, dropped, …} of a sync; null when none. */
  correction: SubtitleCorrection | null;
  score: number | null;
  /** "media": next to the video; "data": in Yomi's data folder (the media folder is read-only, or the name next to the video is taken). */
  location?: "media" | "data";
  /** Why a download is in the data folder, as the server recorded it; "" when not known. */
  locationReason?: "name_taken" | "not_writable" | "";
  /** Why a check left it unchecked: no embedded text subtitle to compare with, too little speech, no clear match with the audio, too few lines, an error; "" when not checked yet (or decided). */
  checkNote?: "no_reference" | "no_speech" | "reference_sparse" | "subtitle_sparse" | "error" | "audio_inconclusive" | "";
}

export interface SubtitleCorrection {
  ratio?: number;
  offsetMs?: number;
  segments?: { fromMs: number; offsetMs: number }[];
  dropped?: number;
  /** "audio": synced against the audio; absent: against an embedded subtitle. */
  method?: "audio";
}

/** The outcome of the last search for a file and language. */
export interface SubtitleJob {
  language: string;
  lastResult: string;
  /** Unix seconds; 0 = none planned. */
  nextTry: number;
}

export interface AudioTrack {
  index: number;
  codec: string;
  language?: string;
  title?: string;
  channels: number;
  default: boolean;
}

export interface SubtitleTrack {
  index: number;
  codec: string;
  language?: string;
  title?: string;
  image: boolean;
  default: boolean;
  forced: boolean;
}

/** Resolution and HDR format of a video stream. */
export interface VideoInfo {
  width: number;
  height: number;
  hdr?: string;
}

export type MediaFilter = "all" | "unrecognized" | "unrated" | "nosubs";
export type MediaView = "list" | "grid";

export interface TitleFile {
  id: number;
  path: string;
  size: number;
  playable: boolean;
  problem: string;
  durationS: number;
  video: VideoInfo | null;
  audio: AudioTrack[];
  subtitles: SubtitleTrack[];
  /** Video codec as ffprobe names it ("hevc"); "" without video. */
  videoCodec: string;
  /** Container ("matroska,webm", "mov,mp4,..."). */
  container: string;
  /** Sidecar, downloaded and corrected subtitle files (the embedded tracks are in `subtitles`). Absent on older servers. */
  subtitleFiles?: SubtitleFile[];
  subtitleJobs?: SubtitleJob[];
  /** Only on the played file; absent on other files and on older servers. */
  segments?: FileSegments;
}

export type SegmentKind = "intro" | "recap" | "credits" | "preview";

/** A segment the TV uses; `source` is a source id. */
export interface UsedSegment {
  kind: SegmentKind;
  startS: number;
  /** null = until the end. */
  endS: number | null;
  auto: boolean;
  source: string;
}

export interface SegmentRow {
  kind: SegmentKind;
  startS: number;
  endS: number | null;
  certain: boolean;
  used: boolean;
  fits: boolean;
}

export interface SegmentSourceReport {
  id: string;
  name: string;
  enabled: boolean;
  /** "not_found", "gone", "error", null (never looked up) or another value when found. */
  result: string | null;
  checkedAt: string | null;
  segments: SegmentRow[];
}

export interface FileSegments {
  used: UsedSegment[];
  sources: SegmentSourceReport[];
}

export interface TitleEpisode {
  id: number;
  episode: number | null;
  title: string;
  still: string;
  status: string;
  files: TitleFile[];
  /** Runtime in seconds (0 = unknown). */
  durationS: number;
  /** Unix seconds. */
  addedAt: number;
  subtitleStatus?: Record<string, SubtitleState>;
  /** A number set by hand (PUT /episodes/{id}/number) is in force; absent means false. */
  numberSet?: boolean;
}

/** PUT and DELETE /episodes/{id}/number: the series that now holds the episode (it may have moved to another). */
export interface EpisodeNumberResult {
  seriesId: number;
  episodeId: number;
}

export interface TitleSeason {
  id: number;
  /** 0 = specials. */
  season: number;
  episodes: TitleEpisode[];
}

/** GET /items/{id} */
export interface TitleDetail extends Item {
  overview: string;
  poster: string;
  backdrop: string;
  libraryName: string;
  /** Unix seconds. */
  addedAt: number;
  /** Runtime in seconds (0 = unknown). */
  durationS: number;
  /** Pre-filled TMDB search; only for items with status "unrecognized". */
  suggestedQuery?: string;
  suggestedYear?: number | null;
  /** Movies; omitted when empty. */
  files?: TitleFile[];
  /** Series; omitted when empty. */
  seasons?: TitleSeason[];
  /** The wanted subtitle languages and, for a movie, the state of its played file per language. */
  subtitleLanguages?: string[];
  subtitleStatus?: Record<string, SubtitleState>;
}
